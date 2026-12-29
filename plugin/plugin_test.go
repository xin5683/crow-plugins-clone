package main

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// commits is a list of commits of different types (push, pull request, tag)
// to help us verify that this clone plugin can handle multiple commit types.
var commits = []struct {
	path           string
	clone          string
	event          string
	branch         string
	commit         string
	ref            string
	file           string
	data           string
	dataSize       int64
	recursive      bool
	lfs            bool
	branchExplicit bool
}{
	// first commit
	{
		path:   "octocat/Hello-World",
		clone:  "https://github.com/octocat/Hello-World.git",
		event:  "push",
		branch: "master",
		commit: "553c2077f0edc3d5dc5d17262f6aa498e69d6f8e",
		ref:    "",
		file:   "README",
		data:   "Hello World!",
	},
	// head commit
	{
		path:   "octocat/Hello-World",
		clone:  "https://github.com/octocat/Hello-World.git",
		event:  "push",
		branch: "master",
		commit: "7fd1a60b01f91b314f59955a4e4d4e80d8edf11d",
		ref:    "",
		file:   "README",
		data:   "Hello World!\n",
	},
	// pull request commit
	{
		path:   "octocat/Hello-World",
		clone:  "https://github.com/octocat/Hello-World.git",
		event:  "pull_request",
		branch: "master",
		commit: "762941318ee16e59dabbacb1b4049eec22f0d303",
		ref:    "",
		file:   "README",
		data:   "Hello World!\n",
	},
	// branch
	{
		path:   "octocat/Hello-World",
		clone:  "https://github.com/octocat/Hello-World.git",
		event:  "push",
		branch: "test",
		commit: "b3cbd5bbd7e81436d2eee04537ea2b4c0cad4cdf",
		ref:    "",
		file:   "CONTRIBUTING.md",
		data:   "## Contributing\n",
	},
	// explicitly configured branches override the pipeline commit
	{
		path:           "octocat/Hello-World",
		clone:          "https://github.com/octocat/Hello-World.git",
		event:          "push",
		branch:         "test",
		branchExplicit: true,
		commit:         "7fd1a60b01f91b314f59955a4e4d4e80d8edf11d",
		file:           "CONTRIBUTING.md",
		data:           "## Contributing\n",
	},
	// tags
	{
		path:   "github/mime-types",
		clone:  "https://github.com/github/mime-types.git",
		event:  "tag",
		branch: "master",
		commit: "bf68d60215a167c935bc5976b7d06a7ffb290926",
		ref:    "",
		file:   ".gitignore",
		data:   "*.swp\n*~\n.rake_tasks~\nhtml\ndoc\npkg\npublish\ncoverage\n",
	},
	// submodules
	{
		path:      "test-assets/woodpecker-git-test-submodule",
		clone:     "https://github.com/test-assets/woodpecker-git-test-submodule.git",
		event:     "push",
		branch:    "main",
		commit:    "cc020eb6aaa601c13ca7b0d5db9d1ca694e7a003",
		ref:       "",
		file:      "Hello-World/README",
		data:      "Hello World!\n",
		recursive: true,
	},
	// checkout with ref only
	{
		path:  "octocat/Hello-World",
		clone: "https://github.com/octocat/Hello-World.git",
		event: "push",
		// commit: "a11fb45a696bf1d696fc9ab2c733f8f123aa4cf5",
		ref:  "pull/2403/head",
		file: "README",
		data: "Hello World!\n\nsomething is changed!\n",
	},
	// checkout with short SHA!
	{
		path:   "octocat/Hello-World",
		clone:  "https://github.com/octocat/Hello-World.git",
		event:  "pull_request",
		branch: "test",
		commit: "7629413",
		ref:    "",
		file:   "README",
		data:   "Hello World!\n",
	},
	// ### test lfs, please do not change order, otherwise TestCloneNonEmpty will fail ###
	// checkout with lfs skip
	{
		path:     "test-assets/woodpecker-git-test-lfs",
		clone:    "https://github.com/test-assets/woodpecker-git-test-lfs.git",
		event:    "push",
		commit:   "69d4dadb4c2899efb73c0095bb58a6454d133cef",
		ref:      "",
		file:     "4M.bin",
		dataSize: 132,
	},
	// checkout with lfs
	{
		path:     "test-assets/woodpecker-git-test-lfs",
		clone:    "https://github.com/test-assets/woodpecker-git-test-lfs.git",
		event:    "push",
		commit:   "69d4dadb4c2899efb73c0095bb58a6454d133cef",
		ref:      "",
		file:     "4M.bin",
		dataSize: 4194304,
		lfs:      true,
	},
}

