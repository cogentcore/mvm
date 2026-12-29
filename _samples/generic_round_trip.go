package main

import "fmt"

type enc interface{ Encap() string }
type dec[E enc] interface {
	Encapsulation() E
	Decap(string) string
}
type E1 struct{ s string }

func (e *E1) Encap() string { return e.s }

type D1 struct{ e E1 }

func (d *D1) Encapsulation() *E1    { return &d.e }
func (d *D1) Decap(s string) string { return "d" + s }
func newD() (*D1, error)            { return &D1{E1{"x"}}, nil }
func newE(b []byte) (*E1, error)    { return &E1{string(b)}, nil }
func newDb(b []byte) (*D1, error)   { return &D1{E1{string(b)}}, nil }

func main() { round(newD, newE, newDb) }

func round[E enc, D dec[E]](gen func() (D, error), ne func([]byte) (E, error), nd func([]byte) (D, error)) {
	d, err := gen()
	if err != nil {
		panic(err)
	}
	ek := d.Encapsulation()
	fmt.Println(d.Decap(ek.Encap()))
	e, _ := ne([]byte("yy"))
	fmt.Println(e.Encap())
	d2, _ := nd([]byte("zz"))
	fmt.Println(d2.Decap("q"))
}

// Output:
// dx
// yy
// dq
