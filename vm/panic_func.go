package vm

import (
	"reflect"
	"sync/atomic"
)

// runDepth is the number of runs that are active, if [countRuns].
var runDepth atomic.Int32

// SetPanicFunc sets the function that is called with the error of an
// interpreted function that native code calls (such as an event handler of a
// GUI, a goroutine or timer of native code, or the method of an interpreted
// type), if it panics when no interpreted code is running that could recover
// it, as after Eval returns. The error is a [PanicError] for a panic, or
// another error that ended the function, such as a [CleanExit]. If f returns
// true, it handled the error, and the function returns zero values to its
// native caller, and the error if its last result is one. Otherwise, and by
// default, the error is raised as a panic in the native caller, which crashes
// the program if it is not recovered. f is called on the goroutine of the
// native caller, which can be any goroutine. It applies to the functions that
// are passed to native code after it is set.
func (m *Machine) SetPanicFunc(f func(err error) bool) {
	m.panicFunc = f
}

// panicHandled returns whether f handled the error of an interpreted
// function that native code called (see [Machine.SetPanicFunc]).
func panicHandled(f func(err error) bool, err error) bool {
	return f != nil && !inRun() && f(err)
}

// errorResults returns the results of a function of the given type that
// ended with the given error, which was handled: zero values, and the error
// if the last result is one, so that the native caller stops (as when it
// reads from an interpreted io.Reader).
func errorResults(t reflect.Type, err error) []reflect.Value {
	n := t.NumOut()
	if n == 0 {
		return nil
	}
	out := make([]reflect.Value, n)
	for i := range out {
		out[i] = reflect.New(t.Out(i)).Elem()
	}
	if t.Out(n-1) == errorIface {
		out[n-1].Set(reflect.ValueOf(err))
	}
	return out
}
