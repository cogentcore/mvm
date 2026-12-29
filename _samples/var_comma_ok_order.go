package main

import "fmt"

type K struct{ n int }
type C struct{ P any }

func parse(n int) C { return C{&K{n}} }

var (
	c1    = parse(1)
	k1, _ = c1.P.(*K)
	c2    = parse(2)
	k2, _ = c2.P.(*K)
)

func main() { fmt.Println(k1.n, k2.n) }

// Output:
// 1 2