// TestClone tests the ability to clone a specific commit into
// a fresh, empty directory every time.
func TestClone(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	for _, c := range commits {
		dir := setup(t)

		plugin := Plugin{
			Repo: Repo{
				Clone: c.clone,
			},
			Pipeline: Pipeline{
				Path:   filepath.Join(dir, c.path),
				Commit: c.commit,
				Event:  c.event,
				Ref:    c.ref,
			},
			Config: Config{
				Recursive:      c.recursive,
				Lfs:            c.lfs,
				Home:           "/tmp",
				Branch:         c.branch,
				BranchExplicit: c.branchExplicit,
			},
		}

		if err := plugin.Exec(); err != nil {
			t.Errorf("Expected successful clone. Got error. %s.", err)
		}

		if c.data != "" {
			data := readFile(plugin.Pipeline.Path, c.file)
			if data != c.data {
				t.Errorf("Expected %s to contain [%s]. Got [%s].", c.file, c.data, data)
			}
		}

		if c.dataSize != 0 {
			size := getFileSize(plugin.Pipeline.Path, c.file)
			if size != c.dataSize {
				t.Errorf("Expected %s size to be [%d]. Got [%d].", c.file, c.dataSize, size)
			}
		}
	}
}

func TestCloneRequiresWorkspace(t *testing.T) {
	plugin := Plugin{Config: Config{Home: t.TempDir()}}
	if err := plugin.Exec(); err == nil || !strings.Contains(err.Error(), "workspace path is required") {
		t.Fatalf("Expected workspace validation error, got %v", err)
	}
}

func TestCloneRequiresRemoteForNewRepository(t *testing.T) {
	plugin := Plugin{
		Pipeline: Pipeline{Path: t.TempDir()},
		Config:   Config{Home: t.TempDir()},
	}
	if err := plugin.Exec(); err == nil || !strings.Contains(err.Error(), "clone remote URL is required") {
		t.Fatalf("Expected remote validation error, got %v", err)
	}
}

func TestMergePullRequestValidation(t *testing.T) {
	testCases := []struct {
		name     string
		pipeline Pipeline
		expected string
	}{
		{
			name:     "invalid event",
			pipeline: Pipeline{Event: "push", TargetBranch: "main"},
			expected: "requires a pull_request pipeline event",
		},
		{
			name:     "missing target branch",
			pipeline: Pipeline{Event: "pull_request"},
			expected: "requires PLUGIN_TARGET_BRANCH or CI_COMMIT_TARGET_BRANCH",
		},
		{
			name:     "explicit ref",
			pipeline: Pipeline{Event: "pull_request", TargetBranch: "main", Ref: "refs/pull/1/head"},
			expected: "cannot be combined with an explicit ref checkout",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			plugin := Plugin{Pipeline: testCase.pipeline, Config: Config{MergePullRequest: true}}
			err := plugin.validateMergePullRequest()
			if err == nil || !strings.Contains(err.Error(), testCase.expected) {
				t.Fatalf("Expected validation error containing %q, got %v", testCase.expected, err)
			}
		})
	}

	plugin := Plugin{Pipeline: Pipeline{Event: "push"}}
	if err := plugin.validateMergePullRequest(); err != nil {
		t.Fatalf("Expected disabled pull request merging to preserve existing behavior, got %v", err)
	}
}

