// Package harness holds repository checks that are cheap enough to run on every
// verify: architecture import rules, a secret scan over fixtures, and a docs
// checklist. It is used by `make harness` and by its own tests.
package harness

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// forbiddenImports maps a package directory (relative to the module root) to
// the imports it must never use.
var forbiddenImports = map[string][]string{
	"internal/history": {
		"github.com/mahdyarief/freebuff-auth-go/internal/registry",
		"github.com/mahdyarief/freebuff-auth-go/internal/tokenstore",
	},
	"internal/credits": {
		"github.com/mahdyarief/freebuff-auth-go/internal/registry",
		"github.com/mahdyarief/freebuff-auth-go/internal/tokenstore",
	},
}

// ImportViolation is one forbidden import found in a package.
type ImportViolation struct {
	File   string
	Import string
}

// LintImports checks the architecture rules under root (the module root).
func LintImports(root string) ([]ImportViolation, error) {
	var violations []ImportViolation
	for pkg, forbidden := range forbiddenImports {
		dir := filepath.Join(root, pkg)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					continue
				}
				for _, banned := range forbidden {
					if imported == banned {
						rel, _ := filepath.Rel(root, path)
						violations = append(violations, ImportViolation{File: rel, Import: imported})
					}
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return violations, nil
}

// secretPatterns are credential-shaped strings that must never appear in the
// repository. Synthetic fixtures use obvious `fake-` prefixes and pass.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\bsk-[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bBearer [A-Za-z0-9._-]{32,}`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|auth[_-]?token|secret)\s*[:=]\s*["'][A-Za-z0-9._-]{24,}["']`),
}

// SecretFinding is one suspicious string.
type SecretFinding struct {
	File string
	Line int
}

// ScanSecrets looks for credential-shaped strings under root, skipping vendor
// directories and binary files.
func ScanSecrets(root string) ([]SecretFinding, error) {
	var findings []SecretFinding
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "bin" || name == "dist" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".md") && !strings.HasSuffix(path, ".json") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, pattern := range secretPatterns {
				if pattern.MatchString(line) {
					rel, _ := filepath.Rel(root, path)
					findings = append(findings, SecretFinding{File: rel, Line: i + 1})
					break
				}
			}
		}
		return nil
	})
	return findings, err
}

// requiredDocs must exist for a release.
var requiredDocs = []string{
	"README.md",
	"AGENTS.md",
	"docs/internals/README.md",
	"docs/adr/0001-rewrite-go.md",
	"docs/adr/0002-token-store.md",
	"docs/adr/0003-shared-history.md",
	"docs/adr/0004-parallel-run-model.md",
	"docs/adr/0005-freebucks-balance.md",
}

// CheckDocs reports which required documents are missing.
func CheckDocs(root string) []string {
	var missing []string
	for _, rel := range requiredDocs {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			missing = append(missing, rel)
		}
	}
	return missing
}

// homeMarkers are the real user data locations tests must never touch.
var homeMarkers = []string{
	".config/freebuff-auth",
	".config/manicode",
}

// CheckTestHomePaths flags test files that mention a real user data path.
func CheckTestHomePaths(root string) ([]ImportViolation, error) {
	var violations []ImportViolation
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "bin" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(data)
		for _, marker := range homeMarkers {
			if strings.Contains(text, marker) {
				rel, _ := filepath.Rel(root, path)
				violations = append(violations, ImportViolation{File: rel, Import: marker})
			}
		}
		return nil
	})
	return violations, err
}

// Report runs every check and returns a summary error when anything fails.
func Report(root string) error {
	violations, err := LintImports(root)
	if err != nil {
		return err
	}
	if len(violations) > 0 {
		var parts []string
		for _, v := range violations {
			parts = append(parts, fmt.Sprintf("%s imports %s", v.File, v.Import))
		}
		return fmt.Errorf("architecture lint failed: %s", strings.Join(parts, "; "))
	}

	findings, err := ScanSecrets(root)
	if err != nil {
		return err
	}
	if len(findings) > 0 {
		var parts []string
		for _, f := range findings {
			parts = append(parts, fmt.Sprintf("%s:%d", f.File, f.Line))
		}
		return fmt.Errorf("possible secret in: %s", strings.Join(parts, ", "))
	}

	if missing := CheckDocs(root); len(missing) > 0 {
		return fmt.Errorf("missing docs: %s", strings.Join(missing, ", "))
	}

	home, err := CheckTestHomePaths(root)
	if err != nil {
		return err
	}
	if len(home) > 0 {
		var parts []string
		for _, v := range home {
			parts = append(parts, fmt.Sprintf("%s mentions %s", v.File, v.Import))
		}
		return fmt.Errorf("tests must not reference real data paths: %s", strings.Join(parts, "; "))
	}
	return nil
}
