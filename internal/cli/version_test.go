package cli

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	runErr := fn()
	w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	return string(out), runErr
}

func TestVersion_TextAndFlagForms(t *testing.T) {
	old := Version
	Version = "1.2.3"
	t.Cleanup(func() { Version = old })

	for _, args := range [][]string{{"version"}, {"--version"}, {"-V"}} {
		out, err := captureStdout(t, func() error { return Run(args) })
		if err != nil {
			t.Fatalf("%v: unexpected error %v", args, err)
		}
		if strings.TrimSpace(out) != "freebuff-auth 1.2.3" {
			t.Fatalf("%v: output = %q, want %q", args, out, "freebuff-auth 1.2.3")
		}
	}
}

func TestVersion_JSON(t *testing.T) {
	old := Version
	Version = "1.2.3"
	t.Cleanup(func() { Version = old })

	out, err := captureStdout(t, func() error { return Run([]string{"--json", "version"}) })
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	if !env.OK || env.Data.Version != "1.2.3" {
		t.Fatalf("envelope = %+v", env)
	}
}
