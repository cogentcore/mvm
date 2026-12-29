package main

import "net"

type set[T *net.IPNet | string, V net.IP | string] struct{ s []T }

func (n *set[T, V]) add(t T) { n.s = append(n.s, t) }

type num[P *int,] struct{ p P }

func main() {
	var s set[string, string]
	s.add("a")
	println(len(s.s))
	i := 3
	println(*num[*int]{&i}.p)
}

// Output:
// 1
// 3
