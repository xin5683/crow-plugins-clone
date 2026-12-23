package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// trace writes the command in the programs stdout for debug purposes.
// the command is wrapped in xml tags for easy parsing.
func trace(cmd *exec.Cmd) {
	args := make([]string, len(cmd.Args))
	for i, arg := range cmd.Args {
		args[i] = redactCommandArg(arg)
	}
	_, _ = fmt.Fprintf(os.Stdout, "+ %s\n", strings.Join(args, " "))
}

func redactCommandArg(arg string) string {
	parsed, err := url.Parse(arg)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return arg
	}
	if parsed.User != nil {
		parsed.User = url.User("REDACTED")
	}
	query := parsed.Query()
	for key := range query {
		normalized := strings.ToLower(key)
		if strings.Contains(normalized, "token") || strings.Contains(normalized, "password") || strings.Contains(normalized, "secret") {
			query.Set(key, "REDACTED")
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// pathExists returns whether the given file or directory exists or not.
func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return true, err
}

// helper function returns true if directory dir is empty.
func isDirEmpty(dir string) (bool, error) {
	f, err := os.Open(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, err
	}
	defer func() {
		_ = f.Close()
	}()

	_, err = f.Readdir(1)
	if errors.Is(err, io.EOF) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, nil
}

// helper function to write a netrc file.
func writeNetrc(home, machine, login, password string) error {
	if machine == "" || (login == "" && password == "") {
		return nil
	}
	out := fmt.Sprintf(
		netrcFile,
		machine,
		login,
		password,
	)

	path := filepath.Join(home, ".netrc")
	return os.WriteFile(path, []byte(out), credentialPermissions)
}

const (
	credentialPermissions = 0o600
	netrcFile             = `
machine %s
login %s
password %s
`
)
