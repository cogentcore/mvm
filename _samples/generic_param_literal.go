package main

// Composite literals of a type parameter whose type argument is a map or a
// slice, including one with the name of another type.

type M []string

type Named map[string]int

func define[M ~map[string]int](m M) M {
	n := M{}
	n["a"] = 1
	return n
}

func assign[M ~map[string]int](m M) (n M) {
	if n == nil {
		n = M{}
	}
	n["a"] = 1
	return n
}

func elems[S ~[]int](s S) S { return S{4, 5, 6} }

func keyed[S ~[]int](s S) S { return S{5: 1} }

func nested[M ~map[string][]int](m M) M { return M{"a": {1, 2}, "b": {3}} }

func slices[S ~[]E, E any](a, b E) []S { return []S{{a, b}, S{b}} }

func main() {
	println(len(define(map[string]int{})), len(define(Named{})), len(assign(Named(nil))))
	println(elems([]int{})[2], len(keyed([]int{})), len(M{"q", "r"}))
	n := nested(map[string][]int{})
	println(len(n), len(n["a"]), n["b"][0])
	s := slices[[]int](7, 8)
	println(len(s), s[0][1], s[1][0])
}

// Output:
// 1 1 1
// 6 6 2
// 2 2 3
// 2 8 8
