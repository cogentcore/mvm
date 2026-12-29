package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/textproto"
)

type faker struct{ io.ReadWriter }

func (f faker) Close() error { return nil }

type req struct {
	Method string           `json:"method"`
	Params *json.RawMessage `json:"params"`
	Id     *json.RawMessage `json:"id"`
}

func (r *req) reset() { r.Method = "" }

func main() {
	var in, out bytes.Buffer
	in.WriteString("220 hello\r\n")
	var f faker
	f.ReadWriter = struct {
		io.Reader
		io.Writer
	}{&in, &out}
	c := textproto.NewConn(f)
	code, msg, err := c.ReadResponse(220)
	fmt.Println(code, msg, err)

	pr, pw := io.Pipe()
	type pipe struct {
		io.Reader
		io.Writer
		io.Closer
	}
	p := pipe{pr, pw, pw}
	go func() { pw.Write([]byte(`{"method":"x"}`)) }()
	var r req
	r.reset()
	fmt.Println(json.NewDecoder(p).Decode(&r), r.Method)
}

// Output:
// 220 hello <nil>
// <nil> x
