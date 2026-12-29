package main

import (
	"fmt"
	"reflect"
)

type Base struct{ n int }

func (b *Base) Add[T ~int | ~float64](v T) T { b.n++; return v + T(b.n) }

type Outer struct {
	Base
	name string
}

type List[E any] struct{ items []E }

func (l *List[X]) Fold[A any](init A, f func(A, X) A) A {
	for _, it := range l.items {
		init = f(init, it)
	}
	return init
}

func (l *List[X]) Rev[K comparable, V any](k K, v V) map[K][]X {
	if len(l.items) > 3 {
		return l.Rev[K, string](k, "x")
	}
	return map[K][]X{k: l.items}
}

type My int

type Str interface{ String() string }

func (m My) String() string         { return "my" }
func (m My) Conv[S Str](s S) string { return s.String() + m.String() }

func gen[T any](l *List[T]) int { return l.Fold(0, func(a int, _ T) int { return a + 1 }) }

func main() {
	o := Outer{name: "o"}
	fmt.Println(o.Add(2), o.Add(1.5), o.Base.Add[My](4) == 7, o.n)
	l := &List[string]{[]string{"a", "b"}}
	fmt.Println(l.Fold("", func(a, s string) string { return s + a }), l.Fold(0, func(n int, s string) int { return n + len(s) }))
	fmt.Println(l.Rev(3, 4.5), gen(l), gen(&List[float64]{[]float64{1}}))
	fmt.Println(My(2).Conv(My(3)))
	f := o.Add[int]
	fmt.Println(f(1), f(1))
	for i := range reflect.TypeOf(&o).NumMethod() {
		fmt.Println(reflect.TypeOf(&o).Method(i).Name)
	}
	fmt.Println(reflect.TypeOf(&o).NumMethod(), reflect.TypeOf(My(0)).NumMethod())
	g := (*Base).Add[float64]
	fmt.Println(g(&o.Base, 1))
}

// Output:
// 3 3.5 true 3
// ba 2
// map[3:[a b]] 2 1
// mymy
// 5 6
// 0 1
// 7
