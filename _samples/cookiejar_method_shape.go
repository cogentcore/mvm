package main

import (
	"fmt"
	"net/http"
	"net/url"
)

type entry struct{ a string }
type Jar struct {
	m map[string]map[string]entry
	l interface{ PublicSuffix(domain string) string }
}

func (j *Jar) Cookies(u *url.URL) (cookies []*http.Cookie)        { return j.cookies(u, 1) }
func (j *Jar) cookies(u *url.URL, n int) (cookies []*http.Cookie) { return nil }
func (j *Jar) SetCookies(u *url.URL, cookies []*http.Cookie)      {}
func New() (*Jar, error)                                          { return &Jar{}, nil }

func main() {
	jar, _ := New()
	c := &http.Client{
		Jar: jar,
	}
	fmt.Println(c.Jar != nil)
}

// Output:
// true
