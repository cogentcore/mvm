// Package vm implement a stack based virtual machine.
package vm

import (
	"errors"
	"fmt" // for tracing only
	"io"
	"math" // for float arithmetic
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe" // to allow setting unexported struct fields
	"weak"

	"github.com/cogentcore/mvm/internal/derive"
	"github.com/cogentcore/mvm/internal/runtype"
	"github.com/cogentcore/mvm/mtype"
)

// Op is a VM opcode (bytecode instruction).
type Op int32

//go:generate stringer -type=Op

// Closure bundles a function code address with its captured variables.
type Closure struct {
	Code int      // code address (same as the plain-int function value)
	Heap []*Value // heap-allocated cells, one per captured variable
}

// SelectCaseInfo describes one case of a select statement.
type SelectCaseInfo struct {
	Dir    reflect.SelectDir // SelectSend, SelectRecv, or SelectDefault
	Slot   int               // local/global index for received value (-1 if unused)
	OkSlot int               // local/global index for ok bool (-1 if unused)
	Local  bool              // true if slots are local (frame-relative), false for global
	Cell   bool              // true if Slot holds a heap-cell pointer (captured var); write through it
	OkCell bool              // true if OkSlot holds a heap-cell pointer (captured var)
}

// SelectMeta holds metadata for a select statement, stored in the data section.
type SelectMeta struct {
	Cases    []SelectCaseInfo
	TotalPop int // precomputed number of stack slots consumed by channel/value entries
}

// Byte-code instruction set.
const (
	// Instruction effect on stack: values consumed -- values produced.
	Nop           Op = iota // --
	Addr                    // a -- &a ;
	AddrCell                // -- &cell ; push pointer into the cell at mem[fp-1+$1]'s stable storage
	AddrGlobal              // -- &global ; push pointer to globals[$1]
	AddrHeap                // -- &cell ; AddrCell for the escaped cell heap[$1]
	AddrLocal               // -- &local ; push pointer to mem[fp-1+$1]
	Append                  // slice [v0..vn-1] -- slice' ; append $0 values to slice
	AppendSlice             // slice [v0..vn-1] -- slice' ; pack $0 values into []T, reflect.AppendSlice
	Call                    // f [a1 .. ai] -- [r1 .. rj] ; r1, ... = prog[f](a1, ...); B bit 15 = spread flag
	CallImm                 // [a1 .. ai] -- [r1 .. rj] ; $1=dataIdx of func, $2=narg<<16|nret
	CallImmFast             // [a1 .. ai] -- [r1 .. rj] ; like CallImm
	Cap                     // -- x ; x = cap(mem[sp-$0])
	Clear                   // x -- ; clear(x): delete all map entries or zero all slice elements
	Convert                 // v -- v' ; v' = convert(v, type at mem[$1]); optional $2 = stack depth offset
	CopySlice               // dst src -- n ; n = copy(dst, src)
	DeferPush               // func [a0..an-1] -- func [a0..an-1] [packed prevHead retIP] ; register deferred call on stack
	DeferRet                // -- ; sentinel: restore outer frame after a deferred call returns
	DeleteMap               // map key -- ; delete(map, key)
	Deref                   // x -- *x ;
	DerefSet                // ptr val -- ; *ptr = val
	Detach                  // -- ; copy the top $1 values that alias slot storage into fresh storage
	Equal                   // n1 n2 -- cond ; cond = n1 == n2
	EqualSet                // n1 n2 -- n1 cond ; cond = n1 == n2
	Exit                    // -- ;
	Field                   // s -- f ; f = s.FieldIndex($1, ...)
	FieldFset               // s i v -- s; s.FieldIndex(i) = v
	FieldRefSet             // fref v -- ; fref = v (via setFuncField)
	FieldSet                // s d -- s ; s.FieldIndex($1, ...) = d
	Fnew                    // -- x; x = new mem[$1]
	FnewE                   // -- x; x = new mem[$1].Elem()
	Get                     // addr -- value ; value = mem[addr]
	Grow                    // -- ; sp += $1
	HealSentinels           // -- ; converge registered sentinel globals on their host values
	HeapAlloc               // -- &cell ; cell = new(Value), push its pointer
	HeapGet                 // -- v    ; v = *State.Heap[$1]
	HeapPtr                 // -- &cell ; push State.Heap[$1] itself (transitive capture)
	HeapSet                 // v --    ; *State.Heap[$1] = v
	CellGet                 // -- v    ; cell = mem[fp-1+$1].(*Value); push *cell
	CellSet                 // v --    ; cell = mem[fp-1+$1].(*Value); *cell = v
	IfaceCall               // iface -- closure ; dynamic dispatch method $1 on iface
	IfaceWrap               // v -- iface ; wrap v in Iface{type at $1, v}
	Index                   // a i -- a[i] ;
	IndexAddr               // a i -- &a[i] ; pointer to element
	IndexSet                // a i v -- a; a[i] = v
	Jump                    // -- ; ip += $1
	JumpFalse               // cond -- ; if cond { ip += $1 }
	JumpSetFalse            //
	JumpSetTrue             //
	JumpTrue                // cond -- ; if cond { ip += $1 }
	Len                     // -- x; x = mem[sp-$1]
	MapIndex                // a i -- a[i]
	MapIndexOk              // a i -- v ok ; v, ok = a[i]
	MapSet                  // a i v -- a; a[i] = v
	MkClosure               // code [&c0..&cn-1] -- clo ; clo = Closure{code, heap}
	MkMap                   // (size?) -- map ; create a map of the type at mem[$0]
	MkSlice                 // [v0..vn-1] -- slice ; collect $0 values into []T, elem type at mem[$1]
	New                     // -- x; mem[fp+$1] = new mem[$2]
	Next                    // -- ; iterator next, set K
	Next0                   // -- ; iterator next, no variable
	Next2                   // -- ; iterator next, set K V
	Not                     // c -- r ; r = !c
	Panic                   // v -- ; pop value, start stack unwinding
	PanicUnwind             // -- ; sentinel: handle panic stack unwinding
	Pop                     // v --
	PtrNew                  // [v] -- ptr ; ptr = new(T), type at mem[$0], with the value v if $1 is 1
	Pull                    // a -- a s n; pull iterator next and stop function
	Pull2                   // a -- a s n; pull iterator next and stop function
	Push                    // -- v
	Recover                 // -- v ; push recovered value (or nil if not panicking in a deferred call)
	Return                  // [r1 .. ri] -- ; exit frame, nret and frameBase from frames
	SetGlobal               // v -- ; mem[$1] = v (globals)
	SetLocal                // v -- ; mem[fp-1+$1] = v
	SetS                    // dest val -- ; dest.Set(val)
	Slice                   // a l h -- a; a = a [l:h]
	Slice3                  // a l h m -- a; a = a[l:h:m]
	Stop                    // -- iterator stop; sp -= 3 + $1
	Swap                    // --
	Trap                    // -- ; pause VM execution and enter debug mode
	TypeAssert              // iface -- v [ok] ; assert iface holds type at mem[$1]
	TypeBranch              // iface -- ; pop iface; if iface doesn't hold type at mem[$2], ip += $1
	WrapFunc                // mvmFuncVal -- MvmFunc ; wrap mvm func in reflect.MakeFunc for native callbacks
	MkMethodExpr            // -- f ; push func value for interpreted method expression T.M

	// Goroutine and channel opcodes.
	GoCall     // f [a1..ai] -- ; spawn goroutine; $0=narg, $1=1: spread, GoBuiltin: [a1..ai] op --
	GoCallImm  // [a1..ai] -- ; spawn goroutine to known func; $0=dataIdx, $1=narg
	MkChan     // -- ch ; create channel; $0=elemTypeIdx, $1=bufsize (-1=from stack)
	ChanSend   // ch v -- ; send to channel
	ChanRecv   // ch -- v [ok] ; receive from channel; $0=1 for ok-form
	ChanClose  // ch -- ; close channel
	SelectExec // ch0 [v0] .. chN [vN] -- chosenIdx ; $0=metaIdx, $1=ncase; calls reflect.Select

	Print   // [v0..vn-1] -- ; print $0 values to m.out
	Println // [v0..vn-1] -- ; println $0 values to m.out, space-separated, trailing newline

	Min // [v0..vn-1] -- min ; find min of $0 values; $1 = reflect.Kind for dispatch
	Max // [v0..vn-1] -- max ; find max of $0 values; $1 = reflect.Kind for dispatch

	Complex // f1 f2 -- c ; c = complex(f1, f2); $0 = reflect.Kind for dispatch
	Real    // c -- f ; f = real(c); $0 = reflect.Kind for dispatch
	Imag    // c -- f ; f = imag(c); $0 = reflect.Kind for dispatch

	// Per-type numeric opcodes. Each block of NumTypes (12) opcodes follows the order:
	// Int, Int8, Int16, Int32, Int64, Uint, Uint8, Uint16, Uint32, Uint64, Float32, Float64.
	// The compiler computes: baseOp + Op(NumKindOffset[kind]).

	AddStr     // s1 s2 -- s ; s = s1 + s2 (string concatenation)
	GreaterStr // s1 s2 -- cond ; cond = s1 > s2
	LowerStr   // s1 s2 -- cond ; cond = s1 < s2

	AddInt // n1 n2 -- sum
	AddInt8
	AddInt16
	AddInt32
	AddInt64
	AddUint
	AddUint8
	AddUint16
	AddUint32
	AddUint64
	AddFloat32
	AddFloat64

	SubInt // n1 n2 -- diff
	SubInt8
	SubInt16
	SubInt32
	SubInt64
	SubUint
	SubUint8
	SubUint16
	SubUint32
	SubUint64
	SubFloat32
	SubFloat64

	MulInt // n1 n2 -- prod
	MulInt8
	MulInt16
	MulInt32
	MulInt64
	MulUint
	MulUint8
	MulUint16
	MulUint32
	MulUint64
	MulFloat32
	MulFloat64

	NegInt // n -- -n
	NegInt8
	NegInt16
	NegInt32
	NegInt64
	NegUint
	NegUint8
	NegUint16
	NegUint32
	NegUint64
	NegFloat32
	NegFloat64

	GreaterInt // n1 n2 -- cond
	GreaterInt8
	GreaterInt16
	GreaterInt32
	GreaterInt64
	GreaterUint
	GreaterUint8
	GreaterUint16
	GreaterUint32
	GreaterUint64
	GreaterFloat32
	GreaterFloat64

	LowerInt // n1 n2 -- cond
	LowerInt8
	LowerInt16
	LowerInt32
	LowerInt64
	LowerUint
	LowerUint8
	LowerUint16
	LowerUint32
	LowerUint64
	LowerFloat32
	LowerFloat64

	DivInt // n1 n2 -- quot
	DivInt8
	DivInt16
	DivInt32
	DivInt64
	DivUint
	DivUint8
	DivUint16
	DivUint32
	DivUint64
	DivFloat32
	DivFloat64

	RemInt // n1 n2 -- rem (integer only)
	RemInt8
	RemInt16
	RemInt32
	RemInt64
	RemUint
	RemUint8
	RemUint16
	RemUint32
	RemUint64
	RemFloat32 // unused, but keeps NumTypes alignment
	RemFloat64 // unused, but keeps NumTypes alignment

	// Bitwise opcodes (generic, operate on raw uint64 bits).
	BitAnd    // n1 n2 -- n1 & n2
	BitOr     // n1 n2 -- n1 | n2
	BitXor    // n1 n2 -- n1 ^ n2
	BitAndNot // n1 n2 -- n1 &^ n2
	BitShl    // n1 n2 -- n1 << n2
	BitShr    // n1 n2 -- n1 >> n2 (arithmetic for signed)
	BitComp   // n -- ^n

	// Bit manipulation opcodes (32-bit and 64-bit variants).
	Clz32    // n -- count ; count leading zeros (32-bit)
	Clz64    // n -- count ; count leading zeros (64-bit)
	Ctz32    // n -- count ; count trailing zeros (32-bit)
	Ctz64    // n -- count ; count trailing zeros (64-bit)
	Popcnt32 // n -- count ; population count (32-bit)
	Popcnt64 // n -- count ; population count (64-bit)
	Rotl32   // n k -- result ; rotate left (32-bit)
	Rotl64   // n k -- result ; rotate left (64-bit)
	Rotr32   // n k -- result ; rotate right (32-bit)
	Rotr64   // n k -- result ; rotate right (64-bit)

	// Float math opcodes (unary: 1 operand; binary: 2 operands).
	AbsFloat32      // n -- |n|
	AbsFloat64      // n -- |n|
	SqrtFloat32     // n -- sqrt(n)
	SqrtFloat64     // n -- sqrt(n)
	CeilFloat32     // n -- ceil(n)
	CeilFloat64     // n -- ceil(n)
	FloorFloat32    // n -- floor(n)
	FloorFloat64    // n -- floor(n)
	TruncFloat32    // n -- trunc(n)
	TruncFloat64    // n -- trunc(n)
	NearestFloat32  // n -- nearest(n)
	NearestFloat64  // n -- nearest(n)
	MinFloat32      // a b -- min(a,b)
	MinFloat64      // a b -- min(a,b)
	MaxFloat32      // a b -- max(a,b)
	MaxFloat64      // a b -- max(a,b)
	CopysignFloat32 // a b -- copysign(a,b)
	CopysignFloat64 // a b -- copysign(a,b)

	// Immediate operand variants: fold Push+BinOp into one instruction.
	// Arg[0] holds the right-hand constant (int, sign-extended to int64).
	AddIntImm      // n -- n+$1
	SubIntImm      // n -- n-$1
	MulIntImm      // n -- n*$1
	GreaterIntImm  // n -- n>$1  (signed)
	GreaterUintImm // n -- n>$1 (unsigned)
	LowerIntImm    // n -- n<$1  (signed)
	LowerUintImm   // n -- n<$1  (unsigned)

	GetGlobal    // -- value ; value = mem[$1] (global variable, syncs num from ref if needed)
	GetLocal     // -- value ; value = mem[$1+fp-1] (local variable, no scope check)
	GetLocalSync // -- value ; value = mem[$1+fp-1] and re-read num from ref (used after AddrLocal)
	NextLocal    // -- ; iterator next, set K (local scope); like Next but scope is always Local
	Next2Local   // -- ; iterator next, set K V (local scope); like Next2 but scope is always Local

	// Fused GetLocal + operation superinstructions.
	// $1 = local offset (as in GetLocal), $2 = immediate operand.
	GetLocal2              // -- v1 v2 ; push two locals: mem[$1+fp-1] then mem[$2+fp-1]
	GetLocalAddIntImm      // -- n+$2 ; push local $1 then add immediate $2
	GetLocalSubIntImm      // -- n-$2 ; push local $1 then subtract immediate $2
	GetLocalMulIntImm      // -- n*$2 ; push local $1 then multiply by immediate $2
	GetLocalLowerIntImm    // -- cond ; push local $1 then compare < immediate $2 (signed)
	GetLocalLowerUintImm   // -- cond ; push local $1 then compare < immediate $2 (unsigned)
	GetLocalGreaterIntImm  // -- cond ; push local $1 then compare > immediate $2 (signed)
	GetLocalGreaterUintImm // -- cond ; push local $1 then compare > immediate $2 (unsigned)
	GetLocalReturn         // -- ; push local $1 then return (nret/frameBase from frame)

	// Fused compare + conditional-jump superinstructions.
	// Only LowerInt variants are needed, compiler rewrites Greater comparisons
	// using the identity: (a > imm) same as !(a < imm+1).
	LowerIntImmJumpFalse         // n -- ; if n >= $2 { ip += $1 } ; sp--
	LowerIntImmJumpTrue          // n -- ; if n < $2 { ip += $1 } ; sp--
	GetLocalLowerIntImmJumpFalse // -- ; if local[$1.lo] >= $2 { ip += $1.hi } ($1 = jumpOff_int16<<16 | localOff_int16, $2 = imm32)
	GetLocalLowerIntImmJumpTrue  // -- ; if local[$1.lo] < $2 { ip += $1.hi } ($1 = jumpOff_int16<<16 | localOff_int16, $2 = imm32)

	// In-place local update super-instructions for `x op= y` and `x op= n`,
	// collapsing the GetLocal2+RHS+SetLocal+Pop sequence. No stack effect.
	AddLocalLocal  // -- ; local[$1] += local[$2]
	SubLocalLocal  // -- ; local[$1] -= local[$2]
	AddLocalIntImm // -- ; local[$1] += $2 (signed, fits int32)
	SubLocalIntImm // -- ; local[$1] -= $2 (signed, fits int32)
	IndexSetBool   // a i -- ; a[i] = bool($1)  (fuses Push/GetGlobal bool + IndexSet + Pop)

	MarkNamedRet // -- ; set hasNamedRetFlag; $1!=0 also sets namedRetFlag (captured)

	// Complex arithmetic. $0 = reflect.Kind (Complex64 or Complex128) for precision.
	AddComplex // c1 c2 -- sum
	SubComplex // c1 c2 -- diff
	MulComplex // c1 c2 -- prod
	DivComplex // c1 c2 -- quot
	NegComplex // c -- -c

	// Float <= and >=. Distinct from !(>) and !(<): NaN makes every ordered comparison false.
	GreaterEqualFloat // n1 n2 -- n1 >= n2
	LowerEqualFloat   // n1 n2 -- n1 <= n2
)

// Memory attributes.
const (
	Global = 0
	Local  = 1
)

// frameOverhead is the number of bookkeeping slots in a call frame
// (deferHead, retIP, prevFP), between the arguments and locals.
const frameOverhead = 3

// Pos is the source code position of instruction.
type Pos int32

// Instruction represents a virtual machine bytecode instruction (16 bytes).
// Fields A, B hold up to 2 immediate operands (0 when unused).
type Instruction struct {
	Op   Op
	A, B int32
	Pos  Pos
}

func (i Instruction) String() (s string) {
	s = fmt.Sprintf("%3d: %v", i.Pos, i.Op)
	if i.A != 0 || i.B != 0 {
		s += fmt.Sprintf(" %v", i.A)
	}
	if i.B != 0 {
		s += fmt.Sprintf(" %v", i.B)
	}
	return s
}

// Code represents the virtual machine byte code.
type Code []Instruction

// Machine is a stack-based virtual machine that executes bytecode instructions.
type Machine struct {
	code       Code       // code to execute
	globals    []Value    // global variable storage, shared across goroutines (set by Push)
	mem        []Value    // stack only (no globals; indices are frame-relative)
	ip, fp     int        // instruction pointer and frame pointer
	heap       []*Value   // active closure's captured cells (nil for plain functions)
	heapFrames [][]*Value // saved caller heaps (only for closure calls where heap != nil)

	// The loop state of runLoop, shared with runWarm and runCold around each
	// call of them (see runWarm).
	tierMem          []Value
	tierIP, tierFP   int
	tierSP           int
	tierSafepointCtr uint
	tierNarg         int

	panicking     bool        // true while unwinding due to panic
	panicVal      Value       // value passed to panic()
	panicInfo     *PanicError // (source pos + mvm stack) captured at panic before unwind
	panicReraised bool        // panicInfo was adopted from a re-entrant run via invokeNative
	goexiting     bool        // true while unwinding due to runtime.Goexit (recover sees no panic)
	goexited      bool        // true after that, until the native caller of this run exits too
	goPanicking   bool        // true while a Go panic, not an mvm one, goes through runLoop

	baseCodeLen int  // len(code) before Run() appends sentinel instructions
	running     bool // a Run is active; re-entrant runs keep it set

	trampBase       int           // marks code as a shared pooledCode slice
	pooledCode      []Instruction // cached shared runner code (built by ensurePooledCode)
	pooledCodeBase  int           // baseCodeLen pooledCode was built from
	pooledCodeEpoch int           // codeEpoch pooledCode was built at
	codeEpoch       int           // bumped by TrimCode: trim+regrow can hit the same length with different content

	funcFields    *funcFieldsTable                  // see funcFieldsTable doc
	funcWrappers  *funcWrapTable                    // see funcWrapTable doc
	typesByRtype  *typesIndex                       // see typesIndex doc
	nativeMethods map[reflect.Type]*nativeMethodSet // per-type method tables

	// sharedMethodStructs dedups a method-bearing struct's rtype across re-Evals on this Machine.
	sharedMethodStructs map[derive.MethodStructKey]*derive.SynthReservation

	// synthIfaces dedups named synth-interface rtypes (derive.ActiveIfaceCache).
	// Shared by reference with runner and goroutine machines, so one interface
	// keeps one rtype across every machine of an interpreter.
	synthIfaces map[string]reflect.Type

	synthReleasesMu sync.Mutex
	synthReleases   []synthRelease // give back this Machine's stub-pool slots.

	// life is shared with every runner and goroutine machine cloned from this
	// one, so it is reachable while any machine of the interpreter can run
	// (see AfterCollected).
	life *lifetime

	fault         *goroutineFault  // shared goroutine-panic sink, lazily created on first `go`
	interrupt     *atomic.Bool     // interrupt request, shared with the machines of its goroutines (see Interrupt)
	panicFunc     func(error) bool // see SetPanicFunc
	faultContinue bool             // policy seed copied into fault when it is created
	isRoot        bool             // the top-level machine; only it aborts channel waits on a fault

	in       io.Reader // machine standard input (nil = os.Stdin)
	out, err io.Writer // machine standard output and error

	MethodNames     []string       // names by global method ID
	MethodFuncTypes []reflect.Type // bound-method func type (no receiver) by global method ID

	runnerPool sync.Pool // reusable runner Machines for native->mvm callbacks

	debugInfoFn func() *DebugInfo // builds DebugInfo on demand (breaks vm->comp cycle)
	debugIn     io.Reader         // debug command input (nil = os.Stdin)
	debugOut    io.Writer         // debug output (nil = os.Stderr)
	trapOrig    int               // ip to resume after Trap

	traceFlags    uint8      // bitmask of traceFlag* values; checked in the hot loop via a single load
	traceLastPos  Pos        // last instruction Pos seen by traceStep (fast-path dedup)
	traceLastFile string     // last source file emitted (slow-path dedup across distinct Pos on same line)
	traceLastLine int        // last source line emitted
	traceDI       *DebugInfo // lazy cache for traceStep; invalidated by SetDebugInfo

	iterStack []iterEntry // active range-loop iterators, kept off the value stack so a defer in the body can't displace them
	iterBase  int         // iterStack floor for the current Run (entries below belong to an outer re-entrant Run)

	PanicNilCompat bool // keeps panic(nil) recovering as nil (pre-Go 1.21)

	sentinels *sentinelTable // see sentinel.go; nil unless io is interpreted
}

// iterEntry is one active range-loop iterator.
type iterEntry struct {
	fp         int
	next, stop Value

	// An indexed entry ranges over the slice or array seq, or up to an int
	// count, by the index i up to n, with no next and stop: an iter.Pull
	// coroutine costs much more per step, above all under goscript, where
	// each step of one suspends.
	indexed bool
	seq     reflect.Value
	i, n    int
}

// indexedIter returns the indexed entry ranging over v, when ranging over
// it yields its indexes (with its elements, for a Seq2): v is a slice or an
// array, or an int count when !two.
func indexedIter(fp int, v Value, two bool) (iterEntry, bool) {
	switch v.ref.Kind() {
	case reflect.Slice, reflect.Array:
		return iterEntry{fp: fp, indexed: true, seq: v.ref, n: v.ref.Len()}, true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		// The variable keeps its own type (see assignSlotNum).
		if n := int64(v.num); !two && int64(int(n)) == n && (n >= 0 || v.ref.CanInt()) {
			return iterEntry{fp: fp, indexed: true, n: int(n)}, true
		}
	}
	return iterEntry{}, false
}

