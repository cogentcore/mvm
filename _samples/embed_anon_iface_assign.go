package main

type Option interface{ filter(s int) string }
type o1 struct{}

func (o1) filter(s int) string { return "o" }

func main() {
	opts := []Option{o1{}}
	println(opts[0].filter(3))
	opts = append(opts, struct{ Option }{o1{}})
	println(opts[1].filter(3))
	var o Option = struct{ Option }{o1{}}
	opts[0] = o
	println(opts[0].filter(3))
	opts = []Option{struct{ Option }{o1{}}}
	println(opts[0].filter(3))
}

// Output:
// o
// o
// o
// o
