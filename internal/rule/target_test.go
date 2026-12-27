package rule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func figure(content string, n int) Target {
	return fixedTarget{
		Location{On: OnElement, Page: 1, StructPath: "/Document[1]/Figure[1]"},
		Identity{Type: "Figure", Content: content, N: n},
	}
}

func failing(targets ...Target) Result {
	r := Result{RuleID: "sample-rule", Outcome: OutcomeFail, Counts: Counts{Failed: len(targets)}}
	for _, target := range targets {
		r.Findings = append(r.Findings, Finding{
			RuleID: r.RuleID, Outcome: OutcomeFail, Code: "missing", Message: "Sample.", Target: target,
		})
	}
	return r
}

func TestComplete(t *testing.T) {
	r := failing(figure("same", 1), figure("same", 2), DocumentTarget(), UnknownTarget("content-limit"), UnknownTarget("cycle"))
	if err := r.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []Location{
		{On: OnElement, Page: 1, StructPath: "/Document[1]/Figure[1]"},
		{On: OnElement, Page: 1, StructPath: "/Document[1]/Figure[1]"},
		{On: OnDocument},
		{On: OnUnknown, Why: "content-limit"},
		{On: OnUnknown, Why: "cycle"},
	}
	for i, f := range r.Findings {
		if !reflect.DeepEqual(f.Location, want[i]) {
			t.Errorf("finding %d: got location %+v, want %+v", i, f.Location, want[i])
		}
	}

	// The second figure keeps its ID when the first gets a description, and wherever it moves.
	moved := fixedTarget{Location{On: OnElement, Page: 9, Object: "99 0 R"}, Identity{Type: "Figure", Content: "same", N: 2}}
	later := failing(moved)
	if err := later.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if later.Findings[0].ID != r.Findings[1].ID {
		t.Errorf("id changed from %s to %s", r.Findings[1].ID, later.Findings[0].ID)
	}
}

// targetFunc is a target that computes its answer.
type targetFunc func(context.Context) (Location, Identity, error)

func (f targetFunc) Locate(ctx context.Context) (Location, Identity, error) { return f(ctx) }

func TestCompleteStopped(t *testing.T) {
	late := targetFunc(func(context.Context) (Location, Identity, error) {
		return Location{}, Identity{}, fmt.Errorf("read page 2: %w", context.DeadlineExceeded)
	})
	ctx, cancel := context.WithCancel(t.Context())
	// This target is stopped halfway and does not notice.
	unaware := targetFunc(func(context.Context) (Location, Identity, error) {
		cancel()
		return Location{On: OnElement, Page: 1}, Identity{Type: "Figure", Content: "half", N: 1}, nil
	})
	tests := []struct {
		name   string
		ctx    context.Context
		target Target
		want   error
	}{
		{"deadline", t.Context(), late, context.DeadlineExceeded},
		{"unnoticed cancellation", ctx, unaware, context.Canceled},
	}
	for _, test := range tests {
		pathOnly := figure("/Document[1]/Figure[1]", 1).(fixedTarget)
		pathOnly.identity.MayMove = true
		r := failing(pathOnly, test.target, figure("b", 1))
		if err := r.Complete(test.ctx); !errors.Is(err, test.want) {
			t.Errorf("%s: got error %v, want %v", test.name, err, test.want)
		}
		for i, f := range r.Findings {
			if f.ID != "" || f.IDMayMove || !reflect.DeepEqual(f.Location, Location{}) {
				t.Errorf("%s: finding %d is filled: %+v", test.name, i, f)
			}
			if f.Outcome != OutcomeFail || f.Code != "missing" || f.Message == "" {
				t.Errorf("%s: finding %d lost what the rule wrote: %+v", test.name, i, f)
			}
		}
		if r.Validate() == nil {
			t.Errorf("%s: a stopped result is valid", test.name)
		}
		if got := Conclude([]Definition{{ID: r.RuleID, Category: Conformance}}, []Result{r}); got != VerdictFail {
			t.Errorf("%s: got verdict %s, want fail", test.name, got)
		}
	}
}

func TestCompleteIDMayMove(t *testing.T) {
	path := "/Document[1]/Figure[1]"
	r := failing(
		fixedTarget{Location{On: OnElement, StructPath: path}, Identity{Type: "Figure", Content: path, N: 1, MayMove: true}},
		fixedTarget{Location{On: OnElement, StructPath: path}, Identity{Type: "Figure", Content: "twin", N: 2, MayMove: true}},
		UnknownTarget("content-limit"),
		figure("Sales", 1),
		DocumentTarget(),
	)
	if err := r.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, true, true, false, false} {
		data, err := json.Marshal(r.Findings[i])
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(data), `"id_may_move":true`); got != want {
			t.Errorf("finding %d: id may move is %v in %s", i, got, data)
		}
	}
}

