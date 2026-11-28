package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// goldenPath is a hand-written fixture in the Rust v0.2.0 v1 schema. It exists
// so any change to the registry encoding shows up as a failing round trip.
const goldenPath = "testdata/rust-v0.2.0/accounts.json"

// v1Keys are the only fields accounts.json v1 may contain. Rust deserialisers
// know exactly these, so adding a field here would silently break rollback.
var v1Keys = map[string]bool{
	"version": true, "accounts": true, "active": true,
	"previous": true, "original_discovered": true,
}

var v1AccountKeys = map[string]bool{
	"key": true, "user_id": true, "email": true, "name": true, "alias": true,
	"config_dir": true, "original": true, "created_at_unix": true,
}

func TestGolden_RustFixtureLoads(t *testing.T) {
	state, err := ReadState(goldenPath)
	if err != nil {
		t.Fatalf("reading the golden fixture: %v", err)
	}

	if state.Version != 1 {
		t.Fatalf("expected version 1, got %d", state.Version)
	}
	if len(state.Accounts) != 3 {
		t.Fatalf("expected 3 accounts, got %d", len(state.Accounts))
	}

	wantOrder := []string{"user-rust-aaa", "user-rust-bbb", "user-rust-ccc"}
	for i, want := range wantOrder {
		if state.Accounts[i].UserID != want {
			t.Fatalf("account %d out of order: got %q, want %q", i, state.Accounts[i].UserID, want)
		}
	}
	if state.Accounts[0].Alias != "work" {
		t.Fatalf("alias lost: %+v", state.Accounts[0])
	}
	if !state.Accounts[2].Original {
		t.Fatalf("original flag lost: %+v", state.Accounts[2])
	}
	if state.Accounts[0].CreatedAtUnix != 1700000001 || state.Accounts[2].CreatedAtUnix != 1700000003 {
		t.Fatalf("created_at_unix lost: %+v", state.Accounts)
	}
	if state.Active != "8b3e3f40-5c6d-4e7f-a01b-2c3d4e5f6071" {
		t.Fatalf("active lost: %q", state.Active)
	}
	if state.Previous != "6f1c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f" {
		t.Fatalf("previous lost: %q", state.Previous)
	}
	if !state.OriginalDiscovered {
		t.Fatal("original_discovered lost")
	}
}

// TestGolden_RoundTripIsByteIdentical proves the writer emits exactly the same
// v1 document it read: no field is dropped, reordered or reformatted.
func TestGolden_RoundTripIsByteIdentical(t *testing.T) {
	original, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}

	state, err := ReadState(goldenPath)
	if err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "accounts.json")
	if err := WriteState(dst, &state); err != nil {
		t.Fatalf("writing state: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != string(original) {
		t.Fatalf("round trip changed the file.\n--- fixture ---\n%s\n--- written ---\n%s", original, got)
	}
}

// TestGolden_JsonUsesOnlyV1Keys guards against adding fields that the Rust
// parser does not know about.
func TestGolden_JsonUsesOnlyV1Keys(t *testing.T) {
	state, err := ReadState(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "accounts.json")
	if err := WriteState(dst, &state); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatal(err)
	}
	for key := range top {
		if !v1Keys[key] {
			t.Fatalf("unexpected top-level key %q; v1 must stay compatible", key)
		}
	}

	var accounts []map[string]json.RawMessage
	if err := json.Unmarshal(top["accounts"], &accounts); err != nil {
		t.Fatal(err)
	}
	for _, acc := range accounts {
		for key := range acc {
			if !v1AccountKeys[key] {
				t.Fatalf("unexpected account key %q; v1 must stay compatible", key)
			}
		}
	}
}

// TestGolden_UnknownFieldIsTolerated makes sure a newer file (or one written by
// a future Rust build) still loads instead of wiping the registry.
func TestGolden_UnknownFieldIsTolerated(t *testing.T) {
	data, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["some_future_setting"] = "x"
	accounts := doc["accounts"].([]any)
	accounts[0].(map[string]any)["future_flag"] = true

	patched, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "accounts.json")
	if err := os.WriteFile(path, append(patched, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	state, err := ReadState(path)
	if err != nil {
		t.Fatalf("unknown fields must not break reading: %v", err)
	}
	if len(state.Accounts) != 3 {
		t.Fatalf("expected 3 accounts, got %d", len(state.Accounts))
	}
}

func TestGolden_ResolveIndexMatchesRustSemantics(t *testing.T) {
	state, err := ReadState(goldenPath)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		query string
		want  int
	}{
		{"1", 0},
		{"3", 2},
		{"work", 0},
		{"aaa@example.test", 0},
		{"user-rust-bbb", 1},
		{"-", 0}, // previous
	}
	for _, tc := range cases {
		idx, err := ResolveIndex(&state, tc.query)
		if err != nil {
			t.Fatalf("ResolveIndex(%q): %v", tc.query, err)
		}
		if idx != tc.want {
			t.Fatalf("ResolveIndex(%q) = %d, want %d", tc.query, idx, tc.want)
		}
	}
}
