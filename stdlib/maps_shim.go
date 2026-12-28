package stdlib

import "github.com/cogentcore/mvm/goparser"

// maps.Clone delegates to an unexported `clone(m any) any` //go:linkname'd to a
// runtime intrinsic mvm can't resolve. This overlay fills that forward-declared
// stub with a reflect-based body, so the mirror keeps maps.go verbatim. It uses
// Seq2, which also has the values of NaN keys, instead of a MapIter, whose
// methods are not found when mvm is compiled to JavaScript by goscript.
const mapsCloneShim = `package maps

import "reflect"

func clone(m any) any {
	if m == nil {
		return nil
	}
	rv := reflect.ValueOf(m)
	if rv.Kind() != reflect.Map {
		return m
	}
	out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
	for k, v := range rv.Seq2() {
		out.SetMapIndex(k, v)
	}
	return out.Interface()
}
`

func init() {
	goparser.RegisterSourceOverlay("maps", "mvm_maps_clone.go", mapsCloneShim)
}
