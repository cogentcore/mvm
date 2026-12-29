package ext

import (
	"crypto/rand"
	"hash/maphash"
	"net/textproto"
	"reflect"
	_ "unsafe" // for go:linkname

	"github.com/cogentcore/mvm/stdlib"
)

// readMIMEHeader is what mime/multipart uses, in the same way.
//
//go:linkname readMIMEHeader net/textproto.readMIMEHeader
func readMIMEHeader(r *textproto.Reader, maxMemory, maxHeaders int64) (textproto.MIMEHeader, error)

// Stubs of internal packages, for the packages that are interpreted from source,
// to run their tests: the random source of the operating system for the crypto
// packages, and the hash functions of the runtime for hash/maphash.
func init() {
	stdlib.Values["crypto/internal/sysrand"] = map[string]reflect.Value{
		"Read": reflect.ValueOf(func(b []byte) { _, _ = rand.Read(b) }),
	}
	stdlib.Values["internal/mvmtextproto"] = map[string]reflect.Value{
		"ReadMIMEHeader": reflect.ValueOf(readMIMEHeader),
	}
	hashSeed := maphash.MakeSeed()
	type seeded struct {
		seed uint64
		v    any
	}
	stdlib.Values["internal/mvmhash"] = map[string]reflect.Value{
		"Bytes": reflect.ValueOf(func(seed uint64, b []byte) uint64 {
			var h maphash.Hash
			h.SetSeed(hashSeed)
			maphash.WriteComparable(&h, seed)
			_, _ = h.Write(b)
			return h.Sum64()
		}),
		"Comparable": reflect.ValueOf(func(seed uint64, v any) uint64 {
			return maphash.Comparable(hashSeed, seeded{seed, v})
		}),
	}
}
