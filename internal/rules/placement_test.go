package rules_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
	"ua1.dev/uacheck/internal/rules/lists"
	"ua1.dev/uacheck/internal/rules/text"
	"ua1.dev/uacheck/internal/rules/toc"
)

// parentReaders are the rules that ask for the layout of the parent of each element that
// they judge. kid has an element that each of them says something about in a line of text.
var parentReaders = []struct {
	name, kid, structType, inLine, unknown string
	check                                  func(context.Context, *facts.Document) (rule.Result, error)
}{
	{"ruby", "<< /S /Ruby /A << /O /Layout /Placement /Block >> /K [<< /S /RB >> << /S /RT >>] >> ", "Ruby",
		"block-in-line", "parent-placement-unknown", text.Ruby},
	{"warichu", "<< /S /Warichu /A << /O /Layout /Placement /Block >> >> ", "Warichu",
		"block-in-line", "parent-placement-unknown", text.Warichu},
	{"list", "<< /S /L >> ", "L", "list-in-line", "placement-unknown", lists.List},
	{"contents", "<< /S /TOC >> ", "TOC", "toc-in-line", "placement-unknown", toc.Contents},
}

// An element may hold any number of children. Its attributes are read once a run, not
// for each child, which took seconds here.
func TestManyChildrenOfOneParent(t *testing.T) {
	const n = 2000
	for _, tt := range parentReaders {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /Span /A ["+strings.Repeat("<< /O /HTML >> ", 10000)+
			"] /K ["+strings.Repeat(tt.kid, n)+"] >>", []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Tree(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		result, err := tt.check(t.Context(), doc)
		took := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Findings) != n || result.Findings[0].Code != tt.inLine || result.Findings[n-1].Code != tt.inLine {
			t.Errorf("%s: got %s, %d findings", tt.name, result.Outcome, len(result.Findings))
		}
		// Far above the few milliseconds it takes, far below one read for each child.
		if took > time.Second {
			t.Errorf("%s: %d children took %s", tt.name, n, took)
		}
	}
}

// stopAfter is a context that is cancelled once it was asked left times.
type stopAfter struct {
	context.Context
	left int
}

func (c *stopAfter) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

// The children of parents with different layouts alternate. Each gets the answer of its
// own parent, also on the run after one that was stopped at any point, the reading of a
// layout included.
func TestParentsTakeTurns(t *testing.T) {
	placed := func(name, placement string, kids ...string) string {
		return "<< /S /" + name + " /A << /O /Layout /Placement /" + placement + " >> /K [" + strings.Join(kids, "") + "] >> "
	}
	element := func(name string, kids ...string) string {
		return "<< /S /" + name + " /K [" + strings.Join(kids, "") + "] >> "
	}
	for _, tt := range parentReaders {
		t.Run(tt.name, func(t *testing.T) {
			// The outer Span is a block, the first inner one inline, the next unknown. The P is
			// a line of text whatever its Placement says, and a NonStruct only groups. The A of
			// the outer Span is object 7, so that reading it can be stopped.
			kid := tt.kid
			doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /Span /A 7 0 R /K ["+
				kid+element("Span", kid)+element("NonStruct", kid)+placed("Span", "Odd", kid, element("NonStruct", kid))+
				placed("P", "Block", kid)+element("Span", kid)+kid+"] >>",
				[]string{""}, "<< /O /Layout /Placement /Block >>"))
			if err != nil {
				t.Fatal(err)
			}
			// The tree is read first, so that every stop is in the rule.
			if _, err := doc.Tree(t.Context()); err != nil {
				t.Fatal(err)
			}
			// cut says that the layout of the outer Span was not read. A stopped run returns
			// what it had found so far, and a complete one knows that layout.
			run := func(ctx context.Context) (got string, cut bool, err error) {
				result, err := tt.check(ctx, doc)
				for _, f := range result.Findings {
					e, ok := f.Target.(*facts.Element)
					cut = cut || ok && f.Code == tt.unknown && rules.Parent(e).Parent == nil
				}
				if err != nil {
					return "", cut, err
				}
				for i := range result.Findings { // as the engine does
					result.Findings[i].RuleID = result.RuleID
				}
				if err := result.Complete(t.Context()); err != nil {
					t.Fatal(err)
				}
				got = fmt.Sprintf("%s %d", result.Outcome, result.Counts.Passed)
				for _, f := range result.Findings {
					got += " " + f.Code + "@" + strings.ReplaceAll(f.Location.StructPath, "[1]", "")
				}
				return got, cut, nil
			}
			// The three children of the two block parents pass.
			want := "warn 3"
			for _, finding := range []string{
				tt.inLine + "@/Span/Span/", tt.unknown + "@/Span/Span[2]/", tt.unknown + "@/Span/Span[2]/NonStruct/",
				tt.inLine + "@/Span/P/", tt.inLine + "@/Span/Span[3]/",
			} {
				want += " " + finding + tt.structType
			}
			cutOnce := false
			for stops := 0; ; stops++ {
				got, cut, err := run(&stopAfter{t.Context(), stops})
				if err == nil {
					if got != want {
						t.Errorf("after %d checks: got %q, want %q", stops, got, want)
					}
					break
				}
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				cutOnce = cutOnce || cut
				if got, _, err := run(t.Context()); err != nil || got != want {
					t.Fatalf("after a stop at check %d: got %q, %v", stops, got, err)
				}
			}
			if !cutOnce {
				t.Error("no run was stopped in the reading of a layout")
			}
		})
	}
}
