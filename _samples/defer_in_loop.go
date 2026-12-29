package main

import "fmt"

func f(i int, c chan int) { c <- i }

func g(n int) (s int) {
	for i := 0; i < n; i++ {
		x := i
		defer func() { s += x }()
		c := make(chan int)
		go f(i, c)
		select {
		case v := <-c:
			s += v
		case <-make(chan int):
		}
	}
	return s
}

func main() { fmt.Println(g(1000)) }

// Output:
// 999000