// nextIndexed advances the indexed entry e, returning the current index.
func (e *iterEntry) nextIndexed() (Value, bool) {
	if e.i >= e.n {
		return Value{}, false
	}
	k := Value{num: word(e.i), ref: zint}
	e.i++
	return k, true
}

func (m *Machine) popIterStop() {
	e := m.iterStack[len(m.iterStack)-1]
	m.iterStack = m.iterStack[:len(m.iterStack)-1]
	if !e.indexed {
		e.stop.ref.Interface().(func())()
	}
}

// hasIterFrames reports whether the range iterators include one of the
// frame at fp, or of a deeper one, for dropIterFrames to drop. Returns check
// it first, since under goscript a call of dropIterFrames suspends.
func (m *Machine) hasIterFrames(fp int) bool {
	n := len(m.iterStack)
	return n > m.iterBase && m.iterStack[n-1].fp >= fp
}

func (m *Machine) dropIterFrames(fp int) {
	for len(m.iterStack) > m.iterBase && m.iterStack[len(m.iterStack)-1].fp >= fp {
		m.popIterStop()
	}
}

// traceFlag* are bits stored in Machine.traceFlags.
const (
	traceFlagLine uint8 = 1 << iota // emit one line per distinct source line
	traceFlagOp                     // emit one line per executed bytecode instruction
)

// NewMachine returns a pointer on a new Machine.
func NewMachine() *Machine {
	return &Machine{in: os.Stdin, out: os.Stdout, err: os.Stderr, interrupt: new(atomic.Bool), synthIfaces: map[string]reflect.Type{}, life: &lifetime{owner: derive.NewOwner()}}
}

// lifetime is a token whose collection means no machine of an interpreter
// is left: neither the root, a runner a native callback may still borrow,
// nor an interpreted goroutine. It carries the interpreter's derive.Owner,
// active while any of its machines runs.
type lifetime struct{ owner *derive.Owner }

// Owner returns the derive.Owner that records m's interpreter's entries in
// the global type caches (nil for a Machine not made by NewMachine).
func (m *Machine) Owner() *derive.Owner {
	if m.life == nil {
		return nil
	}
	return m.life.owner
}

// compileOwners maps a goroutine compiling for an interpreter to its Owner.
var compileOwners sync.Map // uintptr (g pointer) -> *derive.Owner

// EnterCompile makes m's Owner active on the calling goroutine until the
// returned func runs, so the type caches filled while compiling are recorded
// for m's interpreter.
func (m *Machine) EnterCompile() (exit func()) {
	o := m.Owner()
	if o == nil {
		return func() {}
	}
	g := gid()
	prev, had := compileOwners.Swap(g, o)
	return func() {
		if had {
			compileOwners.Store(g, prev)
		} else {
			compileOwners.Delete(g)
		}
	}
}

func activeOwner() *derive.Owner {
	if o, ok := compileOwners.Load(gid()); ok {
		return o.(*derive.Owner)
	}
	if m := ActiveMachine(); m != nil {
		return m.Owner()
	}
	return nil
}

// AfterCollected arranges for f(arg) to run, on the runtime's cleanup
// goroutine, once m and every runner and goroutine machine derived from it
// are unreachable. arg must not reference m.
func (m *Machine) AfterCollected(f func(any), arg any) {
	if m.life != nil {
		runtime.AddCleanup(m.life, f, arg)
	}
}

// SetIO sets the I/O streams for the machine.
func (m *Machine) SetIO(in io.Reader, out, err io.Writer) { m.in = in; m.out = out; m.err = err }

// Out returns the machine's standard output writer.
func (m *Machine) Out() io.Writer { return m.out }

// Err returns the machine's standard error writer.
func (m *Machine) Err() io.Writer { return m.err }

// In returns the machine's standard input reader.
func (m *Machine) In() io.Reader { return m.in }

// SetDebugInfo registers a function that builds DebugInfo on demand and
// invalidates the trace-step cache so the next traceStep call rebuilds.
func (m *Machine) SetDebugInfo(fn func() *DebugInfo) {
	m.debugInfoFn = fn
	m.traceDI = nil
}

// DebugInfo returns the current DebugInfo, or nil if no builder was
// registered with SetDebugInfo.
func (m *Machine) DebugInfo() *DebugInfo {
	if m.debugInfoFn == nil {
		return nil
	}
	return m.debugInfoFn()
}

// CallSitePos returns the source Pos of the instruction that triggered
// the currently executing native call.  Returns 0 when the IP is out of range.
func (m *Machine) CallSitePos() Pos {
	if m.ip <= 0 || m.ip-1 >= len(m.code) {
		return 0
	}
	return m.code[m.ip-1].Pos
}

// SetDebugIO sets the I/O streams for the interactive debug mode.
func (m *Machine) SetDebugIO(in io.Reader, out io.Writer) {
	m.debugIn = in
	m.debugOut = out
}

// SetTracing enables or disables `set -x`-style line tracing.
// Toggles take effect at the next Run().
func (m *Machine) SetTracing(on bool) { m.setTraceFlag(traceFlagLine, on) }

// Tracing reports whether line tracing is enabled.
func (m *Machine) Tracing() bool { return m.traceFlags&traceFlagLine != 0 }

// SetTraceOps enables or disables bytecode-level tracing.
func (m *Machine) SetTraceOps(on bool) { m.setTraceFlag(traceFlagOp, on) }

// TraceOps reports whether bytecode-level tracing is enabled.
func (m *Machine) TraceOps() bool { return m.traceFlags&traceFlagOp != 0 }

func (m *Machine) setTraceFlag(bit uint8, on bool) {
	if on {
		m.traceFlags |= bit
	} else {
		m.traceFlags &^= bit
	}
}

const (
	traceTopDepth     = 3  // operand stack window size
	traceIndentSpaces = 2  // number of spaces per call-stack level
	traceIndentMax    = 32 // maximum number of levels
)

func traceIndent(mem []Value, fp int) string {
	d := 0
	for fp > 0 && fp-1 < len(mem) {
		d++
		fp = fpOf(mem[fp-1].num)
	}
	d-- // discard Eval driver frame
	if d <= 0 {
		return ""
	}
	if d > traceIndentMax {
		d = traceIndentMax
	}
	return strings.Repeat(" ", d*traceIndentSpaces)
}

func (m *Machine) traceOp(ip, fp int, c *Instruction, mem []Value, sp int) {
	_, _ = fmt.Fprintf(m.err, "+ %s[ip:%-4d sp:%-3d fp:%-3d]  [%-16s]  %s\n",
		traceIndent(mem, fp), ip, sp, fp, opString(c), stackTop(mem, sp, fp, traceTopDepth))
}

func opString(c *Instruction) string {
	s := c.Op.String()
	if c.A != 0 || c.B != 0 {
		s += fmt.Sprintf(" %d", c.A)
	}
	if c.B != 0 {
		s += fmt.Sprintf(" %d", c.B)
	}
	return s
}

func stackTop(mem []Value, sp, fp, n int) string {
	if sp < 0 {
		return "[]"
	}
	start := sp + 1 - n
	truncated := start > 0
	if start < 0 {
		start = 0
	}
	var sb strings.Builder
	sb.WriteByte('[')
	if truncated {
		sb.WriteString("... ")
	}
	for i := start; i <= sp; i++ {
		if i > start {
			sb.WriteByte(' ')
		}
		v := mem[i]
		if v.ref.IsValid() {
			fmt.Fprintf(&sb, "%d:%v", i, v.Interface())
			continue
		}
		switch i {
		case fp - 3:
			fmt.Fprintf(&sb, "%d:deferHead=%v", i, v.num)
		case fp - 2:
			retIP := retIPOf(v.num)
			nret := retNret(v.num)
			fb := retFrameBase(v.num)
			fmt.Fprintf(&sb, "%d:ret=%d,nret=%d,fb=%d", i, retIP, nret, fb)
		case fp - 1:
			prevFP := fpOf(v.num)
			heap := fpHeapSaved(v.num)
			if heap {
				fmt.Fprintf(&sb, "%d:prevFP=%d,heap", i, prevFP)
			} else {
				fmt.Fprintf(&sb, "%d:prevFP=%d", i, prevFP)
			}
		default:
			fmt.Fprintf(&sb, "%d:%v", i, v.num)
		}
	}
	sb.WriteByte(']')
	return sb.String()
}

func (m *Machine) traceStep(pos Pos, fp int, mem []Value) {
	if pos == 0 || pos == m.traceLastPos {
		return
	}
	m.traceLastPos = pos
	di := m.traceDI
	if di == nil {
		di = m.DebugInfo()
		if di == nil {
			return
		}
		m.traceDI = di
	}
	file, line, _ := di.Sources.Resolve(int(pos))
	if file == "" {
		return
	}
	if file == m.traceLastFile && line == m.traceLastLine {
		return
	}
	m.traceLastFile, m.traceLastLine = file, line
	_, _ = fmt.Fprintf(m.err, "+ %s%s:%d: %s\n", traceIndent(mem, fp), file, line, di.Sources.LineText(int(pos)))
}

// execConvertNum is the numeric case of execConvert, which it runs and
// reports whether it did. It never suspends under goscript, unlike
// execConvert, so the Convert opcode tries it first.
func (m *Machine) execConvertNum(c *Instruction, mem []Value, sp int) bool {
	idx := sp - int(c.B)
	v := mem[idx]
	if !v.ref.IsValid() {
		return false
	}
	dstType := m.globals[int(c.A)].ref.Type()
	srcKind, dstKind := v.ref.Kind(), dstType.Kind()
	if !isNum(srcKind) || !isNum(dstKind) {
		return false
	}
	mem[idx] = Value{num: convertNum(v.num, srcKind, dstKind), ref: zeroOfKind(dstKind)}
	if dstType.NumMethod() > 0 {
		mem[idx].ref = reflect.Zero(dstType) // preserve named type identity.
	}
	return true
}

func (m *Machine) execConvert(c *Instruction, mem []Value, sp int) {
	idx := sp - int(c.B)
	v := mem[idx]
	dstType := m.globals[int(c.A)].ref.Type()
	dstKind := dstType.Kind()
	if !v.ref.IsValid() {
		if dstKind != reflect.Interface {
			mem[idx] = FromReflect(reflect.Zero(dstType))
		}
		return
	}
	srcKind := v.ref.Type().Kind()

	switch {
	case isNum(srcKind) && isNum(dstKind):
		mem[idx] = Value{num: convertNum(v.num, srcKind, dstKind), ref: zeroOfKind(dstKind)}
		if dstType.NumMethod() > 0 {
			mem[idx].ref = reflect.Zero(dstType) // preserve named type identity.
		}

	case isNum(srcKind) && (dstKind == reflect.Complex64 || dstKind == reflect.Complex128):
		var re float64
		switch {
		case isFloat(srcKind):
			re = wordFloat(v.num)
		case srcKind >= reflect.Uint && srcKind <= reflect.Uintptr:
			re = float64(wordUint(v.num))
		default:
			re = float64(int64(v.num))
		}
		nv := reflect.New(dstType).Elem()
		nv.SetComplex(complex(re, 0))
		mem[idx] = Value{ref: nv}

	case isNum(srcKind) && dstKind == reflect.String:
		mem[idx] = Value{ref: reflect.ValueOf(string(rune(int64(v.num))))}

	case srcKind == reflect.String && dstKind == reflect.Slice && dstType.Elem().Kind() == reflect.Uint8:
		b := reflect.ValueOf([]byte(v.ref.String()))
		switch {
		case b.Type() == dstType:
		case b.Type().ConvertibleTo(dstType):
			b = b.Convert(dstType)
		default:
			// The elements are of a named byte type, which reflect does not convert to.
			s := reflect.New(dstType)
			s.Elem().Set(reflect.MakeSlice(dstType, b.Len(), b.Len()))
			reflect.Copy(reflect.NewAt(b.Type(), s.UnsafePointer()).Elem(), b)
			b = s.Elem()
		}
		mem[idx] = Value{ref: b}

	case srcKind == reflect.String && dstKind == reflect.Slice && dstType.Elem().Kind() == reflect.Int32 &&
		!v.ref.Type().ConvertibleTo(dstType):
		// The same for a named rune type.
		r := reflect.ValueOf([]rune(v.ref.String()))
		s := reflect.New(dstType)
		s.Elem().Set(reflect.MakeSlice(dstType, r.Len(), r.Len()))
		reflect.Copy(reflect.NewAt(r.Type(), s.UnsafePointer()).Elem(), r)
		mem[idx] = Value{ref: s.Elem()}

	case srcKind == reflect.Slice && v.ref.Type().Elem().Kind() == reflect.Int32 && dstKind == reflect.String &&
		!v.ref.Type().ConvertibleTo(dstType):
		s := reflect.New(v.ref.Type())
		s.Elem().Set(v.ref)
		mem[idx] = Value{ref: reflect.ValueOf(string(*(*[]rune)(s.UnsafePointer())))}

	case srcKind == reflect.Slice && v.ref.Type().Elem().Kind() == reflect.Uint8 && dstKind == reflect.String:
		mem[idx] = Value{ref: reflect.ValueOf(string(v.ref.Bytes()))}

	case dstKind == reflect.UnsafePointer &&
		(srcKind == reflect.Pointer || srcKind == reflect.UnsafePointer || srcKind == reflect.Uintptr):
		// reflect.Value.Convert has no convertOp for UnsafePointer, so we build the destination value manually.
		var up unsafe.Pointer
		switch srcKind {
		case reflect.Pointer, reflect.UnsafePointer:
			up = v.ref.UnsafePointer()
		case reflect.Uintptr:
			up = runtype.PointerFromUintptr(uintptr(v.num))
		}
		nv := reflect.New(dstType).Elem()
		nv.SetPointer(up)
		mem[idx] = Value{ref: nv}

	case srcKind == reflect.UnsafePointer &&
		(dstKind == reflect.Pointer || dstKind == reflect.Uintptr):
		up := v.ref.UnsafePointer()
		if dstKind == reflect.Uintptr {
			mem[idx] = Value{num: word(uintptr(up)), ref: reflect.Zero(dstType)}
		} else {
			mem[idx] = FromReflect(reflect.NewAt(dstType.Elem(), up))
		}

	case srcKind == reflect.Pointer && dstKind == reflect.Pointer:
		// Convert when possible: the NewAt path below rebuilds an unnamed
		// *elem, losing a named pointer type's identity (`type P *T`).
		if v.ref.Type().ConvertibleTo(dstType) {
			mem[idx] = FromReflect(v.ref.Convert(dstType))
			return
		}
		// *T -> *U via unsafe reinterpretation.
		// reflect.Value.Convert for two pointer types requires
		// name-identity on the elem types (haveIdenticalType compares
		// nameFor strictly), so it rejects conversions Go's spec allows
		// -- e.g., `(*ipNetValue)(p)` where p is *net.IPNet and
		// ipNetValue is `type ipNetValue net.IPNet`.  reflect.NewAt with
		// the same underlying pointer matches Go's language-level
		// convertibility for unnamed-pointer types.
		mem[idx] = FromReflect(reflect.NewAt(dstType.Elem(), v.ref.UnsafePointer()))

	case srcKind == reflect.Slice && dstKind == reflect.Slice &&
		v.ref.Type().Elem() != dstType.Elem() &&
		v.ref.Type().Elem().Kind() == reflect.Interface && dstType.Elem().Kind() == reflect.Interface:
		// Statically legal slice conversion (identical elem in the source program)
		// whose runtime elems diverged: an erased []interface{} (variadic pack)
		// converted to a named slice with a synth iface elem (cmp's Options(opts)).
		// reflect refuses the direct Convert, so rebuild element-wise.
		mem[idx] = Value{ref: m.bridgeIfaceSliceTo(v.ref, dstType)}

	default:
		// Fallback: use reflect.
		mem[idx] = FromReflect(v.Reflect().Convert(dstType))
	}
}

func (m *Machine) handleTrap(ip, fp, sp int, mem []Value) (int, int, int, []Value) {
	m.trapOrig = ip + 1
	mem = mem[:sp+1]
	m.mem, m.ip, m.fp = mem, m.trapOrig, fp
	m.enterDebug()
	mem, ip, fp = m.mem, m.ip, m.fp
	sp = len(mem) - 1
	mem = mem[:cap(mem)]
	return ip, fp, sp, mem
}

func derefCell(v Value) Value {
	if v.ref.IsValid() && v.ref.Kind() == reflect.Pointer {
		if pv, ok := v.ref.Interface().(*Value); ok {
			return *pv
		}
	}
	return v
}

// finalizeReturns copies the nret result values from a function's fixed
// named-return slots (mem[ofp+0..nret-1]) into the caller's return area at
// newBase, dereferencing cells. Results are registered right-to-left, so
// result i is at slot nret-i (mem[ofp+nret-1-i]). A temp avoids source/dest
// overlap; the stack array covers the common small-nret case allocation-free.
func finalizeReturns(mem []Value, ofp, newBase, nret int) {
	if nret == 0 {
		return
	}
	var tmp [8]Value
	var ret []Value
	if nret <= len(tmp) {
		ret = tmp[:nret]
	} else {
		ret = make([]Value, nret)
	}
	for i := range nret {
		ret[i] = derefCell(mem[ofp+nret-1-i])
	}
	copy(mem[newBase:newBase+nret], ret)
}

func (m *Machine) handleRecover(fp, sp int, mem []Value, deferRetAddr int) (int, []Value) {
	if m.panicking && retIPOf(mem[fp-2].num) == deferRetAddr {
		m.panicking = false
		pv := m.panicVal
		if pv.IsValid() && !pv.IsIface() {
			rv := pv.Reflect()
			// Unwrap an eface-boxed panic value: the ad-hoc Iface must carry the
			// concrete rtype, or Equal's dynamic-type gate rejects
			// `recover() == sentinel` (uuid/ulid Must tests).
			if rv.Kind() == reflect.Interface && !rv.IsNil() {
				rv = runtype.Exportable(rv.Elem())
				pv = FromReflect(rv)
			}
			if rv.IsValid() {
				rt := rv.Type()
				typ := &mtype.Type{Name: rt.Name(), Rtype: rt}
				pv = Value{ref: reflect.ValueOf(Iface{Typ: typ, Val: pv})}
			}
		}
		if sp+1 >= len(mem) {
			mem = growStack(mem, sp, 1)
		}
		sp++
		mem[sp] = pv
		m.panicVal = Value{}
		return sp, mem
	}
	if sp+1 >= len(mem) {
		mem = growStack(mem, sp, 1)
	}
	sp++
	mem[sp] = Value{}
	return sp, mem
}

func (m *Machine) recoverPanic(err *error) {
	if r := recover(); r != nil {
		if pe, ok := asPanicError(r); ok {
			*err = pe
			return
		}
		// A *reflect.ValueError is genuine crash (the VM read a corrupted Value),
		// but it is not a runtime.Error, so capture it explicitly.
		var ve *reflect.ValueError
		if e, ok := r.(error); ok && !errors.As(e, &ve) {
			if _, isRuntimeErr := r.(runtime.Error); !isRuntimeErr {
				*err = e
				return
			}
		}
		*err = m.capturePanic(r)
	}
}

func (m *Machine) posPrefix(pos Pos) string {
	if m.debugInfoFn == nil {
		return ""
	}
	if loc := m.debugInfoFn().PosToLine(pos); loc != "" {
		return loc + ": "
	}
	return ""
}

// goexitFuncPC is the code pointer of runtime.Goexit, used to intercept a
// direct interpreted call so the VM unwinds its own frame chain (running
// interpreted defers) instead of letting native Goexit kill the goroutine
// with the VM defers unran.
var goexitFuncPC = reflect.ValueOf(runtime.Goexit).Pointer()

// CallSpreadFlag is set in the B operand of Call to indicate a spread call
// (f(s...)), so the VM uses reflect.CallSlice instead of reflect.Call for
// native variadic functions.
const CallSpreadFlag int32 = 1 << 15

// nilFuncAddr is the resolved code address of a nil/unresolved func value.
// Real functions are never placed at code index 0 -- that slot holds the
// program-entry Jump emitted by the first Eval -- so a call target of 0 means
// the func value was nil (or, for the *Imm variants, a corrupt global slot).
// Calling it panics with Go's nil-func deref rather than jumping there, which
// would re-run the program/_testmain and recurse without bound.
const nilFuncAddr = 0

// DeferSpreadFlag marks that the call's final argument is a variadic slice, so
// native defers use reflect.CallSlice. Set in the DeferPush B operand alongside
// isX. Defer header layout: isX bits 0-1, spread bit 2, narg bits 3-62, started 63.
const DeferSpreadFlag = 4

// GoBuiltin is the B operand of a GoCall of a builtin function, whose opcode is
// on top of its arguments.
const GoBuiltin = 2

// DeferSlackShift is the position in the DeferPush B operand, above the flags, of
// the expression slack of the function (as in Grow), which has to be left on the
// stack after the record, as a loop can push any number of them.
const DeferSlackShift = 3

// IfaceCallDetachBit in an IfaceCall's B operand (set by the compiler for
// defer/go) makes the native path capture the receiver by value, not alias its
// slot. Low bits stay the recvTypeHint.
const IfaceCallDetachBit = 1 << 30

func growStack(mem []Value, sp, need int) []Value {
	n := max(len(mem)*2, sp+1+need+256)
	newMem := make([]Value, n)
	copy(newMem, mem[:sp+1])
	return newMem
}

// Run runs a program.
func (m *Machine) Run() (err error) {
	if countRuns {
		runDepth.Add(1)
		defer runDepth.Add(-1)
	}
	// Outermost defer (runs last in LIFO order): catches raw Go panics that
	// escape the VM loop (e.g. reflect.Convert) and wraps them with mvm
	// source context. Declared before the state-restore defer below so the
	// state-restore runs first and m.mem/m.ip/m.fp hold panic-time values
	// when capturePanic reads them.
	defer m.recoverPanic(&err)
	prev := SetActiveMachine(m)
	defer SetActiveMachine(prev)

	// Isolate this Run's range iterators from an outer (re-entrant) Run's:
	// raise the floor, then on exit drop any this Run leaked and restore it.
	savedIterBase := m.iterBase
	runIterBase := len(m.iterStack)
	m.iterBase = runIterBase
	defer func() {
		m.iterStack = m.iterStack[:runIterBase]
		m.iterBase = savedIterBase
	}()

	// Append sentinel instructions so negative-IP handlers become normal opcodes.
	// Save baseCodeLen too: a re-entrant Run (CallFunc from a native callback)
	// overwrites it, and panicAddr() reads it freshly, so leaving the inner value
	// would point stageUnwind at a sentinel that the code trim below removed.
	// A pooledCode machine (trampBase != 0) has the sentinels baked in at
	// trampBase and must not append: its code is shared read-only.
	savedBaseCodeLen := m.baseCodeLen
	wasRunning := m.running
	m.running = true
	sentBase := m.trampBase
	sentAppended := false
	if sentBase == 0 {
		sentBase = len(m.code)
		m.code = append(m.code, Instruction{Op: DeferRet}, Instruction{Op: PanicUnwind}, Instruction{Op: Exit})
		sentAppended = true
	}
	m.baseCodeLen = sentBase
	deferRetAddr := sentBase
	panicAddr := m.panicAddr()
	deferRetBits := word(deferRetAddr)

	// Hoist trace flags into a register-resident local so the hot-loop check
	// is a single compare-against-zero on a register. Toggles via
	// SetTracing/SetTraceOps don't take effect until the next Run() entry.
	traceFlags := m.traceFlags

	m.goexited = false
	inLoop := false
	defer func() {
		// Native code called runtime.Goexit, as t.FailNow and t.SkipNow do: it goes
		// on after this has run the interpreted defers.
		if inLoop && !m.goPanicking {
			m.unwindGoexit(traceFlags, panicAddr, deferRetAddr, deferRetBits)
		}
		m.goPanicking = false
		if sentAppended {
			m.code = m.code[:sentBase]
		}
		m.baseCodeLen = savedBaseCodeLen
		m.running = wasRunning
	}()

	// Re-enter the dispatch loop each time it converts a catchable runtime
	// panic from an interpreted opcode into an mvm panic (done=false: m.ip
	// was staged at the unwind sentinel, so defers and recover() run).
	for {
		inLoop = true
		done, lerr := m.runLoop(traceFlags, panicAddr, deferRetAddr, deferRetBits)
		inLoop = false
		if done {
			return lerr
		}
	}
}