func TestMergePullRequest(t *testing.T) {
	remote, sourceCommit := createPullRequestRepository(t, false)
	workspace := filepath.Join(t.TempDir(), "workspace")
	plugin := Plugin{
		Repo: Repo{Clone: remote},
		Pipeline: Pipeline{
			Path:         workspace,
			Commit:       sourceCommit,
			Event:        "pull_request",
			TargetBranch: "main",
		},
		Config: Config{Home: t.TempDir(), MergePullRequest: true},
	}

	if err := plugin.Exec(); err != nil {
		t.Fatalf("Expected pull request merge to succeed: %v", err)
	}
	if data := readFile(workspace, "source.txt"); data != "source\n" {
		t.Errorf("Expected source content, got %q", data)
	}
	if data := readFile(workspace, "target.txt"); data != "target\n" {
		t.Errorf("Expected target content, got %q", data)
	}
	parents := strings.Fields(runGit(t, workspace, "show", "-s", "--format=%P", "HEAD"))
	if len(parents) != 2 {
		t.Fatalf("Expected a synthetic merge commit with two parents, got %v", parents)
	}
	if parents[0] != sourceCommit {
		t.Errorf("Expected source commit as first parent, got %q", parents[0])
	}
}

func TestMergePullRequestConflict(t *testing.T) {
	remote, sourceCommit := createPullRequestRepository(t, true)
	workspace := filepath.Join(t.TempDir(), "workspace")
	plugin := Plugin{
		Repo: Repo{Clone: remote},
		Pipeline: Pipeline{
			Path:         workspace,
			Commit:       sourceCommit,
			Event:        "pull_request",
			TargetBranch: "main",
		},
		Config: Config{Home: t.TempDir(), MergePullRequest: true},
	}

	if err := plugin.Exec(); err == nil {
		t.Fatal("Expected conflicting pull request merge to fail")
	}
	if data := readFile(workspace, "shared.txt"); !strings.Contains(data, "<<<<<<< HEAD") {
		t.Errorf("Expected Git conflict markers to remain available, got %q", data)
	}
}

// TestCloneNonEmpty tests the ability to clone a specific commit into
// a non-empty directory. This is useful if the git workspace is cached
// and re-stored for every workflow.
func TestCloneNonEmpty(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	dir := setup(t)

	for _, c := range commits {
		plugin := Plugin{
			Repo: Repo{
				Clone: c.clone,
			},
			Pipeline: Pipeline{
				Path:   filepath.Join(dir, c.path),
				Commit: c.commit,
				Event:  c.event,
				Ref:    c.ref,
			},
			Config: Config{
				Recursive:      c.recursive,
				Lfs:            c.lfs,
				Home:           "/tmp",
				Branch:         c.branch,
				BranchExplicit: c.branchExplicit,
			},
		}

		if err := plugin.Exec(); err != nil {
			t.Errorf("Expected successful clone. Got error. %s.", err)
		}

		if c.data != "" {
			data := readFile(plugin.Pipeline.Path, c.file)
			if data != c.data {
				t.Errorf("Expected %s to contain [%s]. Got [%s].", c.file, c.data, data)
				break
			}
		}

		if c.dataSize != 0 {
			size := getFileSize(plugin.Pipeline.Path, c.file)
			if size != c.dataSize {
				t.Errorf("Expected %s size to be [%d]. Got [%d].", c.file, c.dataSize, size)
			}
		}
	}
}

