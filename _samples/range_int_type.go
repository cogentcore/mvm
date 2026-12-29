package main

import "fmt"

const ml = 4

func main() {
	b := make([]byte, 600)
	w := make([]byte, 700)
	n := int32(copy(w[1:], b))
	loops := (n + 256 - ml) / 256
	fmt.Printf("%T %T\n", n, loops)
	for j := range loops {
		startindex := j * 256
		end := min(startindex+256+ml-1, n)
		fmt.Printf("%T %T\n", startindex, end)
		for i := range w[:2] {
			di := int32(i) + startindex
			fmt.Println(di)
		}
	}
}

// Output:
// int32 int32
// int32 int32
// 0
// 1
// int32 int32
// 256
// 257
// int32 int32
// 512
// 513
