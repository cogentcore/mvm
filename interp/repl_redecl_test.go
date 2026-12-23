package interp_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cogentcore/mvm/interp"
	"github.com/cogentcore/mvm/lang/golang"
	"github.com/cogentcore/mvm/stdlib"
)

// TestReplRedeclare checks that a package var declared again in a later
// Eval, as in a REPL, with another type, is a new var of that type: it
// reused the var of the earlier Eval, of the earlier type. A func of the
// earlier Eval keeps the earlier var.
func TestReplRedeclare(t *testing.T) {
	i := interp.NewInterpreter(golang.GoSpec)
	var out bytes.Buffer
	i.SetIO(strings.NewReader(""), &out, &out)
	i.ImportPackageValues(stdlib.Values)
	i.AutoImportPackages()
	for _, src := range []string{
		`x := 1`,
		`f := func() int { return x }`,
		`x := "a"`,
		`fmt.Println(x, f())`,
		`var y = 2.5`,
		`var y = "b"`,
		`var z int`,
		`var z string`,
		`fmt.Printf("%T %T\n", y, z)`,
	} {
		if _, err := i.Eval("test", src); err != nil {
			t.Fatalf("%s: %v", src, err)
		}
	}
	if got, want := out.String(), "a 1\nstring string\n"; got != want {
		t.Errorf("output %q, want %q", got, want)
	}
}

// evalOutput returns what the given sources print, each in its own Eval.
func evalOutput(t *testing.T, srcs ...string) string {
	t.Helper()
	i := interp.NewInterpreter(golang.GoSpec)
	var out bytes.Buffer
	i.SetIO(strings.NewReader(""), &out, &out)
	i.ImportPackageValues(stdlib.Values)
	i.AutoImportPackages()
	for _, src := range srcs {
		if _, err := i.Eval("test", src); err != nil {
			t.Fatalf("%s: %v", src, err)
		}
	}
	return out.String()
}

// TestReplRedeclareFunc checks that a func, method or closure declared again
// in a later Eval, as in a REPL, maybe with another signature, is the new one:
// it kept its first body. A func of an earlier Eval that calls it keeps the
// earlier one, as for vars, and main only runs in the Eval that declares it.
func TestReplRedeclareFunc(t *testing.T) {
	for _, test := range []struct {
		name string
		srcs []string
		want string
	}{
		{"func", []string{
			`func f() int { return 1 }`, `func g() int { return f() * 10 }`, `fmt.Println(f(), g())`,
			`func f() string { return "b" }`, `fmt.Println(f(), g())`,
			`func f(x int) int { return x }`, `fmt.Println(f(3), g())`}, "1 10\nb 10\n3 10\n"},
		{"same", []string{
			"func a() int { return 1 }\nfunc b() int { return a() + 1 }", `fmt.Println(b())`,
			"func b() int { return a() + 1 }\nfunc a() int { return 5 }", `fmt.Println(b())`}, "2\n6\n"},
		{"recursive", []string{
			`func f(n int) int { if n == 0 { return 0 }; return 1 + f(n-1) }`, `fmt.Println(f(3))`,
			`func f(n int) int { if n == 0 { return 0 }; return 2 + f(n-1) }`, `fmt.Println(f(3))`}, "3\n6\n"},
		{"closure", []string{
			`func f() func() any { return func() any { v := 1; return func() any { return v }() } }`, `old := f()`,
			`func f() func() any { return func() any { v := "b"; return func() any { return v + "!" }() } }`,
			`fmt.Println(old(), f()())`}, "1 b!\n"},
		{"method", []string{
			"type T struct{ n int }\nfunc (t T) M() int { return t.n }\nfunc (t *T) P() int { return t.n }", `x := T{2}; fmt.Println(x.M(), x.P())`,
			`func (t T) M() int { return t.n * 10 }`, `func (t *T) P() int { return t.n * 100 }`,
			`y := T{3}; fmt.Println(y.M(), y.P())`}, "2 2\n30 300\n"},
		{"interface method", []string{
			"type T struct{}\nfunc (t T) String() string { return \"one\" }", `fmt.Println(T{})`,
			`func (t T) String() string { return "two" }`, `fmt.Println(T{})`}, "one\ntwo\n"},
		{"type", []string{
			"type T struct{ a int }\nfunc (t T) M() int { return t.a }", `fmt.Println(T{1}.M())`,
			"type T struct{ s string }\nfunc (t T) M() string { return t.s }", `fmt.Println(T{"b"}.M())`}, "1\nb\n"},
		{"generic", []string{
			`func f[E any](x E) E { return x }`, `fmt.Println(f(1))`,
			`func f[E any](x E) []E { return []E{x, x} }`, `fmt.Println(f(1), f("a"))`}, "1\n[1 1] [a a]\n"},
		{"main", []string{
			`func main() { fmt.Println("one") }`, `x := 1`, `func main() { fmt.Println("two", x) }`, `fmt.Println("end")`}, "one\ntwo 1\nend\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := evalOutput(t, test.srcs...); got != test.want {
				t.Errorf("output %q, want %q", got, test.want)
			}
		})
	}
}

// TestReplRedeclareError checks that a failed Eval that declares a func again
// keeps the earlier one.
func TestReplRedeclareError(t *testing.T) {
	i := interp.NewInterpreter(golang.GoSpec)
	if _, err := i.Eval("test", `func f() int { return 1 }`); err != nil {
		t.Fatal(err)
	}
	if _, err := i.Eval("test", `func f() int { return undefinedName }`); err == nil {
		t.Fatal("no error")
	}
	v, err := i.Eval("test", `f()`)
	if err != nil || v.Int() != 1 {
		t.Errorf("f() = %v, %v", v, err)
	}
}
