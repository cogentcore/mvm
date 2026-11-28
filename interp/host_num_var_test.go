package interp_test

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/cogentcore/mvm/interp"
	"github.com/cogentcore/mvm/lang/golang"
	"github.com/cogentcore/mvm/stdlib"
)

// Host variables of number types, bound as &var.
var (
	hnF float32 = 1
	hnI         = 1
	hnS         = "a"
)

// TestHostNumberVar checks that a host package variable of a number type is
// the Go variable itself: assigning it sets it, & gives its address, and a
// read sees a change the host made. It was bound as a snapshot of its value,
// so assignment panicked ("reflect.Value.SetFloat using unaddressable
// value"), & addressed a copy, and reads never saw host changes (a Cogent Lab
// notebook setting plot.SaveScale).
func TestHostNumberVar(t *testing.T) {
	newInterp := func(out *bytes.Buffer) *interp.Interp {
		i := interp.NewInterpreter(golang.GoSpec)
		i.SetIO(strings.NewReader(""), out, out)
		i.ImportPackageValues(stdlib.Values)
		i.ImportPackageValues(map[string]map[string]reflect.Value{"hv": {
			"F":    reflect.ValueOf(&hnF),
			"I":    reflect.ValueOf(&hnI),
			"S":    reflect.ValueOf(&hnS),
			"Half": reflect.ValueOf(func(f float32) float32 { return f / 2 }),
		}})
		return i
	}
	for _, test := range []struct{ src, want string }{
		{`import "hv"; hv.F = 2`, "2 1 a"},
		{`import "hv"; hv.F = float32(2)`, "2 1 a"},
		{`import "hv"; p := &hv.F; *p = 3`, "3 1 a"},
		{`import "hv"; hv.I = 5`, "1 5 a"},
		{`import "hv"; hv.I += 5; hv.I++`, "1 7 a"},
		{`import "hv"; hv.S = "b"`, "1 1 b"},
		{`import . "hv"; F = 7`, "7 1 a"},
		{`import "hv"; func f() { hv.F = 8 }; f()`, "8 1 a"},
		{`import "hv"; func f() { p := &hv.I; *p = 9 }; f()`, "1 9 a"},
		{`import "hv"; g := func() { hv.I = hv.I * 4 }; g(); g()`, "1 16 a"},
		{`import "hv"; hv.F = hv.Half(hv.F * 10)`, "5 1 a"},
	} {
		hnF, hnI, hnS = 1, 1, "a"
		var out bytes.Buffer
		if _, err := newInterp(&out).Eval("test", test.src); err != nil {
			t.Errorf("%s: %v", test.src, err)
			continue
		}
		if got := fmt.Sprintf("%v %v %v", hnF, hnI, hnS); got != test.want {
			t.Errorf("%s: F I S = %s, want %s", test.src, got, test.want)
		}
	}

	// A read sees what the host set after the import, at top level and in a
	// function.
	hnF, hnI = 1, 1
	var out bytes.Buffer
	i := newInterp(&out)
	if _, err := i.Eval("test", `import ("fmt"; "hv"); func get() float32 { return hv.F }`); err != nil {
		t.Fatal(err)
	}
	hnF, hnI = 2.5, 42
	if _, err := i.Eval("test", `fmt.Println(hv.F, get(), hv.I+1)`); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "2.5 2.5 43\n"; got != want {
		t.Errorf("reads after a host change: %q, want %q", got, want)
	}
}
