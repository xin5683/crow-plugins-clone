package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Plugin struct {
	Repo     Repo
	Pipeline Pipeline
	Netrc    Netrc
	Config   Config
	Backoff  Backoff
}

const (
	customCertDownloadTimeout = 30 * time.Second
	sha1HashLength            = 40
	sha256HashLength          = 64
	maxCustomCertSize         = 1 << 20
	workspacePermissions      = 0o777
	maxInlineCredentialSize   = 1 << 20
)

var defaultEnvVars = []string{
	// do not set GIT_TERMINAL_PROMPT=0, otherwise git won't load credentials from ".netrc"
	"GIT_LFS_SKIP_SMUDGE=1", // prevents git-lfs from retrieving any LFS files
}

func (p Plugin) Exec() error {
	// set umask to 0 so cloned files are
	// accessible from non-root containers
	umask()
	if err := p.validateMergePullRequest(); err != nil {
		return err
	}

	if p.Pipeline.Path == "" {
		return fmt.Errorf("workspace path is required")
	}
	if err := os.MkdirAll(p.Pipeline.Path, workspacePermissions); err != nil {
		return fmt.Errorf("create workspace: %w", err)
	}

	// make sure pipeline workspace is always writable for anyone
	if err := os.Chmod(p.Pipeline.Path, workspacePermissions); err != nil {
		return fmt.Errorf("make workspace writable: %w", err)
	}
	newRepository, err := isDirEmpty(filepath.Join(p.Pipeline.Path, ".git"))
	if err != nil {
		return fmt.Errorf("inspect Git repository: %w", err)
	}
	if newRepository {
		remoteURL := p.Repo.Clone
		if p.Config.UseSSH {
			remoteURL = p.Repo.CloneSSH
		}
		if remoteURL == "" {
			return fmt.Errorf("clone remote URL is required")
		}
	}
	if p.Config.SafeDirectory == "" {
		p.Config.SafeDirectory = p.Pipeline.Path
	}

	err = writeNetrc(p.Config.Home, p.Netrc.Machine, p.Netrc.Login, p.Netrc.Password)
	if err != nil {
		return err
	}

	commandEnv, err := commandEnvironment(p.Config.Home)
	if err != nil {
		return err
	}
	p.Config.env = commandEnv

	var cmds []*exec.Cmd
	cleanupCustomCert := func() {}
	cleanupSSHKey := func() {}
	defer func() {
		cleanupCustomCert()
		cleanupSSHKey()
	}()
	if p.Config.CustomCert != "" && p.Config.CustomCertRaw != "" {
		return fmt.Errorf("custom-cert and custom-cert-raw cannot be used together")
	}
	if p.Config.SSHKey != "" && p.Config.SSHKeyRaw != "" {
		return fmt.Errorf("ssh-key and ssh-key-raw cannot be used together")
	}

	switch {
	case p.Config.SkipVerify:
		cmds = append(cmds, skipVerify())
	case p.Config.CustomCertRaw != "":
		certPath, cleanup, err := prepareInlineCredential(p.Config.CustomCertRaw, "clone-custom-cert-*.pem")
		if err != nil {
			return fmt.Errorf("prepare inline custom certificate: %w", err)
		}
		cleanupCustomCert = cleanup
		cmds = append(cmds, setCustomCert(certPath))
	case p.Config.CustomCert != "":
		certPath, cleanup, err := prepareCustomCert(p.Config.CustomCert)
		if err != nil {
			return err
		}
		cleanupCustomCert = cleanup
		cmds = append(cmds, setCustomCert(certPath))
	}
	if p.Config.SSHKeyRaw != "" {
		sshKeyPath, cleanup, err := prepareInlineCredential(p.Config.SSHKeyRaw, "clone-ssh-key-*")
		if err != nil {
			return fmt.Errorf("prepare inline SSH key: %w", err)
		}
		cleanupSSHKey = cleanup
		p.Config.SSHKey = sshKeyPath
	}

	// autodetect object-format if not set
	if p.Repo.ObjectFormat == "" {
		p.Repo.ObjectFormat = "sha1"
		if len(p.Pipeline.Commit) == sha256HashLength {
			p.Repo.ObjectFormat = "sha256"
		}
	}

	if newRepository {
		cmds = append(cmds, initGit(p.Config.Branch, p.Repo.ObjectFormat))
		cmds = append(cmds, safeDirectory(p.Config.SafeDirectory))
		if p.Config.UseSSH {
			// If env var PLUGIN_USE_SSH is set to true, use SSH instead of HTTPS
			cmds = append(cmds, remote(p.Repo.CloneSSH))
		} else {
			cmds = append(cmds, remote(p.Repo.Clone))
		}
	}
	if p.Config.UseSSH && p.Config.SSHKey != "" {
		cmds = append(cmds, sshKeyHandler(p.Config.SSHKey))
	}

	switch {
	case p.Pipeline.Ref != "":
		// fetch and checkout by ref
		_, _ = fmt.Fprintln(os.Stdout, "using head checkout")
		cmds = append(cmds, fetch(p.Pipeline.Ref, p.Config.Tags, p.Config.Depth, p.Config.filter))
		cmds = append(cmds, checkoutHead())
	case p.Config.BranchExplicit:
		// An explicitly configured branch overrides the pipeline commit.
		cmds = append(cmds, fetch(p.Config.Branch, p.Config.Tags, p.Config.Depth, p.Config.filter))
		cmds = append(cmds, checkoutHead())
	case len(p.Pipeline.Commit) != sha1HashLength && len(p.Pipeline.Commit) != sha256HashLength:
		// fetch requires full SHA1 (40 chars) or SHA256 (64 chars) commits (unambiguous reference)
		// for short SHA1 or SHA256, fetch and switch the branch before commit reset
		if p.Config.Branch == "" {
			return fmt.Errorf("short commit SHA1 checkout requires a branch")
		}
		cmds = append(cmds, fetch(p.Config.Branch, p.Config.Tags, p.Config.Depth, p.Config.filter))
		cmds = append(cmds, switchBranch(p.Config.Branch))
		cmds = append(cmds, checkoutSha(p.Pipeline.Commit))
	default:
		// fetch and checkout by commit sha
		cmds = append(cmds, fetch(p.Pipeline.Commit, p.Config.Tags, p.Config.Depth, p.Config.filter))
		cmds = append(cmds, checkoutSha(p.Pipeline.Commit))
	}

	// Run the clone (fetch + checkout) first.
	if err := p.runCmds(cmds); err != nil {
		return err
	}
	if p.Config.MergePullRequest {
		mergeCommands := []*exec.Cmd{
			fetchTargetBranch(p.Pipeline.TargetBranch),
			mergeTargetBranch(p.Pipeline.TargetBranch),
		}
		if err := p.runCmds(mergeCommands); err != nil {
			return err
		}
	}

	// Handle submodules only when the repository actually declares any. Running
	// `git submodule update` on a repo without a .gitmodules is a harmless no-op
	// on most platforms, but on the Windows clone image it shells out to a POSIX
	// helper that can fail (the MSYS2 sh can't start on some Windows bases);
	// skipping it when there is nothing to do avoids that path entirely.
	if p.Config.Recursive {
		gitmodulesExists, err := pathExists(filepath.Join(p.Pipeline.Path, ".gitmodules"))
		if err != nil {
			return fmt.Errorf("inspect .gitmodules: %w", err)
		}
		if gitmodulesExists {
			var sub []*exec.Cmd
			if p.Config.Submodules != "" {
				var submoduleOverrides map[string]string
				if err := json.Unmarshal([]byte(p.Config.Submodules), &submoduleOverrides); err != nil {
					return fmt.Errorf("could not parse submodule_override map: %w", err)
				}
				for name, submoduleURL := range submoduleOverrides {
					sub = append(sub, remapSubmodule(name, submoduleURL)...)
				}
			}
			sub = append(sub, updateSubmodules(p.Config.SubmoduleRemote, p.Config.SubmodulePartial))
			if err := p.runCmds(sub); err != nil {
				return err
			}
			if p.Config.Lfs {
				if err := p.runCmds([]*exec.Cmd{pullSubmoduleLFS(p.Config.LfsCacheDir)}); err != nil {
					return err
				}
			}
		}
	}

	if p.Config.Lfs {
		if err := p.runCmds([]*exec.Cmd{fetchLFS(p.Config.LfsCacheDir), checkoutLFS(p.Config.LfsCacheDir)}); err != nil {
			return err
		}
	}

	return nil
}

