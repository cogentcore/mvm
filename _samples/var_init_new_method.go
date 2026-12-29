package main

import "fmt"

type E struct{ a, b int }

func (e *E) Zero() *E { *e = *feZero; return e }

type P struct{ x E }

func (p *P) Set(b []byte) (*P, error) { p.x.Zero(); p.x.a = int(b[0]); return p, nil }

var identity, _ = new(P).Set([]byte{3})
var feZero = &E{0, 7}

func main() { fmt.Println(identity.x) }

// Output:
// {3 7}
