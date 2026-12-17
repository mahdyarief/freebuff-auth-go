package gateway

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"testing"
)

func TestNativeChatCompression(t *testing.T) {
	for _, n := range []int{1, 1023, 1024, 4096} {
		b := bytes.Repeat([]byte("a"), n)
		r, err := newNativeChatRequest(context.Background(), b)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil || int64(len(wire)) != r.ContentLength {
			t.Fatal("bad wire length")
		}
		if n >= 1024 {
			if r.Header.Get("Content-Encoding") != "gzip" {
				t.Fatal("missing encoding")
			}
			z, err := gzip.NewReader(bytes.NewReader(wire))
			if err != nil {
				t.Fatal(err)
			}
			wire, err = io.ReadAll(z)
			z.Close()
			if err != nil {
				t.Fatal(err)
			}
		} else if r.Header.Get("Content-Encoding") != "" {
			t.Fatal("unexpected encoding")
		}
		if !bytes.Equal(wire, b) {
			t.Fatal("payload changed")
		}
	}
}
