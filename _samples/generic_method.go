package main

import "fmt"

type R struct{ k uint64 }

type integer interface{ ~int | ~int64 | ~uint8 }

func (r *R) N[Int integer](n Int) Int { return Int(r.k) + n }

func (r R) Map[A, B any](a A, f func(A) B) B { return f(a) }

type Box[T any] struct{ v T }

func (b Box[T]) To[U any](f func(T) U) Box[U] { return Box[U]{f(b.v)} }

func main() {
	r := &R{4}
	fmt.Println(r.N(3), r.N(int64(5)), r.N[uint8](7))
	fmt.Println(r.Map("abc", func(s string) int { return len(s) }))
	fmt.Println(Box[int]{3}.To(func(i int) string { return fmt.Sprint(i, "!") }).v)
	fmt.Printf("%T\n", r.N(int64(5)))
}

// Output:
// 7 9 11
// 3
// 3!
// int64
