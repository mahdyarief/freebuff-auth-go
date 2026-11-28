package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLintImports_FlagsForbiddenImport(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "internal", "history", "bad.go"), `package history

import "github.com/mahdyarief/freebuff-auth-go/internal/tokenstore"

var _ = tokenstore.ResolveStore
`)

	violations, err := LintImports(root)
	if err != nil {
		t.Fatalf("lint: %v", err)
	}
	if len(violations) != 1 {
		t.Fatalf("expected 1 violation, got %+v", violations)
	}
	if violations[0].Import != "github.com/mahdyarief/freebuff-auth-go/internal/tokenstore" {
		t.Fatalf("unexpected violation: %+v", violations[0])
	}
}

func TestLintImports_AllowsSafeImports(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "internal", "history", "good.go"), `package history

import "github.com/mahdyarief/freebuff-auth-go/internal/fsx"

var _ = fsx.PrivateDir
`)

	violations, err := LintImports(root)
	if err != nil {
		t.Fatalf("lint: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected no violations, got %+v", violations)
	}
}

func TestScanSecrets_FindsAndIgnoresSynthetic(t *testing.T) {
	root := t.TempDir()
	// Build the pattern at runtime so this test file does not match itself.
	secret := "sk-" + strings.Repeat("a", 30)
	write(t, filepath.Join(root, "fixture.go"), "package x\n\nvar token = \""+secret+"\"\n")
	write(t, filepath.Join(root, "synthetic.go"), "package x\n\nvar token = \"fake-token-1\"\n")

	findings, err := ScanSecrets(root)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %+v", findings)
	}
	if !strings.Contains(findings[0].File, "fixture.go") {
		t.Fatalf("wrong file flagged: %+v", findings[0])
	}
}

func TestCheckTestHomePaths(t *testing.T) {
	root := t.TempDir()
	// Built at runtime so this file does not match its own check.
	bad := "~/.config/" + "freebuff-auth/accounts.json"
	write(t, filepath.Join(root, "bad_test.go"), "package x\nconst p = \""+bad+"\"\n")
	write(t, filepath.Join(root, "good_test.go"), `package x
const p = "t.TempDir()"
`)

	violations, err := CheckTestHomePaths(root)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if len(violations) != 1 || !strings.Contains(violations[0].File, "bad_test.go") {
		t.Fatalf("expected only bad_test.go, got %+v", violations)
	}
}

func TestCheckDocs_ReportsMissing(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "README.md"), "readme")
	missing := CheckDocs(root)
	if len(missing) == 0 {
		t.Fatal("expected missing docs in an empty tree")
	}
	for _, rel := range missing {
		if rel == "README.md" {
			t.Fatal("README.md should not be reported missing")
		}
	}
}

func TestReport_FailsOnViolation(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "internal", "history", "bad.go"), `package history

import "github.com/mahdyarief/freebuff-auth-go/internal/registry"

var _ = registry.State{}
`)

	if err := Report(root); err == nil {
		t.Fatal("expected the report to fail on an architecture violation")
	}
}

// TestRepositoryPassesHarness runs the checks against this repository, so a
// forbidden import, a leaked secret, a missing doc or a real home path in a test
// fails `make verify`.
func TestRepositoryPassesHarness(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := Report(root); err != nil {
		t.Fatalf("repository harness failed: %v", err)
	}
}
