package main

import (
	"cmp"
	"fmt"
	"go/ast"
	"slices"
)

type node[K comparable, V any] struct {
	up *ind[K, V]
	k  K
}
type ind[K comparable, V any] struct {
	node[K, V]
	parent *ind[K, V]
}

func newInd[K comparable, V any](p *ind[K, V]) *ind[K, V] { return &ind[K, V]{parent: p} }

type trie[K comparable, V any] struct{ root *ind[K, V] }

func (t *trie[K, V]) expand(p *ind[K, V]) *node[K, V] {
	n := newInd(p)
	top := n
	for range 2 {
		n = newInd(n)
	}
	return &top.node
}

func main() {
	var t trie[string, int]
	fmt.Println(t.expand(nil).k == "")
	ds := []ast.Decl{&ast.BadDecl{From: 5}, &ast.BadDecl{From: 2}}
	slices.SortFunc(ds, func(a, b ast.Decl) int { return cmp.Compare(a.Pos(), b.Pos()) })
	fmt.Println(ds[0].Pos())
}

// Output:
// true
// 2
