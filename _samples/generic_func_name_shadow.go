package main

import "fmt"

func cases[T any](n int, f func(i int) T) (s []T) {
	for i := range n {
		s = append(s, f(i))
	}
	return
}

func run[T any](cases []T) (n int) {
	for range cases {
		n++
	}
	for _, c := range cases {
		_ = c
		n++
	}
	return n + len(cases) + len(cases[1:])
}

func plain(cases []int) int { return cases[0] + len(cases) }

func main() {
	fmt.Println(run(cases(3, func(i int) string { return "a" })))
	fmt.Println(plain(cases(3, func(i int) int { return i + 7 })))
	run := func(i int) int { return i }
	fmt.Println(run(3))
}

// Output:
// 11
// 10
// 3
