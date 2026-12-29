package main

import (
	"fmt"
	"go/types"
)

func f(t *types.Array) *types.Array {
	len := int64(4)
	*t = *types.NewArray(types.Typ[types.Int], len)
	return t
}

func main() { fmt.Println(f(new(types.Array))) }

// Output:
// [4]int
