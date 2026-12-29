package stdlib

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// GorootTestFS returns an fs.FS rooted at $GOROOT/src, intended to serve
// stdlib *_test.go files for `mvm test <stdlib-path>` against the existing
// reflect bindings (e.g. `mvm test strings` loads strings_test.go from the
// host Go installation).
//
// Returns nil if GOROOT cannot be determined or its src/ subtree is absent.
// Callers (the parser's test-source FS hook) must accept nil and treat it
// as "no test sources available" rather than failing.
//
// Important: this FS is intentionally NOT chained into ordinary import
// resolution. Wiring it next to stdlibfs/remotefs would make `import
// "strings"` start loading interpreted source side-by-side with the
// reflect bridge, double-defining every exported symbol. It must only be
// consulted from the test-loading branch in LoadPackageSources.
func GorootTestFS() fs.FS {
	root := findGoroot()
	if root == "" {
		return nil
	}
	src := root + "/src"
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return nil
	}
	return &gorootFS{inner: os.DirFS(src)}
}

// findGoroot resolves the host Go installation's GOROOT, memoized for the
// process. Prefers the GOROOT env var when set; otherwise asks the `go`
// tool via `go env GOROOT` (a subprocess, hence the cache). Returns ""
// when neither is available.
var findGoroot = sync.OnceValue(func() string {
	if v := strings.TrimSpace(os.Getenv("GOROOT")); v != "" {
		return v
	}
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
})

// GorootSrcDir returns the absolute path of $GOROOT/src/<importPath> on
// the host, or "" when GOROOT is unknown or the path is not a directory.
// Callers chdir there before driving bridged-stdlib tests so testdata-
// relative paths resolve against the host's stdlib source tree.
func GorootSrcDir(importPath string) string {
	root := findGoroot()
	if root == "" {
		return ""
	}
	dir := root + "/src/" + importPath
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ""
	}
	return dir
}

// gorootFS wraps os.DirFS with a stdlib-shape guard: a path whose first
// segment contains '.' is treated as a non-stdlib import and refused, so
// accidental misuse cannot reach into a project checkout that happens to
// share $GOROOT/src as its parent directory. Only Open is implemented;
// io/fs's Stat/ReadDir/ReadFile helpers route through it (os.DirFS files
// satisfy the file-level interfaces those helpers fall back to), so the
// guard applies to every access.
type gorootFS struct{ inner fs.FS }

func (g *gorootFS) Open(name string) (fs.File, error) {
	if !IsStdlibImport(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return g.inner.Open(name)
}

// IsStdlibImport reports whether path looks like a Go stdlib import path:
// non-empty and with no dot in its first segment (which would mark a
// module-qualified third-party path like example.com/x).
func IsStdlibImport(name string) bool {
	if name == "" || name == "." {
		return false
	}
	first := name
	if before, _, ok := strings.Cut(name, "/"); ok {
		first = before
	}
	return !strings.ContainsRune(first, '.')
}

// GorootSourceFS returns an fs.FS for testing the standard library package pkg
// from its source, instead of from its bridge: pkg comes from $GOROOT/src, so
// that it matches its tests, and every other package that is not bridged comes
// from fallback (the embedded mirror), and then from $GOROOT/src, which has the
// internal packages. It returns nil if there is no $GOROOT/src/pkg.
func GorootSourceFS(pkg string, fallback fs.FS) fs.FS {
	if GorootSrcDir(pkg) == "" {
		return nil
	}
	registerSourceShims()
	return &gorootSourceFS{pkg: pkg, goroot: GorootTestFS(), fallback: fallback}
}

// SourceDependents returns the bridged packages that are also interpreted from
// source with the package pkg: those with types or state that they share with it.
func SourceDependents(pkg string) []string {
	deps := sourceDependents[pkg]
	if strings.HasPrefix(pkg, "crypto/") {
		// Those that crypto/internal/fips140 has to recognize as its own.
		deps = append([]string{"crypto/sha256", "crypto/sha512", "crypto/sha3"}, deps...)
	}
	return deps
}

var sourceDependents = map[string][]string{
	"crypto/cipher":      {"crypto/aes", "crypto/des"},
	"crypto/mlkem":       {"crypto/mlkem/mlkemtest"},
	"crypto/rsa":         {"crypto/x509"},
	"crypto/tls":         {"crypto/aes", "crypto/cipher", "crypto/des", "crypto/x509"},
	"database/sql":       {"database/sql/driver"},
	"go/token":           {"go/ast", "go/parser", "go/scanner"},
	"testing/cryptotest": {"crypto/ecdsa", "crypto/mlkem", "crypto/rand", "crypto/sha256", "crypto/sha3", "crypto/sha512"},
}

// sourceless are the packages that only work with the runtime of the program, so
// that their own tests cannot run from an interpreted copy.
var sourceless = map[string]bool{
	"os/signal":        true,
	"runtime":          true,
	"runtime/cgo":      true,
	"runtime/coverage": true,
	"runtime/debug":    true,
	"runtime/metrics":  true,
	"runtime/pprof":    true,
	"weak":             true,
}

// SourceTestable reports whether the standard library package pkg can be tested
// from its source in $GOROOT/src.
func SourceTestable(pkg string) bool {
	return IsStdlibImport(pkg) && !sourceless[pkg] && GorootSrcDir(pkg) != ""
}

// SourceFirst reports whether the standard library package pkg is tested from its
// source even if some of its tests can run with its bridge, as most cannot.
func SourceFirst(pkg string) bool {
	switch pkg {
	case "crypto/cipher", "crypto/mlkem", "crypto/rsa", "crypto/x509":
		return SourceTestable(pkg)
	}
	return IsGenericOnly(pkg) && SourceTestable(pkg)
}

type gorootSourceFS struct {
	pkg              string
	goroot, fallback fs.FS
}

func (g *gorootSourceFS) Open(name string) (fs.File, error) {
	if !IsStdlibImport(name) {
		return g.goroot.Open("vendor/" + name)
	}
	if name != g.pkg && !strings.HasPrefix(name, g.pkg+"/") {
		if f, err := g.fallback.Open(name); err == nil {
			return f, nil
		}
	}
	f, err := g.goroot.Open(name)
	if err != nil {
		return nil, err
	}
	return patchSource(name, f)
}

// patchSource returns f with its changes in sourcePatches, if it has any.
func patchSource(name string, f fs.File) (fs.File, error) {
	p, ok := sourcePatches[name]
	if !ok {
		return f, nil
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	b = []byte(strings.NewReplacer(p...).Replace(string(b)))
	return &patchedFile{Reader: bytes.NewReader(b), info: patchedInfo{fi, int64(len(b))}}, nil
}

type patchedFile struct {
	*bytes.Reader
	info patchedInfo
}

func (f *patchedFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *patchedFile) Close() error               { return nil }

type patchedInfo struct {
	fs.FileInfo
	size int64
}

func (i patchedInfo) Size() int64 { return i.size }
