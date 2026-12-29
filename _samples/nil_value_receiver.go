package main

import "fmt"

type St interface{ String() string }
type I struct{ a int }

func (i I) String() string { return "x" }

func f(s St) string { return s.String() }

func main() {
	defer func() { fmt.Println("rec", recover()) }()
	var i *I
	var s St = i
	func() {
		defer func() { fmt.Println("rec1", recover()) }()
		fmt.Println(s.String())
	}()
	func() {
		defer func() { fmt.Println("rec2", recover()) }()
		St(i).String()
	}()
	func() {
		defer func() { fmt.Println("rec3", recover()) }()
		_ = St(i).String()
	}()
	func() {
		defer func() { fmt.Println("rec4", recover()) }()
		s.String()
	}()
	fmt.Println(f(i))
}

// Output:
// rec1 runtime error: invalid memory address or nil pointer dereference
// rec2 runtime error: invalid memory address or nil pointer dereference
// rec3 runtime error: invalid memory address or nil pointer dereference
// rec4 runtime error: invalid memory address or nil pointer dereference
// rec runtime error: invalid memory address or nil pointer dereference