func (p Plugin) validateMergePullRequest() error {
	if !p.Config.MergePullRequest {
		return nil
	}
	if p.Pipeline.Event != "pull_request" {
		return fmt.Errorf("merge_pull_request requires a pull_request pipeline event")
	}
	if p.Pipeline.TargetBranch == "" {
		return fmt.Errorf("merge_pull_request requires PLUGIN_TARGET_BRANCH or CI_COMMIT_TARGET_BRANCH")
	}
	if p.Pipeline.Ref != "" {
		return fmt.Errorf("merge_pull_request cannot be combined with an explicit ref checkout")
	}
	return nil
}

// runCmds executes git commands sequentially in the workspace, retrying
// transient failures per the configured backoff.
func (p Plugin) runCmds(cmds []*exec.Cmd) error {
	for _, cmd := range cmds {
		stdoutBuffer := new(bytes.Buffer)
		stderrBuffer := new(bytes.Buffer)
		cmd.Dir = p.Pipeline.Path
		cmd.Env = p.Config.env
		cmd.Stdout = io.MultiWriter(os.Stdout, stdoutBuffer)
		cmd.Stderr = io.MultiWriter(os.Stderr, stderrBuffer)
		trace(cmd)
		err := cmd.Run()
		output := stdoutBuffer.String() + stderrBuffer.String()
		switch {
		case err != nil && shouldRetry(output):
			if err = retryExec(cmd, p.Backoff.Duration, p.Backoff.Attempts, err); err != nil {
				return err
			}
		case err != nil:
			return describeCommandError(output, err)
		}
	}

	return nil
}

