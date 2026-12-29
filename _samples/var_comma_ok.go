package main

import "fmt"

type K struct{ n int }

var m = map[string]int{"a": 4}
var v, ok = m["a"]
var ch = func() chan int { c := make(chan int, 1); c <- 5; return c }()
var r, ok2 = <-ch
var x any = &K{6}
var _, isK = x.(*K)

func main() { fmt.Println(v, ok, r, ok2, isK) }

// Output:
// 4 true 5 true true
