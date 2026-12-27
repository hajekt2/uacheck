package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
)

// forbiddenProductReference is shared by the source, import and binary scans.
// Import isolation alone cannot catch a launcher that executes a helper by path.
func forbiddenProductReference(data []byte) string {
	text := strings.ReplaceAll(strings.ToLower(string(data)), `\`, "/")
	for strings.Contains(text, "//") {
		text = strings.ReplaceAll(text, "//", "/")
	}
	for _, marker := range []string{
		"verapdf", "validation-1", "scripts/corpus", "corpus/validator",
		"corpus/provision", "corpus-validator", "corpus-provision",
	} {
		if strings.Contains(text, marker) {
			return marker
		}
	}
	return ""
}

// Guard the shipped binary and every non-test source file in its import graph.
// Corpus tooling belongs under scripts/corpus, whose internal packages Go also
// prevents the product from importing. Do not weaken this to a direct-import test.
func TestProductNativeOnlyBoundary(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, system := range []string{"linux", "darwin", "windows"} {
		if err := auditProductGraphFor(ctx, ".", system); err != nil {
			t.Fatalf("%s: %v", system, err)
		}
	}
	binary := buildValidationCLI(t)
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if marker := forbiddenProductReference(data); marker != "" {
		t.Fatalf("product binary contains removed validator, envelope or helper: %s", marker)
	}
	for _, args := range [][]string{
		{"check", "--engine", "verapdf", "absent.pdf"},
		{"check", "--engine", "both", "absent.pdf"},
		{"check", "--verapdf-runtime", "runtime.json", "absent.pdf"},
		{"__validation-worker", "both", "runtime.json", "workspace", "absent.pdf"},
		{"__verapdf-exec", "runtime.json", "absent.pdf"},
	} {
		out, err := exec.CommandContext(ctx, binary, args...).Output()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != ExitUsage || len(out) != 0 {
			t.Fatalf("removed entry point accepted: %v: %v %s", args, err, out)
		}
	}
	if safeInputSupported {
		path := filepath.Join(t.TempDir(), "native.pdf")
		if err := os.WriteFile(path, pdftest.Catalog(pdftest.CatalogXMP), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(ctx, binary, "check", "-format", "json", path).Output()
		if err != nil || !bytes.Contains(out, []byte(`"schema_version":"uacheck-report-1"`)) {
			t.Fatalf("native PDF check failed: %v %s", err, out)
		}
		link := filepath.Join(filepath.Dir(path), "linked.pdf")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		for _, command := range []string{"check", "structure"} {
			direct, err := exec.CommandContext(ctx, binary, command, path).Output()
			if err != nil {
				t.Fatal(err)
			}
			linked, err := exec.CommandContext(ctx, binary, command, link).Output()
			linked = bytes.ReplaceAll(linked, []byte(link), []byte(path)) // The report names the file as it was given.
			if err != nil || !bytes.Equal(direct, linked) {
				t.Fatalf("%s native symlink behavior changed: %v", command, err)
			}
		}
	}
}
