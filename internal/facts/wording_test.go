package facts

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// readWording reads the first element of a file with one page.
func readWording(t *testing.T, kids, content string, most int, skip string) Wording {
	t.Helper()
	doc, err := Open(t.Context(), pdftest.Tagged("/RoleMap << /Bad 7 >> /K ["+kids+"]", []string{content}))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reader, err := doc.Wordings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w, err := reader.Read(t.Context(), tree.Elements[0], most, func(e *Element) bool { return e.Type == skip })
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestWording(t *testing.T) {
	const (
		// One, two and four are on a line, two right after one and four after a gap.
		content = "/P << /MCID 0 >> BDC BT /F 10 Tf 10 100 Td (one) Tj (two ) Tj ET EMC\n" +
			"/P << /MCID 1 >> BDC BT /F 10 Tf 10 80 Td (three) Tj ET EMC\n" +
			"/P << /MCID 2 >> BDC BT /F 10 Tf 80 80 Td (four) Tj ET EMC\n" +
			"/P << /MCID 3 >> BDC BT /F 10 Tf 10 60 Td (\\001) Tj ET EMC\n" +
			"/P << /MCID 4 >> BDC BT /F 10 Tf 10 40 Td (a) Tj ET /Span << /ActualText (b) >> BDC BT /F 10 Tf 16 40 Td (\\001) Tj ET EMC /Artifact BMC BT /F 10 Tf 30 40 Td (c) Tj ET EMC EMC\n" +
			"/P << /MCID 5 >> BDC 10 10 5 5 re f EMC\n" +
			"/P << /MCID 6 >> BDC /Span << /Alt (x) >> BDC BT /F 10 Tf 10 20 Td (e) Tj ET EMC EMC\n"
		on = "/Pg 5 0 R "
	)
	for _, tt := range []struct {
		name, kid string
		want      Wording
	}{
		{"one run after the other", "/K 0", Wording{Shown: "onetwo", Spoken: "onetwo"}},
		{"lines and gaps", "/K [0 1 2]", Wording{Shown: "onetwo three four", Spoken: "onetwo three four"}},
		{"element between content", "/K [1 << /S /Span " + on + "/K 0 >> 2]", Wording{Shown: "three onetwo four", Spoken: "three onetwo four"}},
		{"skipped", "/K [0 << /S /Lbl " + on + "/K 1 >>]", Wording{Shown: "onetwo", Spoken: "onetwo"}},
		{"undecodable", "/K [0 3]", Wording{Shown: "onetwo", Spoken: "onetwo", ShownWhy: WhyBadText, SpokenWhy: WhyBadText}},
		{"replaced in an element", "/K [0 << /S /Span " + on + "/K 3 /ActualText (x  y) >>]", Wording{Shown: "onetwo", Spoken: "onetwo x y", ShownWhy: WhyBadText}},
		{"replaced twice", "/ActualText (outer) /K [0 << /S /Span " + on + "/K 3 /ActualText (inner) >>]", Wording{Shown: "onetwo", Spoken: "outer", ShownWhy: WhyBadText}},
		{"replaced by nothing", "/ActualText () /K 0", Wording{Shown: "onetwo"}},
		{"replaced by what is unread", "/ActualText 5 /K 0", Wording{Shown: "onetwo", Spoken: "onetwo", SpokenWhy: WhyWrongType}},
		{"replaced in marked content, and an artifact", "/K 4", Wording{Shown: "a", Spoken: "ab", ShownWhy: WhyBadText}},
		{"drawing", "/K 5", Wording{Drawn: true}},
		{"no content", "", Wording{}},
		{"figure", "/K [0 << /S /Figure >>]", Wording{Shown: "onetwo", Spoken: "onetwo", Described: true}},
		{"described", "/Alt (x) /K 0", Wording{Shown: "onetwo", Spoken: "onetwo", Described: true}},
		{"described by what is unread", "/Alt 5 /K 0", Wording{Shown: "onetwo", Spoken: "onetwo", Described: true}},
		{"described in marked content", "/K 6", Wording{Shown: "e", Spoken: "e", Described: true}},
		{"content that is not there", "/K 9", Wording{}},
		{"no page", "/Pg 1 0 R /K 0", Wording{ShownWhy: WhyNoPage, SpokenWhy: WhyNoPage}},
		{"unread kid", "/K [0 << /Type /Other >>]", Wording{Shown: "onetwo", Spoken: "onetwo", ShownWhy: WhyBadKid, SpokenWhy: WhyBadKid}},
		{"unknown type inside", "/K [0 << /S /Bad " + on + "/K 1 >>]", Wording{Shown: "onetwo", Spoken: "onetwo", ShownWhy: WhyWrongType, SpokenWhy: WhyWrongType}},
	} {
		pg := on
		if strings.Contains(tt.kid, "/Pg 1") {
			pg = ""
		}
		if got := readWording(t, "<< /S /P "+pg+tt.kid+" >>", content, 100, "Lbl"); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// What is missing from the content of a page gives a reason, so that nobody takes the
// rest for the whole text.
func TestWordingUnread(t *testing.T) {
	const (
		line   = "/P << /MCID 0 >> BDC BT /F 10 Tf 10 100 Td (one) Tj ET EMC\n"
		nested = "/P << /MCID 0 >> BDC BT /F 10 Tf 10 100 Td (one ) Tj ET /Span << /MCID %s >> BDC BT /F 10 Tf 60 100 Td (two) Tj ET EMC EMC\n"
		one    = "<< /S /P /Pg 3 0 R /K 0 >>"
	)
	both := func(text, why string) Wording {
		return Wording{Shown: text, Spoken: text, ShownWhy: why, SpokenWhy: why}
	}
	// The first element has MCID 0 and the ParentTree says who has MCID 1.
	owned := func(t *testing.T, content, owner string) *Document {
		doc, err := Open(t.Context(), pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 6 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /Page /Parent 2 0 R /Contents 5 0 R /StructParents 0 /Resources << /Font << /F 4 0 R >> /XObject << /X 9 0 R /Y 10 0 R >> >> >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			pdftest.Stream("", content),
			"<< /Type /StructTreeRoot /K [7 0 R 8 0 R] /ParentTree << /Nums [0 [7 0 R " + owner + "]] >> >>",
			"<< /S /P /P 6 0 R /Pg 3 0 R /K 0 >>",
			"<< /S /Span /P 6 0 R /Pg 3 0 R /K 1 >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F 4 0 R >> >>", "BT /F 10 Tf ("),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F 4 0 R >> >>", "BT /F 10 Tf 28 100 Td (two) Tj ET"),
		}))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	for _, tt := range []struct {
		name, content, owner string
		want                 Wording
	}{
		{"all of it", line, "null", both("one", "")},
		{"the rest of the page, after the element", line + "BT (", "null", both("one", "")},
		{"the page, before the element", "BT (" + line, "null", both("", WhyPageContentUnread)},
		{"sequence without an end", strings.Replace(line, "EMC", "", 1), "null", both("one", WhyPageContentUnread)},
		{"nested, of another element", strings.Replace(nested, "%s", "1", 1), "8 0 R", both("one", "")},
		{"nested, of no element", strings.Replace(nested, "%s", "1", 1), "null", both("one two", "")},
		{"nested, of what is no element", strings.Replace(nested, "%s", "1", 1), "4 0 R", both("one", WhyOwnerUnreadable)},
		{"nested, with an unread number", strings.Replace(nested, "%s", "-1", 1), "8 0 R", both("one", WhyPageContentUnread)},
		{"form that is not there", "/P << /MCID 0 >> BDC BT /F 10 Tf 10 100 Td (one) Tj ET /None Do EMC\n", "null", both("one", WhyPageContentUnread)},
		{"form that is cut off", "/P << /MCID 0 >> BDC BT /F 10 Tf 10 100 Td (one) Tj ET /X Do EMC\n", "null", both("one", WhyPageContentUnread)},
		{"form, and one that is cut off after the element", "/P << /MCID 0 >> BDC BT /F 10 Tf 10 100 Td (one) Tj ET /Y Do EMC /X Do\n", "null", both("onetwo", "")},
		{"before the most items of a page", line + "/Artifact BMC " + strings.Repeat("0 0 1 1 re f\n", maxGeoItemsPerPage) + "EMC", "null", both("one", "")},
		{"past the most items of a page", "/Artifact BMC " + strings.Repeat("0 0 1 1 re f\n", maxGeoItemsPerPage) + "EMC " + line, "null", both("", WhyPageContentLimit)},
	} {
		doc := owned(t, tt.content, tt.owner)
		tree, err := doc.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		reader, err := doc.Wordings(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		got, err := reader.Read(t.Context(), tree.Elements[0], 100, func(*Element) bool { return false })
		if err != nil || got != tt.want {
			t.Errorf("%s: got %+v %v, want %+v", tt.name, got, err, tt.want)
		}
	}

	r := &WordingReader{ctx: t.Context(), left: 10, most: 10}
	r.sequence(&MarkedSequence{Closed: true, Items: []PaintedItem{{Kind: ItemNestedSequence, Nested: &MarkedSequence{Closed: true, MCIDWhy: WhyBadMCID}}}})
	if r.shown.why != WhyBadMCID || r.spoken.why != WhyBadMCID {
		t.Errorf("a number that the content reader does not know: %+v", r)
	}
}

func TestWordingLimits(t *testing.T) {
	const content = "/P << /MCID 0 >> BDC BT /F 10 Tf 10 100 Td (abcdef) Tj ET EMC"
	const kid = "<< /S /P /Pg 5 0 R /K 0 /ActualText (ABCDEF) >>"
	if w := readWording(t, kid, content, 6, ""); w != (Wording{Shown: "abcdef", Spoken: "ABCDEF"}) {
		t.Errorf("at the limit: %+v", w)
	}
	if w := readWording(t, kid, content, 5, ""); w.ShownWhy != WhyLongText || w.SpokenWhy != WhyLongText || len(w.Shown) > 6 || len(w.Spoken) > 6 {
		t.Errorf("too long: %+v", w)
	}

	// Many elements may name the same marked content.
	doc, err := Open(t.Context(), pdftest.Tagged("/K ["+kid+"]", []string{content}))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reader, err := doc.Wordings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	none := func(*Element) bool { return false }
	reader.left = 10
	for i, want := range []string{"", WhyPageContentLimit} {
		if w, err := reader.Read(t.Context(), tree.Elements[0], 100, none); err != nil || w.ShownWhy != want {
			t.Errorf("read %d: %+v %v", i, w, err)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reader.Read(ctx, tree.Elements[0], 100, none); !errors.Is(err, context.Canceled) {
		t.Errorf("a stop gives %v", err)
	}
}
