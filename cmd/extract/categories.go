package main

import "strings"

// Core lists the stdlib import paths that go into stdlib/core/.
// Everything not listed here goes to stdlib/ext/.
// Pure-compute, browser-safe packages with modest transitive footprint belong here.
// Host-coupled or transitively heavy packages (net/*, os/*, syscall, crypto/*, image/*,
// runtime/*, ...) belong in ext.
var Core = map[string]bool{
	"bytes":           true,
	"cmp":             true,
	"container/heap":  true,
	"container/list":  true,
	"container/ring":  true,
	"context":         true,
	"encoding":        true,
	"encoding/base64": true,
	"encoding/hex":    true,
	"encoding/json":   true,
	"errors":          true,
	"fmt":             true,
	"hash":            true,
	"hash/adler32":    true,
	"hash/crc32":      true,
	"hash/crc64":      true,
	"hash/fnv":        true,
	"hash/maphash":    true,
	"io":              true,
	"iter":            true,
	"maps":            true,
	"math":            true,
	"math/big":        true,
	"math/bits":       true,
	"math/cmplx":      true,
	"math/rand":       true,
	"math/rand/v2":    true,
	"regexp":          true,
	"regexp/syntax":   true,
	"slices":          true,
	"sort":            true,
	"strconv":         true,
	"strings":         true,
	"structs":         true,
	"sync":            true,
	"sync/atomic":     true,
	"text/scanner":    true,
	"text/tabwriter":  true,
	"time":            true,
	"unicode":         true,
	"unicode/utf16":   true,
	"unicode/utf8":    true,
	"unique":          true,
	"unsafe":          true, // hand-written core/unsafe.go goes here too
	"weak":            true,
}

// BuildTags is an optional per-package //go:build expression.
// Used to keep cgo-only bindings out of builds  where cgo is disabled
// (notably GOOS=js GOARCH=wasm), and to gate bindings
// for whole stdlib packages that only build on newer Go releases.
// Per-symbol additions go in SymbolBuildTags instead.
var BuildTags = map[string]string{
	"runtime/cgo":  "cgo",
	"crypto/mldsa": go127,
	"uuid":         go127,
	// Interpreted from the mirror on wasm, not bridged; each must be in ~/src/std.
	// goscript bridges them: its native code calls interpreted methods.
	"errors":          "!wasm || goscript",
	"fmt":             "!wasm || goscript",
	"strings":         "!wasm || goscript",
	"bytes":           "!wasm || goscript",
	"bufio":           "!wasm || goscript",
	"sort":            "!wasm || goscript",
	"io":              "!wasm || goscript",
	"io/fs":           "!wasm || goscript",
	"io/ioutil":       "!wasm || goscript",
	"log/slog":        "!wasm || goscript",
	"context":         "!wasm || goscript",
	"encoding":        "!wasm || goscript",
	"encoding/json":   "!wasm || goscript",
	"encoding/binary": "!wasm || goscript",
	"encoding/hex":    "!wasm || goscript",
	"encoding/base64": "!wasm",
	"container/heap":  "!wasm || goscript",
	"container/list":  "!wasm || goscript",
	"container/ring":  "!wasm || goscript",
	"flag":            "!wasm || goscript",
	"regexp":          "!wasm || goscript",
	"regexp/syntax":   "!wasm || goscript",
	"text/scanner":    "!wasm || goscript",
	"text/tabwriter":  "!wasm || goscript",
	"html":            "!wasm || goscript",
}

// WasmDropPrefixes and WasmDropExact tag bridges !wasm to shrink the binary; the
// linker then DCEs their unused exported functions. See docs/modules/stubs.md.
var WasmDropPrefixes = []string{
	"net",
	"image",
	"debug",
	"go",
	"compress",
	"archive",
	"mime",
	"text/template",
	"html/template",
}

// WasmKeepExact overrides a WasmDrop prefix: a package listed here stays a native
// bridge on wasm even though its prefix is dropped.
var WasmKeepExact = map[string]bool{
	"net": true,
	// Mirror ships only go/build/constraint, so x/text/internal/gen won't load.
	// build.Import itself cannot work on wasip1: it needs `go list`.
	"go/build": true,
}

