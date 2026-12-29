package stdlib

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unsafe"
)

// Stub bindings for std-internal packages that external stdlib test files
// import but mvm cannot bridge for real: they live under the std module's
// internal/ tree, unreachable from this module. Without these, every
// stdlib test file importing one is dropped by loadBridgedTestSources
// (see goparser/import.go), which for many packages means no tests run.
//
// The stubs assume a friendly dev machine: sanitizers off, optimizations
// on, nothing flaky-skipped, exec and source available. That maximizes
// the set of stdlib tests that actually run. Tests gated on a sanitizer
// being *on* simply don't exercise their sanitizer-only path, which is
// the correct behavior for an interpreter that has no sanitizer.
func init() {
	noSize := reflect.ValueOf(func(unsafe.Pointer, uintptr) {})
	for _, pkg := range []string{"internal/asan", "internal/msan"} {
		Values[pkg] = map[string]reflect.Value{
			"Enabled": reflect.ValueOf(false),
			"Read":    noSize,
			"Write":   noSize,
		}
	}
	noAddr := reflect.ValueOf(func(unsafe.Pointer) {})
	noRange := reflect.ValueOf(func(unsafe.Pointer, int) {})
	Values["internal/race"] = map[string]reflect.Value{
		"ReadPC":        reflect.ValueOf(func(unsafe.Pointer, uintptr, uintptr) {}),
		"WritePC":       reflect.ValueOf(func(unsafe.Pointer, uintptr, uintptr) {}),
		"ReadObjectPC":  reflect.ValueOf(func(any, unsafe.Pointer, uintptr, uintptr) {}),
		"WriteObjectPC": reflect.ValueOf(func(any, unsafe.Pointer, uintptr, uintptr) {}),
		"Enabled":       reflect.ValueOf(false),
		"Errors":        reflect.ValueOf(func() int { return 0 }),
		"Disable":       reflect.ValueOf(func() {}),
		"Enable":        reflect.ValueOf(func() {}),
		"Acquire":       noAddr,
		"Release":       noAddr,
		"ReleaseMerge":  noAddr,
		"Read":          noAddr,
		"Write":         noAddr,
		"ReadRange":     noRange,
		"WriteRange":    noRange,
	}
	// internal/goversion.Version: in-development Go 1.x minor, read by go/types
	// api_test.go. Tracks GOROOT.
	Values["internal/goversion"] = map[string]reflect.Value{
		"Version": reflect.ValueOf(goMinor()),
	}
	Values["internal/sysinfo"] = map[string]reflect.Value{
		"CPUName": reflect.ValueOf(func() string { return "" }),
	}
	// internal/reflectlite is a real subset of reflect (used by errors/wrap.go
	// when the errors package is loaded from source, e.g. `mvm test errors`).
	// Unlike the stubs above, this is a faithful re-export of reflect, not a
	// no-op shim. reflectlite.Ptr is the deprecated alias; reflect.Ptr exists.
	Values["internal/reflectlite"] = map[string]reflect.Value{
		"TypeOf":    reflect.ValueOf(reflect.TypeOf),
		"ValueOf":   reflect.ValueOf(reflectliteValueOf),
		"Type":      reflect.ValueOf((*reflect.Type)(nil)),
		"Value":     reflect.ValueOf((*reflect.Value)(nil)),
		"Kind":      reflect.ValueOf((*reflect.Kind)(nil)),
		"Ptr":       reflect.ValueOf(reflect.Pointer),
		"Interface": reflect.ValueOf(reflect.Interface),
		"Swapper":   reflect.ValueOf(reflect.Swapper),
	}
	Values["internal/testenv"] = map[string]reflect.Value{
		"Builder":               reflect.ValueOf(func() string { return "" }),
		"GOROOT":                reflect.ValueOf(func(testing.TB) string { return findGoroot() }),
		"GoToolPath":            reflect.ValueOf(func(testing.TB) string { return findGoroot() + "/bin/go" }),
		"GoTool":                reflect.ValueOf(func() (string, error) { return findGoroot() + "/bin/go", nil }),
		"HasGoBuild":            reflect.ValueOf(hasGoBuild),
		"MustHaveGoBuild":       reflect.ValueOf(mustHaveGoBuild),
		"MustHaveGoRun":         reflect.ValueOf(mustHaveGoBuild),
		"OptimizationOff":       reflect.ValueOf(func() bool { return false }),
		"SkipIfOptimizationOff": reflect.ValueOf(func(testing.TB) {}),
		"SkipFlaky":             reflect.ValueOf(func(testing.TB, int) {}),
		"SkipIfShortAndSlow":    reflect.ValueOf(func(testing.TB) {}),
		"MustHaveExec": reflect.ValueOf(func(tb testing.TB) {
			if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
				tb.Skip("mvm test: cannot exec subprocess on " + runtime.GOOS)
			}
		}),
		"MustHaveSource": reflect.ValueOf(func(testing.TB) {}),
		"MustHaveExecPath": reflect.ValueOf(func(tb testing.TB, path string) {
			if _, err := exec.LookPath(path); err != nil {
				tb.Skipf("mvm test: cannot run %s: %v", path, err)
			}
		}),
		"HasCGO": reflect.ValueOf(func() bool { return false }),
		"MustHaveCGO": reflect.ValueOf(func(tb testing.TB) {
			tb.Skip("mvm test: no cgo")
		}),
		"HasExternalNetwork": reflect.ValueOf(func() bool { return false }),
		"MustHaveExternalNetwork": reflect.ValueOf(func(tb testing.TB) {
			tb.Skip("mvm test: needs a network connection")
		}),
		"HasParallelism":      reflect.ValueOf(func() bool { return true }),
		"MustHaveParallelism": reflect.ValueOf(func(testing.TB) {}),
		"CPUIsSlow":           reflect.ValueOf(func() bool { return true }),
		"CPUProfilingBroken":  reflect.ValueOf(func() bool { return true }),
		"SkipFlakyNet":        reflect.ValueOf(func(testing.TB) {}),
		"ParallelOn64Bit":     reflect.ValueOf(func(t *testing.T) { t.Parallel() }),
		"SyscallIsNotSupported": reflect.ValueOf(func(err error) bool {
			return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, os.ErrPermission)
		}),
		"CommandContext": reflect.ValueOf(func(_ testing.TB, ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, name, args...)
		}),
		"SetGODEBUG": reflect.ValueOf(func(tb testing.TB, v string) {
			tb.Setenv("GODEBUG", os.Getenv("GODEBUG")+","+v)
		}),
		"HasSymlink": reflect.ValueOf(func() bool { ok, _ := hasSymlink(); return ok }),
		"MustHaveSymlink": reflect.ValueOf(func(tb testing.TB) {
			if ok, reason := hasSymlink(); !ok {
				tb.Skip("mvm test: cannot make symlinks: " + reason)
			}
		}),
		// mvm test sets it to a path that runs the same tests, if it can.
		"Executable": reflect.ValueOf(func(tb testing.TB) string {
			if !filepath.IsAbs(os.Args[0]) {
				tb.Skip("mvm test: no test binary to run again")
			}
			return os.Args[0]
		}),
		"CleanCmdEnv": reflect.ValueOf(func(cmd *exec.Cmd) *exec.Cmd { return cmd }),
		"Command": reflect.ValueOf(func(_ testing.TB, name string, args ...string) *exec.Cmd {
			return exec.Command(name, args...)
		}),
	}
	// internal/abi.NoEscape is an escape-analysis hint (strings, bytes); the rest
	// of internal/abi is never referenced by interpreted source.
	Values["internal/abi"] = map[string]reflect.Value{
		"NoEscape": reflect.ValueOf(func(p unsafe.Pointer) unsafe.Pointer { return p }),
	}
	// internal/bytealg is interpreted from the mirror (pure-Go overlay), not
	// bridged: bytes/strings need its generic helpers that can't be reflect-bound.
}

