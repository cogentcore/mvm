package main

import "unsafe"

func loop[T byte | uintptr](a, b []T) int { return len(a) + len(b) }

func first[T any](p *T) T { return *p }

func main() {
	b := []byte{1, 2, 3}
	x := unsafe.Slice(&b[0], 2)
	y := unsafe.Slice(&b[1], 2)
	println(loop(x, y), first(unsafe.SliceData(b)))
}

// Output:
// 4 1
