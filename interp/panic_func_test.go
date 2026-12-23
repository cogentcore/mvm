package interp_test

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cogentcore/mvm/interp"
	"github.com/cogentcore/mvm/lang/golang"
	"github.com/cogentcore/mvm/stdlib"
	"github.com/cogentcore/mvm/vm"
)

// callbackHost is a host that keeps functions of the interpreted code, as a
// GUI keeps its event handlers.
type callbackHost struct {
	fun  func()
	add  func(a, b int) (int, error)
	errs []error
}

func newCallbackHost(t *testing.T, handle bool) (*interp.Interp, *callbackHost) {
	t.Helper()
	h := &callbackHost{}
	in := interp.NewInterpreter(golang.GoSpec)
	in.ImportPackageValues(stdlib.Values)
	in.ImportPackageValues(map[string]map[string]reflect.Value{"host": {
		"Keep":    reflect.ValueOf(func(f func()) { h.fun = f }),
		"KeepAdd": reflect.ValueOf(func(f func(a, b int) (int, error)) { h.add = f }),
		"Call":    reflect.ValueOf(func(f func()) { f() }),
	}})
	in.SetIO(nil, io.Discard, io.Discard)
	in.SetPanicFunc(func(err error) bool {
		h.errs = append(h.errs, err)
		return handle
	})
	return in, h
}

func evalHost(t *testing.T, in *interp.Interp, src string) error {
	t.Helper()
	_, err := in.Eval("code", "import \"host\"\n"+src)
	return err
}

// TestPanicFunc tests that the panic of an interpreted function that
// native code calls after Eval returned is given to the function set by
// SetPanicFunc, with its position, and that the function can be
// called again.
func TestPanicFunc(t *testing.T) {
	in, h := newCallbackHost(t, true)
	if err := evalHost(t, in, `func main() {
	n := 0
	host.Keep(func() {
		n++
		var a []int
		if n < 3 {
			_ = a[n]
		}
	})
	host.KeepAdd(func(a, b int) (int, error) {
		return a / b, nil
	})
}`); err != nil {
		t.Fatal(err)
	}
	h.fun()
	h.fun()
	h.fun() // no panic the 3rd time
	if len(h.errs) != 2 {
		t.Fatalf("got %d errors, want 2: %v", len(h.errs), h.errs)
	}
	d, ok := in.Diagnose(h.errs[0])
	if !ok || !d.Panic || d.Source != "code" || d.Line != 8 || !strings.Contains(d.Msg, "index out of range") {
		t.Errorf("got %+v, %v", d, ok)
	}
	if r, err := h.add(6, 3); r != 2 || err != nil {
		t.Errorf("add(6, 3) = %v, %v", r, err)
	}
	if r, err := h.add(6, 0); r != 0 || err == nil {
		t.Errorf("add(6, 0) = %v, %v", r, err)
	}
	if len(h.errs) != 3 {
		t.Errorf("got %d errors, want 3", len(h.errs))
	}
}

// TestPanicFuncNested tests that the panic of an interpreted function
// that native code calls while interpreted code is running still goes to
// that code, which can recover it, and is an error of Eval otherwise.
func TestPanicFuncNested(t *testing.T) {
	in, h := newCallbackHost(t, true)
	if err := evalHost(t, in, `var Got any
func main() {
	defer func() { Got = recover() }()
	host.Call(func() { panic("inner") })
}`); err != nil {
		t.Fatal(err)
	}
	if len(h.errs) != 0 {
		t.Fatalf("a panic that is recovered is not handled: %v", h.errs)
	}

	in, h = newCallbackHost(t, true)
	err := evalHost(t, in, `func main() { host.Call(func() { panic("inner") }) }`)
	var pe *vm.PanicError
	if !errors.As(err, &pe) || len(h.errs) != 0 {
		t.Fatalf("got err %v, handled %v", err, h.errs)
	}

	// within another callback, it is handled once, for the outer one
	in, h = newCallbackHost(t, true)
	if err := evalHost(t, in, `func main() {
	host.Keep(func() {
		host.Call(func() { panic("inner") })
		panic("not reached")
	})
}`); err != nil {
		t.Fatal(err)
	}
	h.fun()
	if len(h.errs) != 1 || !strings.Contains(h.errs[0].Error(), "inner") {
		t.Fatalf("handled %v", h.errs)
	}
}