// A small file can hold thousands of elements in a very deep tree.
func TestCompleteIsFastOnLongPaths(t *testing.T) {
	path := strings.Repeat("/Sect[1]", MaxStructPath/8)
	targets := make([]Target, 5000)
	for i := range targets {
		targets[i] = fixedTarget{Location{On: OnElement, StructPath: path}, Identity{Type: "Sect", N: i + 1}}
	}
	r := failing(targets...)
	start := time.Now()
	if err := r.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	t.Logf("took %v", took)
	if took > 10*time.Second { // the host may be busy
		t.Errorf("took %v", took)
	}
}

func TestCompleteKeepsPlacesApart(t *testing.T) {
	link := Identity{Type: "Link", Content: "Home", N: 1}
	r := failing(
		fixedTarget{Location{On: OnElement, Page: 1}, link},
		fixedTarget{Location{On: OnAnnotation, Page: 1}, link},
		DocumentTarget(),
		fixedTarget{Location{On: OnElement, Page: 1}, Identity{Type: "document", N: 1}},
	)
	if err := r.Complete(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestPageTarget(t *testing.T) {
	r := failing(PageTarget(1), PageTarget(2))
	if err := r.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f := r.Findings[1]; f.Location.On != OnPage || f.Location.Page != 2 || !f.IDMayMove || f.ID == r.Findings[0].ID {
		t.Errorf("got %+v", f)
	}
}

func TestCompleteEmptyTypeName(t *testing.T) {
	location := Location{On: OnElement, StructPath: StructPathStep("Document", 1) + StructPathStep("", 1)}
	r := failing(
		fixedTarget{location, Identity{Content: "Sales", N: 1}},
		fixedTarget{Location{On: OnUnknown, Why: "path-too-long"}, Identity{Content: "Sales", N: 1}},
	)
	if err := r.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, want := r.Findings[0].Location.StructPath, "/Document[1]/#[1]"; got != want {
		t.Errorf("got path %s, want %s", got, want)
	}
}

func TestCompleteRejects(t *testing.T) {
	tests := []struct {
		name   string
		result Result
		want   string
	}{
		{"no target", failing(figure("a", 1), nil), "finding 1: no target"},
		{"no type", failing(fixedTarget{Location{On: OnDocument}, Identity{N: 1}}), "no type"},
		{"annotation without a type", failing(fixedTarget{Location{On: OnAnnotation, Page: 1}, Identity{N: 1}}), "no type"},
		{"not counted", failing(figure("a", 0)), "not counted from 1"},
		{"same element twice", failing(figure("a", 1), figure("b", 1), figure("a", 1)), "findings 0 and 2 have the same id"},
		{"document twice", failing(DocumentTarget(), DocumentTarget()), "have the same id"},
		{"unknown without a reason", failing(UnknownTarget("")), "invalid reason"},
		{"invalid location", failing(fixedTarget{Location{On: OnPage}, Identity{Type: "page", N: 1}}), "no page"},
	}
	for _, test := range tests {
		if err := test.result.Complete(t.Context()); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got error %v, want %q", test.name, err, test.want)
		}
	}
}

func TestFindingID(t *testing.T) {
	// Baselines store IDs, so a change of this value breaks them.
	// printf '%s' '11:sample-rule7:missing7:element6:Figure5:Sales1' | sha256sum | cut -c1-12
	base := findingID("sample-rule", "missing", OnElement, Identity{Type: "Figure", Content: "Sales", N: 1})
	if want := "57503ca76b70"; base != want {
		t.Errorf("got %s, want %s", base, want)
	}
	seen := map[string]string{base: "base"}
	for name, id := range map[string]string{
		"rule":               findingID("other-rule", "missing", OnElement, Identity{Type: "Figure", Content: "Sales", N: 1}),
		"code":               findingID("sample-rule", "empty", OnElement, Identity{Type: "Figure", Content: "Sales", N: 1}),
		"type":               findingID("sample-rule", "missing", OnElement, Identity{Type: "Formula", Content: "Sales", N: 1}),
		"place":              findingID("sample-rule", "missing", OnAnnotation, Identity{Type: "Figure", Content: "Sales", N: 1}),
		"content":            findingID("sample-rule", "missing", OnElement, Identity{Type: "Figure", Content: "Costs", N: 1}),
		"position":           findingID("sample-rule", "missing", OnElement, Identity{Type: "Figure", Content: "Sales", N: 2}),
		"moved boundary":     findingID("sample-rule", "missing", OnElement, Identity{Type: "FigureS", Content: "ales", N: 1}),
		"position in text":   findingID("sample-rule", "missing", OnElement, Identity{Type: "Figure", Content: "Sales1", N: 1}),
		"position in text 2": findingID("sample-rule", "missing", OnElement, Identity{Type: "Figure", Content: "Sales", N: 11}),
	} {
		if other, ok := seen[id]; ok {
			t.Errorf("%s has the same id as %s", name, other)
		}
		seen[id] = name
	}
}
