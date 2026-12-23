package interp

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cogentcore/mvm/vm"
)

// Diagnostic is the source position and message of an error of Eval,
// for tools that show where the error is in the source code.
type Diagnostic struct {
	// Source is the name of the source, as given to Eval.
	Source string

	// Line and Col are the 1-based line and column (in bytes) of the
	// position in the source.
	Line, Col int

	// Msg is the message of the error, without its position and the
	// snippet of the source that the error message has.
	Msg string

	// Panic is whether the error is a panic of the running code, rather
	// than an error of compiling it.
	Panic bool
}

// Diagnose returns the source position and message of the given error,
// returned by Eval, and whether it has a position in the source.
func (i *Interp) Diagnose(err error) (Diagnostic, bool) {
	var d Diagnostic
	var pos int
	var pe *vm.PanicError
	var sp interface{ SourcePos() int }
	var ep interface{ ErrPos() int }
	switch {
	case errors.As(err, &pe):
		pos, d.Panic = int(pe.Pos), true
		d.Msg = "panic: " + fmt.Sprint(pe.Raw)
	case errors.As(err, &sp):
		pos = sp.SourcePos()
		d.Msg = errorMessage(sp.(error))
	case errors.As(err, &ep):
		pos = ep.ErrPos()
		d.Msg = errorMessage(ep.(error))
	default:
		return d, false
	}
	d.Source, d.Line, d.Col = i.Sources.Resolve(pos)
	if d.Source == "" {
		return d, false
	}
	// The message, or the value of a panic, can start with the position.
	loc := i.Sources.FormatPos(pos) + ": "
	if d.Panic {
		d.Msg = "panic: " + strings.TrimPrefix(strings.TrimPrefix(d.Msg, "panic: "), loc)
	} else {
		d.Msg = strings.TrimPrefix(d.Msg, loc)
	}
	return d, true
}

// Position is a position in one of the Sources of an [Interp].
type Position struct {

	// Source is the name of the source, as given to Eval, and Index is its
	// index in the Sources: those that an Eval added are from the length of
	// Sources before it to that after it.
	Source string
	Index  int

	// Line and Col are the 1-based line and column (in bytes).
	Line, Col int
}

// PanicPositions returns the positions of the calls of the interpreted code
// that panicked with the given error, from the position of the panic to that
// in the function that Eval or native code called. It returns nil if the
// error is not that of a panic.
func (i *Interp) PanicPositions(err error) []Position {
	var pe *vm.PanicError
	if !errors.As(err, &pe) {
		return nil
	}
	var ps []Position
	add := func(pos vm.Pos) {
		if pos == 0 { // code that is not from a source
			return
		}
		p := Position{Index: i.Sources.SourceIndex(int(pos))}
		p.Source, p.Line, p.Col = i.Sources.Resolve(int(pos))
		if p.Source != "" {
			ps = append(ps, p)
		}
	}
	add(pe.Pos)
	for fi, f := range pe.Frames {
		if fi > 0 && !f.Native { // the first is that of the panic
			add(f.Pos)
		}
	}
	return ps
}

// errorMessage returns the first line of the message of the given error,
// which has no snippet of the source.
func errorMessage(err error) string {
	msg, _, _ := strings.Cut(err.Error(), "\n")
	return msg
}