// TestPanicFuncDeclined tests that a panic that the function set by
// SetPanicFunc does not handle is raised in the native caller.
func TestPanicFuncDeclined(t *testing.T) {
	in, h := newCallbackHost(t, false)
	if err := evalHost(t, in, `func main() { host.Keep(func() { panic("oops") }) }`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if msg, ok := vm.FormatPanic(recover()); !ok || !strings.Contains(msg, "oops") {
			t.Errorf("got panic %q, %v", msg, ok)
		}
		if len(h.errs) != 1 {
			t.Errorf("got %d errors, want 1", len(h.errs))
		}
	}()
	h.fun()
}

// TestPanicFuncMethod tests the panic of a method of an interpreted
// type that native code calls through an interface.
func TestPanicFuncMethod(t *testing.T) {
	in, h := newCallbackHost(t, true)
	var w io.Writer
	in.ImportPackageValues(map[string]map[string]reflect.Value{"host2": {
		"KeepWriter": reflect.ValueOf(func(v io.Writer) { w = v }),
	}})
	if _, err := in.Eval("code", `import "host2"
type T struct{ n int }
func (t *T) Write(b []byte) (int, error) { return len(b) / t.n, nil }
func main() { host2.KeepWriter(&T{}) }`); err != nil {
		t.Fatal(err)
	}
	if n, err := w.Write([]byte("abc")); n != 0 || err == nil {
		t.Errorf("Write = %d, %v", n, err)
	}
	if len(h.errs) != 1 {
		t.Fatalf("got %d errors, want 1", len(h.errs))
	}
	if d, ok := in.Diagnose(h.errs[0]); !ok || d.Line != 3 {
		t.Errorf("got %+v, %v", d, ok)
	}
}

// TestPanicPositions tests the positions of a panic in a function of an
// earlier Eval, called by a function that native code calls.
func TestPanicPositions(t *testing.T) {
	in, h := newCallbackHost(t, true)
	if _, err := in.Eval("one", "func div(a, b int) int {\n\treturn a / b\n}"); err != nil {
		t.Fatal(err)
	}
	n := len(in.Sources)
	if _, err := in.Eval("two", "import \"host\"\nfunc main() {\n\thost.Keep(func() {\n\t\tprintln(div(1, 0))\n\t})\n}"); err != nil {
		t.Fatal(err)
	}
	h.fun()
	if len(h.errs) != 1 {
		t.Fatalf("got %d errors, want 1", len(h.errs))
	}
	ps := in.PanicPositions(h.errs[0])
	if len(ps) != 2 || ps[0].Source != "one" || ps[0].Line != 2 || ps[0].Index >= n ||
		ps[1].Source != "two" || ps[1].Line != 4 || ps[1].Index < n {
		t.Errorf("got %+v, with %d sources before", ps, n)
	}
	if ps := in.PanicPositions(errors.New("other")); ps != nil {
		t.Errorf("got %v", ps)
	}
}

// TestGoroutinePanic tests that the panic of an interpreted goroutine is an
// error of the Eval that waits for it, with its position, but not of the
// next one, and that after Eval, it is given to the function set by
// SetPanicFunc.
func TestGoroutinePanic(t *testing.T) {
	h := make(chan error, 1)
	in, host := newCallbackHost(t, true)
	in.SetPanicFunc(func(err error) bool { h <- err; return true })
	_, err := in.Eval("one", "func wait() {\n\tc := make(chan int)\n\tgo func() { panic(\"in goroutine\") }()\n\t<-c\n}\nwait()")
	if d, ok := in.Diagnose(err); !ok || d.Line != 3 || d.Msg != "panic: in goroutine" {
		t.Errorf("got %+v, %v for %v", d, ok, err)
	}
	if err := evalHost(t, in, "var Gate = make(chan int)\nfunc start() {\n\tgo func() {\n\t\t<-Gate\n\t\tpanic(\"later\")\n\t}()\n\thost.Keep(func() { close(Gate) })\n}\nstart()"); err != nil {
		t.Fatalf("Eval after the panic: %v", err)
	}
	if len(h) != 0 {
		t.Error("the panic of the first Eval was handled too")
	}
	host.fun()
	select {
	case err := <-h:
		if d, ok := in.Diagnose(err); !ok || d.Line != 6 || d.Msg != "panic: later" {
			t.Errorf("got %+v, %v for %v", d, ok, err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the panic after Eval was not handled")
	}
	if err := evalHost(t, in, "x := 1"); err != nil {
		t.Errorf("Eval after a handled panic: %v", err)
	}
}