// unwindGoexit runs the defers of all interpreted frames of this run, when its
// goroutine exits by a runtime.Goexit in native code.
func (m *Machine) unwindGoexit(traceFlags uint8, panicAddr, deferRetAddr int, deferRetBits word) {
	inLoop := true
	defer func() {
		if inLoop && !m.goPanicking {
			// A defer has called it again.
			m.unwindGoexit(traceFlags, panicAddr, deferRetAddr, deferRetBits)
		}
	}()
	m.goexiting, m.panicking = true, false
	m.ip = panicAddr
	for {
		done, err := m.runLoop(traceFlags, panicAddr, deferRetAddr, deferRetBits)
		if done {
			inLoop = false
			m.goexited = false
			if err != nil {
				panic(m.reentrantRunErr(err))
			}
			return
		}
	}
}

// exitIfGoexited goes on with a runtime.Goexit of interpreted code that native
// code has called, in the native frames.
func (m *Machine) exitIfGoexited() {
	if m.goexited {
		m.goexited = false
		runtime.Goexit()
	}
}

// runtime.errorString/plainError are unexported; trigger the real panics to reuse them.
// MkSlice/MkChan go through reflect, whose panics differ, so recover() needs the swap.
var (
	makeSliceLenPanic = capturedPanic(func() { n := -1; _ = make([]byte, n) })
	makeSliceCapPanic = capturedPanic(func() { n, c := 2, 1; _ = make([]byte, n, c) })
	makeChanSizePanic = capturedPanic(func() { n := -1; _ = make(chan int, n) })
)

func capturedPanic(f func()) (out any) {
	defer func() { out = recover() }()
	f()
	return nil
}

// "allocation size out of range" can't tell huge len from huge cap; report len.
func makeAllocPanicValue(r any) (any, bool) {
	var s string
	switch v := r.(type) {
	case string:
		s = v
	case runtime.Error:
		s = v.Error()
	default:
		return nil, false
	}
	switch {
	case strings.Contains(s, "reflect.MakeSlice: negative len"),
		strings.Contains(s, "allocation size out of range"):
		return makeSliceLenPanic, true
	case strings.Contains(s, "reflect.MakeSlice: len > cap"):
		return makeSliceCapPanic, true
	case strings.Contains(s, "reflect.MakeChan: negative buffer size"),
		strings.Contains(s, "makechan: size out of range"):
		return makeChanSizePanic, true
	}
	return nil, false
}

// opPanicCatchable reports whether a Go panic raised by an interpreted opcode
// (not a native call) is a user-level runtime panic that Go programs can
// recover: index/slice bounds, divide by zero, make-size overflow, and reflect's
// equivalents for container ops. VM-internal faults (reflect.ValueError, nil
// derefs inside VM code) stay uncatchable so they surface as crashes.
func opPanicCatchable(r any) bool {
	if _, ok := makeAllocPanicValue(r); ok {
		return true
	}
	switch v := r.(type) {
	case string:
		// Index ops panic "reflect: ... out of range"; Slice/Slice3 panic
		// "reflect.Value.Slice: slice index out of bounds" (a different prefix).
		return (strings.HasPrefix(v, "reflect:") || strings.HasPrefix(v, "reflect.Value.Slice")) &&
			(strings.Contains(v, "out of range") || strings.Contains(v, "out of bounds") || strings.Contains(v, "slice bounds"))
	case runtime.Error:
		s := v.Error()
		return strings.Contains(s, "index out of range") ||
			strings.Contains(s, "slice bounds out of range") ||
			strings.Contains(s, "divide by zero")
	}
	return false
}

// opRuntimeError is the recovered value for a reflect-raised opcode panic,
// shaped like gc's runtime.Error ("runtime error: ..." message).
type opRuntimeError string

func (e opRuntimeError) Error() string { return "runtime error: " + string(e) }
func (e opRuntimeError) RuntimeError() {}

// normalizeOpPanic maps a reflect string panic (index ops' "reflect: slice
// index out of range" or Slice's "reflect.Value.Slice: ... out of bounds") to
// gc's runtime.Error shape; genuine runtime.Error values (e.g. divide by zero)
// pass through unchanged.
func normalizeOpPanic(r any) any {
	if v, ok := makeAllocPanicValue(r); ok {
		return v
	}
	s, ok := r.(string)
	if !ok {
		return r
	}
	if strings.Contains(s, "slice bounds") || strings.Contains(s, "out of bounds") {
		return opRuntimeError("slice bounds out of range")
	}
	return opRuntimeError("index out of range")
}

