package main

// unsafe.Sizeof and unsafe.Alignof of an element, a nested field or a
// dereferenced field of a variable are constants, since the argument is not
// evaluated. golang.org/x/sys/unix has const siz = unsafe.Sizeof(mib[0]) on
// darwin, where mib is a nil named result.

import "unsafe"

type cint int32

type inner struct {
	b bool
	f float64
}

type outer struct {
	in  inner
	p   *int16
	arr [3]inner
}

var global [4]int16

func mib() (mib []cint, err error) {
	const siz = unsafe.Sizeof(mib[0])
	n := uintptr(12) * siz
	println(n)
	return
}

func main() {
	mib()

	var o outer
	const f = unsafe.Sizeof(o.in.b)
	const d = unsafe.Sizeof(*o.p)
	const e = unsafe.Sizeof(o.arr[1])
	const a = unsafe.Alignof(o.arr[1].f)
	println(f, d, e, a)

	const g = unsafe.Sizeof(global[1])
	var buf [g * 4]byte
	println(g, len(buf))
}

// Output:
// 48
// 1 2 16 8
// 2 8