func describeCommandError(output string, err error) error {
	normalized := strings.ToLower(output)
	sshFailures := []string{
		"permission denied (publickey)",
		"no supported authentication methods available",
	}
	for _, message := range sshFailures {
		if strings.Contains(normalized, message) {
			return fmt.Errorf("git SSH authentication failed: verify the SSH clone URL and configured SSH key: %w", err)
		}
	}

	httpsFailures := []string{
		"authentication failed",
		"could not read username",
		"could not read password",
		"invalid username or password",
		"terminal prompts disabled",
	}
	for _, message := range httpsFailures {
		if strings.Contains(normalized, message) {
			return fmt.Errorf("git HTTPS authentication failed: verify CI_NETRC_USERNAME and CI_NETRC_PASSWORD: %w", err)
		}
	}
	return err
}

func prepareCustomCert(certPath string) (string, func(), error) {
	if !IsUrl(certPath) {
		return certPath, func() {}, nil
	}

	downloadedPath, err := downloadCert(certPath)
	if err != nil {
		return "", func() {}, err
	}
	return downloadedPath, func() {
		_ = os.Remove(downloadedPath)
	}, nil
}

func prepareInlineCredential(encoded, pattern string) (string, func(), error) {
	if len(encoded) > base64.StdEncoding.EncodedLen(maxInlineCredentialSize)+2 {
		return "", func() {}, fmt.Errorf("encoded value exceeds maximum size")
	}
	content, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", func() {}, fmt.Errorf("decode base64 value: %w", err)
	}
	if len(content) > maxInlineCredentialSize {
		return "", func() {}, fmt.Errorf("decoded value exceeds %d bytes", maxInlineCredentialSize)
	}

	file, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", func() {}, fmt.Errorf("create temporary credential file: %w", err)
	}
	path := file.Name()
	remove := func() {
		_ = os.Remove(path)
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		remove()
		return "", func() {}, fmt.Errorf("write temporary credential file: %w", err)
	}
	if err := file.Close(); err != nil {
		remove()
		return "", func() {}, fmt.Errorf("close temporary credential file: %w", err)
	}
	return path, remove, nil
}

