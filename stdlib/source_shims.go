package stdlib

import (
	"sync"

	"github.com/cogentcore/mvm/goparser"
)

// sourceShims has Go bodies for functions that the packages of the standard
// library declare without one, as the runtime provides them through linkname,
// by import path. They are only used for a package that is interpreted from its
// source, to run its tests (see GorootSourceFS): programs use the bridges.
var sourceShims = map[string]string{
	// The indicator is per goroutine in the runtime. Here it is shared.
	"crypto/internal/fips140": `package fips140

var mvmIndicator uint8

func getIndicator() uint8  { return mvmIndicator }
func setIndicator(i uint8) { mvmIndicator = i }
func fatal(s string)       { panic("fatal error: " + s) }
`,
	"crypto/internal/fips140deps/time": `package time

import "time"

var mvmStart = time.Now()

func monoTime() int64 { return int64(time.Since(mvmStart)) }
`,
	"crypto/internal/fips140hash": `package fips140hash

import (
	fsha3 "crypto/internal/fips140/sha3"
	"crypto/sha3"
)

func sha3Unwrap(s *sha3.SHA3) *fsha3.Digest { return sha3.MvmUnwrap(s) }
`,
	"crypto/sha3": `package sha3

import "crypto/internal/fips140/sha3"

func MvmUnwrap(s *SHA3) *sha3.Digest { return fips140hash_sha3Unwrap(s) }
`,
	"crypto/internal/boring/sig": `package sig

func BoringCrypto() {}

func FIPSOnly() {}

func StandardCrypto() {}
`,
	"crypto/fips140": `package fips140

var mvmBypass bool

func setBypass()       { mvmBypass = true }
func isBypassed() bool { return mvmBypass }
func unsetBypass()     { mvmBypass = false }
`,
	"crypto/subtle": `package subtle

var mvmDIT bool

func setDITEnabled() bool { was := mvmDIT; mvmDIT = true; return was }
func setDITDisabled()     { mvmDIT = false }
`,
	"testing/cryptotest": `package cryptotest

import (
	"crypto/internal/rand"
	"io"
	"testing"
)

func randSetTestingReader(r io.Reader)  { rand.SetTestingReader(r) }
func testingCheckParallel(t *testing.T) {}
`,
	"internal/chacha8rand": `package chacha8rand

func block(seed *[4]uint64, blocks *[32]uint64, counter uint32) { block_generic(seed, blocks, counter) }
`,
	"unique": `package unique

import (
	"math/rand"
	"runtime"
)

func runtime_rand() uint64 { return rand.Uint64() }

func runtime_blockUntilEmptyCleanupQueue(timeout int64) bool {
	for range 3 {
		runtime.GC()
	}
	return true
}
`,
	"mime/multipart": `package multipart

import (
	"internal/mvmtextproto"
	"net/textproto"
)

func readMIMEHeader(r *textproto.Reader, maxMemory, maxHeaders int64) (textproto.MIMEHeader, error) {
	return mvmtextproto.ReadMIMEHeader(r, maxMemory, maxHeaders)
}
`,
	"hash/maphash": `package maphash

import (
	"internal/mvmhash"
	"math/rand"
	"unsafe"
)

func runtime_rand() uint64 { return rand.Uint64() }

func runtime_memhash(p unsafe.Pointer, seed, s uintptr) uintptr {
	return uintptr(mvmhash.Bytes(uint64(seed), unsafe.Slice((*byte)(p), s)))
}

func mvmComparable(seed uint64, v any) uint64 { return mvmhash.Comparable(seed, v) }
`,
	"math/rand/v2": `package rand

import "math/rand"

func runtime_rand() uint64 { return rand.Uint64() }
`,
}

// sourcePatches replaces text in files of the standard library that are
// interpreted from $GOROOT/src, by path. It is for what sourceShims cannot do:
// what the compiler replaces by an instruction, and coroutines. A coroutine is
// here a goroutine that runs only while its caller waits.
var sourcePatches = map[string][]string{
	"crypto/internal/constanttime/constant_time.go": {
		`panic("unreachable; must be intrinsicified")`,
		"if b {\n\t\treturn 1\n\t}\n\treturn 0",
	},
	"internal/abi/escape.go": {
		`func EscapeNonString[T any](v T) { panic("intrinsic") }`, `func EscapeNonString[T any](v T) {}`,
		`func EscapeToResultNonString[T any](v T) T { panic("intrinsic") }`, `func EscapeToResultNonString[T any](v T) T { return v }`,
	},
	// The hash function of a map type is in the type descriptor.
	"hash/maphash/maphash.go": {
		"	s := seed.s\n	var m map[T]struct{}\n", "	return mvmComparable(seed.s, v)\n}\n\nfunc mvmUnusedHash[T comparable](v T, seed Seed) uint64 {\n	s := seed.s\n	var m map[T]struct{}\n",
	},
	"iter/iter.go": {
		"type coro struct{}", `type coro struct {
	inside       bool
	enter, leave chan struct{}
}`,
		"func newcoro(func(*coro)) *coro", `func newcoro(f func(*coro)) *coro {
	c := &coro{enter: make(chan struct{}), leave: make(chan struct{})}
	go func() {
		<-c.enter
		f(c)
		c.inside = false
		c.leave <- struct{}{}
	}()
	return c
}`,
		"func coroswitch(*coro)", `func coroswitch(c *coro) {
	if c.inside {
		c.inside = false
		c.leave <- struct{}{}
		<-c.enter
		return
	}
	c.inside = true
	c.enter <- struct{}{}
	<-c.leave
}`,
	},
}

var registerSourceShims = sync.OnceFunc(func() {
	for path, src := range sourceShims {
		goparser.RegisterSourceOverlay(path, "mvm_runtime_shim.go", src)
	}
})
