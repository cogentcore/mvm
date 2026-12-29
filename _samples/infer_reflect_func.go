package main

import (
	"fmt"
	"io"
	"net/rpc"
	"reflect"
)

type BuiltinTypes struct{}

func (BuiltinTypes) Map(i int, reply *map[int]int) error { (*reply)[i] = i; return nil }
func (BuiltinTypes) Slice(i int, reply *[]int) error     { *reply = append(*reply, i); return nil }

type Args struct{ A int }
type Arith int

func (t *Arith) Scan(args string, r *Args) (err error) { _, err = fmt.Sscan(args, &r.A); return }
func (t *Arith) Mul(args *Args, r *Args) error         { r.A = args.A * 2; return nil }
func (t *Arith) SleepMilli(args *Args, r *Args) error  { return nil }

func show(x any) {
	t := reflect.TypeOf(x)
	fmt.Println(t, t.NumMethod())
	for i := range t.NumMethod() {
		fmt.Println("  ", t.Method(i).Name, t.Method(i).Type)
	}
}

func main() {
	show(BuiltinTypes{})
	show(new(BuiltinTypes))
	show(new(Arith))
	_ = io.EOF
	s := rpc.NewServer()
	fmt.Println(s.Register(new(Arith)), s.RegisterName("b", BuiltinTypes{}))
}

// Output:
// main.BuiltinTypes 2
//    Map func(main.BuiltinTypes, int, *map[int]int) error
//    Slice func(main.BuiltinTypes, int, *[]int) error
// *main.BuiltinTypes 2
//    Map func(*main.BuiltinTypes, int, *map[int]int) error
//    Slice func(*main.BuiltinTypes, int, *[]int) error
// *main.Arith 3
//    Mul func(*main.Arith, *main.Args, *main.Args) error
//    Scan func(*main.Arith, string, *main.Args) error
//    SleepMilli func(*main.Arith, *main.Args, *main.Args) error
// <nil> <nil>
