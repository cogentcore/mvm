package main

import "fmt"

type Option interface{ filter(s int) string }
type wrap interface{ filter(s int) string }

type o1 struct{}

func (o1) filter(s int) string { return fmt.Sprint("o", s) }

func main() {
	opts := []Option{struct{ Option }{o1{}}, struct{ Option }{}, struct{ wrap }{o1{}}}
	fmt.Println(opts[0].filter(3), opts[2].filter(4), len(opts))
	m := map[string]Option{"a": struct{ Option }{o1{}}}
	fmt.Println(m["a"].filter(5))
	type T struct{ o Option }
	t := T{struct{ Option }{o1{}}}
	fmt.Println(t.o.filter(6))
}

// Output:
// o3 o4 3
// o5
// o6
