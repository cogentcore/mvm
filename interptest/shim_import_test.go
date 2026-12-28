package interptest

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/cogentcore/mvm/goparser"
	"github.com/cogentcore/mvm/interp"
	"github.com/cogentcore/mvm/lang/golang"
	"github.com/cogentcore/mvm/stdlib"
	_ "github.com/cogentcore/mvm/stdlib/all"
)

// TestShimImports tests that the functions that are not generic of a source
// package that a generic shim imports are compiled, as the clone func that
// maps.Clone calls, for the shim and for the code that imports the package,
// including after the first unit does not compile.
func TestShimImports(t *testing.T) {
	goparser.RegisterGenericShim("shimimport", `package shimimport

import "maps"

func Copy[M ~map[string]int](m M) M { return maps.Clone(m) }
`, nil)
	for _, first := range []string{"", "x := undefinedName"} {
		var out bytes.Buffer
		in := interp.NewInterpreter(golang.GoSpec)
		in.SetIO(strings.NewReader(""), &out, &out)
		values := map[string]map[string]reflect.Value{"shimimport": {"One": reflect.ValueOf(1)}}
		for path, v := range stdlib.Values {
			if path != "maps" { // interpreted from source
				values[path] = v
			}
		}
		in.ImportPackageValues(values)
		if first != "" {
			if _, err := in.Eval("first", first); err == nil {
				t.Fatalf("%q: no error", first)
			}
		}
		src := `package main
import ("fmt"; "maps"; "math"; "shimimport")
func main() {
	m := map[string]int{"a": 1}
	fmt.Print(shimimport.Copy(m), maps.Clone(m), maps.Clone(map[float64]int{math.NaN(): 2}))
}`
		if _, err := in.Eval("test", src); err != nil {
			t.Fatalf("after %q: %v", first, err)
		}
		if got, want := out.String(), "map[a:1] map[a:1] map[NaN:2]"; got != want {
			t.Errorf("after %q: got %q, want %q", first, got, want)
		}
	}
}