func TestCloneRefreshesSSHKeyInCachedWorkspace(t *testing.T) {
	remote, sourceCommit := createPullRequestRepository(t, false)
	workspace := filepath.Join(t.TempDir(), "workspace")
	firstKey := filepath.Join(t.TempDir(), "first-key")
	plugin := Plugin{
		Repo: Repo{CloneSSH: remote},
		Pipeline: Pipeline{
			Path:   workspace,
			Commit: sourceCommit,
		},
		Config: Config{
			UseSSH: true,
			Home:   t.TempDir(),
			SSHKey: firstKey,
		},
	}

	if err := plugin.Exec(); err != nil {
		t.Fatalf("Expected initial SSH clone to succeed: %v", err)
	}
	if command := runGit(t, workspace, "config", "--local", "--get", "core.sshCommand"); command != "ssh -i "+firstKey {
		t.Fatalf("Expected initial SSH command to use %q, got %q", firstKey, command)
	}

	secondKey := filepath.Join(t.TempDir(), "second-key")
	plugin.Config.SSHKey = secondKey
	if err := plugin.Exec(); err != nil {
		t.Fatalf("Expected cached SSH clone to succeed: %v", err)
	}
	if command := runGit(t, workspace, "config", "--local", "--get", "core.sshCommand"); command != "ssh -i "+secondKey {
		t.Fatalf("Expected refreshed SSH command to use %q, got %q", secondKey, command)
	}
}

func TestPartialCloneCachedWorkspace(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	workspace := t.TempDir()
	home := t.TempDir()
	checkouts := []struct {
		commit string
		data   string
	}{
		{
			commit: "7fd1a60b01f91b314f59955a4e4d4e80d8edf11d",
			data:   "Hello World!\n",
		},
		{
			commit: "553c2077f0edc3d5dc5d17262f6aa498e69d6f8e",
			data:   "Hello World!",
		},
	}

	for _, checkout := range checkouts {
		plugin := Plugin{
			Repo: Repo{Clone: "https://github.com/octocat/Hello-World.git"},
			Pipeline: Pipeline{
				Path:   workspace,
				Commit: checkout.commit,
				Event:  "push",
			},
			Config: Config{
				Branch:  "master",
				Depth:   1,
				Partial: true,
				filter:  "tree:0",
				Home:    home,
			},
		}

		if err := plugin.Exec(); err != nil {
			t.Fatalf("Expected cached partial checkout of %s: %v", checkout.commit, err)
		}
		if data := readFile(workspace, "README"); data != checkout.data {
			t.Errorf("Expected README content %q, got %q", checkout.data, data)
		}
	}
}

// TestFetch tests if the arguments to `git fetch` are constructed properly.
func TestFetch(t *testing.T) {
	testdata := []struct {
		ref   string
		tags  bool
		depth int
		exp   []string
	}{
		{
			"refs/heads/master",
			false,
			0,
			[]string{
				"git",
				"fetch",
				"--no-tags",
				"origin",
				"+refs/heads/master:",
			},
		},
		{
			"refs/heads/master",
			false,
			50,
			[]string{
				"git",
				"fetch",
				"--no-tags",
				"--depth=50",
				"origin",
				"+refs/heads/master:",
			},
		},
		{
			"refs/heads/master",
			true,
			100,
			[]string{
				"git",
				"fetch",
				"--tags",
				"--depth=100",
				"origin",
				"+refs/heads/master:",
			},
		},
	}
	for _, td := range testdata {
		c := fetch(td.ref, td.tags, td.depth, "")
		if len(c.Args) != len(td.exp) {
			t.Errorf("Expected: %s, got %s", td.exp, c.Args)
		}
		for i := range c.Args {
			if c.Args[i] != td.exp[i] {
				t.Errorf("Expected: %s, got %s", td.exp, c.Args)
			}
		}
	}
}

func TestRetryExecPreservesErrorWithZeroAttempts(t *testing.T) {
	expected := errors.New("initial command failure")
	command := exec.Command("git", "--version")

	err := retryExec(command, 0, 0, expected)
	if !errors.Is(err, expected) {
		t.Fatalf("Expected original command error, got %v", err)
	}
}

