package engine

import (
	"bytes"
	"encoding/json"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
)

// These limits keep the seed run inside make check small.
const (
	seedMax   = 20
	seedBytes = 200_000
)

// Every seed must reach the rules: one that the reader refuses would only fuzz the reader.
func TestFuzzSeeds(t *testing.T) {
	seeds := fuzzSeeds(t)
	total := 0
	for _, s := range seeds {
		total += len(s.data)
		if got := runOn(t, s.data)[s.rule]; got.Outcome != s.outcome {
			t.Errorf("%s: %s is %q %+v, want %s", s.name, s.rule, got.Outcome, got.Findings, s.outcome)
		}
	}
	if len(seeds) > seedMax || total > seedBytes {
		t.Errorf("%d seeds of %d bytes, want at most %d and %d", len(seeds), total, seedMax, seedBytes)
	}
}

// FuzzRun is the end-to-end fuzz target: bytes go through the reader and every
// rule. No rule may break, and the same bytes give the same results.
func FuzzRun(f *testing.F) {
	for _, data := range [][]byte{
		[]byte("%PDF-1.7\n"),
		pdftest.Form(false),
		pdftest.Form(true),
		pdftest.Catalog(pdftest.CatalogXMP),
		pdftest.SelectedTitleWith("Original test document"),
		pdftest.SelectedTitleAbsent(),
	} {
		f.Add(data)
	}
	for _, s := range fuzzSeeds(f) {
		f.Add(s.data)
	}
	f.Fuzz(runsAreEqual)
}

// runsAreEqual is the body of the fuzz target.
func runsAreEqual(t *testing.T, data []byte) {
	first, firstErr := fuzzRun(t, data)
	second, secondErr := fuzzRun(t, data)
	if (firstErr == nil) != (secondErr == nil) {
		t.Fatalf("same input changed outcome: %v then %v", firstErr, secondErr)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("two runs on the same input gave different results")
	}
}

// fuzzRun returns the results as JSON, or the error of a file that was not read.
func fuzzRun(t *testing.T, data []byte) ([]byte, error) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		return nil, err
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		return nil, err
	}
	for _, r := range results {
		// The engine turns a panic into a finding, which would hide it here.
		for _, finding := range r.Findings {
			if finding.Code == "rule-stopped" || finding.Code == "rule-result-invalid" {
				t.Fatalf("%s: %s %v", r.RuleID, finding.Code, finding.Facts)
			}
		}
	}
	out, err := json.Marshal(results)
	if err != nil {
		t.Fatalf("results do not marshal: %v", err)
	}
	return out, nil
}
