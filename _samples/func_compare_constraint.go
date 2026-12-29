package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

func Map[T, U any](s []T, f func(T) U) []U {
	var r []U
	for _, x := range s {
		r = append(r, f(x))
	}
	return r
}

func pair[T any](x T) []T { return []T{x, x} }
func id[T any](x T) T     { return x }

func main() {
	s := []string{"b", "a"}
	slices.SortFunc(s, cmp.Compare)
	fmt.Println(s, Map(s, id), Map(s, pair), Map([]int{1}, pair))
	slices.SortFunc(s, strings.Compare)
	fmt.Println(slices.IsSortedFunc([]int{1, 2}, cmp.Compare[int]))
}

// Output:
// [a b] [a b] [[a a] [b b]] [[1 1]]
// true
