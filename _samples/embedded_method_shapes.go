package main

import (
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"hash"
)

type aead interface {
	cipher.AEAD
	explicitNonceLen() int
}
type cbcMode interface {
	cipher.BlockMode
	SetIV([]byte)
}
type pre struct {
	nonce [12]byte
	aead  cipher.AEAD
}

func (f *pre) NonceSize() int        { return 8 }
func (f *pre) Overhead() int         { return f.aead.Overhead() }
func (f *pre) explicitNonceLen() int { return f.NonceSize() }
func (f *pre) Seal(out, nonce, plaintext, additionalData []byte) []byte {
	return f.aead.Seal(out, f.nonce[:], plaintext, additionalData)
}
func (f *pre) Open(out, nonce, ciphertext, additionalData []byte) ([]byte, error) {
	return f.aead.Open(out, f.nonce[:], ciphertext, additionalData)
}

func newAEAD() aead {
	b, _ := aes.NewCipher(make([]byte, 16))
	a, _ := cipher.NewGCM(b)
	return &pre{aead: a}
}

type half struct {
	cipher, next any
	mac          hash.Hash
}

func kind(c any) string {
	switch c := c.(type) {
	case cipher.Stream:
		return "stream"
	case aead:
		return fmt.Sprint("aead", c.explicitNonceLen())
	case cbcMode:
		return "cbc"
	}
	return "unknown"
}

func kind2(c any) string {
	switch c := c.(type) {
	case cipher.Stream:
		return "stream"
	case cipher.AEAD:
		return fmt.Sprint("AEAD", c.Overhead())
	}
	return "unknown"
}

func main() {
	h := &half{}
	h.next = newAEAD()
	h.cipher = h.next
	h.next = nil
	fmt.Println(kind(h.cipher), kind(newAEAD()), kind2(h.cipher))
	b, _ := aes.NewCipher(make([]byte, 16))
	h.cipher = cipher.NewCBCEncrypter(b, make([]byte, 16))
	fmt.Println(kind(h.cipher))
	var x any = newAEAD
	h.cipher = x.(func() aead)()
	fmt.Println(kind(h.cipher))
}

// Output:
// aead8 aead8 AEAD16
// cbc
// aead8
