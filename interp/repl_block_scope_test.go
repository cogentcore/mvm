package interp_test

import (
	"testing"

	"github.com/cogentcore/mvm/interp"
	"github.com/cogentcore/mvm/lang/golang"
)

// TestReplBlockScope checks that what a block (for, if, switch) or a func
// declares in one Eval is not seen in the block at the same place of a later
// Eval, which has the same scope name, such as for0/b: a name there resolved
// to that of the earlier block, instead of the outer one.
func TestReplBlockScope(t *testing.T) {
	for _, test := range []struct {
		name string
		srcs []string
		want string
	}{
		{"for", []string{
			`for range 1 { r := 7; _ = r }`,
			`r := 1; for range 1 { fmt.Println(r) }`}, "1\n"},
		{"if", []string{
			`if true { r := 7; _ = r }`,
			`r := 1; if true { fmt.Println(r) }`}, "1\n"},
		{"nested for", []string{
			`for range 1 { for r := range 3 { _ = r } }`,
			`for r := range 2 { for i := range 1 { fmt.Println(i, r) } }`}, "0 0\n0 1\n"},
		{"if init", []string{
			`if r := 7; r > 0 { _ = r }`,
			`r := 1; if true { fmt.Println(r) }`}, "1\n"},
		{"switch", []string{
			`switch { case true: r := 7; _ = r }`,
			`r := 1; switch { case true: fmt.Println(r) }`}, "1\n"},
		{"type switch", []string{
			`var a any = 7; switch r := a.(type) { case int: _ = r }`,
			`r := 1; switch a.(type) { case int: fmt.Println(r) }`}, "1\n"},
		{"select", []string{
			`c := make(chan int, 2); c <- 7; c <- 8; select { case r := <-c: _ = r }`,
			`r := 1; select { case <-c: fmt.Println(r) }`}, "1\n"},
		{"block", []string{
			`{ r := 7; _ = r }`,
			`r := 1; { fmt.Println(r) }`}, "1\n"},
		{"var", []string{
			`if true { var r, s = 7, 8; _, _ = r, s }`,
			`r, s := 1, 2; if true { fmt.Println(r, s) }`}, "1 2\n"},
		{"const", []string{
			`if true { const r = 7; _ = r }`,
			`r := 1; if true { fmt.Println(r) }`}, "1\n"},
		{"type", []string{
			`if true { type T struct{ a int }; _ = T{7} }`,
			`type T struct{ b string }; if true { fmt.Println(T{b: "x"}) }`}, "{x}\n"},
		{"multi", []string{
			`for range 1 { r, s := 7, 8; _, _ = r, s }`,
			`r, s := 1, 2; for range 1 { fmt.Println(r, s) }`}, "1 2\n"},
		{"multi call", []string{
			`func f() (int, int) { return 7, 8 }`,
			`for range 1 { r, s := f(); _, _ = r, s }`,
			`r, s := 1, 2; for range 1 { fmt.Println(r, s) }`}, "1 2\n"},
		{"multi partly outer", []string{
			`for range 1 { r, s := 7, 8; _, _ = r, s }`,
			`r, s := 1, 2; for range 1 { r, u := 3, s; s++; fmt.Println(r, s, u) }; fmt.Println(r, s)`}, "3 3 2\n1 3\n"},
		{"assign", []string{
			`for range 1 { r := 7; _ = r }`,
			`r := 1`, `for range 1 { r = 5 }`, `fmt.Println(r)`}, "5\n"},
		{"other type", []string{
			`for range 1 { r := 7; _ = r }`,
			`for range 1 { r := "a"; fmt.Println(r) }`}, "a\n"},
		{"func", []string{
			`func f() int { if true { r := 7; return r }; return 0 }; _ = f()`,
			`r := 1`, `func f() int { if true { return r }; return 0 }`, `fmt.Println(f())`}, "1\n"},
		{"func const", []string{
			`func f() int { const r = 7; return r }`,
			`r := 1`, `func f() int { return r }`, `fmt.Println(f())`}, "1\n"},
		{"func type", []string{
			`func f() any { type T struct{ a int }; return T{7} }`,
			`type T struct{ b string }`, `func f() any { return T{b: "x"} }`, `fmt.Println(f())`}, "{x}\n"},
		// Closures keep the variables of their own block.
		{"closure", []string{
			`var get func() int; var add func()`,
			`if true { r := 7; get = func() int { return r }; add = func() { r++ } }`,
			`r := 1; if true { r := 2; r++; fmt.Println(r, get()) }`,
			`add()`, `if true { fmt.Println(r, get()) }`}, "3 7\n1 8\n"},
		{"loop closures", []string{
			`var fs []func() int`,
			`for i := range 3 { r, s := i, 10; fs = append(fs, func() int { r += s; return r }) }`,
			`for i := range 3 { r, s := 5, 6; _, _, _ = i, r, s }`,
			`for _, f := range fs { fmt.Println(f(), f()) }`}, "10 20\n11 21\n12 22\n"},
		{"type value", []string{
			`var v any; if true { type T struct{ a int }; v = T{7} }`,
			`if true { type T struct{ b string }; fmt.Printf("%+v %+v\n", v, T{"x"}) }`}, "{a:7} {b:x}\n"},
		{"embedded type value", []string{
			"type B struct{ n int }\nfunc (b B) M() int { return b.n }",
			`var v any; if true { type T struct{ B }; v = T{B{7}} }`,
			`if true { type T struct{ s string }; _ = T{"x"} }`,
			`type I interface{ M() int }`, `if true { fmt.Println(v.(I).M()) }`}, "7\n"},
		// Top-level declarations persist.
		{"top level", []string{
			`r := 1; const c = 2; type T struct{ a int }`, `func f() int { return r + c }`,
			`for range 1 { r++ }`, `if true { fmt.Println(r, c, f(), T{3}) }`}, "2 2 4 {3}\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := evalOutput(t, test.srcs...); got != test.want {
				t.Errorf("output %q, want %q", got, test.want)
			}
		})
	}
}

// TestReplBlockScopeError checks that a block of an Eval that failed, when
// compiled or run, leaves no names for the block at the same place of a
// later Eval.
func TestReplBlockScopeError(t *testing.T) {
	i := interp.NewInterpreter(golang.GoSpec)
	if _, err := i.Eval("test", `r, k := 1, 0`); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		`if true { r := 7; _ = r; undefinedName() }`,
		`if true { r := 7; _ = r; panic("stop") }`,
	} {
		if _, err := i.Eval("test", src); err == nil {
			t.Fatalf("%s: no error", src)
		}
		if _, err := i.Eval("test", `if true { k = r }`); err != nil {
			t.Fatal(err)
		}
		if v, err := i.Eval("test", `k`); err != nil || v.Int() != 1 {
			t.Errorf("after %s: k = %v (%v), want 1", src, v, err)
		}
	}
}