func TestShouldRetry(t *testing.T) {
	testCases := map[string]bool{
		"fatal: couldn't find remote ref refs/pull/1/head":                                                      true,
		"fatal: unable to access 'https://codefloe.com/o/r.git/': The requested URL returned error: 503":        true,
		"error: RPC failed; HTTP 503 curl 22 The requested URL returned error: 503\nfatal: expected 'packfile'": true,
		"The requested URL returned error: 429":                                                                 true,
		"fatal: early EOF":                                                                                      true,
		"fatal: unable to access 'https://x/': Could not resolve host: x":                                       true,
		"fatal: unable to access 'https://x/': Failed to connect to x port 443: Connection refused":             true,
		"error: RPC failed; curl 56 Recv failure: Connection reset by peer":                                     true,
		"fatal: Authentication failed for 'https://codefloe.com/o/r.git/'":                                      false,
		"error: RPC failed; HTTP 401 curl 22 The requested URL returned error: 401":                             false,
		"fatal: unable to access 'https://x/': The requested URL returned error: 403":                           false,
		"git@codefloe.com: Permission denied (publickey).\nfatal: Could not read from remote repository.":       false,
		"fatal: repository 'https://x/r.git/' not found":                                                        false,
		"error: pathspec 'main' did not match any file(s) known to git":                                         false,
		"": false,
	}

	for output, expected := range testCases {
		if actual := shouldRetry(output); actual != expected {
			t.Errorf("shouldRetry(%q) = %v, expected %v", output, actual, expected)
		}
	}
}

func TestRetryDelay(t *testing.T) {
	base := 5 * time.Second
	expectedBase := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, maxRetryDelay, maxRetryDelay}
	for attempt, expected := range expectedBase {
		for range 20 {
			delay := retryDelay(base, attempt)
			if delay < expected || delay > expected+expected/5 {
				t.Fatalf("retryDelay(%v, %d) = %v, expected between %v and %v", base, attempt, delay, expected, expected+expected/5)
			}
		}
	}
	if delay := retryDelay(0, 3); delay != 0 {
		t.Fatalf("retryDelay(0, 3) = %v, expected 0", delay)
	}
}

func TestRetryExecStopsOnSuccess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	marker := filepath.Join(t.TempDir(), "attempted")
	// fail with a transient error on the first retry, succeed on the second
	script := `if [ -f "$1" ]; then exit 0; fi; touch "$1"; echo "The requested URL returned error: 503" >&2; exit 1`
	command := exec.Command("sh", "-c", script, "sh", marker)

	if err := retryExec(command, time.Millisecond, 5, errors.New("initial failure")); err != nil {
		t.Fatalf("Expected retry to succeed, got %v", err)
	}
}

func TestRetryExecStopsOnPermanentFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	counter := filepath.Join(t.TempDir(), "count")
	script := `echo x >> "$1"; echo "fatal: Authentication failed for 'https://x/'" >&2; exit 128`
	command := exec.Command("sh", "-c", script, "sh", counter)

	err := retryExec(command, time.Millisecond, 5, errors.New("initial failure"))
	if err == nil || !strings.Contains(err.Error(), "git HTTPS authentication failed") {
		t.Fatalf("Expected described authentication error, got %v", err)
	}
	content, readErr := os.ReadFile(counter)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if runs := strings.Count(string(content), "x"); runs != 1 {
		t.Fatalf("Expected one retry before stopping, got %d", runs)
	}
}

func TestRedactCommandArg(t *testing.T) {
	testCases := map[string]string{
		"https://user:password@example.com/repo.git":               "https://REDACTED@example.com/repo.git",
		"https://example.com/repo.git?access_token=sensitive":      "https://example.com/repo.git?access_token=REDACTED",
		"https://example.com/repo.git?password=sensitive&ref=main": "https://example.com/repo.git?password=REDACTED&ref=main",
		"git@example.com:owner/repo.git":                           "git@example.com:owner/repo.git",
	}

	for input, expected := range testCases {
		if actual := redactCommandArg(input); actual != expected {
			t.Errorf("Expected %q, got %q", expected, actual)
		}
	}
}

