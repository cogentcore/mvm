package main

import "fmt"

type U struct {
	a int
	p *U
}

func (u *U) Clone() *U {
	uc := new(*u)
	if u.p != nil {
		uc.p = new(*u.p)
	}
	return uc
}

type S8 []B
type B byte

func main() {
	u := &U{1, &U{2, nil}}
	c := u.Clone()
	c.a, c.p.a = 5, 6
	fmt.Println(u.a, u.p.a, c.a, c.p.a)
	pp := new(*U)
	fmt.Println(*pp == nil)
	x := 3
	q := new(x + 1)
	*q++
	fmt.Println(*q, x)
	w := []B("hello")
	fmt.Println(len(w), w, string(w), S8("hi"))
	r := []rune("hé")
	fmt.Println(r)
}

// Output:
// 1 2 5 6
// true
// 5 3
// 5 [104 101 108 108 111] hello [104 105]
// [104 233]
