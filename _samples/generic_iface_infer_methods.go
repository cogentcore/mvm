package main

import "fmt"

type Hasher[T any] interface {
	Equal(a, b T) bool
}
type CI struct{}

func (CI) Equal(a, b int) bool { return a == b }

type CH[T comparable] struct{ x int }

func (CH[T]) Equal(a, b T) bool { return a == b }

func New[V any](h Hasher[V], n V) bool { return h.Equal(n, n) }
func New2[V any](h Hasher[V]) bool     { var a V; return h.Equal(a, a) }

func main() {
	fmt.Println(New(CI{}, 2))
	fmt.Println(New2(CI{}))
	fmt.Println(New2(CH[int]{}))
}

// Output:
// true
// true
// true
