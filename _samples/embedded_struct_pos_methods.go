package main

import (
	"cmp"
	"fmt"
	"go/ast"
	"slices"
)

func main() {
	comments := []*ast.CommentGroup{{List: []*ast.Comment{{Slash: 5, Text: "b"}}}, {List: []*ast.Comment{{Slash: 2, Text: "a"}}}}
	slices.SortFunc(comments, func(a, b *ast.CommentGroup) int { return cmp.Compare(a.Pos(), b.Pos()) })
	fmt.Println(comments[0].Pos(), comments[1].Pos())
	decls := []ast.Decl{&ast.GenDecl{TokPos: 7}, &ast.GenDecl{TokPos: 3}}
	slices.SortFunc(decls, func(a, b ast.Decl) int { return cmp.Compare(a.Pos(), b.Pos()) })
	fmt.Println(decls[0].Pos(), decls[1].Pos())
}

// Output:
// 2 5
// 3 7
