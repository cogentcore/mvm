package main

import (
	"fmt"
	"sync"
)

// A builtin function can be the function of a go statement.
func main() {
	c := make(chan int)
	go close(c)
	<-c

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		d := make(chan struct{})
		go close(d)
		_, ok := <-d
		fmt.Println("closed:", !ok)
	}()
	wg.Wait()
	fmt.Println("ok")
}

// Output:
// closed: true
// ok
