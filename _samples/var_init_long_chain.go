package main

type B struct{ n int }

func (b *B) A(i int) *B { b.n += i; return b }

// The order of the variables needs the methods of the chain, which took a time
// that is exponential in its length.
var (
	x = y
	y = f()
)

func f() int {
	b := &B{}
	return b.
		A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).
		A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).
		A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).
		A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).A(1).n
}

func main() { println(x, y) }

// Output:
// 40 40
