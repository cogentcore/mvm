package main

import "unsafe"

type T struct{ a, b int32 }

func main() {
	s := [3]T{{1, 2}, {3, 4}, {5, 6}}
	p := (*[1 << 45]T)(unsafe.Pointer(&s))[:3:3]
	println(len(p), p[1].b)
}

// Output:
// 3 4