// runLoop executes the dispatch loop until program exit or an unrecovered
// panic (done=true). A catchable Go runtime panic from an interpreted op is
// converted into an mvm panic at the faulting instruction (done=false), so an
// interpreted recover() catches it like a native-call panic (see invokeNative).
func (m *Machine) runLoop(traceFlags uint8, panicAddr, deferRetAddr int, deferRetBits word) (done bool, err error) {
	mem, ip, fp := m.mem, m.ip, m.fp
	sp := len(mem) - 1
	// Extend mem to full capacity so all writes up to cap are in bounds.
	mem = mem[:cap(mem)]
	var safepointCtr uint // throttles the interrupt poll on the call opcodes

	defer func() {
		m.mem, m.ip, m.fp = mem[:sp+1], ip, fp
		if r := recover(); r != nil {
			if !opPanicCatchable(r) {
				m.goPanicking = true
				panic(r)
			}
			m.panicking = true
			m.panicVal = FromReflect(reflect.ValueOf(normalizeOpPanic(r)))
			m.ip = m.stageUnwindAt(ip, fp, mem)
		}
	}()

	for {
		c := &m.code[ip] // current instruction (pointer avoids 16-byte struct copy per iter)
		if traceFlags != 0 {
			if traceFlags&traceFlagLine != 0 {
				m.traceStep(c.Pos, fp, mem)
			}
			if traceFlags&traceFlagOp != 0 {
				m.traceOp(ip, fp, c, mem, sp)
			}
		}
		switch c.Op {
		case SetLocal:
			if dst, src := &mem[fp-1+int(c.A)], mem[sp]; !assignSlotNum(dst, src) {
				m.assignSlot(dst, src)
			}
			sp--
		case SetGlobal:
			if dst, src := &m.globals[int(c.A)], mem[sp]; !assignSlotNum(dst, src) {
				m.assignSlot(dst, src)
			}
			sp--
		case Call:
			// Safepoint for a state dump or an interrupt: covers recursion
			// that never hits a back-edge.
			if attention.Load() != 0 && m.attend(ip, fp, mem) {
				ip = m.stageUnwind(ip, fp, mem)
				continue
			}
			// Interrupt poll, gated so mvm run (no hook) pays only a predicted
			// branch; off the loop back-edge so pure compute loops are unaffected.
			if safepointHook != nil {
				safepointCtr = m.callSafepoint(ip, fp, mem, safepointCtr)
			}
			narg := int(c.A)
			fval := mem[sp-narg]
			switch fval.ref.Kind() {
			case reflect.Func:
				// Inline fast path: only call resolveFuncField for addressable Func fields.
				if fval.ref.CanAddr() {
					fval = m.resolveFuncField(fval)
				} else if mf, ok := m.recoverWrappedFunc(fval.ref); ok {
					// A wrapped mvm func read from a non-addressable slot (map/iface):
					// dispatch interpreted so a synth-interface return is not boxed.
					fval = mf
				}
			case reflect.Struct:
				// Calling directly a an MvmFunc box dispatches its interpreted func.
				if pf, ok := asMvmFunc(fval.ref); ok {
					fval = pf.Val
				}
			case reflect.Interface:
				// A wrapped mvm func boxed in an interface-typed slot (e.g. a func
				// variable read from a map): unwrap and recover so the call runs
				// interpreted rather than via reflect.Call.
				if e := fval.ref; !e.IsNil() {
					el := e.Elem()
					if pf, ok := asMvmFunc(el); ok {
						fval = pf.Val
					} else if m.funcFields != nil && m.funcFields.hasWrappers.Load() {
						if mf, ok := m.recoverWrappedFunc(el); ok {
							fval = mf
						}
					}
				}
			}
			fval.ref = runtype.Exportable(fval.ref)
			prevHeap := m.heap
			var nip int
			// fval.ref may be non-addressable AND read-only (method value
			// taken off an unexported struct field, which make .Interface() panics).
			canCallInterface := fval.ref.IsValid() && fval.ref.CanInterface()
			var clo Closure
			var mframe *methodFrame
			var isClosure, isInt bool
			var iv int
			if canCallInterface {
				switch v := fval.ref.Interface().(type) {
				case *methodFrame:
					mframe = v
				case Closure:
					clo, isClosure = v, true
				case int:
					iv, isInt = v, true
				}
			}
			// Cannot use switch here: the final else branch contains a `break`
			// that must exit the outer Op switch (native func call returns
			// values directly without setting up a call frame).
			if isNum(fval.ref.Kind()) { //nolint:gocritic
				// Plain int code address stored inline in num.
				nip = int(fval.num)
				m.heap = nil
			} else if mframe != nil {
				nip = mframe.code
				m.heap = mframe.slot[:]
			} else if isClosure {
				nip = clo.Code
				m.heap = clo.Heap
			} else if isInt {
				// Function variable slot holds a plain code address boxed as interface{}.
				nip = iv
				m.heap = nil
			} else {
				var ctl int
				m.tierMem, m.tierIP, m.tierSP, m.tierNarg = mem, ip, sp, narg
				nip, ctl = m.callIndirect(c, fval, fp)
				mem, ip, sp, narg = m.tierMem, m.tierIP, m.tierSP, m.tierNarg
				if ctl == callContinue {
					continue
				}
				if ctl == callDone {
					break
				}
			}
			if nip == nilFuncAddr {
				m.raiseNilDeref()
				ip = m.stageUnwind(ip, fp, mem)
				continue
			}
			nret := int(c.B &^ CallSpreadFlag)
			fpVal := fpWord(fp, false)
			if prevHeap != nil {
				m.heapFrames = append(m.heapFrames, prevHeap)
				fpVal = fpWord(fp, true)
			}
			// Inline the callee's leading Grow (when present); see CallImm.
			var locals, slack int
			if g := m.code[nip]; g.Op == Grow {
				locals, slack = int(g.A), int(g.B)
				nip++
			}
			if sp+3+locals+slack >= len(mem) {
				mem = growStack(mem, sp, 3+locals+slack)
			}
			mem[sp+1] = Value{}
			mem[sp+2] = Value{num: packRetIP(ip+1, nret, narg+4)}
			mem[sp+3] = Value{num: fpVal}
			sp += 3 // deferHead, retIP+info, prevFP+heapFlag
			fp = sp + 1
			for i := 1; i <= locals; i++ {
				mem[sp+i] = Value{}
			}
			sp += locals
			if narg > 0 {
				detachByValueArgs(mem[fp-narg-3 : fp-3])
			}
			ip = nip
			continue
		case CallImm:
			if attention.Load() != 0 && m.attend(ip, fp, mem) {
				ip = m.stageUnwind(ip, fp, mem)
				continue
			}
			if safepointHook != nil {
				safepointCtr = m.callSafepoint(ip, fp, mem, safepointCtr)
			}
			narg := int(c.B) >> 16
			nret := int(c.B) & 0xFFFF
			fpVal := fpWord(fp, false)
			if m.heap != nil {
				// preserve caller closure context
				m.heapFrames = append(m.heapFrames, m.heap)
				fpVal = fpWord(fp, true)
				m.heap = nil
			}
			nip := int(m.globals[int(c.A)].num)
			if nip == nilFuncAddr { // defense in depth: nil/corrupt global slot
				m.raiseNilDeref()
				ip = m.stageUnwind(ip, fp, mem)
				continue
			}
			// Inline the callee's leading Grow (when present) to save one
			// dispatch per call and combine its bounds check with our own.
			var locals, slack int
			if g := m.code[nip]; g.Op == Grow {
				locals, slack = int(g.A), int(g.B)
				nip++
			}
			if sp+3+locals+slack >= len(mem) {
				mem = growStack(mem, sp, 3+locals+slack)
			}
			mem[sp+1] = Value{} // clear deferHead slot
			mem[sp+2] = Value{num: packRetIP(ip+1, nret, narg+3)}
			mem[sp+3] = Value{num: fpVal}
			sp += 3
			fp = sp + 1
			for i := 1; i <= locals; i++ {
				mem[sp+i] = Value{}
			}
			sp += locals
			if narg > 0 {
				detachByValueArgs(mem[fp-narg-3 : fp-3])
			}
			ip = nip
			continue
		case CallImmFast:
			// Fast-path CallImm: emitted when no callee param has reflect Kind
			// Struct or Array, so detachByValueArgs would be a no-op.
			if attention.Load() != 0 && m.attend(ip, fp, mem) {
				ip = m.stageUnwind(ip, fp, mem)
				continue
			}
			if safepointHook != nil {
				safepointCtr = m.callSafepoint(ip, fp, mem, safepointCtr)
			}
			narg := int(c.B) >> 16
			nret := int(c.B) & 0xFFFF
			fpVal := fpWord(fp, false)
			if m.heap != nil {
				m.heapFrames = append(m.heapFrames, m.heap)
				fpVal = fpWord(fp, true)
				m.heap = nil
			}
			nip := int(m.globals[int(c.A)].num)
			if nip == nilFuncAddr { // defense in depth: nil/corrupt global slot
				m.raiseNilDeref()
				ip = m.stageUnwind(ip, fp, mem)
				continue
			}
			var locals, slack int
			if g := m.code[nip]; g.Op == Grow {
				locals, slack = int(g.A), int(g.B)
				nip++
			}
			if sp+3+locals+slack >= len(mem) {
				mem = growStack(mem, sp, 3+locals+slack)
			}
			mem[sp+1] = Value{}
			mem[sp+2] = Value{num: packRetIP(ip+1, nret, narg+3)}
			mem[sp+3] = Value{num: fpVal}
			sp += 3
			fp = sp + 1
			for i := 1; i <= locals; i++ {
				mem[sp+i] = Value{}
			}
			sp += locals
			ip = nip
			continue
		case GetLocal:
			sp++
			mem[sp] = mem[int(c.A)+fp-1]
		case GetLocal2:
			mem[sp+1] = mem[int(c.A)+fp-1]
			mem[sp+2] = mem[int(c.B)+fp-1]
			sp += 2
		case GetLocalAddIntImm:
			sp++
			v := mem[int(c.A)+fp-1]
			v.num = word(int(v.num) + int(c.B))
			v.ref = zint
			mem[sp] = v
		case GetLocalSubIntImm:
			sp++
			v := mem[int(c.A)+fp-1]
			v.num = word(int(v.num) - int(c.B))
			v.ref = zint
			mem[sp] = v
		case GetLocalMulIntImm:
			sp++
			v := mem[int(c.A)+fp-1]
			v.num = word(int(v.num) * int(c.B))
			v.ref = zint
			mem[sp] = v
		case GetLocalLowerIntImm:
			sp++
			mem[sp] = boolVal(int(mem[int(c.A)+fp-1].num) < int(c.B))
		case GetLocalGreaterIntImm:
			sp++
			mem[sp] = boolVal(int(mem[int(c.A)+fp-1].num) > int(c.B))
		case GetLocalReturn:
			sp++
			mem[sp] = mem[int(c.A)+fp-1]
			retIPInfo := mem[fp-2].num
			frameBase := retFrameBase(retIPInfo)
			ip = retIPOf(retIPInfo)
			ofp := fp
			if m.hasIterFrames(ofp) {
				m.dropIterFrames(ofp) // early return out of a range loop skips Stop
			}
			fpVal := mem[fp-1].num
			if fpHeapSaved(fpVal) {
				fp = fpOf(fpVal)
				top := len(m.heapFrames) - 1
				m.heap = m.heapFrames[top]
				m.heapFrames[top] = nil // clear for GC
				m.heapFrames = m.heapFrames[:top]
			} else {
				fp = int(fpVal)
				m.heap = nil
			}
			newBase := ofp - frameBase
			nret := retNret(retIPInfo)
			switch nret {
			case 0:
			case 1:
				mem[newBase] = mem[sp]
			default:
				copy(mem[newBase:], mem[sp-nret+1:sp+1])
			}
			sp = newBase + nret - 1
			continue
		case LowerIntImmJumpFalse:
			sp--
			if int(mem[sp+1].num) >= int(c.B) {
				ip += int(c.A)
				continue
			}
		case LowerIntImmJumpTrue:
			sp--
			if int(mem[sp+1].num) < int(c.B) {
				ip += int(c.A)
				continue
			}
		case GetLocalLowerIntImmJumpFalse:
			if int(mem[int(int16(c.A))+fp-1].num) >= int(c.B) {
				ip += int(c.A >> 16)
				continue
			}
		case GetLocalLowerIntImmJumpTrue:
			if int(mem[int(int16(c.A))+fp-1].num) < int(c.B) {
				ip += int(c.A >> 16)
				continue
			}
		case AddLocalLocal:
			slot := &mem[int(c.A)+fp-1]
			n := word(int(slot.num) + int(mem[int(c.B)+fp-1].num))
			slot.num = n
			if isNum(slot.ref.Kind()) && slot.ref.CanSet() {
				setNumReflect(slot.ref, n)
			}
		case SubLocalLocal:
			slot := &mem[int(c.A)+fp-1]
			n := word(int(slot.num) - int(mem[int(c.B)+fp-1].num))
			slot.num = n
			if isNum(slot.ref.Kind()) && slot.ref.CanSet() {
				setNumReflect(slot.ref, n)
			}
		case AddLocalIntImm:
			slot := &mem[int(c.A)+fp-1]
			n := word(int(slot.num) + int(c.B))
			slot.num = n
			if isNum(slot.ref.Kind()) && slot.ref.CanSet() {
				setNumReflect(slot.ref, n)
			}
		case SubLocalIntImm:
			slot := &mem[int(c.A)+fp-1]
			n := word(int(slot.num) - int(c.B))
			slot.num = n
			if isNum(slot.ref.Kind()) && slot.ref.CanSet() {
				setNumReflect(slot.ref, n)
			}
		case GetGlobal:
			// Global slots written via SetS update ref through a shared pointer without
			// updating num in the original slot; sync num from ref before copying.
			v := m.globals[int(c.A)]
			if isNum(v.ref.Kind()) && v.ref.CanAddr() {
				v.num = numBits(v.ref)
			}
			if sp+1 >= len(mem) {
				mem = growStack(mem, sp, 1)
			}
			sp++
			mem[sp] = v
		case New:
			typ := m.globals[int(c.B)].ref.Type()
			if isNum(typ.Kind()) {
				// Non-addressable backing: slot.num is authoritative; slot.ref
				// is a typed zero used only for Kind/Type. AddrLocal promotes
				// to addressable on demand (vm.go:1164). Lets the in-place
				// super-instructions skip setNumReflect when the local is not
				// address-taken (the common case).
				mem[int(c.A)+fp-1] = Value{ref: reflect.Zero(typ)}
			} else {
				mem[int(c.A)+fp-1] = NewValue(typ)
			}
		case Equal:
			mem[sp-1] = boolVal(mem[sp-1].Equal(mem[sp]))
			sp--
		case Convert:
			if !m.execConvertNum(c, mem, sp) {
				m.execConvert(c, mem, sp)
			}

		case Fnew:
			if sp+1 >= len(mem) {
				mem = growStack(mem, sp, 1)
			}
			sp++
			mem[sp] = NewValue(m.globals[int(c.A)].ref.Type(), int(c.B))
		case Field:
			rv := reflect.Indirect(mem[sp].ref)
			if !rv.IsValid() {
				// A nil pointer here is a nil-receiver field access like x.v.
				// Raise a recoverable nil deref, not a raw reflect panic.
				m.raiseNilDeref()
				ip = m.stageUnwind(ip, fp, mem)
				continue
			}
			fv := forceSettable(fieldByAB(rv, int(c.A), int(c.B)))
			// Strip the read-only flag from an unexported field read off a
			// non-addressable struct (e.g. a map index) so a later .Interface() won't panic.
			if !fv.CanInterface() {
				fv = runtype.Exportable(fv)
			}
			if isNum(fv.Kind()) {
				// Preserve addressable ref for write-through on struct field mutations.
				mem[sp] = Value{num: numBits(fv), ref: fv}
			} else {
				mem[sp] = Value{ref: fv}
			}
		case FieldSet:
			if fv, val := forceSettable(fieldByAB(mem[sp-1].ref, int(c.A), int(c.B))), mem[sp]; !setFieldNum(fv, val) {
				m.setFuncField(fv, val)
			}
			sp--
		case FieldFset:
			if fv, val := forceSettable(mem[sp-2].ref.Field(int(mem[sp-1].num))), mem[sp]; !setFieldNum(fv, val) {
				m.setFuncField(fv, val)
			}
			sp -= 2
		case FieldRefSet:
			if fv, val := forceSettable(mem[sp-1].ref), mem[sp]; !setFieldNum(fv, val) {
				m.setFuncField(fv, val)
			}
			sp -= 2
		case Jump:
			// Safepoint at loop back-edges (backward jumps), for a state dump or
			// an interrupt, so that a loop without calls can be interrupted: a
			// single load of attention, avoiding a per-instruction poll. The
			// hook of the OS interrupts lives on the call opcodes.
			if c.A < 0 && attention.Load() != 0 && m.attend(ip, fp, mem) {
				ip = m.stageUnwind(ip, fp, mem)
				continue
			}
			ip += int(c.A)
			continue
		case JumpTrue:
			cond := mem[sp].num != 0
			sp--
			if cond {
				ip += int(c.A)
				continue
			}
		case JumpFalse:
			cond := mem[sp].num != 0
			sp--
			if !cond {
				ip += int(c.A)
				continue
			}
		case Len:
			if sp+1 >= len(mem) {
				mem = growStack(mem, sp, 1)
			}
			sp++
			// An invalid value represents a zero/nil slice/map/chan/string; Go's
			// len of those is 0, so avoid reflect.Value.Len's zero-Value panic.
			if src := mem[sp-1-int(c.A)].ref; src.IsValid() {
				mem[sp] = ValueOf(src.Len())
			} else {
				mem[sp] = ValueOf(0)
			}
		case NextLocal:
			if e := &m.iterStack[len(m.iterStack)-1]; e.indexed {
				k, ok := e.nextIndexed()
				if !ok {
					ip += int(c.A)
					continue
				}
				assignSlotNum(&mem[fp-1+int(c.B)], k)
				break
			}
			if k, ok := m.iterStack[len(m.iterStack)-1].next.ref.Interface().(func() (reflect.Value, bool))(); ok {
				if dst, src := &mem[fp-1+int(c.B)], FromReflect(k); !assignSlotNum(dst, src) {
					m.assignSlot(dst, src)
				}
			} else {
				ip += int(c.A)
				continue
			}
		case Next0:
			if e := &m.iterStack[len(m.iterStack)-1]; e.indexed {
				if _, ok := e.nextIndexed(); !ok {
					ip += int(c.A)
					continue
				}
				break
			}
			if _, ok := m.iterStack[len(m.iterStack)-1].next.ref.Interface().(func() (reflect.Value, bool))(); !ok {
				ip += int(c.A)
				continue
			}
		case Next2Local:
			if e := &m.iterStack[len(m.iterStack)-1]; e.indexed {
				i := e.i
				k, ok := e.nextIndexed()
				if !ok {
					ip += int(c.A)
					continue
				}
				kAddr, vAddr := int(int16(c.B)), int(int16(c.B>>16))
				assignSlotNum(&mem[fp-1+kAddr], k)
				if dst, src := &mem[fp-1+vAddr], FromReflect(e.seq.Index(i)); !assignSlotNum(dst, src) {
					m.assignSlot(dst, src)
				}
				break
			}
			if k, v, ok := m.iterStack[len(m.iterStack)-1].next.ref.Interface().(func() (reflect.Value, reflect.Value, bool))(); ok {
				kAddr, vAddr := int(int16(c.B)), int(int16(c.B>>16))
				if dst, src := &mem[fp-1+kAddr], FromReflect(k); !assignSlotNum(dst, src) {
					m.assignSlot(dst, src)
				}
				if dst, src := &mem[fp-1+vAddr], FromReflect(v); !assignSlotNum(dst, src) {
					m.assignSlot(dst, src)
				}
			} else {
				ip += int(c.A)
				continue
			}
		case Not:
			if mem[sp].num != 0 {
				mem[sp].num = 0
			} else {
				mem[sp].num = 1
			}
			mem[sp].ref = zbool
		case Pop:
			sp -= int(c.A)
		case Push:
			if sp+1 >= len(mem) {
				mem = growStack(mem, sp, 1)
			}
			sp++
			mem[sp] = Value{num: word(int(c.A)), ref: zint}
		case Grow:
			a := int(c.A)
			if n := a + int(c.B); sp+n >= len(mem) {
				mem = growStack(mem, sp, n)
			}
			// Zero local-variable slots so named returns and other implicitly
			// declared locals don't retain values from a previous invocation
			// that reused this region of the stack.
			for i := 1; i <= a; i++ {
				mem[sp+i] = Value{}
			}
			sp += a
		case Return:
			// Read nret and frameBase from the packed retIP slot.
			retIPInfo := mem[fp-2].num
			nret := retNret(retIPInfo)
			frameBase := retFrameBase(retIPInfo)
			// If there are pending defers in this frame, dispatch the top one (LIFO).
			dh := int(mem[fp-3].num)
			if dh != 0 {
				packed := mem[dh-2].num
				narg := deferNarg(packed)
				isX := deferIsX(packed)
				prevHead := int(mem[dh-1].num)
				funcVal := mem[dh-narg-3]
				retBase := dh - narg - 3
				// Defer site, seeded by deferPush; read before the VM branch overwrites it.
				deferIP := int(int32(mem[dh].num))
				if isX == 2 {
					if Op(funcVal.num) == Panic {
						// defer panic(arg): begin panicking, drop the pending return
						// values, then unwind the remaining defers of this frame.
						m.panicVal = m.effectivePanicVal(mem[dh-narg-2])
						m.panicking = true
						mem[fp-3].num = word(prevHead)
						clear(mem[retBase : sp+1])
						sp = retBase - 1
						ip = m.stageUnwind(ip, fp, mem)
						continue
					}
					m.execBuiltinDeferred(Op(funcVal.num), dh-narg-2, narg, mem)
					// Move the return values down past the defer record, as deferRet
					// does for VM defers; otherwise the func/arg slots of the record
					// are read as the return values (e.g. `defer close(ch)` would
					// return the ChanClose opcode number where a pointer is expected).
					copy(mem[retBase:retBase+nret], mem[dh+1:dh+1+nret])
					clear(mem[retBase+nret : sp+1])
					sp = retBase + nret - 1
					mem[fp-3].num = word(prevHead)
					continue
				}
				if isX == 1 {
					// Native function: call via reflect, discard results.
					rv := runtype.Exportable(unwrapIface(funcVal.ref))
					if rv.Kind() != reflect.Func || rv.IsNil() {
						// Nil deferred call panics; flag started so panicUnwind pops it.
						mem[dh-2].num = deferSetStarted(mem[dh-2].num)
						m.raiseNilDeref()
						ip = m.stageUnwindAt(deferIP, fp, mem)
						continue
					}
					rin := make([]reflect.Value, narg)
					for i := range rin {
						rin[i] = mem[dh-narg-2+i].Reflect()
					}
					coerceInterfaceArgs(rin, rv.Type(), deferSpread(packed))
					m.wrapFuncArgs(rin, mem[dh-narg-2:dh-2], rv.Type(), 0, deferSpread(packed))
					// Flag started so a panic inside isn't re-run by panicUnwind.
					// invokeNative makes the panic catchable by an enclosing
					// recover() (Go semantics) instead of escaping the VM raw.
					mem[dh-2].num = deferSetStarted(mem[dh-2].num)
					m.mem, m.fp, m.ip = mem, fp, deferIP+1
					if _, panicked := m.invokeNative(nil, reflect.Value{}, rv, rin, deferSpread(packed)); panicked {
						ip = m.stageUnwindAt(deferIP, fp, mem)
						continue
					}
					// Move return values (at dh+1..dh+nret) down over the defer entry.
					for i := range nret {
						mem[retBase+i] = mem[dh+1+i]
					}
					clear(mem[retBase+nret : sp+1])
					sp = retBase + nret - 1
					mem[fp-3].num = word(prevHead)
					continue // re-check for more defers
				}
				// VM function: pack ip and nret into the returnIP slot, then call.
				mem[dh].num = packDeferRet(ip, nret)
				mem[dh-2].num = deferSetStarted(mem[dh-2].num)
				prevHeap := m.heap
				nip := m.resolveIPAndHeap(funcVal)
				if nip == nilFuncAddr {
					// Nil deferred call panics; the entry stays on the chain (flagged
					// started above) for panicUnwind's started guard to pop.
					m.raiseNilDeref()
					ip = m.stageUnwindAt(deferIP, fp, mem)
					continue
				}
				// Push func+args copy and 3-slot call frame (retIP, prevFP, deferHead=0).
				base := sp
				if sp+1 >= len(mem) {
					mem = growStack(mem, sp, 1)
				}
				sp++
				mem[sp] = funcVal
				{
					n := (dh - 2) - (dh - narg - 2)
					if sp+n >= len(mem) {
						mem = growStack(mem, sp, n)
					}
					copy(mem[sp+1:], mem[dh-narg-2:dh-2])
					sp += n
				}
				defFPVal := fpWord(fp, false)
				if prevHeap != nil {
					m.heapFrames = append(m.heapFrames, prevHeap)
					defFPVal = fpWord(fp, true)
				}
				if sp+3 >= len(mem) {
					mem = growStack(mem, sp, 3)
				}
				mem[sp+1] = Value{}
				mem[sp+2] = Value{num: deferRetBits}
				mem[sp+3] = Value{num: defFPVal}
				sp += 3
				fp = base + 1 + narg + 3 + 1
				ip = nip
				continue
			}
			// No pending defers: normal frame teardown.
			ip = retIPOf(retIPInfo)
			ofp := fp
			if m.hasIterFrames(ofp) {
				m.dropIterFrames(ofp) // early return out of a range loop skips Stop
			}
			fpVal := mem[fp-1].num
			if fpHeapSaved(fpVal) {
				fp = fpOf(fpVal)
				top := len(m.heapFrames) - 1
				m.heap = m.heapFrames[top]
				m.heapFrames[top] = nil // clear for GC
				m.heapFrames = m.heapFrames[:top]
			} else {
				fp = int(fpVal)
				m.heap = nil
			}
			newBase := ofp - frameBase
			if retHasFlag(retIPInfo, namedRetFlag) {
				// Captured named returns: finalize results from the fixed
				// named-return slots (mem[ofp+0..nret-1]) AFTER defers, so a
				// deferred closure's write to a named return is reflected.
				finalizeReturns(mem, ofp, newBase, nret)
			} else {
				// Fast path: results are the pushed values at the stack top.
				// Inline copy for common small nret to avoid runtime.typedslicecopy.
				switch nret {
				case 0:
					// nothing to copy
				case 1:
					mem[newBase] = mem[sp]
				default:
					copy(mem[newBase:], mem[sp-nret+1:sp+1])
				}
			}
			sp = newBase + nret - 1
			continue
		case HeapAlloc:
			cell := new(Value)
			*cell = mem[sp] // initialise cell with top-of-stack value
			if k := cell.ref.Kind(); isNum(k) {
				rv := reflect.New(cell.ref.Type()).Elem()
				setNumReflect(rv, cell.num)
				cell.ref = rv
			} else if cell.ref.CanAddr() {
				rv := reflect.New(cell.ref.Type()).Elem()
				rv.Set(cell.ref)
				cell.ref = rv
			} else {
				// A non-addressable reference value still needs its own addressable cell storage,
				// or a later write through &cell is lost vs a CellGet read. A non-addressable
				// struct/array (e.g. a map-index result bound as a value receiver) likewise needs
				// addressable storage so the method body can write its fields.
				switch cell.ref.Kind() {
				case reflect.Slice, reflect.Map, reflect.Chan, reflect.Pointer,
					reflect.Struct, reflect.Array:
					rv := reflect.New(cell.ref.Type()).Elem()
					rv.Set(runtype.Exportable(cell.ref))
					cell.ref = rv
				}
			}
			mem[sp] = ValueOf(cell) // replace value with cell pointer
		case HeapGet:
			if sp+1 >= len(mem) {
				mem = growStack(mem, sp, 1)
			}
			sp++
			v := *m.heap[int(c.A)]
			if isNum(v.ref.Kind()) && v.ref.CanAddr() {
				v.num = numBits(v.ref)
				v.ref = reflect.Zero(v.ref.Type()) // detach; see CellGet
			}
			mem[sp] = v
		case HeapSet:
			setCell(m.heap[int(c.A)], mem[sp])
			sp--
		case MkClosure:
			n := int(c.A)
			codeAddr := int(mem[sp-n].num)
			heap := make([]*Value, n)
			for i := range n {
				heap[i] = mem[sp-n+1+i].ref.Interface().(*Value)
			}
			clo := ValueOf(Closure{Code: codeAddr, Heap: heap})
			clear(mem[sp-n : sp+1]) // clear code addr + cell ptr slots
			sp -= n
			mem[sp] = clo
		case Index:
			idx := int(mem[sp].num)
			ref := reflect.Indirect(mem[sp-1].ref)
			if ref.Kind() == reflect.String {
				mem[sp-1] = Value{num: word(ref.String()[idx]), ref: zuint8}
			} else {
				mem[sp-1] = FromReflect(ref.Index(idx))
			}
			sp--
		case IndexSet:
			idx := int(mem[sp-1].num)
			slot := reflect.Indirect(mem[sp-2].ref).Index(idx)
			if fv, val := slot, mem[sp]; !setFieldNum(fv, val) {
				m.setFuncField(fv, val)
			}
			sp -= 2
		case AddInt:
			mem[sp-1].num = addInt(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zint
			sp--
		case AddFloat64:
			mem[sp-1].num = addfFloat64(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zfloat64
			sp--

		// Per-type Sub.
		case SubInt:
			mem[sp-1].num = subInt(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zint
			sp--
		case SubFloat64:
			mem[sp-1].num = subfFloat64(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zfloat64
			sp--

		// Per-type Mul.
		case MulInt:
			mem[sp-1].num = mulInt(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zint
			sp--
		case MulFloat64:
			mem[sp-1].num = mulfFloat64(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zfloat64
			sp--

		// Per-type Div.
		case DivInt:
			mem[sp-1].num = divInt(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zint
			sp--
		case DivFloat64:
			mem[sp-1].num = divfFloat64(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zfloat64
			sp--

		// Per-type Rem (integer only).
		case RemInt:
			mem[sp-1].num = remInt(mem[sp-1].num, mem[sp].num)
			mem[sp-1].ref = zint
			sp--
		case NegInt:
			mem[sp].num = negInt(mem[sp].num)
			mem[sp].ref = zint
		case GreaterInt, GreaterInt8, GreaterInt16, GreaterInt32, GreaterInt64:
			mem[sp-1] = boolVal(int64(mem[sp-1].num) > int64(mem[sp].num))
			sp--
		case GreaterFloat32, GreaterFloat64:
			mem[sp-1] = boolVal(wordFloat(mem[sp-1].num) > wordFloat(mem[sp].num))
			sp--

		// Per-type Lower.
		case LowerInt, LowerInt8, LowerInt16, LowerInt32, LowerInt64:
			mem[sp-1] = boolVal(int64(mem[sp-1].num) < int64(mem[sp].num))
			sp--
		case LowerFloat32, LowerFloat64:
			mem[sp-1] = boolVal(wordFloat(mem[sp-1].num) < wordFloat(mem[sp].num))
			sp--
		case AddIntImm:
			mem[sp].num = word(int(mem[sp].num) + int(c.A))
			mem[sp].ref = zint
		case SubIntImm:
			mem[sp].num = word(int(mem[sp].num) - int(c.A))
			mem[sp].ref = zint
		case MulIntImm:
			mem[sp].num = word(int(mem[sp].num) * int(c.A))
			mem[sp].ref = zint
		case GreaterIntImm:
			mem[sp] = boolVal(int(mem[sp].num) > int(c.A))
		case LowerIntImm:
			mem[sp] = boolVal(int(mem[sp].num) < int(c.A))
		// The other opcodes run in runWarm and runCold (see there). They are
		// listed rather than left to a default so the switch stays a jump table.
		case Addr, Deref, DerefSet, AddrLocal, AddrGlobal, EqualSet, IfaceWrap, IfaceCall, TypeAssert, TypeBranch, Next, Next2, Pull, Pull2, Slice, Slice3, Stop, BitAnd, BitOr, BitXor, BitAndNot, BitShl, BitShr, Swap, MkSlice, MkMap, Append, AppendSlice, CopySlice, DeleteMap, IndexAddr, MapIndex, MapIndexOk, MapSet, GreaterStr, LowerStr:
			m.tierMem, m.tierIP, m.tierFP, m.tierSP, m.tierSafepointCtr = mem, ip, fp, sp, safepointCtr
			ctl, cdone, cerr := m.runWarm(c, traceFlags, panicAddr, deferRetAddr, deferRetBits)
			mem, ip, fp, sp, safepointCtr = m.tierMem, m.tierIP, m.tierFP, m.tierSP, m.tierSafepointCtr
			if ctl == coldContinue {
				continue
			}
			if ctl == coldReturn {
				return cdone, cerr
			}
		case HealSentinels, Detach, GetLocalSync, GetLocalLowerUintImm, GetLocalGreaterUintImm, IndexSetBool, Get, Exit, FnewE, JumpSetTrue, JumpSetFalse, DeferPush, GoCall, GoCallImm, MkChan, ChanSend, ChanRecv, ChanClose, SelectExec, Print, Println, Complex, Real, Imag, AddComplex, SubComplex, MulComplex, DivComplex, NegComplex, Min, Max, WrapFunc, MkMethodExpr, Trap, Panic, Recover, MarkNamedRet, BitComp, Clz32, Clz64, Ctz32, Ctz64, Popcnt32, Popcnt64, Rotl32, Rotl64, Rotr32, Rotr64, AbsFloat32, AbsFloat64, SqrtFloat32, SqrtFloat64, CeilFloat32, CeilFloat64, FloorFloat32, FloorFloat64, TruncFloat32, TruncFloat64, NearestFloat32, NearestFloat64, MinFloat32, MinFloat64, MaxFloat32, MaxFloat64, CopysignFloat32, CopysignFloat64, CellGet, AddrCell, CellSet, AddrHeap, HeapPtr, Clear, Cap, PtrNew, SetS, AddStr, AddInt8, AddInt16, AddInt32, AddInt64, AddUint, AddUint8, AddUint16, AddUint32, AddUint64, AddFloat32, SubInt8, SubInt16, SubInt32, SubInt64, SubUint, SubUint8, SubUint16, SubUint32, SubUint64, SubFloat32, MulInt8, MulInt16, MulInt32, MulInt64, MulUint, MulUint8, MulUint16, MulUint32, MulUint64, MulFloat32, DivInt8, DivInt16, DivInt32, DivInt64, DivUint, DivUint8, DivUint16, DivUint32, DivUint64, DivFloat32, RemInt8, RemInt16, RemInt32, RemInt64, RemUint, RemUint8, RemUint16, RemUint32, RemUint64, NegInt8, NegInt16, NegInt32, NegInt64, NegUint, NegUint8, NegUint16, NegUint32, NegUint64, NegFloat32, NegFloat64, GreaterUint, GreaterUint8, GreaterUint16, GreaterUint32, GreaterUint64, LowerUint, LowerUint8, LowerUint16, LowerUint32, LowerUint64, GreaterEqualFloat, LowerEqualFloat, GreaterUintImm, LowerUintImm, DeferRet, PanicUnwind:
			m.tierMem, m.tierIP, m.tierFP, m.tierSP, m.tierSafepointCtr = mem, ip, fp, sp, safepointCtr
			ctl, cdone, cerr := m.runCold(c, traceFlags, panicAddr, deferRetAddr, deferRetBits)
			mem, ip, fp, sp, safepointCtr = m.tierMem, m.tierIP, m.tierFP, m.tierSP, m.tierSafepointCtr
			if ctl == coldContinue {
				continue
			}
			if ctl == coldReturn {
				return cdone, cerr
			}
		}
		ip++
	}
}

func (m *Machine) restoreFP(fpVal word) int {
	if fpHeapSaved(fpVal) {
		fp := fpOf(fpVal)
		top := len(m.heapFrames) - 1
		m.heap = m.heapFrames[top]
		m.heapFrames[top] = nil // clear for GC
		m.heapFrames = m.heapFrames[:top]
		return fp
	}
	m.heap = nil
	return int(fpVal)
}

func unwrapIface(rv reflect.Value) reflect.Value {
	if rv.Kind() == reflect.Interface && !rv.IsNil() {
		return rv.Elem()
	}
	return rv
}

// interfaceToInterface coerces a reflect.Value of interface kind to target,
// which must also be an interface type. reflect.Convert(interface{}, error)
// panics, so unwrap to the concrete element first. Returns reflect.Zero(target)
// for nil. src.Kind() must be reflect.Interface.
func interfaceToInterface(src reflect.Value, target reflect.Type) reflect.Value {
	if src.IsNil() {
		return reflect.Zero(target)
	}
	return src.Elem().Convert(target)
}

func isNativeFunc(rv reflect.Value) bool {
	return unwrapIface(rv).Kind() == reflect.Func
}

func (m *Machine) resolveIPAndHeap(funcVal Value) int {
	if isNum(funcVal.ref.Kind()) {
		m.heap = nil
		return int(funcVal.num)
	}
	switch v := funcVal.ref.Interface().(type) {
	case *methodFrame:
		m.heap = v.slot[:]
		return v.code
	case Closure:
		m.heap = v.Heap
		return v.Code
	case int:
		m.heap = nil
		return v
	}
	m.heap = nil
	return int(funcVal.num)
}

func (m *Machine) deferPush(c *Instruction, ip int, mem []Value, fp, sp int) ([]Value, int) {
	narg := int(c.A)
	isX := int(c.B) & 3
	spread := 0
	if c.B&DeferSpreadFlag != 0 {
		spread = 1
	}
	if isX == 2 {
		// Builtin opcode defer: funcVal (opcode number) is on top of stack,
		// args are below it. Rotate to standard layout: funcVal at sp-narg,
		// args at sp-narg+1..sp.
		funcVal := mem[sp]
		copy(mem[sp-narg+1:sp+1], mem[sp-narg:sp])
		mem[sp-narg] = funcVal
	} else if isX == 0 && isNativeFunc(mem[sp-narg].ref) {
		// Compile-time couldn't tell a variable holding a native Go func from
		// one holding a VM func; detect native at runtime so Return dispatches
		// via reflect.Call instead of jumping to a bogus code address.
		isX = 1
	}
	// Capture the func value at the defer statement (args below via snapshotArg).
	if isX != 2 {
		mem[sp-narg] = snapshotFuncVal(mem[sp-narg])
	}
	for i := sp - narg + 1; i <= sp; i++ {
		mem[i] = snapshotArg(mem[i])
	}
	// Push 3-slot header: packed(narg/isX), prevHead link, returnIP placeholder.
	// isX uses 2 bits: 0=VM func, 1=native reflect func, 2=builtin opcode.
	prevHead := int(mem[fp-3].num)
	if slack := int(c.B) >> DeferSlackShift; sp+3+slack >= len(mem) {
		mem = growStack(mem, sp, 3+slack)
	}
	mem[sp+1] = Value{num: packDefer(narg, isX, spread)}
	mem[sp+2] = Value{num: word(prevHead)}
	// returnIP placeholder, seeded with the defer-site IP so a panic dispatching
	// the call reports the defer site; Return overwrites it for VM defers.
	mem[sp+3] = Value{num: word(uint32(ip))}
	sp += 3
	mem[fp-3].num = word(sp) // dh = index of returnIP slot
	return mem, sp
}

func (m *Machine) deferRet(mem []Value, fp, sp int) ([]Value, int, int) {
	mem = mem[:sp+1]
	dh := int(mem[fp-3].num)
	narg := deferNarg(mem[dh-2].num)
	val := mem[dh].num
	returnIP := deferRetIP(val)
	nret := deferRetNret(val)
	prevHead := int(mem[dh-1].num)
	retBase := dh - narg - 3
	copy(mem[retBase:], mem[dh+1:dh+1+nret]) // move return values down
	clear(mem[retBase+nret:])                // clear stale slots
	mem = mem[:retBase+nret]
	mem[fp-3].num = word(prevHead)
	sp = len(mem) - 1
	mem = mem[:cap(mem)]
	return mem, sp, returnIP
}

func (m *Machine) panicUnwind(mem *[]Value, fp, sp, ip *int, panicAddr int) (bool, error) {
	deferRetBits := word(panicAddr - 1)
	*mem = (*mem)[:*sp+1]
	if *fp == 0 {
		// Top-level: no call frame to unwind.
		m.mem, m.ip, m.fp = *mem, 0, 0
		if m.goexiting && !m.panicking {
			m.goexiting, m.goexited = false, true
			return true, nil // goroutine terminated cleanly
		}
		return true, m.escapeErr()
	}
	dh := int((*mem)[*fp-3].num)
	if dh != 0 {
		packed := (*mem)[dh-2].num
		narg := deferNarg(packed)
		isX := deferIsX(packed)
		prevHead := int((*mem)[dh-1].num)
		funcVal := (*mem)[dh-narg-3]
		retBase := dh - narg - 3
		deferIP := int(int32((*mem)[dh].num)) // defer site, seeded by deferPush
		popDefer := func() (bool, error) {
			clear((*mem)[retBase:])
			*mem = (*mem)[:retBase]
			(*mem)[*fp-3].num = word(prevHead)
			*sp = len(*mem) - 1
			*mem = (*mem)[:cap(*mem)]
			return false, nil
		}
		if deferStarted(packed) {
			// Body already ran and panicked; skip rather than loop re-running it.
			return popDefer()
		}
		if isX == 2 {
			if Op(funcVal.num) == Panic {
				// defer panic(arg) reached while already unwinding: the new panic
				// value replaces the current one; unwinding then resumes.
				m.panicVal = m.effectivePanicVal((*mem)[dh-narg-2])
				return popDefer()
			}
			m.execBuiltinDeferred(Op(funcVal.num), dh-narg-2, narg, *mem)
			return popDefer()
		}
		if isX == 1 {
			// Native defer: call via reflect, discard results.
			rv := runtype.Exportable(unwrapIface(funcVal.ref))
			if rv.Kind() != reflect.Func || rv.IsNil() {
				// Nil deferred call supersedes the in-flight panic (see VM case below).
				m.raiseNilDeref()
				m.panicInfo = m.capturePanicAt(deferIP, *fp, *mem, m.panicRaw())
				return popDefer()
			}
			rin := make([]reflect.Value, narg)
			for i := range rin {
				rin[i] = (*mem)[dh-narg-2+i].Reflect()
			}
			coerceInterfaceArgs(rin, rv.Type(), deferSpread(packed))
			m.wrapFuncArgs(rin, (*mem)[dh-narg-2:dh-2], rv.Type(), 0, deferSpread(packed))
			// A panic here supersedes the in-flight one (Go); invokeNative
			// captures it as an mvm panic rather than letting it escape raw.
			m.mem, m.fp, m.ip = *mem, *fp, deferIP+1
			if _, panicked := m.invokeNative(nil, reflect.Value{}, rv, rin, deferSpread(packed)); panicked {
				if !m.panicReraised {
					m.panicInfo = m.capturePanicAt(deferIP, *fp, *mem, m.panicRaw())
				}
				m.panicReraised = false
			}
			return popDefer()
		}
		// VM defer: store panicAddr as return address, push frame.
		retIPInfo := (*mem)[*fp-2].num
		nret := retNret(retIPInfo)
		(*mem)[dh].num = packDeferRet(panicAddr, nret)
		(*mem)[dh-2].num = deferSetStarted((*mem)[dh-2].num)
		prevHeap := m.heap
		nip := m.resolveIPAndHeap(funcVal)
		if nip == nilFuncAddr {
			// Nil deferred call supersedes the in-flight panic with a nil-deref
			// pointing at the defer site, then unwinding continues.
			m.raiseNilDeref()
			m.panicInfo = m.capturePanicAt(deferIP, *fp, *mem, m.panicRaw())
			return popDefer()
		}
		base := len(*mem)
		*mem = append(*mem, funcVal)
		*mem = append(*mem, (*mem)[dh-narg-2:dh-2]...)
		defFPVal := fpWord(*fp, false)
		if prevHeap != nil {
			m.heapFrames = append(m.heapFrames, prevHeap)
			defFPVal = fpWord(*fp, true)
		}
		*mem = append(*mem, Value{}, Value{num: deferRetBits}, Value{num: defFPVal})
		*fp = base + 1 + narg + 3
		*ip = nip
		*sp = len(*mem) - 1
		*mem = (*mem)[:cap(*mem)]
		return false, nil
	}
	// No more defers in this frame.
	if !m.panicking && !m.goexiting {
		// Recovered: produce the result values and tear down the frame.
		retIPInfo := (*mem)[*fp-2].num
		nret := retNret(retIPInfo)
		frameBase := retFrameBase(retIPInfo)
		*ip = retIPOf(retIPInfo)
		ofp := *fp
		m.dropIterFrames(ofp)
		*fp = m.restoreFP((*mem)[*fp-1].num)
		newBase := ofp - frameBase
		newSP := newBase + nret
		if retHasFlag(retIPInfo, hasNamedRetFlag) {
			// A recover returns the current named values, captured or not.
			finalizeReturns(*mem, ofp, newBase, nret)
		} else {
			clear((*mem)[newBase:newSP]) // unnamed returns: zeros after recover
		}
		clear((*mem)[newSP:]) // clear stale slots (incl. the source slots)
		*mem = (*mem)[:newSP]
		*sp = len(*mem) - 1
		*mem = (*mem)[:cap(*mem)]
		return false, nil
	}
	// Still panicking (or goexiting): tear down frame, continue unwinding parent.
	frameBase := retFrameBase((*mem)[*fp-2].num)
	ofp := *fp
	m.dropIterFrames(ofp)
	*fp = m.restoreFP((*mem)[*fp-1].num)
	if *fp == 0 {
		// Top of stack.
		m.mem, m.ip, m.fp = *mem, 0, 0
		if m.goexiting && !m.panicking {
			m.goexiting, m.goexited = false, true
			return true, nil // goroutine terminated cleanly
		}
		return true, m.escapeErr()
	}
	newBase := ofp - frameBase
	clear((*mem)[newBase:])
	*mem = (*mem)[:newBase]
	*sp = len(*mem) - 1
	*mem = (*mem)[:cap(*mem)]
	return false, nil
}

// fieldByABC reconstructs a FieldByIndex path from fixed A, B, C args.
// B < 0 means single-level; C < 0 means two-level; otherwise three-level.
// fieldByAB accesses a struct field using the A, B encoding:
//
//	B == -1: single field at index A
//	B >= 0:  two-level path [A, B]
func fieldByAB(v reflect.Value, a, b int) reflect.Value {
	if b < 0 {
		return v.Field(a)
	}
	return v.FieldByIndex([]int{a, b})
}

// nativeMethodLookup resolves a method by name, unwrapping interface/pointer
// indirection. Returns invalid on miss; never reaches reflect's "method on
// zero Value" panic path. Kind() on invalid returns Invalid so the Interface
// branch is skipped naturally; only the post-Elem check is load-bearing
// (a non-nil interface containing a typed-nil value Elem()s to invalid).
//
// m is the calling Machine; reflectValueShim captures it into MakeFunc
// closures so concurrent Run() invocations on different goroutines don't
// race through a shared global.
func nativeMethodLookup(m *Machine, rv reflect.Value, name string) reflect.Value {
	if rv.Kind() == reflect.Interface {
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return reflect.Value{}
	}
	// A method on a named func type (e.g. http.HandlerFunc.ServeHTTP): the
	// receiver is an MvmFunc box; resolve on its native func wrapper, which
	// carries the named rtype and its method set.
	if pf, ok := asMvmFunc(rv); ok {
		rv = pf.GF
	}
	if shim := tryMethodValueShim(rv, name); shim.IsValid() {
		return shim
	}
	if shim := reflectValueShim(m, rv, name); shim.IsValid() {
		return shim
	}
	if shim := reflectTypeShim(m, rv, name); shim.IsValid() {
		return shim
	}
	if mv := runtype.ValueMethodByName(rv, name); mv.IsValid() {
		return mv
	}
	return runtype.ValueMethodByName(reflect.Indirect(rv), name)
}

// isSynthOrSynthPtr reports a runtype-built rtype (or pointer to one).
func isSynthOrSynthPtr(rt reflect.Type) bool {
	if runtype.IsSynth(rt) {
		return true
	}
	return rt.Kind() == reflect.Pointer && runtype.IsSynth(rt.Elem())
}

// embeddedIfaceStub reports a struct rtype offering method name only via an
// embedded interface field: reflect.StructOf builds those method entries as
// stubs that panic when called, so dispatch must stay interpreted (EmbedIface walk).
// Over-matching a genuine native type is harmless: the caller's typeByRtype
// check keeps unmapped types on native dispatch.
func embeddedIfaceStub(rt reflect.Type, name string) bool {
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct {
		return false
	}
	for f := range rt.Fields() {
		if f.Anonymous && f.Type.Kind() == reflect.Interface {
			if _, ok := f.Type.MethodByName(name); ok {
				return true
			}
		}
	}
	return false
}

func hasNativeMethod(rt reflect.Type, name string) bool {
	if runtype.TypeHasMethodByName(rt, name) {
		return true
	}
	if rt.Kind() != reflect.Pointer {
		if runtype.TypeHasMethodByName(reflect.PointerTo(rt), name) {
			return true
		}
	}
	return false
}

var nilPointerPanicValue = func() (out any) {
	defer func() { out = recover() }()
	var p *byte
	_ = *p
	return nil
}()

func isNilReceiver(rv reflect.Value) bool {
	return !rv.IsValid() || (rv.Kind() == reflect.Interface && rv.IsNil())
}

func (m *Machine) raiseNilDeref() {
	m.panicking = true
	m.panicVal = Value{ref: reflect.ValueOf(nilPointerPanicValue)}
}

// nilMapAssignPanicValue is the runtime.Error for a write to a nil map,
// captured by triggering it (as for nilPointerPanicValue).
var nilMapAssignPanicValue = func() (out any) {
	defer func() { out = recover() }()
	var nm map[int]int
	nm[0] = 0 //nolint:staticcheck // intentional nil-map write to capture the panic value
	return nil
}()

func (m *Machine) raiseNilMapAssign() {
	m.panicking = true
	m.panicVal = Value{ref: reflect.ValueOf(nilMapAssignPanicValue)}
}

// nilInterfacePanic reports whether a panic argument is a nil interface (which
// Go 1.21+ replaces with *runtime.PanicNilError), as opposed to a typed nil
// like (*int)(nil), which is a non-nil interface and kept as-is.
func nilInterfacePanic(v Value) bool {
	if !v.IsValid() {
		return true
	}
	if v.IsIface() {
		return v.IfaceVal().Typ == nil
	}
	return v.ref.Kind() == reflect.Interface && v.ref.IsNil()
}

// panicNilErr is the value Go 1.21+ panics with for panic(nil). Shared since
// recover only reads it.
var panicNilErr = Value{ref: reflect.ValueOf(&runtime.PanicNilError{})}

// panicRaw returns the panic value as a plain any; an untyped-nil panic
// (PanicNilCompat) yields nil.
func (m *Machine) panicRaw() any {
	if !m.panicVal.IsValid() {
		return nil
	}
	return m.panicVal.Interface()
}

// effectivePanicVal substitutes *runtime.PanicNilError for a nil panic value
// (Go 1.21+), or a clean nil interface in PanicNilCompat mode.
func (m *Machine) effectivePanicVal(v Value) Value {
	if !nilInterfacePanic(v) {
		return v
	}
	if m.PanicNilCompat {
		return Value{} // recovers as untyped nil (pre-1.21 semantics)
	}
	return panicNilErr
}

func (m *Machine) panicAddr() int { return m.baseCodeLen + 1 }

func (m *Machine) stageUnwind(ip, fp int, mem []Value) int {
	return m.stageUnwindAt(ip, fp, mem)
}

// stageUnwindAt captures the panic snapshot at panicIP rather than the current
// ip, so a panic dispatching a deferred call points at the defer site, not Return.
func (m *Machine) stageUnwindAt(panicIP, fp int, mem []Value) int {
	if m.panicReraised {
		// invokeNative already adopted the inner run's snapshot (which has the
		// real panic site); the boundary frame here would only point at the
		// native call. Consume the flag and keep the inner snapshot.
		m.panicReraised = false
	} else {
		m.panicInfo = m.capturePanicAt(panicIP, fp, mem, m.panicRaw())
	}
	return m.panicAddr()
}

func (m *Machine) escapeErr() error {
	if m.panicInfo != nil {
		return m.panicInfo
	}
	return fmt.Errorf("panic: %v", m.panicRaw())
}

var typePtrRtype = reflect.TypeFor[*mtype.Type]()

func (m *Machine) typeByRtype(rt reflect.Type) *mtype.Type {
	if m.typesByRtype == nil {
		m.typesByRtype = &typesIndex{}
	}
	if t := m.typesByRtype.lookup(m.globals, rt); t != nil {
		return t
	}
	// A value-only interpreted type (its *Type never globalized) is absent from the
	// globals index; recover it from the reservation registry. Gate on a synth rtype
	// so genuine native-rtype misses (the hot path) skip the scan.
	if rt != nil && isSynthOrSynthPtr(rt) {
		return derive.TypeForReservedRtype(rt)
	}
	return nil
}

func (m *Machine) canonicalDispatchType(v Value, methodID int) *mtype.Type {
	rv := v.Reflect()
	if !rv.IsValid() {
		return nil
	}
	if ct := m.typeByRtype(rv.Type()); ct != nil && ct.ResolveMethodType(methodID) != nil {
		return ct
	}
	if rv.Kind() == reflect.Pointer {
		if et := m.typeByRtype(rv.Type().Elem()); et != nil {
			if vt := et.ResolveMethodType(methodID); vt != nil {
				return derive.PointerTo(vt)
			}
		}
	}
	return nil
}

func (m *Machine) ifaceMethodFuncType(name string) reflect.Type {
	return mtype.MethodFuncType(m.MethodNames, m.MethodFuncTypes, name)
}

// PushCode adds instructions to the machine code (with zero source positions).
func (m *Machine) PushCode(code ...Instruction) (p int) {
	p = len(m.code)
	m.code = append(m.code, code...)
	return p
}

// CodeLen returns the current length of the loaded code.
func (m *Machine) CodeLen() int { return len(m.code) }

// PatchJump sets the Jump instruction at pos to transfer control to target.
func (m *Machine) PatchJump(pos, target int) { m.code[pos].A = int32(target - pos) }

// SetIP sets the value of machine instruction pointer to given index.
func (m *Machine) SetIP(ip int) { m.ip = ip }

// Push pushes data values into the machine's global storage.
// Globals are always loaded via Push before Run is called.
func (m *Machine) Push(v ...Value) (l int) {
	l = len(m.globals)
	m.globals = append(m.globals, v...)
	return l
}

func minMax(mem []Value, sp, n int, kind reflect.Kind, isMax bool) int {
	best := sp - n + 1
	switch {
	case kind >= reflect.Int && kind <= reflect.Int64:
		for i := best + 1; i <= sp; i++ {
			if isMax {
				if int64(mem[i].num) > int64(mem[best].num) {
					best = i
				}
			} else {
				if int64(mem[i].num) < int64(mem[best].num) {
					best = i
				}
			}
		}
	case kind >= reflect.Uint && kind <= reflect.Uint64:
		for i := best + 1; i <= sp; i++ {
			if isMax {
				if mem[i].num > mem[best].num {
					best = i
				}
			} else {
				if mem[i].num < mem[best].num {
					best = i
				}
			}
		}
	case kind == reflect.Float32 || kind == reflect.Float64:
		for i := best + 1; i <= sp; i++ {
			fi := wordFloat(mem[i].num)
			fb := wordFloat(mem[best].num)
			switch {
			case math.IsNaN(fi):
				best = i
			case isMax && fi > fb:
				best = i
			case !isMax && fi < fb:
				best = i
			case fi == fb:
				// +0 and -0 compare equal under </>; Go's max prefers +0, min -0.
				if isMax && math.Signbit(fb) && !math.Signbit(fi) {
					best = i
				} else if !isMax && !math.Signbit(fb) && math.Signbit(fi) {
					best = i
				}
			}
		}
	case kind == reflect.String:
		for i := best + 1; i <= sp; i++ {
			if isMax {
				if mem[i].ref.String() > mem[best].ref.String() {
					best = i
				}
			} else {
				if mem[i].ref.String() < mem[best].ref.String() {
					best = i
				}
			}
		}
	default:
		panic(fmt.Sprintf("minMax: unorderable type %v", kind))
	}
	mem[sp-n+1] = mem[best]
	return sp - n + 1
}

// appendValues appends n values from mem[sp-n+1..sp] to the slice at mem[sp-n].
func (m *Machine) appendValues(mem []Value, sp, n int) {
	result := mem[sp-n].ref
	elemType := result.Type().Elem()
	for i := range n {
		val := mem[sp-n+1+i]
		var v reflect.Value
		if val.ref.IsValid() {
			v = m.reflectForSend(val, elemType)
		}
		if !v.IsValid() {
			v = reflect.Zero(elemType)
		}
		result = reflect.Append(result, v)
	}
	mem[sp-n] = Value{ref: result}
}

func (m *Machine) reflectForSend(val Value, elemType reflect.Type) reflect.Value {
	if !val.IsValid() {
		return reflect.Zero(elemType)
	}
	if elemType.Kind() == reflect.Func {
		return m.wrapForFunc(val, elemType)
	}
	if elemType.Kind() == reflect.Interface && val.IsIface() {
		// The value is unboxed as a store into a field is (see setFuncField).
		if w, ok := m.unboxIfaceFor(val, elemType); ok {
			return w
		}
		if elemType == mtype.AnyRtype {
			return val.Reflect()
		}
		return m.bridgeIface(val.IfaceVal(), elemType)
	}
	rv := val.Reflect()
	if rv.Type() == elemType {
		return rv
	}
	if rv.Kind() == reflect.Interface && elemType.Kind() == reflect.Interface {
		return interfaceToInterface(rv, elemType)
	}
	return rv.Convert(elemType)
}

func (m *Machine) bridgeIface(ifc Iface, targetType reflect.Type) reflect.Value {
	val := ifc.Val.Reflect()
	if ifc.Typ != nil && (!val.IsValid() || (val.Kind() == reflect.Interface && val.IsNil())) {
		return reflect.Zero(ifc.Typ.Rtype)
	}
	if ifc.Typ != nil && ifc.Typ.Rtype == nil {
		derive.MaterializeRtype(ifc.Typ)
	}
	if ifc.Typ != nil && ifc.Typ.Rtype.Kind() == reflect.Func {
		if gf := m.wrapForFunc(ifc.Val, ifc.Typ.Rtype); gf.IsValid() {
			return gf
		}
	}
	if ifc.Typ == nil {
		return val
	}
	if rt := ifc.Typ.Rtype; rt != nil && isNum(rt.Kind()) && isNum(ifc.Val.ref.Kind()) {
		return numReflect(rt, ifc.Val)
	}
	// Restore a named string type the value lost the same way.
	if rt := ifc.Typ.Rtype; rt != nil && val.IsValid() &&
		rt.Kind() == reflect.String && val.Kind() == reflect.String &&
		val.Type() != rt && val.Type().ConvertibleTo(rt) {
		return val.Convert(rt)
	}
	// A struct embedding an interface satisfies a native interface param via
	// methods promoted from the embedded field; reflect.StructOf cannot build
	// those callably, so install a synth rtype that forwards them.
	if targetType != nil && targetType.Kind() == reflect.Interface && targetType.NumMethod() > 0 &&
		val.IsValid() && val.Kind() == reflect.Struct {
		if sv := m.bridgeStructEmbedIface(val, targetType); sv.IsValid() {
			return sv
		}
	}
	if synthSharedPC && !synthJSMethods && targetType != nil && targetType.Kind() == reflect.Interface && val.IsValid() {
		// Reader/Writer only: a native sink dispatches the method, so the shim is
		// needed. error/Stringer must keep concrete identity here -- they reach a
		// native callee that introspects the type (errors.As, reflect), and their
		// fmt method-dispatch case is handled on the variadic path instead.
		if w, ok := m.wrapSynthIfaceForNative(val.Type(), targetType, val, true); ok {
			return w
		}
	}
	return val
}

func (m *Machine) wrapForFunc(val Value, funcType reflect.Type) reflect.Value {
	if funcType.Kind() != reflect.Func {
		if !val.ref.IsValid() {
			return reflect.Zero(funcType)
		}
		// When storing into interface{} (e.g. map[string]interface{}), unwrap
		// MvmFunc to the native Go function so native code sees a real func.
		if pf, ok := val.ref.Interface().(MvmFunc); ok {
			return pf.GF
		}
		// Unbox an mvm Iface for an interface destination so native code sees
		// raw Go values (e.g. a map[string]any literal passed to json.Marshal).
		if w, ok := m.unboxIfaceFor(val, funcType); ok {
			return w
		}
		// Storing into an interface slot narrower than interface{} (e.g.
		// image.Image): bridge an mvm Iface to the concrete it wraps, or unwrap
		// an interface{}-boxed value through its element -- both to satisfy
		// reflect assignability. Mirrors reflectForSend.
		if funcType.Kind() == reflect.Interface && funcType != mtype.AnyRtype {
			if val.IsIface() {
				return m.bridgeIface(val.IfaceVal(), funcType)
			}
			if rv := val.Reflect(); rv.IsValid() && rv.Kind() == reflect.Interface && rv.Type() != funcType {
				return interfaceToInterface(rv, funcType)
			}
		}
		return numReflect(funcType, val)
	}
	rv := val.Reflect()
	if !rv.IsValid() {
		return reflect.Zero(funcType)
	}
	// A nil interface slot is a zero func, not a callback: do not wrap it.
	if rv.Kind() == reflect.Interface && rv.IsNil() {
		return reflect.Zero(funcType)
	}
	// Unwrap an interface-boxed func: Elem() also detaches it from addressable
	// storage (e.g. a loop-var slot), so the wrapper can't alias the live slot.
	if rv.Kind() == reflect.Interface && rv.Elem().Kind() == reflect.Func {
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Func {
		if pf, ok := rv.Interface().(MvmFunc); ok {
			return m.mvmFuncFor(pf, funcType)
		}
		// Retype a native func for a named destination; Convert keeps the funcval pointer.
		if rv.Type() != funcType && rv.Type().ConvertibleTo(funcType) {
			rv = rv.Convert(funcType)
		}
		return rv // already a proper Go func
	}
	// Already wrapped by WrapFunc: extract the Go func wrapper.
	if pf, ok := val.ref.Interface().(MvmFunc); ok {
		return m.mvmFuncFor(pf, funcType)
	}
	return m.makeCallFunc(val, funcType)
}

func (m *Machine) mvmFuncFor(pf MvmFunc, funcType reflect.Type) reflect.Value {
	if pf.GF.IsValid() && pf.GF.Type() != funcType {
		return m.makeCallFunc(pf.Val, funcType)
	}
	return pf.GF
}

// funcFieldsTable maps the underlying Go func pointer of a wrapped
// reflect.MakeFunc value back to the mvm func Value it represents.
type funcRef struct{ val Value }

// methodExpr marks a funcFields entry as a method-expression wrapper carrying
// its body code address, so the Call opcode dispatches it through the
// interpreter (binding the first arg as receiver) instead of reflect.Call.
// Going via reflect.Call would require boxing the args into the wrapper's
// (possibly synthetic) interface param types, which reflect rejects when an
// interpreted concrete does not carry the interface's method set in its rtype.
type methodExpr struct{ code int }

type funcFieldEntry struct {
	strong Value
	weak   weak.Pointer[funcRef]
	isWeak bool
	gen    uint64 // registration generation; lets a cleanup skip a successor at a recycled address

	// self is the funcval of a strong entry. The cleanup of the entry can run after
	// the address is in use again, but self is nil as soon as the funcval is gone.
	self   weak.Pointer[byte]
	isSelf bool // self is set
}

// stale reports whether e is a strong entry of a funcval that is gone.
func (e *funcFieldEntry) stale() bool { return e.isSelf && e.self.Value() == nil }

type funcFieldsTable struct {
	mu            sync.RWMutex
	m             map[uintptr]funcFieldEntry
	gen           uint64
	hasMethodExpr atomic.Bool // any methodExpr entry registered; gates the Call-opcode lookup
	hasWrappers   atomic.Bool // any recoverable (weak/strong) wrapper registered; gates recoverWrappedFunc
}

func newFuncFieldsTable() *funcFieldsTable {
	return &funcFieldsTable{m: make(map[uintptr]funcFieldEntry)}
}

func (t *funcFieldsTable) get(p uintptr) (Value, bool) {
	t.mu.RLock()
	e, ok := t.m[p]
	t.mu.RUnlock()
	if !ok {
		return Value{}, false
	}
	if e.isWeak {
		if r := e.weak.Value(); r != nil {
			return r.val, true
		}
		return Value{}, false // receiver graph collected; entry is stale
	}
	if e.stale() {
		return Value{}, false
	}
	return e.strong, true
}

// setStrongKeep registers v at p unless a LIVE weak entry already maps the
// address: that entry belongs to the funcval currently alive at p (an address
// cannot be recycled under a live referent) and self-prunes, which a strong
// overwrite would forfeit. A strong or dead-weak entry is replaced: the
// address was recycled, and keeping the old mapping resolves the new funcval
// to a dead wrapper's closure (observed as quicktest's checkParams.fail
// calling a finished test's t.Fatal: "Fail in goroutine after X completed").
// Returns the stored generation, or 0 when the weak entry was kept.
func (t *funcFieldsTable) setStrongKeep(p uintptr, v Value) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.m[p]; ok && e.isWeak && e.weak.Value() != nil {
		return 0 // a live weak entry already maps p; hasWrappers is already set
	}
	t.gen++
	t.m[p] = funcFieldEntry{strong: v, gen: t.gen}
	t.hasWrappers.Store(true)
	return t.gen
}

// pruneStrong deletes the strong entry at p if it is still generation gen;
// a later registration at a recycled p must survive its predecessor's cleanup.
func (t *funcFieldsTable) pruneStrong(p uintptr, gen uint64) {
	t.mu.Lock()
	if e, ok := t.m[p]; ok && !e.isWeak && e.gen == gen {
		delete(t.m, p)
	}
	t.mu.Unlock()
}

// cleanupStrong ties the entry's lifetime to the funcval fp: when it is
// collected the entry is pruned, so a recycled address can never resolve to a
// dead wrapper's closure, and the entry stops pinning the closure graph.
func (t *funcFieldsTable) cleanupStrong(fp unsafe.Pointer, gen uint64) {
	defer func() { _ = recover() }()
	p := uintptr(fp)
	// AddCleanup panics or does nothing for a func that is static data, which is never
	// collected. It must be first, as weak.Make crashes the program for such a func.
	if runtime.AddCleanup((*byte)(fp), func(g uint64) { t.pruneStrong(p, g) }, gen) == (runtime.Cleanup{}) {
		return
	}
	self := weak.Make((*byte)(fp))
	t.mu.Lock()
	if e, ok := t.m[p]; ok && !e.isWeak && e.gen == gen {
		e.self, e.isSelf = self, true
		t.m[p] = e
	}
	t.mu.Unlock()
}

func (t *funcFieldsTable) setWeak(p uintptr, ref *funcRef) {
	t.mu.Lock()
	t.m[p] = funcFieldEntry{weak: weak.Make(ref), isWeak: true}
	t.mu.Unlock()
	t.hasWrappers.Store(true)
}

func (t *funcFieldsTable) prune(p uintptr) {
	t.mu.Lock()
	if e, ok := t.m[p]; ok && e.isWeak && e.weak.Value() == nil {
		delete(t.m, p)
	}
	t.mu.Unlock()
}

// setMethodExpr records p as a method-expression wrapper for body code.
func (t *funcFieldsTable) setMethodExpr(p uintptr, code int) {
	t.mu.Lock()
	t.m[p] = funcFieldEntry{strong: Value{ref: reflect.ValueOf(methodExpr{code})}}
	t.mu.Unlock()
	t.hasMethodExpr.Store(true)
}

// methodExprCode returns the body code address if p is a method-expression wrapper.
func (t *funcFieldsTable) methodExprCode(p uintptr) (int, bool) {
	if !t.hasMethodExpr.Load() {
		return 0, false
	}
	t.mu.RLock()
	e, ok := t.m[p]
	t.mu.RUnlock()
	if !ok || e.isWeak || !e.strong.ref.IsValid() || !e.strong.ref.CanInterface() {
		return 0, false
	}
	me, ok := e.strong.ref.Interface().(methodExpr)
	return me.code, ok
}

// funcWrapTable memoises the MakeFunc wrapper for a heap-less mvm func.
type funcWrapTable struct {
	mu sync.RWMutex
	m  map[funcWrapKey]reflect.Value
}

type funcWrapKey struct {
	code  int
	rtype reflect.Type
}

func newFuncWrapTable() *funcWrapTable {
	return &funcWrapTable{m: make(map[funcWrapKey]reflect.Value)}
}

func (t *funcWrapTable) getOrBuild(k funcWrapKey, build func() reflect.Value) reflect.Value {
	t.mu.RLock()
	v, ok := t.m[k]
	t.mu.RUnlock()
	if ok {
		return v
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if v, ok := t.m[k]; ok {
		return v
	}
	v = build()
	t.m[k] = v
	return v
}

func staticFuncCode(val Value) (int, bool) {
	if !val.ref.IsValid() {
		return 0, false
	}
	if isNum(val.ref.Kind()) {
		return int(val.num), true
	}
	if !val.ref.CanInterface() {
		return 0, false
	}
	switch f := val.ref.Interface().(type) {
	case Closure:
		if len(f.Heap) == 0 {
			return f.Code, true
		}
	case int:
		return f, true
	}
	return 0, false
}

// typesIndex memoises a reflect.Type -> *Type lookup over a Machine's globals.
type typesIndex struct {
	once sync.Once
	m    map[reflect.Type]*mtype.Type
}

func (t *typesIndex) lookup(globals []Value, rt reflect.Type) *mtype.Type {
	t.once.Do(func() {
		t.m = map[reflect.Type]*mtype.Type{}
		// Rtypes mapping to two genuinely different *Types are ambiguous: reflect
		// cannot mint a distinct named rtype for a defined type, so it reuses the
		// base's rtype -- `type A int`/`type B int` both resolve to int's rtype, and
		// `type Y X` (X a named struct) reuses X's reflect.StructOf rtype. A value
		// round-tripped through native reflect has lost which one it was, so
		// recovering "the" *Type would dispatch the wrong type's methods; declaring
		// even an unused sibling thus makes the original decline. Decline (return
		// nil) for such rtypes rather than guess. SameAs clones (same type, e.g.
		// struct-field shallow copies) are not ambiguous.
		ambiguous := map[reflect.Type]bool{}
		visited := map[*mtype.Type]bool{}
		// register indexes v by its rtype (with the ambiguity rule) and recurses
		// into its component types. The recursion makes types reachable only
		// through a func signature resolvable -- e.g. a struct used solely as a
		// closure parameter: its func *Type is in globals (WrapFunc typeIndexes it)
		// but the param type itself was never separately typeIndexed. Recurse only
		// into Params/Returns/ElemType/KeyType, NOT Fields/Base, whose clones can
		// carry a field/base name distinct from the type name and falsely trip the
		// SameAs ambiguity check.
		var register func(v *mtype.Type)
		index := func(rt reflect.Type, v *mtype.Type) {
			if rt == nil || ambiguous[rt] {
				return
			}
			if prev, ok := t.m[rt]; ok {
				if prev != v && !prev.SameAs(v) {
					delete(t.m, rt)
					ambiguous[rt] = true
				}
			} else {
				t.m[rt] = v
			}
		}
		register = func(v *mtype.Type) {
			if v == nil || visited[v] {
				return
			}
			visited[v] = true
			index(v.Rtype, v)
			for _, p := range v.Params {
				register(p)
			}
			for _, r := range v.Returns {
				register(r)
			}
			register(v.ElemType)
			register(v.KeyType)
		}
		for _, g := range globals {
			if !g.ref.IsValid() || g.ref.Type() != typePtrRtype {
				continue
			}
			if v, _ := g.ref.Interface().(*mtype.Type); v != nil {
				register(v)
			}
		}
	})
	return t.m[rt]
}

// runnerState captures the Machine fields needed to create lightweight runner
// Machines for re-entrant execution (bridge callbacks, MakeFunc adapters).
type runnerState struct {
	interrupt       *atomic.Bool
	globals         []Value
	code            []Instruction // shared pooledCode (prefix + sentinels + trampolines)
	baseCodeLen     int
	trampBase       int
	out, err        io.Writer
	methodNames     []string
	methodFuncTypes []reflect.Type
	funcFields      *funcFieldsTable // parent-owned; pointer-shared with runner
	funcWrappers    *funcWrapTable   // parent-owned; pointer-shared with runner
	typesByRtype    *typesIndex      // parent-owned; pointer-shared with runner
	synthIfaces     map[string]reflect.Type
	life            *lifetime
	debugInfoFn     func() *DebugInfo
	pool            *sync.Pool      // shared pool on the parent Machine
	fault           *goroutineFault // shared goroutine-panic sink
	panicFunc       func(error) bool
	faultContinue   bool
	panicNilCompat  bool
	sentinels       *sentinelTable
}

func (m *Machine) ensureSharedTables() {
	if m.funcFields == nil {
		m.funcFields = newFuncFieldsTable()
	}
	if m.funcWrappers == nil {
		m.funcWrappers = newFuncWrapTable()
	}
	if m.typesByRtype == nil {
		m.typesByRtype = &typesIndex{}
	}
}

// Trampoline-table arity bounds; calls above them fall back to the append path.
const trampMaxArgs, trampMaxRets = 16, 16

// ensurePooledCode (re)builds the shared runner code.
// Runners and goroutine machines share it read-only, so pooled re-entry never appends.
// Rebuilt when baseCodeLen changes (new Eval, TrimCode).
func (m *Machine) ensurePooledCode() {
	// Idle, baseCodeLen is stale (Run restores it to a pre-Eval value), so code
	// compiled since lives past it; running, it is the sentinel boundary.
	base := m.baseCodeLen
	if !m.running {
		base = len(m.code)
	}
	if m.pooledCode != nil && m.pooledCodeBase == base && m.pooledCodeEpoch == m.codeEpoch {
		return
	}
	code := make([]Instruction, base, base+3+(trampMaxArgs+1)*(trampMaxRets+1)*2)
	copy(code, m.code[:base])
	code = append(code, Instruction{Op: DeferRet}, Instruction{Op: PanicUnwind}, Instruction{Op: Exit})
	for a := 0; a <= trampMaxArgs; a++ {
		for r := 0; r <= trampMaxRets; r++ {
			code = append(code, Instruction{Op: Call, A: int32(a), B: int32(r)}, Instruction{Op: Exit})
		}
	}
	m.pooledCode = code
	m.pooledCodeBase = base
	m.pooledCodeEpoch = m.codeEpoch
}

// trampolineIP returns the static Call trampoline address for an arity pair,
// or ok=false when this machine has no table or the arity is out of bounds.
func (m *Machine) trampolineIP(narg, nret int) (int, bool) {
	if m.trampBase == 0 || narg > trampMaxArgs || nret > trampMaxRets {
		return 0, false
	}
	return m.trampBase + 3 + (narg*(trampMaxRets+1)+nret)*2, true
}

func (m *Machine) captureRunnerState() *runnerState {
	m.ensureSharedTables()
	m.ensurePooledCode()
	return &runnerState{
		interrupt:       m.interrupt,
		globals:         m.globals,
		code:            m.pooledCode,
		baseCodeLen:     m.pooledCodeBase,
		trampBase:       m.pooledCodeBase,
		out:             m.out,
		err:             m.err,
		methodNames:     m.MethodNames,
		methodFuncTypes: m.MethodFuncTypes,
		funcFields:      m.funcFields,
		funcWrappers:    m.funcWrappers,
		typesByRtype:    m.typesByRtype,
		synthIfaces:     m.synthIfaces,
		life:            m.life,
		debugInfoFn:     m.debugInfoFn,
		pool:            &m.runnerPool,
		fault:           m.fault,
		faultContinue:   m.faultContinue,
		panicFunc:       m.panicFunc,
		panicNilCompat:  m.PanicNilCompat,
		sentinels:       m.sentinels,
	}
}

func (rs *runnerState) acquireRunner() *Machine {
	m, _ := rs.pool.Get().(*Machine)
	if m == nil {
		m = &Machine{}
	}
	m.globals = rs.globals
	m.code = rs.code
	m.baseCodeLen = rs.baseCodeLen
	m.trampBase = rs.trampBase
	m.pooledCode = rs.code
	m.pooledCodeBase = rs.baseCodeLen
	m.codeEpoch, m.pooledCodeEpoch = 0, 0 // runners never trim; keep the cache hit-condition true
	m.out = rs.out
	m.err = rs.err
	m.MethodNames = rs.methodNames
	m.MethodFuncTypes = rs.methodFuncTypes
	m.funcFields = rs.funcFields
	m.funcWrappers = rs.funcWrappers
	m.typesByRtype = rs.typesByRtype
	m.synthIfaces = rs.synthIfaces
	m.life = rs.life
	m.debugInfoFn = rs.debugInfoFn
	m.fault = rs.fault
	m.faultContinue = rs.faultContinue
	m.panicFunc = rs.panicFunc
	m.interrupt = rs.interrupt
	m.PanicNilCompat = rs.panicNilCompat
	m.sentinels = rs.sentinels
	return m
}

func (rs *runnerState) releaseRunner(m *Machine) {
	m.mem = m.mem[:0]
	m.code = m.code[:rs.baseCodeLen]
	m.heap = nil
	m.heapFrames = nil
	m.ip = 0
	m.fp = 0
	m.panicking = false
	m.panicVal = Value{}
	m.iterStack = m.iterStack[:0]
	rs.pool.Put(m)
}

func (m *Machine) unwrapVariadicIface(last reflect.Value) reflect.Value {
	if last.Kind() == reflect.Interface && !last.IsNil() {
		last = last.Elem()
	}
	if last.Kind() != reflect.Slice {
		return last
	}
	for i := range last.Len() {
		elem := last.Index(i)
		if elem.Kind() != reflect.Interface || elem.IsNil() {
			continue
		}
		inner, boxed := elem.Elem(), false
		if ifc, ok := elem.Interface().(Iface); ok {
			inner, boxed = ifc.Val.Reflect(), true
		}
		if synthSharedPC && !synthJSMethods && inner.IsValid() {
			// Variadic (fmt) path: dispatch the method, so wrap error/Stringer too.
			if w, ok := m.wrapSynthIfaceForNative(inner.Type(), elem.Type(), inner, false); ok {
				elem.Set(w)
				continue
			}
		}
		if boxed {
			elem.Set(inner)
		}
	}
	return last
}

// invokeNative runs a native func/method call, recovering any Go panic.
func (m *Machine) invokeNative(hook NativeMethodHook, hookRecv, rv reflect.Value, in []reflect.Value, spread bool) (out []reflect.Value, panicked bool) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		// An mvm panic that escaped a nested re-entrant Run via a native callback:
		// re-establish it with its original value so an outer interpreted recover() sees it.
		if pe, ok := asPanicError(r); ok {
			m.panicking = true
			m.panicVal = FromReflect(reflect.ValueOf(pe.Raw))
			m.stitchBoundary(pe, rv)
			m.panicInfo = pe // keep the inner run's source pos + mvm stack
			m.panicReraised = true
			panicked = true
			return
		}
		// Clean-exit signal must not be interceptable by recover(); re-panic.
		// A genuine native panic(err) is NOT a clean exit and must stay catchable.
		if _, ok := r.(CleanExit); ok {
			panic(r)
		}
		// A goroutine-fault abort is not a recoverable; re-panic so it reaches Run's recoverPanic.
		if e, ok := r.(error); ok && errors.Is(e, ErrGoroutineFault) {
			panic(r)
		}
		// Genuine native panic; make it catchable by interpreted recover().
		m.panicking = true
		m.panicVal = FromReflect(reflect.ValueOf(m.nativePanicValue(rv, in, r)))
		panicked = true
	}()
	switch {
	case hook != nil && !spread:
		return hook(m, hookRecv, in), false
	case spread:
		if err := checkNativeCall(rv, in, true); err != nil {
			panic(err)
		}
		// For spread calls (f(s...)), unwrap Iface values inside the variadic slice and use CallSlice.
		in[len(in)-1] = m.unwrapVariadicIface(in[len(in)-1])
		return rv.CallSlice(in), false
	default:
		if out, ok := interceptReflectCtor(rv, in); ok {
			return out, false
		}
		if err := checkNativeCall(rv, in, false); err != nil {
			panic(err)
		}
		return rv.Call(in), false
	}
}

func checkNativeCall(rv reflect.Value, in []reflect.Value, slice bool) error {
	if rv.Kind() != reflect.Func {
		return fmt.Errorf("call of non-function value of kind %s", rv.Kind())
	}
	ft := rv.Type()
	want, variadic := ft.NumIn(), ft.IsVariadic()
	switch {
	case variadic && !slice:
		if len(in) < want-1 {
			return fmt.Errorf("call to %v: got %d arguments, want at least %d", ft, len(in), want-1)
		}
	default:
		if len(in) != want {
			return fmt.Errorf("call to %v: got %d arguments, want %d", ft, len(in), want)
		}
	}
	return nil
}

func describeNativePanic(rv reflect.Value, in []reflect.Value, r any) any {
	s, ok := r.(string)
	if !ok || !strings.HasPrefix(s, "reflect") || rv.Kind() != reflect.Func {
		return r
	}
	args := make([]string, len(in))
	for i, a := range in {
		if a.IsValid() {
			args[i] = a.Type().String()
		} else {
			args[i] = "<invalid>"
		}
	}
	return fmt.Sprintf("%s (calling %v with args [%s])", s, rv.Type(), strings.Join(args, ", "))
}

func (m *Machine) nativePanicValue(rv reflect.Value, in []reflect.Value, r any) any {
	desc := describeNativePanic(rv, in, r)
	s, ok := r.(string)
	if !ok || !strings.HasPrefix(s, "reflect") {
		return desc
	}
	ds, _ := desc.(string)
	var pos Pos
	if i := m.ip - 1; i >= 0 && i < len(m.code) { // m.ip was advanced past the call opcode
		pos = m.code[i].Pos
	}
	return m.posPrefix(pos) + ds
}

func (m *Machine) makeCallFunc(fval Value, fnType reflect.Type) reflect.Value {
	if code, ok := staticFuncCode(fval); ok {
		m.ensureSharedTables()
		return m.funcWrappers.getOrBuild(funcWrapKey{code: code, rtype: fnType},
			func() reflect.Value { return m.buildCallFunc(fval, fnType) })
	}
	return m.buildCallFunc(fval, fnType)
}

func (m *Machine) buildCallFunc(fval Value, fnType reflect.Type) reflect.Value {
	rs := m.captureRunnerState()
	if fval.ref.IsValid() && fval.ref.CanAddr() {
		cp := reflect.New(fval.ref.Type()).Elem()
		cp.Set(runtype.Exportable(fval.ref))
		fval.ref = cp
	}
	ref := &funcRef{val: fval}
	w := reflect.MakeFunc(fnType, func(args []reflect.Value) []reflect.Value {
		runner := rs.acquireRunner()
		defer rs.releaseRunner(runner)
		defer runtime.KeepAlive(ref)
		out, err := runner.callPooled(fval, fnType, args)
		if err != nil {
			if panicHandled(rs.panicFunc, err) {
				return errorResults(fnType, err)
			}
			var pe *PanicError
			if errors.As(err, &pe) {
				panic(reraisedPanic{pe}) // raw value for native recover; see reraisedPanic
			}
			panic(err)
		}
		return out
	})
	key := funcDataPtr(w)
	m.funcFields.setWeak(key, ref)
	runtime.AddCleanup(ref, m.funcFields.prune, key)
	return w
}

// makeMethodExprFunc returns the func value for a method expression T.M.
func (m *Machine) makeMethodExprFunc(codeAddr int, exprType reflect.Type) reflect.Value {
	m.ensureSharedTables()
	return m.funcWrappers.getOrBuild(funcWrapKey{code: codeAddr, rtype: exprType},
		func() reflect.Value {
			w := m.buildMethodExprFunc(codeAddr, exprType)
			m.funcFields.setMethodExpr(funcDataPtr(w), codeAddr)
			return w
		})
}

func (m *Machine) buildMethodExprFunc(codeAddr int, exprType reflect.Type) reflect.Value {
	ins := make([]reflect.Type, exprType.NumIn()-1)
	for i := range ins {
		ins[i] = exprType.In(i + 1)
	}
	outs := make([]reflect.Type, exprType.NumOut())
	for i := range outs {
		outs[i] = exprType.Out(i)
	}
	innerType := reflect.FuncOf(ins, outs, exprType.IsVariadic())
	rs := m.captureRunnerState()
	return reflect.MakeFunc(exprType, func(args []reflect.Value) []reflect.Value {
		cell := new(Value)
		*cell = FromReflect(args[0])
		clo := Value{ref: reflect.ValueOf(Closure{Code: codeAddr, Heap: []*Value{cell}})}
		runner := rs.acquireRunner()
		defer rs.releaseRunner(runner)
		out, err := runner.callPooled(clo, innerType, args[1:])
		if err != nil {
			if panicHandled(rs.panicFunc, err) {
				return errorResults(innerType, err)
			}
			panic(err)
		}
		return out
	})
}

// TrimStack removes leftover stack values from a previous Run.
// Call before pushing new global data on re-entry.
func (m *Machine) TrimStack() {
	m.mem = m.mem[:0]
}

// CallFunc executes a mvm function value with the given arguments and returns the results.
func (m *Machine) CallFunc(fval Value, funcType reflect.Type, args []reflect.Value) ([]reflect.Value, error) {
	// Save volatile per-frame state (globals are intentionally shared).
	savedMem := m.mem
	savedIP := m.ip
	savedFP := m.fp
	savedHeap := m.heap
	savedFrames := m.heapFrames
	savedPanicking := m.panicking
	savedPanicVal := m.panicVal
	savedPanicInfo := m.panicInfo
	savedPanicReraised := m.panicReraised
	savedCodeLen := len(m.code)

	defer func() {
		m.mem = savedMem
		m.ip = savedIP
		m.fp = savedFP
		m.heap = savedHeap
		m.heapFrames = savedFrames
		m.panicking = savedPanicking
		m.panicVal = savedPanicVal
		m.panicInfo = savedPanicInfo
		m.panicReraised = savedPanicReraised
		m.code = m.code[:savedCodeLen]
	}()

	// Reset per-call state.
	m.heap = nil
	m.heapFrames = nil
	m.panicking = false
	m.panicVal = Value{}
	m.panicInfo = nil
	m.panicReraised = false

	// Fresh stack with func value and args.
	m.mem = nil
	m.mem = append(m.mem, fval)
	for _, a := range args {
		m.mem = append(m.mem, FromReflect(a))
	}

	// Drive the function to completion via a static trampoline when one exists.
	narg := funcType.NumIn()
	nret := funcType.NumOut()
	if ip, ok := m.trampolineIP(narg, nret); ok {
		m.ip = ip
	} else {
		callIP := len(m.code)
		m.code = append(m.code, Instruction{Op: Call, A: int32(narg), B: int32(nret)})
		m.code = append(m.code, Instruction{Op: Exit})
		m.ip = callIP
	}
	m.fp = 0

	if err := m.Run(); err != nil {
		return nil, m.reentrantRunErr(err)
	}
	m.exitIfGoexited()
	return m.collectReturns(funcType, nret), nil
}

// callPooled runs a mvm function on a runner Machine that has just been acquired from a pool.
func (m *Machine) callPooled(fval Value, funcType reflect.Type, args []reflect.Value) ([]reflect.Value, error) {
	m.mem = append(m.mem, fval)
	for _, a := range args {
		m.mem = append(m.mem, FromReflect(a))
	}
	narg := funcType.NumIn()
	nret := funcType.NumOut()
	if ip, ok := m.trampolineIP(narg, nret); ok {
		m.ip = ip
	} else {
		callIP := len(m.code)
		m.code = append(m.code, Instruction{Op: Call, A: int32(narg), B: int32(nret)})
		m.code = append(m.code, Instruction{Op: Exit})
		m.ip = callIP
	}
	m.fp = 0

	if err := m.Run(); err != nil {
		return nil, m.reentrantRunErr(err)
	}
	m.exitIfGoexited()
	return m.collectReturns(funcType, nret), nil
}

func (m *Machine) reentrantRunErr(runErr error) error {
	if m.panicking {
		if m.panicInfo != nil {
			return m.panicInfo
		}
		return &PanicError{Raw: m.panicRaw()}
	}
	return runErr
}

func (m *Machine) collectReturns(funcType reflect.Type, nret int) []reflect.Value {
	if nret == 0 {
		return nil
	}
	out := make([]reflect.Value, nret)
	for i := range out {
		// A native sink (io.Copy, io.ReadAll) compares the return against host io.EOF.
		if m.sentinels != nil && sentinelMapInterp != nil {
			if nv, ok := sentinelMapInterp(m, m.mem[i]); ok {
				out[i] = nv
				continue
			}
		}
		rv := m.mem[i].Reflect()
		if !rv.IsValid() {
			// A nil/zero value (e.g. nil error) must be typed for MakeFunc callers.
			rv = reflect.Zero(funcType.Out(i))
		} else if m.mem[i].IsIface() {
			// Unwrap Iface return values so MakeFunc callers see the concrete value.
			// IsIface handles both direct Iface and Iface inside an interface{} slot.
			rv = m.bridgeIface(m.mem[i].IfaceVal(), funcType.Out(i))
		} else if outType := funcType.Out(i); rv.Type() != outType {
			switch {
			case outType.Kind() == reflect.Interface:
				// Interface locals use interface{} internally; convert to the expected interface type.
				rv = interfaceToInterface(rv, outType)
			case outType.Kind() == reflect.Func && rv.Kind() != reflect.Func:
				// mvm func value returned where a native func is expected.
				rv = m.makeCallFunc(m.mem[i], outType)
			case rv.Type().ConvertibleTo(outType):
				// A loosely-typed numeric return must be converted to the declared return type.
				rv = rv.Convert(outType)
			}
		}
		out[i] = rv
	}
	return out
}

func (m *Machine) newGoroutine(fval Value, args []Value, spread bool) (panicked bool) {
	// Inline fast path: resolve addressable struct func fields (mirrors Call opcode).
	if fval.ref.Kind() == reflect.Func && fval.ref.CanAddr() {
		fval = m.resolveFuncField(fval)
	}
	rv := fval.ref
	if rv.Kind() == reflect.Interface && !rv.IsNil() {
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Func {
		// Native Go function: call via reflection in a plain goroutine.
		rv = runtype.Exportable(rv)
		in := make([]reflect.Value, len(args))
		for i, a := range args {
			in[i] = a.Reflect()
		}
		coerceInterfaceArgs(in, rv.Type(), spread)
		m.wrapFuncArgs(in, args, rv.Type(), 0, spread)
		if spread {
			in[len(in)-1] = m.unwrapVariadicIface(in[len(in)-1])
			go func() { rv.CallSlice(in) }()
		} else {
			go func() { rv.Call(in) }()
		}
		return false
	}

	// Resolve VM function address and closure heap.
	var nip int
	var heap []*Value
	if isNum(fval.ref.Kind()) {
		nip = int(fval.num)
	} else {
		switch v := fval.ref.Interface().(type) {
		case *methodFrame:
			nip, heap = v.code, v.slot[:]
		case Closure:
			nip, heap = v.Code, v.Heap
		case int:
			nip = v
		default:
			nip = int(fval.num)
		}
	}
	if nip == nilFuncAddr {
		m.raiseNilDeref()
		return true
	}

	m.ensureSharedTables()
	m.ensurePooledCode()

	// Pre-build the call frame: [fval, args..., deferHead, retIP+info, prevFP].
	// The return address targets the Exit sentinel baked in at trampBase+2.
	narg := len(args)
	frameBase := narg + 4
	exitAddr := m.pooledCodeBase + 2
	mem := make([]Value, frameBase, frameBase+16)
	mem[0] = fval
	copy(mem[1:], args)
	// mem[narg+1] is zero (deferHead)
	mem[narg+2] = Value{num: packRetIP(exitAddr, 0, frameBase)}
	mem[narg+3] = Value{num: 0} // prevFP = 0

	child := m.goroutineMachine(nip, frameBase, mem, heap)
	go child.runGoroutine()
	return false
}

// goroutineMachine returns the machine of a new goroutine, that starts at ip
// with the frame at fp of mem.
func (m *Machine) goroutineMachine(ip, fp int, mem []Value, heap []*Value) *Machine {
	if m.fault == nil {
		m.fault = newGoroutineFault(m.err, m.faultContinue)
	}
	m.fault.spawned.Store(true)
	return &Machine{
		globals:         m.globals,
		code:            m.pooledCode,
		baseCodeLen:     m.pooledCodeBase,
		trampBase:       m.pooledCodeBase,
		pooledCode:      m.pooledCode,
		pooledCodeBase:  m.pooledCodeBase,
		heap:            heap,
		ip:              ip,
		fp:              fp,
		mem:             mem,
		in:              m.in,
		out:             m.out,
		err:             m.err,
		debugIn:         m.debugIn,
		debugOut:        m.debugOut,
		MethodNames:     m.MethodNames,
		MethodFuncTypes: m.MethodFuncTypes,
		funcFields:      m.funcFields,
		funcWrappers:    m.funcWrappers,
		typesByRtype:    m.typesByRtype,
		interrupt:       m.interrupt,
		synthIfaces:     m.synthIfaces,
		life:            m.life,
		fault:           m.fault,
		panicFunc:       m.panicFunc,
		debugInfoFn:     m.debugInfoFn,
		PanicNilCompat:  m.PanicNilCompat,
		sentinels:       m.sentinels,
	}
}

// runGoroutine runs the machine of a goroutine.
func (m *Machine) runGoroutine() {
	// An unrecovered panic in an interpreted goroutine returns from Run as an error.
	// Go would crash the process; record it so main surfaces it.
	if err := m.Run(); err != nil {
		m.fault.goroutineError(err, m.panicFunc)
	}
}

// goBuiltin runs the builtin function of op in a new goroutine, for the go
// statement at ip. A panic is that of the goroutine: it starts unwinding a
// frame that has nothing else in it.
func (m *Machine) goBuiltin(op Op, args []Value, ip int) {
	m.ensureSharedTables()
	m.ensurePooledCode()
	const frameBase = 4 // [fval, deferHead, retIP+info, prevFP]
	mem := make([]Value, frameBase, frameBase+16)
	mem[2] = Value{num: packRetIP(m.pooledCodeBase+2, 0, frameBase)}
	child := m.goroutineMachine(ip, frameBase, mem, nil)
	go func() {
		if v, panicked := child.runBuiltin(op, args); panicked {
			child.panicVal, child.panicking = v, true
			child.ip = child.stageUnwind(ip, frameBase, mem)
			child.runGoroutine()
		}
	}()
}

// runBuiltin runs the builtin function of op, and returns the value that it
// panics with, if it does.
func (m *Machine) runBuiltin(op Op, args []Value) (v Value, panicked bool) {
	if op == Panic {
		return m.effectivePanicVal(args[0]), true
	}
	defer func() {
		if r := recover(); r != nil {
			v, panicked = FromReflect(reflect.ValueOf(normalizeOpPanic(r))), true
		}
	}()
	m.execBuiltinDeferred(op, 0, len(args), args)
	return Value{}, false
}

func clearValue(rv reflect.Value) {
	if rv = unwrapIface(rv); rv.IsValid() {
		rv.Clear()
	}
}

func (m *Machine) execBuiltinDeferred(op Op, base, narg int, mem []Value) {
	switch op {
	case Println, Print:
		args := make([]any, narg)
		for i := range narg {
			args[i] = mem[base+i].Interface()
		}
		if op == Println {
			_, _ = fmt.Fprintln(m.out, args...)
		} else {
			_, _ = fmt.Fprint(m.out, args...)
		}
	case ChanClose:
		mem[base].ref.Close()
	case DeleteMap:
		mem[base].ref.SetMapIndex(m.mapKey(mem[base].ref.Type().Key(), mem[base+1]), reflect.Value{})
	case CopySlice:
		m.copySlice(mem[base].ref, mem[base+1].ref)
	case Clear:
		clearValue(mem[base].Reflect())
	default:
		panic(fmt.Sprintf("unsupported deferred builtin opcode: %v", op))
	}
}

func snapshotArg(v Value) Value {
	if v.ref.CanAddr() {
		if isNum(v.ref.Kind()) {
			v.ref = reflect.Zero(v.ref.Type())
		} else {
			v.ref = reflect.ValueOf(v.ref.Interface())
		}
	}
	return v
}

// snapshotFuncVal captures a deferred func value at the defer statement by
// detaching it from an aliased slot (a func field or func var), so a later write
// that nils the slot is not seen when the call runs. The copy preserves type
// (New().Set, not ValueOf(.Interface())) to keep a VM closure's interface{int}
// encoding intact; Exportable allows copying from an unexported field.
func snapshotFuncVal(v Value) Value {
	if k := v.ref.Kind(); (k == reflect.Func || k == reflect.Interface) && v.ref.CanAddr() {
		nv := reflect.New(v.ref.Type()).Elem()
		nv.Set(runtype.Exportable(v.ref))
		v.ref = nv
	}
	return v
}

func detachByValueArgs(args []Value) {
	for i := range args {
		r := args[i].ref
		if !r.IsValid() {
			continue
		}
		var detach bool
		switch r.Kind() {
		case reflect.Struct, reflect.Array:
			// A struct/array is copied by value; detach unconditionally so the
			// callee's mutations stay local and the caller stays unmutated.
			detach = true
		case reflect.Slice, reflect.Map, reflect.Chan, reflect.Pointer, reflect.Func:
			// A reference-header value is also passed by value: only its header
			// is copied, the pointee is shared. The header copy matters only when
			// the arg aliases mutable storage (a field/index/var the callee can
			// reassign through a co-passed pointer); a non-addressable header is
			// already standalone, so detach just the addressable case.
			detach = r.CanAddr()
		}
		if !detach {
			continue
		}
		nv := reflect.New(r.Type()).Elem()
		nv.Set(runtype.Exportable(r))
		args[i].ref = nv
	}
}

// HeapSize returns the number of heap-allocated cells currently held by
// the machine's active closure context. Typically 0 between Run() calls;
// nonzero only mid-execution. Reported by FormatStats when nonzero.
func (m *Machine) HeapSize() int { return len(m.heap) }

// Top returns (but not remove)  the value on the top of machine stack.
func (m *Machine) Top() (v Value) {
	if l := len(m.mem); l > 0 {
		v = m.mem[l-1]
	} else if l := len(m.globals); l > 0 {
		// When the stack is empty, return the last global.
		v = m.globals[l-1]
	}
	return v
}

// StackLen returns the number of values left on the data stack.
func (m *Machine) StackLen() int { return len(m.mem) }

// PopExit removes the last machine code instruction if is Exit.
func (m *Machine) PopExit() {
	if l := len(m.code); l > 0 && m.code[l-1].Op == Exit {
		m.code = m.code[:l-1]
	}
}

// TrimCode drops m.code back to length n (a no-op if it is already <= n).
func (m *Machine) TrimCode(n int) {
	if n >= 0 && n < len(m.code) {
		m.code = m.code[:n]
		m.codeEpoch++
	}
}

// Vstring returns the string representation of a list of values.
func Vstring(lv []Value) string {
	var sb strings.Builder
	sb.WriteByte('[')
	appendValues(&sb, lv)
	sb.WriteByte(']')
	return sb.String()
}

func appendValues(sb *strings.Builder, lv []Value) {
	for i, v := range lv {
		if i > 0 {
			sb.WriteByte(' ')
		}
		if !v.ref.IsValid() {
			fmt.Fprintf(sb, "<%v>", v.num)
		} else {
			fmt.Fprintf(sb, "%v", v.Interface())
		}
	}
}

// funcValueUnsafe reads the funcval pointer out of an addressable func slot.
func funcValueUnsafe(fv reflect.Value) unsafe.Pointer {
	return *(*unsafe.Pointer)(fv.Addr().UnsafePointer())
}

func funcValuePtr(fv reflect.Value) uintptr { return uintptr(funcValueUnsafe(fv)) }

func funcDataPtr(w reflect.Value) uintptr {
	h := reflect.New(w.Type()).Elem()
	h.Set(w)
	return funcValuePtr(h)
}

func forceSettable(fv reflect.Value) reflect.Value {
	if !fv.CanSet() && fv.CanAddr() {
		fv = reflect.NewAt(fv.Type(), unsafe.Pointer(fv.UnsafeAddr())).Elem()
	}
	return fv
}

func (m *Machine) methodExprBypass(rv reflect.Value, allowed bool) (int, bool) {
	if !allowed || m.funcFields == nil || !m.funcFields.hasMethodExpr.Load() {
		return 0, false
	}
	if rv.Kind() != reflect.Func || rv.IsNil() {
		return 0, false
	}
	return m.funcFields.methodExprCode(funcDataPtr(rv))
}

func (m *Machine) wrappedFuncFor(p uintptr) (Value, bool) {
	pf, ok := m.funcFields.get(p)
	if !ok || !pf.ref.IsValid() {
		return Value{}, false
	}
	if m.funcFields.hasMethodExpr.Load() && pf.ref.CanInterface() {
		if _, isME := pf.ref.Interface().(methodExpr); isME {
			return Value{}, false
		}
	}
	return pf, true
}

func (m *Machine) resolveFuncField(v Value) Value {
	if v.ref.Kind() == reflect.Func && v.ref.CanAddr() && !v.ref.IsNil() && m.funcFields != nil {
		if pf, ok := m.wrappedFuncFor(funcValuePtr(v.ref)); ok {
			return pf // a method-expr wrapper yields ok=false, so v (the wrapper) falls through
		}
	}
	return v
}

func (m *Machine) recoverWrappedFunc(rv reflect.Value) (Value, bool) {
	// hasWrappers gates the funcDataPtr allocation + lock: skip when no recoverable
	// wrapper exists (cheap atomic, like methodExprBypass's hasMethodExpr).
	if m.funcFields == nil || !m.funcFields.hasWrappers.Load() || rv.Kind() != reflect.Func || rv.IsNil() {
		return Value{}, false
	}
	// funcDataPtr copies rv into a fresh slot, which panics on a read-only value.
	return m.wrappedFuncFor(funcDataPtr(runtype.Exportable(rv)))
}

func (m *Machine) setGoFuncField(fv, gf reflect.Value, val Value) {
	fv.Set(gf)
	fp := funcValueUnsafe(fv)
	if fp == nil {
		return
	}
	if m.funcFields == nil {
		m.funcFields = newFuncFieldsTable()
	}
	if gen := m.funcFields.setStrongKeep(uintptr(fp), val); gen != 0 {
		m.funcFields.cleanupStrong(fp, gen)
	}
}

// copySlice tolerates interpreted interface-element erasure: a variadic pack can yield a []interface{} where the destination is []NamedIface, which reflect.Copy rejects.
// Such slices are copied element-wise (setFuncField bridges each); others take reflect.Copy.
func (m *Machine) copySlice(dst, src reflect.Value) int {
	if src.Kind() == reflect.Slice {
		de, se := dst.Type().Elem(), src.Type().Elem()
		if de != se && de.Kind() == reflect.Interface && se.Kind() == reflect.Interface {
			n := min(dst.Len(), src.Len())
			for i := range n {
				m.setFuncField(dst.Index(i), FromReflect(src.Index(i)))
			}
			return n
		}
	}
	return reflect.Copy(dst, src)
}

// setFieldNum is the numeric case of setFuncField: it sets the numeric
// field fv to the numeric val, and reports whether it did. Like
// assignSlotNum, it lets the opcodes skip a call that suspends under goscript.
func setFieldNum(fv reflect.Value, val Value) bool {
	if !val.ref.IsValid() || !isNum(fv.Kind()) || !isNum(val.ref.Kind()) {
		return false
	}
	setNumReflect(fv, val.num)
	return true
}

func (m *Machine) setFuncField(fv reflect.Value, val Value) {
	if !val.ref.IsValid() {
		fv.Set(reflect.Zero(fv.Type()))
		return
	}
	val.ref = runtype.Exportable(val.ref)
	if pf, ok := val.ref.Interface().(MvmFunc); ok && fv.CanAddr() {
		m.setGoFuncField(fv, pf.GF, pf.Val)
		return
	}
	if fv.Kind() == reflect.Func && fv.CanAddr() {
		if gf := m.wrapForFunc(val, fv.Type()); gf.IsValid() {
			m.setGoFuncField(fv, gf, val)
		}
		return
	}
	if isNum(fv.Kind()) && isNum(val.ref.Kind()) {
		// Avoid reflect.Set type-mismatch when field and value are different numeric kinds.
		setNumReflect(fv, val.num)
		return
	}
	if fv.Kind() == reflect.Interface {
		if w, ok := m.unboxIfaceFor(val, fv.Type()); ok {
			fv.Set(w)
			return
		}
	}
	src := val.Reflect()
	if fv.Kind() == reflect.Interface && src.Kind() == reflect.Interface && src.Type() != fv.Type() {
		src = interfaceToInterface(src, fv.Type())
	}
	// Before AssignableTo below, which infinite-loops on recursive cross-universe rtypes.
	if src.IsValid() && src.Type() != fv.Type() {
		if r, ok := reinterpretSameLayout(src, fv.Type()); ok {
			fv.Set(r)
			return
		}
	}
	if src.IsValid() && src.Kind() == fv.Kind() && src.Type() != fv.Type() &&
		!src.Type().AssignableTo(fv.Type()) && src.Type().ConvertibleTo(fv.Type()) {
		src = src.Convert(fv.Type())
	}
	if src.IsValid() && ifaceSliceSplit(src.Type(), fv.Type()) {
		src = m.bridgeIfaceSliceTo(src, fv.Type())
	}
	fv.Set(src)
}

// reinterpretSameLayout coerces src to dst when file-by-file compilation built one
// Go type as two distinct rtypes (a methodless forward clone vs the canonical).
// Same kind+size+String means identical layout, so the reinterpret is sound.
// Only reached on the path that would otherwise panic in reflect.Set.
func reinterpretSameLayout(src reflect.Value, dst reflect.Type) (reflect.Value, bool) {
	st := src.Type()
	if st.Kind() != dst.Kind() || st.Size() != dst.Size() || st.String() != dst.String() {
		return reflect.Value{}, false
	}
	tmp := reflect.New(st)
	tmp.Elem().Set(src)
	return reflect.NewAt(dst, tmp.UnsafePointer()).Elem(), true
}

// unboxIfaceFor converts a boxed mvm Iface to a reflect value assignable to
// the interface type dst.
// Native concretes unwrap to raw Go values; interpreted concretes bridge for
// non-empty targets.
// ok is false when val is not a boxed Iface for an interface dst, or when the
// value must stay Iface-boxed to keep its interpreted type info.
func (m *Machine) unboxIfaceFor(val Value, dst reflect.Type) (reflect.Value, bool) {
	if dst.Kind() != reflect.Interface || !val.IsIface() {
		return reflect.Value{}, false
	}
	iv := val.IfaceVal()
	// Unwrap Iface for native types so reflect-based code sees raw Go values.
	// An interpreted named type whose rtype does not identify it, such as a
	// methodless named type with the rtype of its underlying type, keeps the
	// box, for its identity. The *Type of a pointer has the name of its
	// element, so a pointer is not one; nor is a type whose rtype the machine
	// maps back to it, as a generic instance, whose name is spelled
	// differently (Map#string#int, Map[string,int]).
	keepInterpreted := iv.Typ.Name != "" && iv.Typ.Rtype.Kind() != reflect.Pointer &&
		iv.Typ.Name != iv.Typ.Rtype.Name() && !isSynthOrSynthPtr(iv.Typ.Rtype) &&
		m.typeByRtype(iv.Typ.Rtype) == nil
	// Also keep a pointer to an interpreted interface.
	if !keepInterpreted && iv.Typ.Rtype.Kind() == reflect.Pointer &&
		iv.Typ.ElemType != nil && iv.Typ.ElemType.Rtype.Kind() == reflect.Interface &&
		len(iv.Typ.ElemType.IfaceMethods) > 0 {
		keepInterpreted = true
	}
	if iv.Typ.Rtype.Kind() == reflect.Func && !keepInterpreted {
		// Wrap as a callable typed with the named func rtype: method-bearing
		// ones carry their (synth-attached) methods natively, and a nil value
		// stays a TYPED nil so fmt still dispatches String (gc semantics).
		return m.wrapForFunc(iv.Val, iv.Typ.Rtype), true
	}
	if len(iv.Typ.Methods) == 0 && !keepInterpreted {
		// adoptNamedType: a typed const's runtime value keeps the underlying
		// rtype (the named type lives only in Iface.Typ), so retype it or the
		// eface loses the named identity (e.g. a `type T string` const stored
		// into an `any` field would assert as string, not T).
		return adoptNamedType(numReflect(iv.Typ.Rtype, iv.Val), iv.Typ.Rtype), true
	}
	// Native interface target: bridge so the mvm-typed concrete value is assignable.
	if dst.NumMethod() > 0 {
		// A synth interface field keeps the raw concrete (which satisfies dst on
		// wasm), not a native-boundary shim, so a later assertion still sees its
		// dynamic type (archive/zip's countWriter.w.(*bufio.Writer)).
		if !keepInterpreted && runtype.IsSynth(dst) {
			if c := adoptNamedType(numReflect(iv.Typ.Rtype, iv.Val), iv.Typ.Rtype); c.IsValid() && c.Type().AssignableTo(dst) {
				return c, true
			}
		}
		if w := m.bridgeIface(iv, dst); w.IsValid() {
			return w, true
		}
	} else if !keepInterpreted {
		// Empty-interface target: store the raw synth-typed concrete (a real eface),
		// not the boxed Iface struct, so native reflect/unsafe reads see a Go value.
		// An empty interface has no methods to bridge; the synth rtype carries the
		// concrete's methods and typeByRtype recovers the interpreted *Type.
		return adoptNamedType(numReflect(iv.Typ.Rtype, iv.Val), iv.Typ.Rtype), true
	}
	return reflect.Value{}, false
}

// promoteSlot retypes a func/interface{} box slot to its declared type and moves
// it to heap storage, so &slot is a stable *T (not a *interface{} aliasing the
// frame slot). A narrow interface (error) is bridged by assignSlot.
func (m *Machine) promoteSlot(slot *Value, dt reflect.Type) {
	if slot.ref.IsValid() && slot.ref.Type() == dt && slot.ref.CanAddr() {
		return
	}
	orig := *slot
	slot.ref = reflect.New(dt).Elem()
	slot.num = 0
	if nilEqual(orig) {
		return
	}
	// A boxed mvm Iface is not a Go eface; bridge it so &iface is a real
	// *T (unsafe access via protobuf pointerOfIface, correct dynamic type),
	// not a pointer to the Iface box assignSlot would store into interface{}.
	if dt.Kind() == reflect.Interface && orig.IsIface() {
		if cv := m.bridgeIface(orig.IfaceVal(), dt); cv.IsValid() {
			slot.ref.Set(cv)
		}
		return
	}
	m.assignSlot(slot, orig)
}

// setCell writes into a closure heap cell, coercing an untyped nil to the cell's
// typed zero (as assignSlot does for locals) so a later append/index on the cell
// does not read a zero Value.
// The cell always gets fresh addressable cell-owned storage (as HeapAlloc):
// it detaches a src owned elsewhere, and a non-addressable ref would make the
// next &var alias a detached copy and lose writes through it.
// Fresh (not in-place): Values already read from the cell alias its old
// storage and must keep snapshot semantics.
// Known gap: &var taken BEFORE a reassignment misses later writes.
func setCell(cell *Value, src Value) {
	// Write through the cell's existing storage: &capturedVar (CellGet;Addr)
	// aliases it, so rebinding the cell to fresh storage would strand that
	// pointer (sync TestOnceFuncPanic reads *calls the closure incremented).
	if cell.ref.IsValid() && cell.ref.CanSet() && src.ref.IsValid() && src.ref.Type() == cell.ref.Type() {
		if isNum(src.ref.Kind()) {
			setNumReflect(cell.ref, src.num)
		} else {
			cell.ref.Set(runtype.Exportable(src.ref))
		}
		cell.num = src.num
		return
	}
	if !src.ref.IsValid() && cell.ref.IsValid() {
		src.ref = reflect.Zero(cell.ref.Type())
	}
	if src.ref.IsValid() {
		rv := reflect.New(src.ref.Type()).Elem()
		if isNum(src.ref.Kind()) {
			setNumReflect(rv, src.num)
		} else {
			rv.Set(runtype.Exportable(src.ref))
		}
		src.ref = rv
	}
	*cell = src
}

// assignSlotNum is the numeric case of assignSlot: it assigns src to dst if
// src is numeric and dst does not hold a func, and reports whether it did.
// It never re-enters the interpreter, so the opcodes call it first and fall
// back to assignSlot, which can, only when it reports false (under goscript,
// calls of assignSlot suspend).
func assignSlotNum(dst *Value, src Value) bool {
	if !isNum(src.ref.Kind()) || dst.ref.Kind() == reflect.Func {
		return false
	}
	dst.num = src.num
	switch {
	case !dst.ref.CanSet():
		if dst.ref.IsValid() && isNum(dst.ref.Kind()) {
			break
		}
		dst.ref = src.ref
	case isNum(dst.ref.Kind()):
		setNumReflect(dst.ref, src.num)
	default:
		dst.ref.Set(src.Reflect())
	}
	return true
}

func (m *Machine) assignSlot(dst *Value, src Value) {
	if pf := m.resolveFuncField(src); pf != src {
		*dst = pf
		return
	}
	// Promoting a captured local to a heap cell stores the cell pointer into its slot.
	// That is a raw overwrite, never a reflect.Set into the slot's old typed value.
	if src.ref.Kind() == reflect.Pointer && src.ref.Type() == cellPtrRtype {
		*dst = src
		return
	}
	// Synth-iface slot in mvm eface form: a reflect copy would misread its rtype word as an itab.
	if src.ref.Kind() == reflect.Interface {
		if ifc, ok := mvmEfaceInSynthSlot(src.ref, src.ref.Type()); ok {
			src = Value{ref: reflect.ValueOf(ifc)}
		}
	}
	if dst.ref.Kind() == reflect.Func && dst.ref.CanAddr() {
		dst.num = src.num
		if gf := m.wrapForFunc(src, dst.ref.Type()); gf.IsValid() {
			m.setGoFuncField(dst.ref, gf, src)
		}
		return
	}
	if assignSlotNum(dst, src) {
		return
	}
	if !src.ref.IsValid() && dst.ref.IsValid() && isNum(dst.ref.Kind()) {
		dst.num = src.num
		if dst.ref.CanSet() {
			setNumReflect(dst.ref, src.num)
		}
		return
	}
	if !dst.ref.CanSet() {
		// Adopting a settable ref would alias storage owned elsewhere (e.g. a
		// global whose value was returned by a callee); a later assignment to
		// this slot would then write through it. Detach into fresh storage.
		// Reached when the slot was never materialized by New, e.g. a named
		// return whose first executed assignment is not the first textual one.
		if src.ref.CanSet() {
			r := reflect.New(src.ref.Type()).Elem()
			r.Set(src.ref)
			src.ref = r
		}
		dst.ref = src.ref
		return
	}
	s := src.ref
	if !s.IsValid() {
		s = reflect.Zero(dst.ref.Type())
	} else if dst.ref.Kind() == reflect.Interface && s.Kind() == reflect.Func && s.IsNil() {
		// A func variable's slot is an interface{} box; a typed nil func
		// stored in it would break `f == nil`. Other nilable kinds keep
		// their type: `var i any = []byte(nil)` must be non-nil.
		s = reflect.Zero(dst.ref.Type())
	}
	// A value read from an unexported field carries reflect's read-only flag, strip it.
	s = runtype.Exportable(s)
	// A promoted &iface local has a narrow native interface slot; an interpreted
	// value (vm.Iface, or interface{} box) is not assignable, so bridge it.
	if dt := dst.ref.Type(); dt.Kind() == reflect.Interface && s.IsValid() && !s.Type().AssignableTo(dt) {
		if src.IsIface() {
			s = m.bridgeIface(src.IfaceVal(), dt)
		} else if s.Kind() == reflect.Interface {
			s = runtype.Exportable(s.Elem())
		}
		if !s.IsValid() {
			s = reflect.Zero(dt)
		}
	}
	// Statically identical slice types whose runtime elems diverged (an erased
	// []interface{} vs a synth iface elem, e.g. an append result stored back
	// into a []protoreflect.ProtoMessage slot): rebuild element-wise.
	if dt := dst.ref.Type(); s.IsValid() && ifaceSliceSplit(s.Type(), dt) {
		s = m.bridgeIfaceSliceTo(s, dt)
	}
	dst.ref.Set(adoptNamedType(s, dst.ref.Type()))
}

// ifaceSliceSplit reports an erased-vs-synth iface slice materialization split:
// distinct, non-assignable slice types both carrying interface elems.
func ifaceSliceSplit(st, dt reflect.Type) bool {
	return st != dt && st.Kind() == reflect.Slice && dt.Kind() == reflect.Slice &&
		st.Elem().Kind() == reflect.Interface && dt.Elem().Kind() == reflect.Interface &&
		!st.AssignableTo(dt)
}

// bridgeIfaceSliceTo rebuilds src as a dt slice, bridging each elem (see
// ifaceSliceSplit); sharing the backing array is impossible across the split.
func (m *Machine) bridgeIfaceSliceTo(src reflect.Value, dt reflect.Type) reflect.Value {
	if src.IsNil() {
		return reflect.Zero(dt)
	}
	n := src.Len()
	out := reflect.MakeSlice(dt, n, n)
	for i := range n {
		m.setFuncField(out.Index(i), FromReflect(src.Index(i)))
	}
	return out
}

// adoptNamedType converts v to dt when only the named identity differs:
// an untyped-const load carries the native layout type, the destination a
// defined type's carrier rtype (`v = "lit"`, a map[NamedString]V literal key).
func adoptNamedType(v reflect.Value, dt reflect.Type) reflect.Value {
	if !v.IsValid() {
		return v
	}
	vt := v.Type()
	if vt == dt || v.Kind() != dt.Kind() || dt.Kind() == reflect.Interface {
		return v
	}
	// Duplicate identities of one recursive type (a re-Eval remints its
	// placeholder-built rtype): ConvertibleTo's structural walk has no cycle
	// check and would exhaust the stack, so reinterpret instead.
	if vt.String() == dt.String() && typeCycles(dt, nil) {
		if r, ok := reinterpretSameLayout(v, dt); ok {
			return r
		}
		return v
	}
	if vt.ConvertibleTo(dt) {
		return v.Convert(dt)
	}
	return v
}

// typeCycles reports whether t is self-referential (start with a nil path).
func typeCycles(t reflect.Type, path map[reflect.Type]bool) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan,
		reflect.Map, reflect.Struct, reflect.Func:
	default:
		return false
	}
	if path[t] {
		return true
	}
	if path == nil {
		path = map[reflect.Type]bool{}
	}
	path[t] = true
	defer delete(path, t)
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan:
		return typeCycles(t.Elem(), path)
	case reflect.Map:
		return typeCycles(t.Key(), path) || typeCycles(t.Elem(), path)
	case reflect.Struct:
		for f := range t.Fields() {
			if typeCycles(f.Type, path) {
				return true
			}
		}
	case reflect.Func:
		for in := range t.Ins() {
			if typeCycles(in, path) {
				return true
			}
		}
		for out := range t.Outs() {
			if typeCycles(out, path) {
				return true
			}
		}
	}
	return false
}

func setNumReflect(rv reflect.Value, num word) {
	switch rv.Kind() {
	case reflect.Bool:
		rv.SetBool(num != 0)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		rv.SetInt(int64(num))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		rv.SetUint(wordUint(num))
	case reflect.Float32, reflect.Float64:
		rv.SetFloat(wordFloat(num))
	}
}

func numSet(dst reflect.Value, src Value) {
	if isNum(dst.Kind()) && isNum(src.ref.Kind()) {
		setNumReflect(dst, src.num)
		return
	}
	s := src.Reflect()
	if !s.IsValid() {
		s = reflect.Zero(dst.Type())
	}
	dst.Set(adoptNamedType(s, dst.Type()))
}

func derefArray(v reflect.Value) reflect.Value {
	if v.Kind() == reflect.Pointer && v.Elem().Kind() == reflect.Array {
		return v.Elem()
	}
	return v
}

func numReflect(t reflect.Type, src Value) reflect.Value {
	if isNum(t.Kind()) && isNum(src.ref.Kind()) {
		r := reflect.New(t).Elem()
		setNumReflect(r, src.num)
		return r
	}
	return src.Reflect()
}

func mapKeyReflect(t reflect.Type, src Value) reflect.Value {
	rv := adoptNamedType(numReflect(t, src), t)
	if !rv.IsValid() {
		// Bare nil key literal: use the key type's zero value.
		return reflect.Zero(t)
	}
	if rv.IsValid() && rv.Kind() == reflect.Interface && t.Kind() == reflect.Interface &&
		rv.Type() != t && !rv.Type().AssignableTo(t) {
		if rv.IsNil() {
			return reflect.Zero(t)
		}
		if dv := rv.Elem(); dv.Type().AssignableTo(t) {
			return dv
		}
	}
	return rv
}

// mapKey prepares src as a reflect map key. An Iface key into an interface-typed
// map is unwrapped to its native concrete; the boxed struct would never collide.
func (m *Machine) mapKey(t reflect.Type, src Value) reflect.Value {
	if t.Kind() == reflect.Interface && src.IsIface() {
		if rv, ok := m.unboxIfaceFor(src, t); ok {
			return rv
		}
	}
	return mapKeyReflect(t, src)
}

// skip leading args are native method receivers: pass them through untouched.
// They are already-native values, so bridging is a no-op, and deep-unboxing a
// live receiver (e.g. an active http.ResponseWriter) walks native maps a
// concurrent goroutine may mutate, which is a data race.
func (m *Machine) bridgeArgs(in []reflect.Value, funcType reflect.Type, fn reflect.Value, skip int) []ifaceWriteback {
	var wb []ifaceWriteback
	var retyped []int // args relabeled to *synthIface; excluded from the unbox walk
	for i, rv := range in {
		if i < skip {
			continue
		}
		if !rv.IsValid() || rv.Type() != ifaceRtype {
			if rv.IsValid() && rv.Kind() == reflect.Interface && !rv.IsNil() &&
				rv.Elem().Type() == ifaceRtype {
				rv = rv.Elem()
			} else {
				continue
			}
		}
		ifc := rv.Interface().(Iface)
		if st := m.bridgePtrToIface(ifc, ifc.Val.Reflect(), fn); st.IsValid() {
			in[i] = st
			retyped = append(retyped, i)
			if !st.IsNil() && isSynthIfaceWriteTargetFunc(fn) {
				ptr := st.UnsafePointer()
				wb = append(wb, ifaceWriteback{ptr: ptr, st: st.Type().Elem(), before: *(*[2]uintptr)(ptr)})
			}
			continue
		}
		// A bare interpreted sentinel (io.EOF, fs.ErrNotExist) reaching a native
		// callee (syscall.Errno.Is) must arrive as the host value it compares by ==.
		if m.sentinels != nil && sentinelMapInterp != nil {
			if nv, ok := sentinelMapInterp(m, FromReflect(rv)); ok {
				in[i] = nv
				continue
			}
		}
		targetType := paramTypeFor(funcType, i)
		if targetType == nil {
			targetType = mtype.AnyRtype
		}
		in[i] = m.bridgeIface(ifc, targetType)
	}
	// Iface boxes nested in a composite arg leak into native reflect walks.
	// Skip args relabeled to *synthIface: their pointee is the caller's interface
	// cell in mvm form, which deepUnboxIface would misread as Go iface layout.
	for i, rv := range in {
		if i < skip || slices.Contains(retyped, i) {
			continue
		}
		if w, ch := m.deepUnboxIface(rv, 0, 0, nil); ch {
			in[i] = w
		}
	}
	return wb
}

func paramTypeFor(funcType reflect.Type, i int) reflect.Type {
	numIn := funcType.NumIn()
	switch {
	case funcType.IsVariadic() && i >= numIn-1:
		return funcType.In(numIn - 1).Elem()
	case i < numIn:
		return funcType.In(i)
	default:
		return nil
	}
}

// argParamType returns the type of the parameter of the argument i of the
// arguments in of a call of a func of type funcType: for the last argument
// of a call that passes the variadic arguments as a slice (spread), that
// of the slice.
func argParamType(funcType reflect.Type, in []reflect.Value, i int, spread bool) reflect.Type {
	if spread && funcType.IsVariadic() && i == len(in)-1 {
		return funcType.In(funcType.NumIn() - 1)
	}
	return paramTypeFor(funcType, i)
}

// coerceInterfaceArgs converts the arguments in of a call of a func of type
// funcType to the types of their parameters where they differ: interface
// values to their concrete values, and values of named or numeric types to
// the parameter type. spread is whether the call passes the variadic
// arguments as a slice (reflect.CallSlice), whose last argument is then
// that slice.
func coerceInterfaceArgs(in []reflect.Value, funcType reflect.Type, spread bool) {
	for i, rv := range in {
		if rv.IsValid() && !rv.CanInterface() {
			rv = runtype.Exportable(rv)
			in[i] = rv
		}
		paramType := argParamType(funcType, in, i, spread)
		if paramType == nil {
			continue
		}
		if !rv.IsValid() {
			in[i] = reflect.Zero(paramType)
			continue
		}
		if rv.Type() == paramType {
			continue
		}
		if rv.Kind() == reflect.Interface && rv.IsNil() && paramType.Kind() == reflect.Interface {
			in[i] = reflect.Zero(paramType)
			continue
		}
		if rv.Kind() == reflect.Interface && !rv.IsNil() {
			in[i] = rv.Elem()
		} else if rv.Kind() == paramType.Kind() || (isNum(rv.Kind()) && isNum(paramType.Kind())) {
			// Convert named types or across numeric kinds (e.g. int to time.Duration).
			in[i] = rv.Convert(paramType)
		}
	}
}

// wrapFuncArgs replaces the arguments in of a call of a native func of type
// funcType that are interpreted funcs passed for a func parameter by native
// funcs. args are the interpreted arguments, those of in from index np on:
// np is 1 when in[0] is a receiver that is not in args. spread is whether
// the call passes the variadic arguments as a slice (reflect.CallSlice),
// whose last argument is then that slice.
func (m *Machine) wrapFuncArgs(in []reflect.Value, args []Value, funcType reflect.Type, np int, spread bool) {
	for i := np; i < len(in); i++ {
		paramType := argParamType(funcType, in, i, spread)
		if paramType == nil || paramType.Kind() != reflect.Func {
			continue
		}
		if in[i].IsValid() && in[i].Type() == paramType {
			continue
		}
		if gf := m.wrapForFunc(args[i-np], paramType); gf.IsValid() {
			in[i] = gf
		}
	}
}

func (m *Machine) makeMethodCell(ifc Iface, method mtype.Method) (*Value, Value) {
	codeAddr := int(m.globals[method.Index].num)
	cell := new(Value)
	*cell = ifc.Val
	if path := method.Path; path != nil {
		rv := reflect.Indirect(ifc.Val.Reflect())
		for _, idx := range path {
			if rv.Kind() == reflect.Pointer {
				rv = rv.Elem()
			}
			rv = rv.Field(idx)
		}
		if method.PtrRecv && rv.CanAddr() {
			rv = runtype.Exportable(rv).Addr()
		}
		*cell = FromReflect(rv)
	}
	return cell, Value{ref: reflect.ValueOf(Closure{Code: codeAddr, Heap: []*Value{cell}})}
}

// MakeMethodCallable returns a mvm func Value suitable for Machine.CallFunc.
func (m *Machine) MakeMethodCallable(ifc Iface, method mtype.Method) Value {
	_, fval := m.makeMethodCell(ifc, method)
	return fval
}

// MethodByName returns the first resolved method named `name` reachable from t,
// binding ids through the Machine's program-global method-name table. The lookup
// itself is structural (mtype); the Machine supplies only the name table.
func (m *Machine) MethodByName(t *mtype.Type, name string) (mtype.Method, bool) {
	return mtype.MethodByName(t, m.MethodNames, name)
}

// Results of callIndirect.
const (
	callFrame    = iota // enter the interpreted code at nip
	callContinue        // resume at ip, already set
	callDone            // the native call is done, its results pushed
)

// callIndirect runs the Call opcode c on a func value fval that is not an
// interpreted code address, closure or method frame: a native func or
// method, called through reflect, or a method expression, which binds its
// receiver and enters the interpreted code at nip. It is out of runLoop to
// keep runLoop small (see runWarm), and shares its state the same way, with
// the argument count, written back by a deferred call: a native call can
// panic after changing the state.
func (m *Machine) callIndirect(c *Instruction, fval Value, fp int) (nip, ctl int) {
	mem, ip, sp, narg := m.tierMem, m.tierIP, m.tierSP, m.tierNarg
	defer func() { m.tierMem, m.tierIP, m.tierSP, m.tierNarg = mem, ip, sp, narg }()
	rv := fval.ref
	if rv.Kind() == reflect.Interface && !rv.IsNil() {
		rv = rv.Elem()
	}
	// Method-call sentinel: IfaceCall placed a boundHookCall on
	// the stack because the target method has a registered NativeMethodHook.
	var hookRecvType reflect.Type
	var hookMethod string
	var hookRecv reflect.Value
	if rv.IsValid() && rv.Type() == boundHookCallRtype {
		bhc := rv.Interface().(boundHookCall)
		rv = bhc.Fn
		hookRecvType = bhc.RecvType
		hookMethod = bhc.Method
		hookRecv = bhc.Recv
	}
	// Native method-table marker: call Unbound with Recv prepended
	var cncRecv reflect.Value
	if rv.IsValid() && rv.Type() == cachedNativeCallRtype {
		cnc := rv.Interface().(cachedNativeCall)
		rv = cnc.Unbound
		cncRecv = cnc.Recv
	}
	if rv.Kind() == reflect.Interface && !rv.IsNil() {
		rv = rv.Elem()
	}
	rv = runtype.Exportable(rv)
	if codeAddr, ok := m.methodExprBypass(rv, narg >= 1 && c.B&CallSpreadFlag == 0); ok {
		// Dispatch a method expression T.M through the interpreter:
		// bind the first arg as the receiver heap cell, drop it from
		// the arg list, then fall through to the closure frame setup.
		recv := mem[sp-narg+1]
		if k := recv.ref.Kind(); k == reflect.Struct || k == reflect.Array {
			nv := reflect.New(recv.ref.Type()).Elem() // value receiver gets a copy
			nv.Set(runtype.Exportable(recv.ref))
			recv.ref = nv
		}
		cell := new(Value)
		*cell = recv
		copy(mem[sp-narg+1:sp], mem[sp-narg+2:sp+1]) // shift args over receiver slot
		mem[sp] = Value{}
		sp--
		narg--
		m.heap = []*Value{cell}
		nip = codeAddr
	} else if rv.Kind() == reflect.Func {
		if rv.Pointer() == goexitFuncPC {
			// runtime.Goexit: unwind this goroutine's interpreted frame
			// chain running its defers, then terminate. recover() in a
			// defer sees no panic and returns nil (Go semantics).
			sp -= narg + 1
			m.goexiting = true
			ip = m.panicAddr()
			return 0, callContinue
		}
		funcType := rv.Type()
		np := 0
		if cncRecv.IsValid() {
			np = 1 // inline-cache call: receiver is arg 0 of the unbound func
		}
		in := make([]reflect.Value, narg+np)
		if np == 1 {
			in[0] = cncRecv
		}
		for i := range narg {
			in[i+np] = mem[sp-narg+1+i].Reflect()
		}
		ifaceWB := m.bridgeArgs(in, funcType, rv, np)
		coerceInterfaceArgs(in, funcType, c.B&CallSpreadFlag != 0)
		m.wrapFuncArgs(in, mem[sp-narg+1:sp+1], funcType, np, c.B&CallSpreadFlag != 0)
		sp -= narg + 1
		// Sync mem/fp/ip into the Machine so native funcs that
		// introspect the interpreter (e.g. the runtime.Callers
		// bridge) see live state. The local fp/ip remain
		// authoritative; this is a one-way push.
		m.mem, m.fp, m.ip = mem, fp, ip+1
		// Invoke the native func/method, converting any Go panic
		// into an mvm panic so an interpreted recover() can catch it.
		hook := lookupNativeMethodHook(hookRecvType, hookMethod)
		out, panicked := m.invokeNative(hook, hookRecv, rv, in, c.B&CallSpreadFlag != 0)
		if panicked {
			ip = m.stageUnwind(ip, fp, mem)
			return 0, callContinue
		}
		if ifaceWB != nil {
			m.normalizeIfaceWritebacks(ifaceWB)
		}
		for _, v := range out {
			if sp+1 >= len(mem) {
				mem = growStack(mem, sp, 1)
			}
			sp++
			mem[sp] = FromReflect(v)
		}
		return 0, callDone
	} else {
		nip = int(fval.num)
		m.heap = nil
	}
	return nip, callFrame
}
