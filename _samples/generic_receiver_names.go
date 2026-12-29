package main

type L[E, F any] struct {
	i []E
	f F
}

func (l *L[X, _]) Get() X       { var x X = l.i[0]; return x }
func (l *L[F, E]) Swap() (E, F) { return l.f, l.i[0] }

func main() {
	l := &L[string, int]{[]string{"a"}, 2}
	println(l.Get())
	a, b := l.Swap()
	println(a, b)
}

// Output:
// a
// 2 a
