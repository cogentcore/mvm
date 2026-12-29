package main

type T struct {
	A func(string)
	B func()
	C func(int, bool) error
	D func(int) error
}

func c0[F func()](n, o F) F {
	if o == nil {
		return n
	}
	if n == nil {
		return o
	}
	return func() { o(); n() }
}

func c1[F func(A), A any](n, o F) F {
	if o == nil {
		return n
	}
	if n == nil {
		return o
	}
	return func(a A) { o(a); n(a) }
}

func c2[F func(A) R, A, R any](n, o F) F {
	if o == nil {
		return n
	}
	return func(a A) R { o(a); return n(a) }
}

func main() {
	t := &T{A: func(s string) { println("n", s) }, B: func() { println("nb") }, D: func(i int) error { println("d", i); return nil }}
	o := &T{A: func(s string) { println("o", s) }}
	t.A = c1(t.A, o.A)
	t.B = c0(t.B, o.B)
	t.D = c2(t.D, t.D)
	t.A("x")
	t.B()
	t.D(2)
}

// Output:
// o x
// n x
// nb
// d 2
// d 2
