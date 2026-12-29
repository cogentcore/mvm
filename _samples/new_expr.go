package main

import (
	"errors"
	"fmt"
)

type N uint8

const K N = 3

type T struct{ a, b int }

func main() {
	var n int32 = 2
	for j := range n {
		fmt.Printf("%T %v\n", j, j)
	}
	for j := range N(2) {
		fmt.Printf("%T %v\n", j, j+K)
	}
	for j := range K {
		fmt.Printf("%T %v\n", j, j)
	}
	for j := range 2 {
		fmt.Printf("%T %v\n", j, j)
	}
	for j := range uint64(2) {
		defer func() { fmt.Printf("%T %v\n", j, j) }()
	}
	for range int64(-1) {
		fmt.Println("no")
	}
	var i int8
	for i = range 5 {
	}
	fmt.Println(i)
	p := new(5)
	*p++
	f := new(1.5)
	s := new("a" + "b")
	e := new(error(errors.New("x")))
	fn := new(func(i int) int { return i * 2 })
	t := new(T{1, 2})
	t.a = 7
	fmt.Println(*p, *f, *s, *e, (*fn)(4), *t, *new(K))
	fmt.Printf("%T %T %T %T\n", p, e, t, new(K))
	b := new(3 > 2)
	fmt.Println(*b, *new(int), *new(*t))
}

// Output:
// int32 0
// int32 1
// main.N 3
// main.N 4
// main.N 0
// main.N 1
// main.N 2
// int 0
// int 1
// 4
// 6 1.5 ab x 8 {7 2} 3
// *int *error *main.T *main.N
// true 0 {7 2}
// uint64 1
// uint64 0
