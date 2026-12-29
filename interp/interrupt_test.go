package interp_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cogentcore/mvm/interp"
	"github.com/cogentcore/mvm/lang/golang"
	"github.com/cogentcore/mvm/vm"
)

// TestInterrupt checks that Interrupt stops running code, as Ctrl-C does
// in a REPL: loops without calls, loops with calls, and recursion, with an
// error at the position where it stopped.
func TestInterrupt(t *testing.T) {
	i := interp.NewInterpreter(golang.GoSpec)
	var out bytes.Buffer
	i.SetIO(strings.NewReader(""), &out, &out)
	for _, src := range []string{
		"for i := range 10000000000 { }",
		"n := 0\nfor i := 0; i < 10000000000; i++ { n += i }",
		"func f(x int) int { return x + 1 }\nfor i := range 10000000000 { f(i) }",
		"func r(x int) int { if x == 0 { return 0 }; return r(x-1) + r(x-1) }\nr(100)",
	} {
		timer := time.AfterFunc(50*time.Millisecond, i.Interrupt)
		start := time.Now()
		_, err := i.Eval("test", src)
		timer.Stop()
		if !errors.Is(err, vm.ErrInterrupted) {
			t.Fatalf("%q: error %v, want %v", src, err, vm.ErrInterrupted)
		}
		if d, ok := i.Diagnose(err); !ok || d.Line == 0 {
			t.Errorf("%q: no position: %+v", src, d)
		}
		if el := time.Since(start); el > 2*time.Second {
			t.Errorf("%q: interrupted after %v", src, el)
		}
	}
	// the interpreter still works after an interrupt
	if v, err := i.Eval("test", "1 + 2"); err != nil || v.Int() != 3 {
		t.Errorf("after interrupts: %v, %v", v, err)
	}
	// an interrupt when no code is running does not stop the next code
	i.Interrupt()
	if v, err := i.Eval("test", "n := 0\nfor i := range 1000 { n += i }\nn"); err != nil || v.Int() != 499500 {
		t.Errorf("after an interrupt without code: %v, %v", v, err)
	}
}

// TestAttention checks that all kinds of calls and loops work while there is
// an interrupt for another interpreter, or a safepoint hook, which they check
// for on a separate path.
func TestAttention(t *testing.T) {
	const src = `
type pt struct{ x, y int }
func (p pt) sum() int { return p.x + p.y }
type summer interface{ sum() int }
func fib(n int) int { if n < 2 { return n }; return fib(n-1) + fib(n-2) }
func set(p pt) int { p.x = 100; return p.x }
func locals(n int) (r int) { a, b := n, n*2; defer func() { r += a + b }(); return 1 }
func add(n int) func(int) int { return func(m int) int { n += m; return n } }
func run() int {
	p := pt{1, 2}
	f := add(10)
	r := fib(12)
	for i := 0; i < 10; i++ { r += f(i) + locals(i) }
	var s summer = p
	return r + set(p) + p.x + s.sum()
}
run()`
	eval := func() any {
		t.Helper()
		v, err := interp.NewInterpreter(golang.GoSpec).Eval("test", src)
		if err != nil {
			t.Fatal(err)
		}
		return v.Interface()
	}
	want := eval()
	if want != 144+265+145+100+1+3 {
		t.Fatal(want)
	}

	other := interp.NewInterpreter(golang.GoSpec)
	other.Interrupt()
	if got := eval(); got != want {
		t.Errorf("with an interrupt of another interpreter: got %v, want %v", got, want)
	}
	other.ClearInterrupt()

	n := 0
	vm.SetSafepointHook(func() { n++ })
	defer vm.SetSafepointHook(nil)
	i := interp.NewInterpreter(golang.GoSpec)
	v, err := i.Eval("test", src+"\nfor i := 0; i < 10000; i++ { fib(2) }\nrun()")
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Interface(); got != want {
		t.Errorf("with a safepoint hook: got %v, want %v", got, want)
	}
	if n == 0 {
		t.Error("the safepoint hook was not called")
	}
}