// goMinor returns the minor version of the Go release that built mvm.
func goMinor() int {
	_, v, _ := strings.Cut(runtime.Version(), "go1.")
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// Distinct func identity from reflect.ValueOf so reflectlite.ValueOf alone can be
// allowlisted for synth-iface target retyping (synth_iface_targets.go).
func reflectliteValueOf(v any) reflect.Value { return reflect.ValueOf(v) }

// No subprocess on wasm, so no go toolchain either.
func hasGoBuild() bool { return runtime.GOOS != "js" && runtime.GOOS != "wasip1" }

func mustHaveGoBuild(tb testing.TB) {
	if !hasGoBuild() {
		tb.Skip("mvm test: cannot run the go tool on " + runtime.GOOS)
	}
}

// Probe like internal/testenv: wasm runtimes may forbid symlinks.
var hasSymlink = sync.OnceValues(func() (bool, string) {
	dir, err := os.MkdirTemp("", "")
	if err != nil {
		return false, err.Error()
	}
	defer func() { _ = os.RemoveAll(dir) }()
	fpath := filepath.Join(dir, "testfile.txt")
	if err := os.WriteFile(fpath, nil, 0o600); err != nil {
		return false, err.Error()
	}
	if err := os.Symlink(fpath, filepath.Join(dir, "testlink")); err != nil {
		return false, err.Error()
	}
	return true, ""
})
