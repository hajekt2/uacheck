package pdf

import (
	"strconv"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// looksLikeInteger is a shape guard in front of strconv.ParseInt: it skips the
// parse, and the syntax error the parse allocates, for the tokens that can never
// be an integer. The guard is only correct while its answer agrees with the
// parser on the accept side, so every token ParseInt accepts must be accepted
// here, and a token this guard rejects must be one ParseInt rejects.
func TestLooksLikeIntegerAgreesWithParseInt(t *testing.T) {
	tokens := []string{
		"0", "1", "-1", "+1", "42", "007", "-0", "+0",
		"1.5", "-0.25", ".5", "5.", "+.5", "1e3", "1E-3",
		"", "-", "+", "--1", "1-", "1+", "1_0", "0x10", " 1", "1 ", "\n",
		"9223372036854775807", "-9223372036854775808", "9223372036854775808",
		"-9223372036854775809", "99999999999999999999999999",
		"Tj", "true", "null", "/Name", "(str)", "[", "]", "<</A 1>>",
		"1.0.0", "١٢٣",
	}
	accepted := 0
	for _, token := range tokens {
		parses := false
		if _, err := strconv.ParseInt(token, 10, 64); err == nil {
			parses = true
		}
		if parses {
			accepted++
			if !looksLikeInteger(token) {
				t.Fatalf("ParseInt accepts %q but looksLikeInteger rejects it", token)
			}
		}
		if !parses && looksLikeInteger(token) {
			// An overflow has the integer shape and still fails the parse.
			if _, err := strconv.ParseFloat(token, 64); err != nil {
				t.Fatalf("looksLikeInteger accepts %q, which neither parser reads", token)
			}
		}
	}
	if accepted == 0 {
		t.Fatal("no token exercised the accept side")
	}
}

// looksLikeIntegerSink keeps the guarded call's result used, so the allocation
// measurement stays a real call and not a dead one.
var looksLikeIntegerSink bool

func TestLooksLikeIntegerAllocatesNothing(t *testing.T) {
	for _, token := range []string{"12", "-3.5", "Tj", ""} {
		if allocs := testing.AllocsPerRun(100, func() { looksLikeIntegerSink = looksLikeInteger(token) }); allocs != 0 {
			t.Fatalf("looksLikeInteger(%q) allocates %.1f objects per call, want 0", token, allocs)
		}
	}
}

// The content reader keeps the operand spelling it had before the guard: an
// integer token reads as an integer, a decimal as a real, and a token that is
// neither is refused.
func TestContentOperandIntegersReadAsBefore(t *testing.T) {
	cases := []struct {
		token   string
		kind    string
		integer int64
		number  float64
	}{
		{"0", "integer", 0, 0},
		{"-12", "integer", -12, 0},
		{"+7", "integer", 7, 0},
		{"007", "integer", 7, 0},
		{"1.5", "real", 0, 1.5},
		{"-0.25", "real", 0, -0.25},
	}
	for _, c := range cases {
		lexer := contentLexer{data: []byte(c.token), charge: func(int) bool { return true }}
		got, err := lexer.value(0)
		if err != nil {
			t.Fatalf("%q: %v", c.token, err)
		}
		if got.Kind != c.kind {
			t.Fatalf("%q reads kind %s, want %s", c.token, got.Kind, c.kind)
		}
		if got.Kind == "integer" {
			if got.Integer == nil || *got.Integer != c.integer {
				t.Fatalf("%q reads integer %v, want %d", c.token, got.Integer, c.integer)
			}
			continue
		}
		if got.Number != c.number {
			t.Fatalf("%q reads real %v, want %v", c.token, got.Number, c.number)
		}
	}
	// An integer that overflows int64 has no decimal point, so the real reader
	// rejects it too: the operand is refused exactly as it was before the guard.
	for _, token := range []string{"1_0", "0x10", "1.0.0", "9223372036854775808"} {
		lexer := contentLexer{data: []byte(token), charge: func(int) bool { return true }}
		if got, err := lexer.value(0); err == nil {
			t.Fatalf("%q reads as %s %v, want a refusal", token, got.Kind, got.Number)
		}
	}
}

// The kept path answers a repeat lookup without a deadline, which is the whole
// point of moving the deadline behind the cache: a document's checks ask for the
// same objects hundreds of thousands of times.
func TestKeptSyntaxObjectAllocatesNothing(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.Form(false))
	if err != nil {
		t.Fatal(err)
	}
	ref := *doc.CatalogRef
	if _, err := doc.SyntaxObject(t.Context(), ref); err != nil {
		t.Fatalf("first lookup: %v", err)
	}
	allocs := testing.AllocsPerRun(20, func() {
		if _, err := doc.SyntaxObject(t.Context(), ref); err != nil {
			t.Fatalf("kept lookup: %v", err)
		}
	})
	if allocs != 0 {
		t.Fatalf("a kept SyntaxObject lookup allocates %.1f objects, want 0", allocs)
	}
}
