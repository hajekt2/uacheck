package headings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func open(t *testing.T, kids string) *facts.Document {
	t.Helper()
	const content = "/P << /MCID 0 >> BDC BT /F 9 Tf 20 180 Td (Running text that ends as a sentence.) Tj ET EMC " +
		"/P << /MCID 1 >> BDC BT /F 14 Tf 20 150 Td (Secret title) Tj ET EMC " +
		"/P << /MCID 2 >> BDC BT /F 9 Tf 20 120 Td (Some more of it that ends as a sentence.) Tj ET EMC"
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K ["+kids+"]", []string{content}))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// The question goes with every outcome of the rule and leaves its counts alone.
func TestLooksLikeHeading(t *testing.T) {
	const text = "<< /S /P /Pg 5 0 R /K 0 >> << /S /P /Pg 5 0 R /K 1 >> << /S /P /Pg 5 0 R /K 2 >> "
	for _, tt := range []struct {
		name, kids string
		outcome    rule.Outcome
		counts     rule.Counts
		codes      []string
	}{
		{"with a heading", text + "<< /S /H1 >>", rule.OutcomePass, rule.Counts{Passed: 1}, []string{"looks-like-heading"}},
		{"without one", text, rule.OutcomeWarn, rule.Counts{Warned: 1}, []string{"no-headings", "looks-like-heading"}},
		{"not known", text + "<< /Type /Other >>", rule.OutcomeUndecided, rule.Counts{}, []string{"kid-invalid", "looks-like-heading"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := open(t, tt.kids)
			result, err := Present(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			for i := range result.Findings {
				result.Findings[i].RuleID = result.RuleID
			}
			if err := result.Complete(t.Context()); err != nil {
				t.Fatal(err)
			}
			var codes []string
			for _, f := range result.Findings {
				codes = append(codes, f.Code)
			}
			if result.Outcome != tt.outcome || result.Counts != tt.counts || !slices.Equal(codes, tt.codes) {
				t.Fatalf("%s %+v %q", result.Outcome, result.Counts, codes)
			}
			f := result.Findings[len(result.Findings)-1]
			if want := "Should this paragraph be tagged as a heading? Its font size is 14, while most running text has size 9 or less."; f.Outcome != rule.OutcomeReview || f.Message != want {
				t.Errorf("%s %q", f.Outcome, f.Message)
			}
			if l := f.Location; l.StructPath != "/P[2]" || l.Page != 1 || l.Text != "Secret title" || l.BBox == nil || l.BBox[1] >= 150 || l.BBox[3] <= 150 {
				t.Errorf("location %+v", l)
			}
			if f.Facts["tag"] != "P" || f.Facts["font_size"] != 14.0 || f.Facts["body_font_size"] != 9.0 || f.Facts["font"] != "Helvetica" || f.Facts["bold"] != false {
				t.Errorf("facts %v", f.Facts)
			}
			// The same question again, as other rules may have read the document by then.
			again, err := Present(t.Context(), doc)
			if err != nil || len(again.Findings) != len(result.Findings) {
				t.Errorf("again: %d findings, %v", len(again.Findings), err)
			}
		})
	}
}

func TestLooksLikeHeadingBold(t *testing.T) {
	const same = "Should this paragraph be tagged as a heading? It is bold and its font size is 9.5, while most running text has size 9.5 or less."
	if got := question(facts.HeadingLike{Size: 9.5, BodySize: 9.5, Bold: true}); got != same {
		t.Errorf("got %q", got)
	}
	const both = "Should this paragraph be tagged as a heading? Its font size is 14, while most running text has size 9.5 or less."
	if got := question(facts.HeadingLike{Size: 14, BodySize: 9.5, Bold: true, BodyBold: true}); got != both {
		t.Errorf("got %q", got)
	}
	if e := evidence(facts.HeadingLike{}); e["font"] != nil || e["body_font"] != nil {
		t.Errorf("fonts without a name: %v", e)
	}
}

// Of very many questions the first are kept and the others counted.
func TestLooksLikeHeadingCountsTheRest(t *testing.T) {
	const pages, each = 11, 1000 // two paragraphs each
	contents := make([]string, pages)
	var kids strings.Builder
	var elements []string
	for page := range pages {
		var content strings.Builder
		for i := range each {
			fmt.Fprintf(&content, "/P << /MCID %d >> BDC BT /F 14 Tf 20 150 Td (Title %d here) Tj ET EMC ", 2*i, page*each+i)
			fmt.Fprintf(&content, "/P << /MCID %d >> BDC BT /F 9 Tf 20 120 Td (Running text that ends as a sentence.) Tj ET EMC ", 2*i+1)
			for k := range 2 {
				fmt.Fprintf(&kids, "%d 0 R ", 5+2*pages+len(elements))
				elements = append(elements, fmt.Sprintf("<< /S /P /Pg %d 0 R /K %d >>", 5+2*page, 2*i+k))
			}
		}
		contents[page] = content.String()
	}
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/K ["+kids.String()+"]", contents, elements...))
	if err != nil {
		t.Fatal(err)
	}
	result, err := Present(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(result.Findings); n != 10_001 || result.Dropped[rule.OutcomeReview] != pages*each-10_000 || len(result.Dropped) != 1 ||
		result.Outcome != rule.OutcomeWarn || result.Counts != (rule.Counts{Warned: 1}) {
		t.Errorf("%s, %d findings, dropped %v, %+v", result.Outcome, n, result.Dropped, result.Counts)
	}
}

func TestLooksLikeHeadingStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Present(ctx, open(t, "<< /S /P /Pg 5 0 R /K 1 >> << /S /H1 >>")); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
