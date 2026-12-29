package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
)

var tests = []struct {
	in  []byte
	err error
}{{[]byte("a"), nil}}

func main() {
	for _, tt := range tests {
		h := http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			fmt.Println(r.Method, tt.err)
		})
		r, _ := http.NewRequest("GET", "/", nil)
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
}

// Output:
// GET <nil>