var WasmDropExact = map[string]bool{
	"database/sql":        true,
	"database/sql/driver": true,
	"expvar":              true,
	"index/suffixarray":   true,
	"os/user":             true,
	"log/syslog":          true,
	"encoding/gob":        true,
	"encoding/asn1":       true,
	"encoding/csv":        true,
	"encoding/xml":        true,
	"encoding/pem":        true,
	"encoding/ascii85":    true,
	"encoding/base32":     true,
	"runtime/pprof":       true,
	"runtime/trace":       true,
	"runtime/metrics":     true,
	"runtime/coverage":    true,
	"testing/fstest":      true,
	"testing/slogtest":    true,
	"testing/iotest":      true,
	"testing/cryptotest":  true,
}

// supplementTag returns the build constraint of a supplement file for the
// symbols with the given tag: a package that is not bridged on wasm has no
// base file there, so it cannot have a supplement either.
func supplementTag(importPath, tag string) string {
	if strings.HasPrefix(BuildTags[importPath], "!wasm") {
		return tag + " && !wasm"
	}
	return wasmDropTag(importPath, tag)
}

func isWasmDropped(importPath string) bool {
	if WasmKeepExact[importPath] {
		return false
	}
	if WasmDropExact[importPath] {
		return true
	}
	for _, pre := range WasmDropPrefixes {
		if importPath == pre || strings.HasPrefix(importPath, pre+"/") {
			return true
		}
	}
	return false
}

// wasmDropTag folds !wasm into a dropped package's build constraint.
func wasmDropTag(importPath, tag string) string {
	if !isWasmDropped(importPath) {
		return tag
	}
	if tag == "" {
		return "!wasm"
	}
	return tag + " && !wasm"
}

// goscriptDropTag adds !goscript to the build tag of the js/wasm syscall
// bindings: they name constants (SO_ERROR, SYS_FCNTL, ...) that the syscall
// package of goscript, which also builds for js/wasm, does not define.
func goscriptDropTag(importPath, goos, tag string) string {
	if importPath != "syscall" || goos != "js" {
		return tag
	}
	return tag + " && !goscript"
}

// SymbolBuildTags lists individual exported symbols that were added in a newer
// Go release, keyed by import path then by build expression.
// Tagged symbols are emitted in a supplement file <pkg>_<suffix>.go (e.g. crypto_go127.go).
//
// The go.mod floor (go1.26) absorbs every symbol added through go1.26. This list
// of those of later releases is hand-maintained, from a comparison of the output
// of extract -list for the packages of the two releases.
var SymbolBuildTags = map[string]map[string][]string{
	"bytes":               {go127: {"CutLast"}},
	"crypto":              {go127: {"MLDSAMu"}},
	"crypto/tls":          {go127: {"MLDSA44", "MLDSA65", "MLDSA87", "MLKEM1024"}},
	"crypto/x509":         {go127: {"MLDSA", "MLDSA44", "MLDSA65", "MLDSA87"}},
	"database/sql":        {go127: {"ConvertAssign"}},
	"database/sql/driver": {go127: {"RowsColumnScanner", "ScanContext"}},
	"go/constant":         {go127: {"StringLen"}},
	"go/types":            {go127: {"Hasher", "HasherIgnoreTags"}},
	"math/big":            {go127: {"Ceil", "Floor", "Round", "Trunc"}},
	"net/http":            {go127: {"DefaultMaxHeaderValueCount"}},
	"net/http/httptest":   {go127: {"NewTestServer"}},
	"strings":             {go127: {"CutLast"}},
	"syscall@plan9":       {go127: {"Errno"}},
	"testing/synctest":    {go127: {"Sleep"}},
	"unicode":             {go127: {"Beria_Erfe", "Garay", "Gurung_Khema", "IDS_Unary_Operator", "ID_Compat_Math_Continue", "ID_Compat_Math_Start", "Kirat_Rai", "Modifier_Combining_Mark", "Ol_Onal", "Sidetic", "Sunuwar", "Tai_Yo", "Todhri", "Tolong_Siki", "Tulu_Tigalari"}},
}

// go127 is for what is new in Go 1.27. The packages of goscript do not have it.
const go127 = "go1.27 && !goscript"

// tagFileSuffix maps a build expression to the filename suffix used for
// supplement files. Only expressions actually used in SymbolBuildTags need
// to be listed.
var tagFileSuffix = map[string]string{go127: "go127"}

func subDir(importPath string) string {
	if Core[importPath] {
		return "core"
	}
	return "ext"
}
