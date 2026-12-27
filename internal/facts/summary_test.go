package facts

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func summaryOf(t *testing.T, data []byte) Summary {
	t.Helper()
	doc, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := doc.Summary(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const headingContent = "/A << /MCID 0 >> BDC BT /F 12 Tf 10 100 Td (Annual report) Tj ET EMC " +
	"/A << /MCID 1 >> BDC BT /F 12 Tf 10 80 Td (Costs) Tj ET EMC"

func TestSummary(t *testing.T) {
	kids := `/RoleMap << /Title /H1 /Odd /H9 >> /K << /S /Document /K [
		<< /S /Title /Pg 3 0 R /K 0 >> << /S /Sect /K << /S /H2 /Pg 3 0 R /K 1 >> >> << /S /H7 >> << /S /Odd >> << /S /H >>
		<< /S /Table /K << /S /TR >> >> << /S /Figure >> << /S /Figure >> << /S /L >> << /S /Link >> << /S /P >> << /S /Own >>
		<< /S /Private /K [<< /S /H1 >> << /S /Table >>] >> ] >>`
	got := summaryOf(t, document(kids, headingContent))
	want := Summary{
		Tree: Present, Headings: 5, HeadingLevels: map[string]int{"H1": 1, "H2": 1, "H": 1, DeepHeadings: 2},
		Tables: 1, Figures: 2, Lists: 1, Links: 1,
		Outline: []Heading{{"H1", "Annual report", 1}, {"H2", "Costs", 1}, {"H7", "", 0}, {"H9", "", 0}, {"H", "", 0}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// Whoever compares two summaries must know when an element may only not have been seen.
func TestSummaryOfDamagedTree(t *testing.T) {
	for name, tt := range map[string]struct {
		root     string
		why      string
		headings int
	}{
		"kid of wrong type":        {"/K [<< /S /H1 >> << /Type /Wrong /S /H1 >>]", WhyBadKid, 1},
		"missing kid":              {"/K [<< /S /H1 >> 77 0 R]", WhyMissing, 1},
		"no type":                  {"/K [<< /S /H1 >> << /K << /S /H2 >> >>]", WhyNoType, 1},
		"role map of wrong type":   {"/RoleMap 1 /K [<< /S /H1 >>]", WhyWrongType, 0},
		"in a private element":     {"/K [<< /S /H1 >> << /S /Private /K [<< /Type /Wrong >> << /K 1 >>] >>]", "", 1},
		"unknown custom type":      {"/K [<< /S /H1 >> << /S /Own >>]", "", 1},
		"content that is not read": {"/K << /S /H1 /K << /Type /MCR /MCID -1 >> >>", "", 1},
	} {
		t.Run(name, func(t *testing.T) {
			got := summaryOf(t, damagedIf(tt.why, document(tt.root, "")))
			if got.Tree != Present || got.Why != tt.why || got.Headings != tt.headings {
				t.Errorf("%+v", got)
			}
		})
	}
	if got := summaryOf(t, []byte(strings.Replace(string(document("", "")), "/StructTreeRoot 4 0 R", "/StructTreeRoot 5     ", 1))); got.Tree != Unknown || got.Why != WhyWrongType {
		t.Errorf("a root that cannot be read: %+v", got)
	}
	if got := summaryOf(t, []byte(strings.Replace(string(document("", "")), "/StructTreeRoot 4 0 R", strings.Repeat(" ", 21), 1))); got.Tree != Absent || got.Why != "" {
		t.Errorf("no root: %+v", got)
	}
}

func TestSummaryBookmarks(t *testing.T) {
	with := func(outlines string, objects ...string) []byte {
		data := document("/K << /S /P >>", "", objects...)
		return []byte(strings.Replace(string(data), "/StructTreeRoot 4 0 R >>", "/StructTreeRoot 4 0 R /Outlines "+outlines+" >>", 1))
	}
	for name, tt := range map[string]struct {
		data  []byte
		count int
		why   string
	}{
		"two":   {with("10 0 R", "<< /First 11 0 R /Last 12 0 R /Count 2 >>", "<< /Title (A) /Next 12 0 R >>", "<< /Title (B) >>"), 2, ""},
		"loop":  {with("10 0 R", "<< /First 11 0 R /Last 11 0 R /Count 2 >>", "<< /Title (A) /Next 11 0 R >>"), 1, WhyOutlineCycle},
		"wrong": {with("1"), 0, WhyWrongType},
	} {
		if got := summaryOf(t, tt.data); got.Bookmarks != tt.count || got.BookmarksWhy != tt.why {
			t.Errorf("%s: %d, %q", name, got.Bookmarks, got.BookmarksWhy)
		}
	}
}

// The list ends at the limit and the count does not. A stop gives no summary at all.
func TestSummaryLimitAndStop(t *testing.T) {
	doc, err := Open(t.Context(), document("/K ["+strings.Repeat("<< /S /H2 >> ", 5)+"]", ""))
	if err != nil {
		t.Fatal(err)
	}
	s, err := doc.summary(t.Context(), 3)
	if err != nil || s.Headings != 5 || s.HeadingLevels["H2"] != 5 || len(s.Outline) != 3 {
		t.Errorf("%v %+v", err, s)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if doc, err = Open(t.Context(), document("/K << /S /H2 >>", "")); err != nil {
		t.Fatal(err)
	}
	if s, err := doc.Summary(ctx); !errors.Is(err, context.Canceled) || slices.ContainsFunc(s.Outline, func(Heading) bool { return true }) {
		t.Errorf("%v %+v", err, s)
	}
}
