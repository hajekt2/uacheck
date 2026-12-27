package structure_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/structure"
)

func TestObjectSnapshot(t *testing.T) {
	data := pdftest.Form(true)
	result, err := structure.Extract(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	if result.SchemaVersion != "objects-1" || result.SHA256 != hex.EncodeToString(digest[:]) || result.Document == nil {
		t.Fatal("object envelope identity changed")
	}
	// The notice keeps a syntax snapshot from reading as a validation result.
	if result.Notice != structure.Notice || !strings.Contains(result.Notice, "not a check") {
		t.Fatalf("syntax snapshot does not say that it is no check: %q", result.Notice)
	}
	first, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(first, []byte(`"notice":"`+structure.Notice+`"`)) {
		t.Fatal("objects-1 JSON omits the notice")
	}
	for _, removed := range []string{`"effective_role"`, `"inherited_language"`, `"role"`, `"issues"`} {
		if bytes.Contains(first, []byte(removed)) {
			t.Fatalf("semantic projection retained: %s", removed)
		}
	}
	if result.Document.Structure == nil || len(result.Document.Structure.Nodes) == 0 {
		t.Fatal("structure syntax facts missing")
	}
	again, err := structure.Extract(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	second, err := json.Marshal(again)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("nondeterministic object snapshot: %v", err)
	}
}

func TestExtractFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result, err := structure.Extract(ctx, pdftest.Form(false)); err == nil || result != nil {
		t.Fatal("cancelled extraction returned a document")
	}
	if result, err := structure.Extract(context.Background(), []byte("%PDF-1.7\n")); err == nil || result != nil {
		t.Fatal("bad input returned a document")
	}
}
