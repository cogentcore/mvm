package main

import "fmt"

type enc interface{ Encap() string }
type dec[E enc] interface {
	Encapsulation() E
}
type E1 struct{ s string }

func (e *E1) Encap() string { return e.s }

type D1 struct{ e E1 }

func (d *D1) Encapsulation() *E1 { return &d.e }

func round[E enc, D dec[E]](d D) { fmt.Println(d.Encapsulation().Encap()) }

func main() { round[*E1, *D1](&D1{E1{"x"}}); round(&D1{E1{"y"}}) }

// Output:
// x
// y
