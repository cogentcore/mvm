package main

import "fmt"

func f(
	a int,
	b string,
) (
	c string,
	err error,
) {
	return b + fmt.Sprint(a), nil
}

type T struct{}

func (T) M(
	a, b int,
) int {
	return a - b
}

func main() {
	fmt.Println(f(1, "x"))
	fmt.Println(T{}.M(3, 1))
	g := func(
		a int,
		b string,
	) (
		c string,
		d int,
	) {
		return b, a
	}
	fmt.Println(g(1, "y"))
	func(
		a int,
		b string,
	) {
		k := a + 1
		fmt.Println(a, b, k)
	}(4, "z")
	for i := range 2 {
		h := func(
			a int,
			b ...string,
		) {
			fmt.Println(a, b, i)
		}
		h(i, "u", "v")
	}
}

// Output:
// x1 <nil>
// 2
// y 1
// 4 z 5
// 0 [u v] 0
// 1 [u v] 1