func IsUrl(str string) bool {
	u, err := url.Parse(str)
	return err == nil && u.Scheme != "" && u.Host != ""
}

func downloadCert(certURL string) (string, error) {
	client := &http.Client{Timeout: customCertDownloadTimeout}
	resp, err := client.Get(certURL)
	if err != nil {
		return "", fmt.Errorf("download custom SSL certificate: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("download custom SSL certificate: unexpected HTTP status %s", resp.Status)
	}

	out, err := os.CreateTemp("", "clone-custom-cert-*.pem")
	if err != nil {
		return "", fmt.Errorf("create custom SSL certificate file: %w", err)
	}
	path := out.Name()
	removeFile := true
	defer func() {
		if removeFile {
			_ = os.Remove(path)
		}
	}()

	written, copyErr := io.Copy(out, io.LimitReader(resp.Body, maxCustomCertSize+1))
	closeErr := out.Close()
	if copyErr != nil {
		return "", fmt.Errorf("write custom SSL certificate: %w", copyErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("close custom SSL certificate: %w", closeErr)
	}
	if written > maxCustomCertSize {
		return "", fmt.Errorf("download custom SSL certificate: response exceeds %d bytes", maxCustomCertSize)
	}

	removeFile = false
	return path, nil
}

// transientFailures lists lowercase fragments of Git and curl output that
// indicate a failure likely to succeed when the command is run again, such as
// a remote ref that is not yet visible, a server-side 5xx/429 response or a
// dropped connection.
var transientFailures = []string{
	"find remote ref",
	"the requested url returned error: 429",
	"the requested url returned error: 500",
	"the requested url returned error: 502",
	"the requested url returned error: 503",
	"the requested url returned error: 504",
	"rpc failed",
	"expected 'packfile'",
	"early eof",
	"unexpected disconnect",
	"the remote end hung up unexpectedly",
	"connection reset",
	"connection refused",
	"connection timed out",
	"operation timed out",
	"could not resolve host",
	"temporary failure in name resolution",
	"failed to connect to",
	"gnutls recv error",
	"ssl_read",
	"tls connection was non-properly terminated",
}

// permanentFailures lists lowercase fragments of output that indicate a failure
// that retrying cannot fix, such as rejected credentials. They take precedence
// over transientFailures because Git often reports both, for example
// "RPC failed" together with an HTTP 401.
var permanentFailures = []string{
	"the requested url returned error: 401",
	"the requested url returned error: 403",
	"the requested url returned error: 404",
	"permission denied (publickey)",
	"no supported authentication methods available",
	"authentication failed",
	"could not read username",
	"could not read password",
	"invalid username or password",
	"terminal prompts disabled",
	"repository not found",
}

const (
	// maxRetryDelay caps the exponential backoff between retry attempts.
	maxRetryDelay = 2 * time.Minute
	// retryJitterDivisor bounds the random jitter to delay/retryJitterDivisor.
	retryJitterDivisor = 5
)

// shouldRetry reports whether the command output describes a transient failure
// that is worth re-executing the command for.
func shouldRetry(s string) bool {
	normalized := strings.ToLower(s)
	for _, message := range permanentFailures {
		if strings.Contains(normalized, message) {
			return false
		}
	}
	for _, message := range transientFailures {
		if strings.Contains(normalized, message) {
			return true
		}
	}
	return false
}

// retryDelay returns the wait before the given zero-based retry attempt. The
// delay doubles with every attempt, is capped at maxRetryDelay and carries up
// to 20% random jitter so parallel workflows do not hit the forge in lockstep.
func retryDelay(base time.Duration, attempt int) time.Duration {
	if base <= 0 {
		return 0
	}
	delay := base
	for i := 0; i < attempt && delay < maxRetryDelay; i++ {
		delay *= 2
	}
	if delay > maxRetryDelay {
		delay = maxRetryDelay
	}
	if jitter := int64(delay / retryJitterDivisor); jitter > 0 {
		delay += time.Duration(rand.Int64N(jitter + 1))
	}
	return delay
}

// retryExec re-runs a command that failed transiently, up to retries times. It
// stops early when the command succeeds or fails with an error that retrying
// cannot fix, and returns the last error annotated by describeCommandError.
func retryExec(cmd *exec.Cmd, backoff time.Duration, retries int, previousErr error) error {
	err := previousErr
	output := ""
	for i := 0; i < retries; i++ {
		delay := retryDelay(backoff, i)
		_, _ = fmt.Fprintf(os.Stdout, "retry %d/%d in %v\n", i+1, retries, delay.Round(time.Millisecond))
		<-time.After(delay)

		// copy the original command
		outputBuffer := new(bytes.Buffer)
		retry := exec.Command(cmd.Args[0], cmd.Args[1:]...)
		retry.Dir = cmd.Dir
		retry.Env = cmd.Env
		retry.Stdout = io.MultiWriter(os.Stdout, outputBuffer)
		retry.Stderr = io.MultiWriter(os.Stderr, outputBuffer)
		trace(retry)
		err = retry.Run()
		if err == nil {
			return nil
		}
		output = outputBuffer.String()
		if !shouldRetry(output) {
			break
		}
	}
	return describeCommandError(output, err)
}

func appendEnv(cmd *exec.Cmd, env ...string) *exec.Cmd {
	cmd.Env = append(cmd.Env, env...)
	return cmd
}

// Creates an empty git repository.
func initGit(branch, objectFormat string) *exec.Cmd {
	if branch == "" {
		return appendEnv(exec.Command("git", "init", "--object-format", objectFormat), defaultEnvVars...)
	}
	return appendEnv(exec.Command("git", "init", "--object-format", objectFormat, "-b", branch), defaultEnvVars...)
}

func safeDirectory(safeDirectory string) *exec.Cmd {
	return appendEnv(exec.Command("git", "config", "--global", "--replace-all", "safe.directory", safeDirectory), defaultEnvVars...)
}

// Use a custom SSH key with core.sshCommand.
func sshKeyHandler(sshKey string) *exec.Cmd {
	return appendEnv(exec.Command("git", "config", "core.sshCommand", "ssh -i "+sshKey), defaultEnvVars...)
}

// Sets the remote origin for the repository.
func remote(remote string) *exec.Cmd {
	return appendEnv(exec.Command(
		"git",
		"remote",
		"add",
		"origin",
		remote,
	), defaultEnvVars...)
}

// Checkout executes a git checkout command.
func checkoutHead() *exec.Cmd {
	return appendEnv(exec.Command(
		"git",
		"checkout",
		"-qf",
		"FETCH_HEAD",
	), defaultEnvVars...)
}

// Checkout executes a git checkout command.
func checkoutSha(commit string) *exec.Cmd {
	return appendEnv(exec.Command(
		"git",
		"reset",
		"--hard",
		"-q",
		commit,
	), defaultEnvVars...)
}

// Switch executes a git switch command.
func switchBranch(branch string) *exec.Cmd {
	return appendEnv(exec.Command(
		"git",
		"switch",
		"-q",
		branch,
	), defaultEnvVars...)
}

// lfsStorageConfig returns the git arguments that configure the LFS storage
// directory. A command-level setting is used because it applies to the main
// repository and nested submodules alike, and it takes precedence over the
// repository's own configuration.
func lfsStorageConfig(cacheDir string) []string {
	if cacheDir == "" {
		return nil
	}
	return []string{"-c", "lfs.storage=" + cacheDir}
}

func lfsCommand(cacheDir string, args ...string) *exec.Cmd {
	gitArgs := append(lfsStorageConfig(cacheDir), "lfs")
	gitArgs = append(gitArgs, args...)
	return appendEnv(exec.Command("git", gitArgs...), defaultEnvVars...)
}

func fetchLFS(cacheDir string) *exec.Cmd {
	return lfsCommand(cacheDir, "fetch")
}

func checkoutLFS(cacheDir string) *exec.Cmd {
	return lfsCommand(cacheDir, "checkout")
}

func pullSubmoduleLFS(cacheDir string) *exec.Cmd {
	args := append(lfsStorageConfig(cacheDir), "submodule", "foreach", "--recursive", "git", "lfs", "pull")
	return appendEnv(exec.Command("git", args...), defaultEnvVars...)
}

// fetch returns git command that fetches from origin. If tags is true
// then tags will be fetched.
func fetch(ref string, tags bool, depth int, filter string) *exec.Cmd {
	tags_option := "--no-tags"
	if tags {
		tags_option = "--tags"
	}
	cmd := exec.Command(
		"git",
		"fetch",
		tags_option,
	)
	if depth != 0 {
		cmd.Args = append(cmd.Args, fmt.Sprintf("--depth=%d", depth))
	}
	if filter != "" {
		cmd.Args = append(cmd.Args, "--filter="+filter)
	}
	cmd.Args = append(cmd.Args, "origin")
	cmd.Args = append(cmd.Args, fmt.Sprintf("+%s:", ref))

	return appendEnv(cmd, defaultEnvVars...)
}

func fetchTargetBranch(branch string) *exec.Cmd {
	ref := "refs/heads/" + branch
	destination := "refs/remotes/origin/" + branch
	return appendEnv(exec.Command(
		"git",
		"fetch",
		"--no-tags",
		"origin",
		fmt.Sprintf("+%s:%s", ref, destination),
	), defaultEnvVars...)
}

func mergeTargetBranch(branch string) *exec.Cmd {
	return appendEnv(exec.Command(
		"git",
		"-c",
		"user.name=Crow CI",
		"-c",
		"user.email=crow@localhost",
		"merge",
		"--no-edit",
		"--no-ff",
		"refs/remotes/origin/"+branch,
	), defaultEnvVars...)
}

// updateSubmodules recursively initializes and updates submodules.
func updateSubmodules(remote, partial bool) *exec.Cmd {
	args := []string{"submodule", "update", "--init", "--recursive"}
	if partial {
		args = append(args, "--depth=1", "--recommend-shallow")
	}
	cmd := exec.Command("git", args...)

	if remote {
		cmd.Args = append(cmd.Args, "--remote")
	}

	return appendEnv(cmd, defaultEnvVars...)
}

// skipVerify returns a git command that, when executed configures git to skip
// ssl verification. This should may be used with self-signed certificates.
func skipVerify() *exec.Cmd {
	return appendEnv(exec.Command(
		"git",
		"config",
		"--global",
		"http.sslVerify",
		"false",
	), defaultEnvVars...)
}

func setCustomCert(path string) *exec.Cmd {
	return appendEnv(exec.Command(
		"git",
		"config",
		"--global",
		"http.sslCAInfo",
		path,
	), defaultEnvVars...)
}

// remapSubmodule returns git commands that configure a submodule URL at every
// path depth used while Git recursively enters parent submodules.
func remapSubmodule(name, url string) []*exec.Cmd {
	parts := strings.Split(strings.Trim(name, "/"), "/")
	commands := make([]*exec.Cmd, 0, len(parts))
	for i := range parts {
		key := fmt.Sprintf("submodule.%s.url", strings.Join(parts[i:], "/"))
		commands = append(commands, appendEnv(exec.Command(
			"git",
			"config",
			"--global",
			key,
			url,
		), defaultEnvVars...))
	}
	return commands
}

func commandEnvironment(home string) ([]string, error) {
	// make sure home dir exist and is set
	homeExist, err := pathExists(home)
	if err != nil {
		return nil, err
	}
	if !homeExist {
		return nil, fmt.Errorf("home directory '%s' do not exist", home)
	}

	env := make([]string, 0, len(os.Environ())+len(defaultEnvVars)+1)
	for _, variable := range os.Environ() {
		key, _, _ := strings.Cut(variable, "=")
		if strings.EqualFold(key, "HOME") || strings.EqualFold(key, "GIT_LFS_SKIP_SMUDGE") {
			continue
		}
		env = append(env, variable)
	}
	env = append(env, defaultEnvVars...)
	env = append(env, "HOME="+home)
	return env, nil
}