func TestDescribeCommandError(t *testing.T) {
	commandErr := errors.New("exit status 128")
	testCases := []struct {
		name     string
		output   string
		expected string
	}{
		{
			name:     "HTTPS username",
			output:   "fatal: could not read Username for 'https://example.com': No such device or address",
			expected: "git HTTPS authentication failed",
		},
		{
			name:     "HTTPS credentials",
			output:   "fatal: Authentication failed for 'https://example.com/repo.git'",
			expected: "git HTTPS authentication failed",
		},
		{
			name:     "SSH public key",
			output:   "git@example.com: Permission denied (publickey).",
			expected: "git SSH authentication failed",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			err := describeCommandError(testCase.output, commandErr)
			if !strings.Contains(err.Error(), testCase.expected) {
				t.Errorf("Expected %q, got %q", testCase.expected, err)
			}
			if !errors.Is(err, commandErr) {
				t.Errorf("Expected wrapped command error, got %v", err)
			}
		})
	}
}

func TestDescribeCommandErrorPreservesUnknownFailure(t *testing.T) {
	commandErr := errors.New("exit status 1")
	if err := describeCommandError("fatal: unable to read tree", commandErr); !errors.Is(err, commandErr) || err.Error() != commandErr.Error() {
		t.Errorf("Expected unchanged command error, got %v", err)
	}
}

// TestUpdateSubmodules tests if the arguments to `git submodule update`
// are constructed properly.
func TestUpdateSubmodules(t *testing.T) {
	testdata := []struct {
		partial bool
		exp     []string
	}{
		{
			false,
			[]string{
				"git",
				"submodule",
				"update",
				"--init",
				"--recursive",
			},
		},
		{
			true,
			[]string{
				"git",
				"submodule",
				"update",
				"--init",
				"--recursive",
				"--depth=1",
				"--recommend-shallow",
			},
		},
	}
	for _, td := range testdata {
		c := updateSubmodules(false, td.partial)
		if len(c.Args) != len(td.exp) {
			t.Errorf("Expected: %s, got %s", td.exp, c.Args)
		}
		for i := range c.Args {
			if c.Args[i] != td.exp[i] {
				t.Errorf("Expected: %s, got %s", td.exp, c.Args)
			}
		}
	}
}

func TestLFSCommands(t *testing.T) {
	const cacheDir = "/var/cache/git-lfs"
	testdata := []struct {
		name string
		cmd  *exec.Cmd
		exp  []string
	}{
		{
			name: "fetch",
			cmd:  fetchLFS(""),
			exp:  []string{"git", "lfs", "fetch"},
		},
		{
			name: "fetch with cache directory",
			cmd:  fetchLFS(cacheDir),
			exp:  []string{"git", "-c", "lfs.storage=" + cacheDir, "lfs", "fetch"},
		},
		{
			name: "checkout",
			cmd:  checkoutLFS(""),
			exp:  []string{"git", "lfs", "checkout"},
		},
		{
			name: "checkout with cache directory",
			cmd:  checkoutLFS(cacheDir),
			exp:  []string{"git", "-c", "lfs.storage=" + cacheDir, "lfs", "checkout"},
		},
		{
			name: "pull submodules",
			cmd:  pullSubmoduleLFS(""),
			exp:  []string{"git", "submodule", "foreach", "--recursive", "git", "lfs", "pull"},
		},
		{
			name: "pull submodules with cache directory",
			cmd:  pullSubmoduleLFS(cacheDir),
			exp: []string{
				"git", "-c", "lfs.storage=" + cacheDir,
				"submodule", "foreach", "--recursive", "git", "lfs", "pull",
			},
		},
	}
	for _, td := range testdata {
		t.Run(td.name, func(t *testing.T) {
			if !reflect.DeepEqual(td.cmd.Args, td.exp) {
				t.Errorf("Expected: %s, got %s", td.exp, td.cmd.Args)
			}
		})
	}
}

