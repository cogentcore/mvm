package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Tests can run their own test binary again, as os.Args[0], in most cases with
// -test.run, to observe a test that exits or crashes. There is no such binary
// here, so os.Args[0] is a link to mvm in a temporary directory, with a file
// next to it that has the target of the test: mvm runs the tests of that target
// if it is started by this name, with its arguments as those of a test binary.

const (
	testExecName = "mvm.test"
	testExecInfo = "info"
)

// testExecEnv are the environment variables that loading a target depends on.
// They are saved with it, as a test can start its binary without them.
var testExecEnv = []string{
	"GOROOT", "GOPATH", "GOMODCACHE", "GOPROXY", "MVMCACHE", "HOME", "XDG_CACHE_HOME", "USERPROFILE", "LocalAppData",
}

var (
	// testExec is the path of the link of the running test, or empty.
	testExec string

	// testExecChild is whether a test has started this process with that link.
	testExecChild bool

	// removeTestExec removes the link, if this process has made it.
	removeTestExec = func() {}

	// restoreTestEnv resets the variables of testExecEnv to those that the test
	// has started this process with, after loading.
	restoreTestEnv = func() {}
)

// makeTestExec makes the link for tests of target, and sets testExec and
// removeTestExec. It returns the name of the program for the tests.
func makeTestExec(target string) string {
	const name = "mvm-test" // if there can be no link
	if testExec != "" {
		return testExec
	}
	exe, err := os.Executable()
	if err != nil {
		return name
	}
	dir, err := os.MkdirTemp("", "mvm-test-exec-")
	if err != nil {
		return name
	}
	info := []string{target}
	for _, k := range testExecEnv {
		if v, ok := os.LookupEnv(k); ok {
			info = append(info, k+"="+v)
		}
	}
	path := filepath.Join(dir, testExecName)
	//nolint:gosec,nolintlint // in the directory that was just made; not all runs of gosec report it
	if os.WriteFile(filepath.Join(dir, testExecInfo), []byte(strings.Join(info, "\n")), 0o600) != nil || os.Symlink(exe, path) != nil {
		_ = os.RemoveAll(dir)
		return name
	}
	testExec = path
	removeTestExec = func() { _ = os.RemoveAll(dir) }
	return path
}

// testExecTarget returns the target of the tests to run if the program was
// started with a link of makeTestExec, or else an empty string. It sets the
// variables of testExecEnv, until restoreTestEnv.
func testExecTarget(arg0 string) string {
	if filepath.Base(arg0) != testExecName {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(arg0), testExecInfo)) //nolint:gosec // beside the link that started this process
	if err != nil {
		return ""
	}
	testExec, testExecChild = arg0, true
	target, env, _ := strings.Cut(string(b), "\n")
	saved := map[string]*string{}
	for kv := range strings.SplitSeq(env, "\n") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		saved[k] = nil
		if old, ok := os.LookupEnv(k); ok {
			saved[k] = &old
		}
		_ = os.Setenv(k, v)
	}
	restoreTestEnv = func() {
		for k, v := range saved {
			if v == nil {
				_ = os.Unsetenv(k)
			} else {
				_ = os.Setenv(k, *v)
			}
		}
	}
	return target
}
