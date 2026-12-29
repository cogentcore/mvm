package main

import "fmt"

type E struct{ a, b int }

func (e *E) Zero() *E { *e = *feZero; return e }

type P struct{ x E }

func (p *P) Set(b []byte) (*P, error) { p.x.a = int(b[0]); return p, nil }
func (p *P) Base() *P                 { p.x.Zero(); return p }
func (p *P) Chain() *P                { p.x.b = one; return p }
func NewP() *P                        { return &P{} }

var c1 = NewP().Chain()
var c2 = new(P).Set2().Chain()
var c3, err = f()
var c4 = *c3 + 1
var one = *new(int) + g()

func (p *P) Set2() *P  { return p }
func g() int           { return 1 }
func f() (*int, error) { x := two; return &x, nil }

var two = one + 1
var feZero = &E{0, 7}
var c5 = z2 + 1
var z1, z2 = f2()

func f2() (int, int) { return two, two }

func main() { fmt.Println(c1.x, c2.x, *c3, c4, err, c5, z1) }

// Output:
// {0 1} {0 1} 2 3 <nil> 3 2
