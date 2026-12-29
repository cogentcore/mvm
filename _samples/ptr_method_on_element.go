package main

import "fmt"

type H uint32

func (h *H) set(v uint16, n uint8) { *h = H(n) | H(v)<<8 }
func (h H) get() int               { return int(h) }

type S struct {
	c []H
	a [3]H
	h H
	p *H
}

type N struct{ l uint16 }

func (s *S) do(l []N) {
	for i, n := range l {
		s.c[n.l].set(uint16(i), 1)
	}
}

func main() {
	s := &S{c: make([]H, 4), p: new(H)}
	s.c[1].set(1, 1)
	s.a[1].set(1, 1)
	s.h.set(1, 1)
	s.p.set(1, 1)
	fmt.Println(s.c, s.a, s.h, *s.p)
	s.do([]N{{2}, {3}})
	fmt.Println(s.c)
	c := make([]H, 2)
	c[1].set(2, 2)
	i := 0
	c[i].set(3, 3)
	var x H
	x.set(4, 4)
	var a [2]H
	a[i].set(1, 1)
	fmt.Println(c, x, x.get(), a, c[1].get())
}

// Output:
// [0 257 0 0] [0 257 0] 257 257
// [0 257 1 257]
// [771 514] 1028 1028 [257 0] 514