func TestRemapNestedSubmodule(t *testing.T) {
	commands := remapSubmodule("parent/other_dir/nested", "https://example.com/nested.git")
	expectedKeys := []string{
		"submodule.parent/other_dir/nested.url",
		"submodule.other_dir/nested.url",
		"submodule.nested.url",
	}
	if len(commands) != len(expectedKeys) {
		t.Fatalf("Expected %d remap commands, got %d", len(expectedKeys), len(commands))
	}
	for i, command := range commands {
		if command.Args[3] != expectedKeys[i] {
			t.Errorf("Expected remap key %q, got %q", expectedKeys[i], command.Args[3])
		}
		if command.Args[4] != "https://example.com/nested.git" {
			t.Errorf("Expected remap URL, got %q", command.Args[4])
		}
	}
}

func TestCustomCertUrl(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("certificate"))
	}))
	defer server.Close()

	path, cleanup, err := prepareCustomCert(server.URL)
	if err != nil {
		t.Fatalf("Expected certificate download to succeed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Expected downloaded certificate to exist: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("Expected certificate permissions 0600, got %o", info.Mode().Perm())
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Expected cleanup to remove certificate, got %v", err)
	}
}

func TestCustomCertFile(t *testing.T) {
	path, cleanup, err := prepareCustomCert("/etc/ssl/my-cert.pem")
	if err != nil {
		t.Fatalf("Expected certificate path to succeed: %v", err)
	}
	cleanup()
	if path != "/etc/ssl/my-cert.pem" {
		t.Errorf("Expected original certificate path, got %s", path)
	}
}

func TestCustomCertHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, "missing", http.StatusNotFound)
	}))
	defer server.Close()

	if _, _, err := prepareCustomCert(server.URL); err == nil {
		t.Fatal("Expected HTTP error to reject custom certificate")
	}
}

func TestCustomCertSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(strings.Repeat("x", maxCustomCertSize+1)))
	}))
	defer server.Close()

	if _, _, err := prepareCustomCert(server.URL); err == nil {
		t.Fatal("Expected oversized custom certificate to be rejected")
	}
}

