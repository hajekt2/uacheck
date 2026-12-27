package document

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/rule"
)

func documentCases[T any](t *testing.T, suite string, size int) []T {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + suite + "/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Cases []T }
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) != size {
		t.Fatalf("%s: got %d cases, want %d", suite, len(file.Cases), size)
	}
	return file.Cases
}

type documentAnswer struct {
	Outcome rule.Outcome
	Counts  rule.Counts
	Codes   []string
}

func (want documentAnswer) check(t *testing.T, got rule.Result) {
	t.Helper()
	var codes []string
	for _, f := range got.Findings {
		codes = append(codes, string(f.Outcome)+":"+f.Code)
	}
	if got.Outcome != want.Outcome || got.Counts != want.Counts || !slices.Equal(codes, want.Codes) {
		t.Errorf("got %s %+v %v, want %+v", got.Outcome, got.Counts, codes, want)
	}
}

type fileAndLayerCase struct {
	ID       string
	Objects  []string
	Expected documentAnswer
}

func fileAndLayerCases(t *testing.T, prefix string, size int) []fileAndLayerCase {
	t.Helper()
	all := documentCases[fileAndLayerCase](t, "embedded-files-and-optional-content", 17)
	cases := slices.DeleteFunc(all, func(c fileAndLayerCase) bool { return !strings.HasPrefix(c.ID, prefix) })
	if len(cases) != size {
		t.Fatalf("%s: got %d cases, want %d", prefix, len(cases), size)
	}
	return cases
}
