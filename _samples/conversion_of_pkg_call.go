package main

import "time"

func main() {
	n := 3
	println(float64(n)*time.Duration(2e9).Seconds(), int64(n)*time.Time{}.Unix())
}

// Output:
// 6 -186406790400