func TestPrepareInlineCredential(t *testing.T) {
	content := []byte("secret material")
	path, cleanup, err := prepareInlineCredential(base64.StdEncoding.EncodeToString(content), "clone-test-credential-*")
	if err != nil {
		t.Fatalf("Expected inline credential: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Expected credential file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("Expected credential permissions 0600, got %o", info.Mode().Perm())
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Expected credential content: %v", err)
	}
	if string(written) != string(content) {
		t.Errorf("Expected %q, got %q", content, written)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Expected cleanup to remove credential, got %v", err)
	}
}

func TestPrepareInlineCredentialRejectsInvalidBase64(t *testing.T) {
	if _, _, err := prepareInlineCredential("not base64", "clone-test-credential-*"); err == nil {
		t.Fatal("Expected invalid base64 to fail")
	}
}

func TestSwitchBranch(t *testing.T) {
	testdata := []struct {
		exp []string
	}{
		{
			[]string{
				"git",
				"switch",
				"-q",
				"test",
			},
		},
	}

	for _, td := range testdata {
		c := switchBranch("test")
		if len(c.Args) != len(td.exp) {
			t.Errorf("Expected: %s, got %s", td.exp, c.Args)
		}
		for i := range c.Args {
			if c.Args[i] != td.exp[i] {
				t.Errorf("Expected: %s, got %s", td.exp, c.Args)
			}
		}
	}
}

func TestCommandEnvironmentDoesNotMutateDefaults(t *testing.T) {
	originalDefaults := append([]string{}, defaultEnvVars...)
	firstHome := t.TempDir()
	secondHome := t.TempDir()

	firstEnv, err := commandEnvironment(firstHome)
	if err != nil {
		t.Fatalf("Expected first environment: %v", err)
	}
	secondEnv, err := commandEnvironment(secondHome)
	if err != nil {
		t.Fatalf("Expected second environment: %v", err)
	}

	if !reflect.DeepEqual(defaultEnvVars, originalDefaults) {
		t.Errorf("Expected default environment to remain unchanged, got %v", defaultEnvVars)
	}
	if firstEnv[len(firstEnv)-1] != "HOME="+firstHome {
		t.Errorf("Expected first HOME to be isolated, got %s", firstEnv[len(firstEnv)-1])
	}
	if secondEnv[len(secondEnv)-1] != "HOME="+secondHome {
		t.Errorf("Expected second HOME to be isolated, got %s", secondEnv[len(secondEnv)-1])
	}
	for _, variable := range firstEnv[:len(firstEnv)-1] {
		if strings.HasPrefix(variable, "HOME=") {
			t.Errorf("Expected one HOME entry, got duplicate %s", variable)
		}
	}
}

// TestUpdateSubmodules tests if the arguments to `git submodule update`
// are constructed properly.
func TestUpdateSubmodulesRemote(t *testing.T) {
	testdata := []struct {
		exp []string
	}{
		{
			[]string{
				"git",
				"submodule",
				"update",
				"--init",
				"--recursive",
				"--remote",
			},
		},
		{
			[]string{
				"git",
				"submodule",
				"update",
				"--init",
				"--recursive",
				"--remote",
			},
		},
	}
	for _, td := range testdata {
		c := updateSubmodules(true, false)
		if len(c.Args) != len(td.exp) {
			t.Errorf("Expected: %s, got %s", td.exp, c.Args)
		}
		for i := range c.Args {
			if c.Args[i] != td.exp[i] {
				t.Errorf("Expected: %s, got %s", td.exp, c.Args)
			}
		}
	}
}

// setup creates a temporary clone workspace.
func setup(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

// helper function to read a file in the temporary worskapce.
func readFile(dir, file string) string {
	filename := filepath.Join(dir, file)
	data, _ := os.ReadFile(filename)
	return string(data)
}

func getFileSize(dir, file string) int64 {
	filename := filepath.Join(dir, file)
	fi, _ := os.Stat(filename)
	return fi.Size()
}

func createPullRequestRepository(t *testing.T, conflict bool) (string, string) {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	repository := filepath.Join(root, "repository")
	runGit(t, root, "init", "--bare", remote)
	runGit(t, root, "init", "-b", "main", repository)
	runGit(t, repository, "config", "user.name", "Test Author")
	runGit(t, repository, "config", "user.email", "test@example.com")
	writeTestFile(t, repository, "shared.txt", "base\n")
	runGit(t, repository, "add", "shared.txt")
	runGit(t, repository, "commit", "-m", "base")
	runGit(t, repository, "remote", "add", "origin", remote)
	runGit(t, repository, "switch", "-c", "source")
	writeTestFile(t, repository, "source.txt", "source\n")
	if conflict {
		writeTestFile(t, repository, "shared.txt", "source\n")
	}
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "source")
	sourceCommit := runGit(t, repository, "rev-parse", "HEAD")
	runGit(t, repository, "switch", "main")
	writeTestFile(t, repository, "target.txt", "target\n")
	if conflict {
		writeTestFile(t, repository, "shared.txt", "target\n")
	}
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "target")
	runGit(t, repository, "push", "origin", "main", "source")
	return remote, sourceCommit
}

func runGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("Expected git %v to succeed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeTestFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
		t.Fatalf("Expected test file %s: %v", name, err)
	}
}
