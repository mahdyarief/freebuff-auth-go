package runs

import (
	"testing"
)

func TestStore_ListEmpty(t *testing.T) {
	s := &Store{}
	// Without FREEBUFF_AUTH_HOME, List returns nil.
	out, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if out != nil {
		t.Fatal("expected nil list")
	}
}

func TestStore_ArgsHashStable(t *testing.T) {
	h1 := ArgsHash([]string{"--", "--help"})
	h2 := ArgsHash([]string{"--", "--help"})
	if h1 != h2 {
		t.Fatalf("expected stable hash, got %s != %s", h1, h2)
	}
	if ArgsHash([]string{}) == ArgsHash([]string{"x"}) {
		t.Fatal("different args should differ")
	}
}
