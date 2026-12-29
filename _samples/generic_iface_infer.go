package main

import "fmt"

type Hasher[T any] interface {
	Hash(h *int, v T)
	Equal(a, b T) bool
}
type CH[T comparable] struct{ _ [0]func() }

func (CH[T]) Hash(h *int, v T)  { *h++ }
func (CH[T]) Equal(a, b T) bool { return a == b }

type BF[V any] struct{ h Hasher[V] }

func New[V any](h Hasher[V], n int) *BF[V] { return &BF[V]{h} }
func NewC[V comparable](n int) *BF[V]      { return New(CH[V]{}, n) }

func main() {
	b := NewC[string](3)
	fmt.Println(b.h.Equal("a", "a"), New(CH[int]{}, 2).h.Equal(1, 2))
}

// Output:
// true false
