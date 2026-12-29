package main

import (
	"fmt"
	"reflect"
)

type u8 uint8

type um struct{ T bool }

func (u *um) Foo() {}

type bm byte

func (b bm) MarshalJSON() ([]byte, error) { return nil, nil }

func main() {
	for _, p := range []any{new([]um), new(*um), new(map[u8]string), new([]bm), new(map[um]bool), new([]u8)} {
		t := reflect.TypeOf(p)
		v := reflect.New(t.Elem()).Interface()
		fmt.Println(t, reflect.TypeOf(v) == t, reflect.DeepEqual(p, v), reflect.ValueOf(p).Elem().IsZero())
	}
}

// Output:
// *[]main.um true true true
// **main.um true true true
// *map[main.u8]string true true true
// *[]main.bm true true true
// *map[main.um]bool true true true
// *[]main.u8 true true true
