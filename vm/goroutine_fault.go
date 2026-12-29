package vm

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"sync"
	"sync/atomic"
)

// ErrGoroutineFault aborts a Run that was waiting on a channel when a goroutine
// panicked elsewhere; recoverPanic returns it and the top-level Eval maps it to a
// non-zero exit.
var ErrGoroutineFault = errors.New("vm: unrecovered goroutine panic")

// goroutineFault carries the first unrecovered panic from a spawned goroutine,
// shared by the root machine and every goroutine child.
type goroutineFault struct {
	mu      sync.Mutex
	err     error         // first recorded fault, nil until one occurs
	abort   chan struct{} // closed when err is first set, to wake channel waits
	cont    bool          // policy: record+log only, don't propagate (mvm test)
	spawned atomic.Bool   // a goroutine has been started (arms channel-wait aborts)
	idle    atomic.Bool   // no Eval is running that a fault would be an error of
	out     io.Writer     // where record surfaces the panic
	exit    func()        // if set, called after the panic is surfaced
}

func newGoroutineFault(out io.Writer, cont bool) *goroutineFault {
	return &goroutineFault{abort: make(chan struct{}), cont: cont, out: out}
}

// EnableGoroutineFaults arms goroutine-panic capture on the root machine before
// it runs, so runner machines and goroutine children share the sink. Idempotent.
func (m *Machine) EnableGoroutineFaults() {
	m.isRoot = true
	if m.fault == nil {
		m.fault = newGoroutineFault(m.err, m.faultContinue)
	}
	m.fault.idle.Store(false)
}

// SetGoroutinesIdle records that the run after [Machine.EnableGoroutineFaults]
// is done, so that a later panic of a goroutine that it started goes to the
// function set by [Machine.SetPanicFunc], if any.
func (m *Machine) SetGoroutinesIdle() {
	if m.fault != nil {
		m.fault.idle.Store(true)
	}
}

// ClearGoroutineFault clears the recorded goroutine panic, after it was
// returned as the error of a run, so that it does not fail the next one.
func (m *Machine) ClearGoroutineFault() {
	g := m.fault
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err != nil {
		g.err = nil
		g.abort = make(chan struct{})
	}
}

// goroutineError handles the error that ended the run of a goroutine.
func (g *goroutineFault) goroutineError(err error, f func(err error) bool) {
	if g.idle.Load() && panicHandled(f, err) {
		return
	}
	g.record(err)
}

func (g *goroutineFault) record(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err != nil {
		return
	}
	g.err = err
	_, _ = fmt.Fprintf(g.out, "\n-- panic in goroutine --\n%v\n", err)
	close(g.abort)
	if g.exit != nil {
		g.exit()
	}
}

func (g *goroutineFault) pending() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.err
}

// SetGoroutineFaultContinue picks the policy for a later goroutine panic: false
// (default) propagates it as a non-zero exit; true records+logs only and lets
// execution continue (mvm test keeps running the suite). Call before the run.
func (m *Machine) SetGoroutineFaultContinue(v bool) {
	m.faultContinue = v
	if m.fault != nil {
		m.fault.cont = v
	}
}

// SetGoroutineFaultExit sets a function that is called after an unrecovered
// panic of a goroutine was logged, which can exit from the process as Go does,
// whatever the other goroutines wait for. Call before the run.
func (m *Machine) SetGoroutineFaultExit(f func()) {
	m.EnableGoroutineFaults()
	m.fault.exit = f
}

// PendingGoroutineFault reports a recorded goroutine panic that should propagate
// (nil when none, or under the continue policy).
func (m *Machine) PendingGoroutineFault() error {
	if m.fault == nil || m.fault.cont {
		return nil
	}
	return m.fault.pending()
}

// GoroutineFault reports the first recorded goroutine panic regardless of policy.
// Under the continue policy the suite still runs to the end; the driver calls
// this afterward to fail the run.
func (m *Machine) GoroutineFault() error {
	if m.fault == nil {
		return nil
	}
	return m.fault.pending()
}

func (m *Machine) chanRecv(ch reflect.Value) (reflect.Value, bool) {
	if !m.watchFault() {
		return ch.Recv()
	}
	chosen, v, ok := reflect.Select([]reflect.SelectCase{
		{Dir: reflect.SelectRecv, Chan: ch},
		{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(m.fault.abort)},
	})
	if chosen == 1 {
		panic(ErrGoroutineFault)
	}
	return v, ok
}

func (m *Machine) chanSend(ch, v reflect.Value) {
	if !m.watchFault() {
		ch.Send(v)
		return
	}
	if chosen, _, _ := reflect.Select([]reflect.SelectCase{
		{Dir: reflect.SelectSend, Chan: ch, Send: v},
		{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(m.fault.abort)},
	}); chosen == 1 {
		panic(ErrGoroutineFault)
	}
}

func (m *Machine) watchFault() bool {
	return m.isRoot && m.fault != nil && !m.fault.cont && m.fault.spawned.Load()
}
