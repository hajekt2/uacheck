package facts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

// document builds a file with one page. Object 3 is the page, 4 the structure
// tree root with the given entries, 5 a font and 6 the page content. The other
// objects are numbered from 10.
func document(root, content string, objects ...string) []byte {
	all := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Resources << /Font << /F 5 0 R >> /XObject << /X 10 0 R /Y 11 0 R >> >> >>",
		"<< /Type /StructTreeRoot " + root + " >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", content),
		"null", "null", "null",
	}
	return pdftest.Serialize(append(all, objects...))
}

// damaged breaks the pointer to the cross-reference table. The reader finds the
// objects anyway, but cannot know that it found all of them.
func damaged(data []byte) []byte {
	at := bytes.LastIndex(data, []byte("startxref\n")) + len("startxref\n")
	return append(append(bytes.Clone(data[:at]), '1'), data[at:]...)
}

// damagedIf damages the file for a test that expects a missing object.
func damagedIf(reason string, data []byte) []byte {
	if reason == WhyMissing {
		return damaged(data)
	}
	return data
}

func readTree(t *testing.T, data []byte) *Tree {
	t.Helper()
	doc, err := pdf.Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := buildTree(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func gapReason(g *Gap) string {
	if g == nil {
		return ""
	}
	return g.Reason
}

// outline writes the tree as nested type names.
func outline(elements []*Element) string {
	var names []string
	for _, e := range elements {
		name := e.OriginalType
		if len(e.Children) > 0 {
			name += "(" + outline(e.Children) + ")"
		}
		names = append(names, name)
	}
	return strings.Join(names, " ")
}

func TestTreeState(t *testing.T) {
	catalog := func(entry string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R " + entry + " >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>",
		})
	}
	for _, test := range []struct {
		entry string
		state State
		gap   string
	}{
		{"", Absent, ""},
		{"/StructTreeRoot null", Absent, ""},
		{"/StructTreeRoot << >>", Present, ""},
		{"/StructTreeRoot 7", Unknown, WhyWrongType},
		{"/StructTreeRoot 99 0 R", Unknown, WhyMissing},
		{"/StructTreeRoot << >> /StructTreeRoot << >>", Unknown, WhyDuplicateKey},
	} {
		tree := readTree(t, damagedIf(test.gap, catalog(test.entry)))
		if tree.State != test.state || gapReason(tree.Gap()) != test.gap {
			t.Errorf("%q: got state %d gap %q", test.entry, tree.State, gapReason(tree.Gap()))
		}
	}
}

func TestTreeKids(t *testing.T) {
	const p = "<< /S /P >>"
	for _, test := range []struct {
		name, kids string
		objects    []string
		want       string
		gap        string
		gapAt      string // original type of the element with the gap
	}{
		{name: "one direct kid", kids: "/K << /S /P >>", want: "P"},
		{name: "none", kids: "", want: ""},
		{name: "document order", kids: "/K [10 0 R 11 0 R]", want: "Sect(H1 P) P",
			objects: []string{"<< /S /Sect /K [<< /S /H1 >> << /S /P >>] >>", p}},
		{name: "nulls are nothing", kids: "/K [null 10 0 R]", want: "P", objects: []string{"<< /S /P /K null >>"}},
		{name: "array in array", kids: "/K [[10 0 R] 11 0 R]", want: "P P", objects: []string{p, p}},
		{name: "indirect array", kids: "/K 10 0 R", want: "P", objects: []string{"[11 0 R]", p}},
		{name: "missing object", kids: "/K [10 0 R 99 0 R 11 0 R]", want: "P P", gap: WhyMissing, objects: []string{p, p}},
		{name: "missing kid of a child", kids: "/K 10 0 R", want: "Sect", gap: WhyMissing, gapAt: "Sect",
			objects: []string{"<< /S /Sect /K 99 0 R >>"}},
		{name: "string as kid", kids: "/K 10 0 R", want: "P", gap: WhyBadKid, gapAt: "P", objects: []string{"<< /S /P /K (x) >>"}},
		{name: "other dictionary", kids: "/K 10 0 R", want: "P", gap: WhyBadKid, gapAt: "P",
			objects: []string{"<< /S /P /K << /Type /Page >> >>"}},
		{name: "content of the root", kids: "/K [0 10 0 R]", want: "P", gap: WhyBadKid, objects: []string{p}},
		{name: "two K entries", kids: "/K 10 0 R", want: "P", gap: WhyDuplicateKey, gapAt: "P", objects: []string{"<< /S /P /K 0 /K 1 >>"}},
		{name: "no type", kids: "/K 10 0 R", want: "", gap: WhyNoType, gapAt: "", objects: []string{"<< /K 0 >>"}},
		{name: "shared kid", kids: "/K [10 0 R 11 0 R]", want: "Sect(P) Div", gap: WhySharedKid, gapAt: "Div",
			objects: []string{"<< /S /Sect /K 12 0 R >>", "<< /S /Div /K 12 0 R >>", p}},
		{name: "shared array", kids: "/K [10 0 R 11 0 R]", want: "Sect(P) Div", gap: WhySharedKid, gapAt: "Div",
			objects: []string{"<< /S /Sect /K 12 0 R >>", "<< /S /Div /K 12 0 R >>", "[13 0 R]", p}},
		{name: "own kid", kids: "/K 10 0 R", want: "Sect", gap: WhyKidLoop, gapAt: "Sect", objects: []string{"<< /S /Sect /K [10 0 R] >>"}},
		{name: "loop of two", kids: "/K 10 0 R", want: "Sect(Div(P))", gap: WhyKidLoop, gapAt: "Div",
			objects: []string{"<< /S /Sect /K 11 0 R >>", "<< /S /Div /K [10 0 R 12 0 R] >>", p}},
		{name: "loop to the root", kids: "/K 10 0 R", want: "Sect", gap: WhyBadKid, gapAt: "Sect", objects: []string{"<< /S /Sect /K 4 0 R >>"}},
		{name: "array in itself", kids: "/K 10 0 R", want: "P", gap: WhyKidLoop, objects: []string{"[10 0 R 11 0 R]", p}},
	} {
		t.Run(test.name, func(t *testing.T) {
			tree := readTree(t, damagedIf(test.gap, document(test.kids, "", test.objects...)))
			if got := outline(tree.Children); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
			gap := tree.Gap()
			if gapReason(gap) != test.gap {
				t.Fatalf("got gap %q, want %q", gapReason(gap), test.gap)
			}
			if gap != nil && gap.Element != nil && gap.Element.OriginalType != test.gapAt || test.gapAt != "" && gap.Element == nil {
				t.Errorf("gap is at %v, want %q", gap.Element, test.gapAt)
			}
		})
	}
}

func TestGapReachesAncestorsOnly(t *testing.T) {
	tree := readTree(t, damaged(document("/K 10 0 R", "",
		"<< /S /Document /K [11 0 R 12 0 R] >>",
		"<< /S /Sect /K << /S /P >> >>",
		"<< /S /Table /K [<< /S /TR /K 99 0 R >> << /S /TR >>] >>")))
	sect, table := tree.Children[0].Children[0], tree.Children[0].Children[1]
	if sect.Gap() != nil || table.Children[1].Gap() != nil {
		t.Error("an element without gaps below it reports one")
	}
	for _, e := range []*Element{tree.Children[0], table, table.Children[0]} {
		if gap := e.Gap(); gap == nil || gap.Element != table.Children[0] || gap.Reason != WhyMissing {
			t.Errorf("%s: got gap %+v", e.OriginalType, gap)
		}
	}
}

// Hides tells a rule whether an element may be missing below another, Loses
// whether it may be missing from the whole tree.
func TestGapHidesElements(t *testing.T) {
	for _, test := range []struct {
		kids, reason string
		hides, loses bool
	}{
		{"/K 99 0 R", WhyMissing, true, true},
		{"/K [-1 99 0 R]", WhyBadMCID, true, true},
		{"/K [99 0 R -1]", WhyMissing, true, true},
		{"/K -1", WhyBadMCID, false, false},
		{"/K (x)", WhyBadKid, false, false},
		{"/K 0 /Pg 99 0 R", WhyMissing, false, false},
		{"/K << /Type /MCR /MCID 0 /Stm 99 0 R >>", WhyMissing, false, false},
		{"/K << /Type /StructElement /S /Sect /K << /S /Figure >> >>", WhyBadKid, true, true},
		{"/K 11 0 R", WhyBadKid, true, true},
		{"/K 10 0 R", WhyKidLoop, true, false},
		{"/K [<< /S /P >> 12 0 R 12 0 R]", WhySharedKid, true, false},
		{"/K [12 0 R 12 0 R 99 0 R]", WhySharedKid, true, true},
		{"/K [10 0 R << /S /P /K 99 0 R >>]", WhyKidLoop, true, true},         // at a child
		{"/K [<< /S /Private /K 12 0 R >> 12 0 R]", WhySharedKid, true, true}, // nobody looks into a Private element
		{"/K [12 0 R << /S /Private /K 12 0 R >>]", WhySharedKid, true, false},
		{"/K << /S /Private /K [12 0 R << /S /P /K 12 0 R >>] >>", WhySharedKid, true, false},
		{"/K 0 /K 1", WhyDuplicateKey, true, true},
		{"/K [<< /S /P /K -1 >> << /S /P /K 99 0 R >>]", WhyBadMCID, true, true}, // at two children
		{"/K [<< /S /P /K 99 0 R >> << /S /P /K -1 >>]", WhyMissing, true, true},
		{"/K [<< /S /P /K -1 >> << /S /P /K -1 >>]", WhyBadMCID, false, false},
	} {
		tree := readTree(t, damaged(document("/K 10 0 R", "", "<< /S /Sect "+test.kids+" >>",
			pdftest.Stream("/Type /StructElem /S /Figure", ""), "<< /S /P >>")))
		for _, gap := range []*Gap{tree.Gap(), tree.Children[0].Gap()} {
			if gap == nil || gap.Reason != test.reason || gap.Hides != test.hides || gap.Loses != test.loses {
				t.Errorf("%s: got gap %+v", test.kids, gap)
			}
		}
	}
	tree := readTree(t, damaged(document("/K [<< /S /P /K -1 >> 99 0 R << /S /P >>]", "")))
	if gap := tree.Gap(); !gap.Hides || gap.Element != nil {
		t.Errorf("root: got %+v", gap)
	}
	if first, last := tree.Children[0].Gap(), tree.Children[1].Gap(); first.Hides || first.Element != tree.Children[0] || last != nil {
		t.Errorf("siblings: got %+v, %+v", first, last)
	}
}

// An element with two parents says so, with "twice" when one parent lists it twice.
// The array 13 has the Span.
func TestListedAgain(t *testing.T) {
	for kids, want := range map[string]string{
		"12 0 R << /S /Div /K 12 0 R >>": "P",
		"12 0 R 12 0 R":                  "twice P",
		"13 0 R 13 0 R":                  "Span",
		"<< /S /Div /K 13 0 R >> << /S /Sect /K 13 0 R >>":     "Span",
		"<< /S /Div /K 13 0 R >> 13 0 R":                       "Span",
		"<< /S /Private /K 12 0 R >> 12 0 R":                   "P",
		"12 0 R << /S /Private /K 12 0 R >>":                   "",
		"11 0 R":                                               "Sect", // its own descendant lists it
		"<< /S /Div /K [12 0 R 12 0 R] >> << /S /P /K 0 >>":    "twice P",
		"12 0 R << /S /Div /K 12 0 R >> << /S /Sect /K 1 >> 7": "P",
	} {
		tree := readTree(t, document("/K ["+kids+"]", "", "null", "<< /S /Sect /K << /S /Span /K 11 0 R >> >>", "<< /S /P >>", "[<< /S /Span >>]"))
		var got []string
		for _, e := range tree.Elements {
			if e.ListedTwice() {
				got = append(got, "twice "+e.OriginalType)
			}
			if e.ListedAgain() {
				got = append(got, e.OriginalType)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: got %q, want %q", kids, got, want)
		}
	}
}

// A bar stands before each element that a heading may be missing in front of. Object
// 12 is an H1, 13 a P, 14 an array with an H1 and 15 a Sect that lists itself.
func TestNumberedHeadingsKnownSince(t *testing.T) {
	for kids, want := range map[string]string{
		"12 0 R 13 0 R":                                          "H1 P",
		"99 0 R 13 0 R 12 0 R":                                   "|P H1",
		"13 0 R 99 0 R 12 0 R":                                   "P |H1",
		"13 0 R 12 0 R 99 0 R":                                   "P H1",
		"(x) 12 0 R":                                             "H1",
		"<< /S /Sect /K 99 0 R >> 13 0 R":                        "Sect |P",
		"<< /S /Private /K 99 0 R >> 13 0 R":                     "Private P",
		"<< /S /Bad /K << /S /H1 >> >> 13 0 R":                   "Bad H1 |P",
		"<< /S /Private /K << /S /Bad >> >> 13 0 R":              "Private Bad P",
		"13 0 R 13 0 R 12 0 R":                                   "P H1",
		"13 0 R 12 0 R << /S /TD >> 12 0 R 11 0 R":               "P |H1 |TD |Div",
		"13 0 R << /S /Sect /K 12 0 R >> << /S /TD /K 12 0 R >>": "P Sect |H1 |TD",
		"<< /S /Div /K 14 0 R >> 13 0 R 14 0 R 11 0 R":           "Div |H1 |P |Div",
		"12 0 R << /S /Private /K 12 0 R >> 13 0 R":              "H1 Private P",
		"<< /S /Private /K 12 0 R >> 13 0 R 12 0 R 11 0 R":       "Private H1 P |Div",
		"<< /S /Private /K 13 0 R >> 13 0 R 11 0 R":              "Private P Div",
		"15 0 R 13 0 R":                                          "|Sect |P",
		"16 0 R 13 0 R 16 0 R 11 0 R":                            "Private H1 P Div",
		"17 0 R 13 0 R 17 0 R 11 0 R":                            "Sect Private H1 P Div",
		"<< /S /Private /K 17 0 R >> 13 0 R 17 0 R 11 0 R":       "Private Sect Private H1 P |Div",
		"18 0 R 13 0 R 18 0 R 11 0 R":                            "H P Div",
	} {
		tree := readTree(t, damaged(document("/RoleMap << /Bad 7 >> /K ["+kids+"]", "", "null",
			"<< /S /Div >>", "<< /S /H1 >>", "<< /S /P >>", "[<< /S /H1 >>]", "<< /S /Sect /K 15 0 R >>",
			"<< /S /Private /K << /S /H1 >> >>", "<< /S /Sect /K << /S /Private /K << /S /H1 >> >> >>", "<< /S /H >>")))
		var got []string
		var earlier *Element
		for _, e := range tree.Elements {
			name := e.OriginalType
			if !e.NumberedHeadingsKnownSince(earlier) {
				name = "|" + name
			}
			got, earlier = append(got, name), e
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: got %q, want %q", kids, got, want)
		}
	}
}

// Gaps has each gap at its own element, with what that one alone hides.
func TestGapsAreListedOnce(t *testing.T) {
	tree := readTree(t, damaged(document("/K [(x) << /S /Sect /K [-1 << /S /P /K 99 0 R >> << /S /Div >>] >>]", "")))
	var got []string
	for _, gap := range tree.Gaps() {
		name := "root"
		if gap.Element != nil {
			name = gap.Element.OriginalType
		}
		got = append(got, fmt.Sprintf("%s %s %t", name, gap.Reason, gap.Loses))
	}
	want := []string{"root " + WhyBadKid + " false", "Sect " + WhyBadMCID + " false", "P " + WhyMissing + " true"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Every kind of value that a file can put into K, there and behind a reference,
// alone and in an array.
func TestEveryKindOfKid(t *testing.T) {
	for _, test := range []struct {
		kid, reason string // no reason: the kid is understood
		hides       bool
	}{
		{"null", "", false},
		{"true", WhyBadKid, false},
		{"0", "", false},
		{"-1", WhyBadMCID, false},
		{"1.5", WhyBadKid, false},
		{"(x)", WhyBadKid, false},
		{"<78>", WhyBadKid, false},
		{"/Figure", WhyBadKid, false},
		{"[]", "", false},
		{"[<< /S /Figure >>]", "", false},
		{"[(x)]", WhyBadKid, false},
		{"<< /S /Figure >>", "", false},
		{"<< /Type /StructElem /S /Figure >>", "", false},
		{"<< /Type /Other /S /Figure >>", WhyBadKid, true},
		{"<< /Type 7 /S /Figure >>", WhyWrongType, true},
		{"<< /Type /MCR /MCID 0 >>", "", false},
		{"<< /Type /MCR >>", WhyBadMCID, false},
		{"<< /Type /OBJR /Obj 3 0 R >>", "", false},
		{"<< /Type /OBJR >>", WhyBadKid, false},
		{pdftest.Stream("/Type /StructElem /S /Figure", ""), WhyBadKid, true}, // only behind a reference
		{pdftest.Stream("/S /Figure", ""), WhyBadKid, true},
		{pdftest.Stream("", ""), WhyBadKid, true},
		{"bogus", WhyUnreadable, true},
		{"99 0 R", WhyMissing, true},
	} {
		forms := []string{"/K 11 0 R", "/K [11 0 R]", "/K 12 0 R"}
		if !strings.Contains(test.kid, "stream") {
			forms = append(forms, "/K "+test.kid, "/K ["+test.kid+"]")
		}
		for _, form := range forms {
			data := damagedIf(test.reason, document("/K 10 0 R", "", "<< /S /Sect /Pg 3 0 R "+form+" >>", test.kid, "11 0 R"))
			tree := readTree(t, data)
			gap := tree.Children[0].Gap()
			if gapReason(gap) != test.reason || gap != nil && gap.Hides != test.hides {
				t.Errorf("%s with %q: got gap %+v", form, test.kid, gap)
			}
			// What Hides is for: a figure in the file is in the tree, or may be missing.
			figure := strings.Contains(test.kid, "/S /Figure")
			if found := len(tree.Elements) == 2; figure && !found && (gap == nil || !gap.Hides) || found != (figure && test.reason == "") {
				t.Errorf("%s with %q: got %d elements, gap %+v", form, test.kid, len(tree.Elements), gap)
			}
		}
	}
}

func TestTypes(t *testing.T) {
	long := strings.Repeat("a", 128)
	for _, test := range []struct{ roleMap, original, want, why string }{
		{"", "Figure", "Figure", ""},
		{"", "Chart", "", NotMapped},
		{"/RoleMap << /Chart /Figure >>", "Chart", "Figure", ""},
		{"/RoleMap << /Chart /Image /Image /Figure >>", "Chart", "Figure", ""},
		{"/RoleMap << /Chart /Image >>", "Chart", "", NotMapped},
		{"/RoleMap << /Chart /Chart >>", "Chart", "", RoleMapLoop},
		{"/RoleMap << /Chart /Image /Image /Chart >>", "Chart", "", RoleMapLoop},
		{"/RoleMap << /Lead /Chart /Chart /Image /Image /Chart >>", "Lead", "", RoleMapLoop},
		// A standard type is mapped too, and the chain ends at a standard type.
		{"/RoleMap << /Figure /P >>", "Figure", "P", ""},
		{"/RoleMap << /P /P >>", "P", "P", ""},
		{"/RoleMap << /Figure /Chart /Chart /P >>", "Figure", "P", ""},
		{"/RoleMap << /Figure /Chart >>", "Figure", "", NotMapped},
		{"/RoleMap << /Chart /P /P /Span >>", "Chart", "P", ""},
		// Headings from H7 up keep their level.
		{"/RoleMap << /H7 /H6 >>", "H7", "H7", ""},
		{"/RoleMap << /Deep /H10 /H10 /P >>", "Deep", "H10", ""},
		{"/RoleMap << /H07 /P >>", "H07", "P", ""},
		{"/RoleMap 7", "Chart", "", WhyWrongType},
		{"/RoleMap 7", "Figure", "", WhyWrongType},
		{"/RoleMap 7", "H7", "", WhyWrongType},
		{"/RoleMap 99 0 R", "Chart", "", WhyMissing},
		{"/RoleMap << /H7 99 0 R >>", "H7", "", WhyMissing},
		{"/RoleMap << /Chart /P /Chart /Figure >>", "Chart", "", WhyDuplicateKey},
		{"/RoleMap << /Other /P /Other /Figure /Chart /Figure >>", "Chart", "Figure", ""},
		{"/RoleMap << /Chart (Figure) >>", "Chart", "", WhyWrongType},
		{"/RoleMap << /Chart /" + long + " >>", "Chart", "", WhyLongName},
	} {
		tree := readTree(t, damagedIf(test.why, document(test.roleMap+" /K << /S /"+test.original+" >>", "")))
		e := tree.Children[0]
		if e.OriginalType != test.original || e.Type != test.want || e.TypeWhy != test.why {
			t.Errorf("%s with %q: got %q %q, want %q %q", test.original, test.roleMap, e.Type, e.TypeWhy, test.want, test.why)
		}
		known := test.why == "" || test.why == NotMapped || test.why == RoleMapLoop
		if (e.Gap() == nil) != known {
			t.Errorf("%s with %q: got gap %+v", test.original, test.roleMap, e.Gap())
		}
	}
}

func TestEntries(t *testing.T) {
	for _, test := range []struct {
		alt  string
		want Entry
	}{
		{"", Entry{State: Absent}},
		{"/Alt null", Entry{State: Absent}},
		{"/Alt ()", Entry{State: Present}},
		{"/Alt (A chart)", Entry{State: Present, Value: "A chart", Readable: true}},
		{"/Alt <FEFF010D>", Entry{State: Present, Value: "č", Readable: true}},
		{"/Alt 10 0 R", Entry{State: Present, Value: "shared", Readable: true}},
		{"/Alt <4100>", Entry{State: Present, Value: "A\ufffd", Readable: true, Why: WhyBadText}},
		{"/Alt <FEFF0041D8>", Entry{State: Present, Value: "\ufffd", Why: WhyBadText}},
		{"/Alt /Chart", Entry{Why: WhyWrongType}},
		{"/Alt 99 0 R", Entry{Why: WhyMissing}},
		{"/Alt (a) /Alt (b)", Entry{Why: WhyDuplicateKey}},
	} {
		tree := readTree(t, damagedIf(test.want.Why, document("/K << /S /Figure "+test.alt+" >>", "", "(shared)")))
		if e := tree.Children[0]; e.Alt != test.want || e.ActualText.State != Absent {
			t.Errorf("%q: got %+v", test.alt, e.Alt)
		}
	}
	tree := readTree(t, document("/K << /S /P /ID <00FF> /Lang (en) /E (for example) /ActualText (x) >>", ""))
	e := tree.Children[0]
	if e.ID.Value != "\x00\xff" || e.Lang.Value != "en" || e.E.Value != "for example" || e.ActualText.Value != "x" {
		t.Errorf("got %+v", e)
	}
}

func TestReadable(t *testing.T) {
	for value, want := range map[string]bool{
		"": false, "\ufffd": false,
		" \u00a0\t\n":            false,
		"\u00ad\u200b\ufeff\x00": false,
		"\ufe0f":                 false, // variation selector
		"\u034f":                 false, // combining grapheme joiner
		"\u3164":                 false, // Hangul filler
		"\U000e0100":             false, // variation selector 17
		"\u2764\ufe0f":           true,
		"a\u034fb":               true,
		"-":                      true,
		"caf\ufffd":              true,
	} {
		if got := strings.ContainsFunc(value, readable); got != want {
			t.Errorf("%q: got %t", value, got)
		}
	}
}

func TestAttributes(t *testing.T) {
	for _, test := range []struct {
		name, entries, classes string
		want                   string // name value, or the reason
		state                  State
	}{
		{name: "none", state: Absent},
		{name: "dictionary", entries: "/A << /O /Table /Scope /Row >>", state: Present, want: "Row"},
		{name: "other owner", entries: "/A << /O /Layout /Scope /Row >>", state: Absent},
		{name: "no owner", entries: "/A << /Scope /Row >>", state: Absent},
		{name: "revision numbers", entries: "/A [<< /O /Layout >> 0 << /O /Table /Scope /Row >> 2]", state: Present, want: "Row"},
		{name: "class", entries: "/C /Head", classes: "/Head << /O /Table /Scope /Column >>", state: Present, want: "Column"},
		{name: "class list", entries: "/C [/None 0 /Head 1]", classes: "/Head [<< /O /List >> << /O /Table /Scope /Column >>]", state: Present, want: "Column"},
		{name: "A before C", entries: "/A << /O /Table /Scope /Row >> /C /Head", classes: "/Head << /O /Table /Scope /Column >>", state: Present, want: "Row"},
		{name: "two values", entries: "/A [<< /O /Table /Scope /Row >> << /O /Table /Scope /Both >>]", want: WhyConflict},
		{name: "unread object", entries: "/A [99 0 R << /O /Table >>]", want: WhyMissing},
		{name: "unread object hides the class", entries: "/A 99 0 R /C /Head", classes: "/Head << /O /Table /Scope /Column >>", want: WhyMissing},
		{name: "unread class", entries: "/C /Head", classes: "/Head 99 0 R", want: WhyMissing},
		{name: "unread value", entries: "/A << /O /Table /Scope 99 0 R >>", want: WhyMissing},
		{name: "unread owner", entries: "/A << /O 99 0 R /Scope /Row >>", want: WhyMissing},
		{name: "wrong type", entries: "/A (Scope)", want: WhyWrongType},
		{name: "an object cannot be read, another has the attribute", entries: "/A [99 0 R << /O /Table /Scope /Row >>]", want: WhyMissing},
		{name: "the same in the other order", entries: "/A [<< /O /Table /Scope /Row >> 99 0 R]", want: WhyMissing},
		{name: "an owner cannot be read, another has the attribute", entries: "/A [<< /O 99 0 R /Scope /Column >> << /O /Table /Scope /Row >>]", want: WhyMissing},
		{name: "a later class cannot be read", entries: "/C [/H1 /H2]", classes: "/H1 << /O /Table /Scope /Row >> /H2 99 0 R", want: WhyMissing},
		{name: "an earlier class cannot be read", entries: "/C [/H2 /H1]", classes: "/H1 << /O /Table /Scope /Row >> /H2 99 0 R", want: WhyMissing},
		{name: "a class name cannot be read", entries: "/C [/H1 99 0 R]", classes: "/H1 << /O /Table /Scope /Row >>", want: WhyMissing},
		{name: "A before a class that cannot be read", entries: "/A << /O /Table /Scope /Row >> /C 99 0 R", state: Present, want: "Row"},
		// ISO 32000-1 does not say which class wins.
		{name: "two classes", entries: "/C [/Base /Col]", classes: "/Base << /O /Table /Scope /Row >> /Col << /O /Table /Scope /Column >>", want: WhyConflict},
		// A number may only stand behind a member of A or C.
		{name: "A is a number", entries: "/A 5", want: WhyWrongType},
		{name: "A holds only a number", entries: "/A [5]", want: WhyWrongType},
		{name: "two numbers in A", entries: "/A [<< /O /Table /Scope /Row >> 0 1]", want: WhyWrongType},
		{name: "C is a number", entries: "/C 5", want: WhyWrongType},
		{name: "C starts with a number", entries: "/C [5 /Head]", classes: "/Head << /O /Table /Scope /Row >>", want: WhyWrongType},
		{name: "a class is a number", entries: "/C /Head", classes: "/Head 5", want: WhyWrongType},
		{name: "a number in a class", entries: "/C /Head", classes: "/Head [<< /O /Table /Scope /Row >> 2]", want: WhyWrongType},
		{name: "a number behind null in A", entries: "/A [null 5]", want: WhyWrongType},
		{name: "a number behind null in C", entries: "/C [null 5]", want: WhyWrongType},
		{name: "a number behind null, then the attribute", entries: "/A [null 5 << /O /Table /Scope /Row >>]", want: WhyWrongType},
		{name: "a number behind an undefined object", entries: "/A [99 0 R 5 << /O /Table /Scope /Row >>]", want: WhyWrongType},
		{name: "null between objects", entries: "/A [null << /O /Table /Scope /Row >> 5 null]", state: Present, want: "Row"},
		{name: "array in A", entries: "/A [[<< /O /Table /Scope /Row >>]]", want: WhyWrongType},
		{name: "two A entries", entries: "/A << /O /Table >> /A << /O /Table >>", want: WhyDuplicateKey},
		{name: "two C entries", entries: "/C /Head /C /None", want: WhyDuplicateKey},
	} {
		tree := readTree(t, damagedIf(test.want, document("/ClassMap << "+test.classes+" >> /K << /S /TH "+test.entries+" >>", "")))
		got := tree.Children[0].Attribute("Table", "Scope")
		if got.State != test.state || got.Value.Name+got.Why != test.want {
			t.Errorf("%s: got %d %q %q", test.name, got.State, got.Value.Name, got.Why)
		}
		if tree.Gap() != nil {
			t.Errorf("%s: an attribute is a gap", test.name)
		}
	}

	tree := readTree(t, document("/ClassMap 7 /K [<< /S /TH /C /Head >> << /S /TD /A << /O /Table /Headers [10 0 R (b)] >> >>]", "", "(a)"))
	if got := tree.Children[0].Attribute("Table", "Scope"); got.Why != WhyWrongType {
		t.Errorf("class map of a wrong type: got %+v", got)
	}
	for _, member := range []string{"bogus", "1.2.3", "<z>", "(a) bogus"} {
		tree := readTree(t, document("/K << /S /TD /A << /O /Table /Headers ["+member+"] >> >>", ""))
		if got := tree.Children[0].Attribute("Table", "Headers"); got.State != Unknown || got.Why != WhyUnreadable {
			t.Errorf("headers [%s]: got %+v", member, got)
		}
	}
	headers := tree.Children[1].Attribute("Table", "Headers").Value.Array
	if len(headers) != 2 || string(headers[0].Bytes) != "a" || string(headers[1].Bytes) != "b" {
		t.Errorf("got headers %+v", headers)
	}
}

func TestContent(t *testing.T) {
	tree := readTree(t, document("/K 10 0 R", "",
		"<< /S /P /Pg 3 0 R /K [0 << /S /Span >> << /Type /MCR /MCID 1 /Stm 12 0 R >> << /Type /OBJR /Obj 11 0 R >> << /Type /OBJR /Pg 10 0 R /Obj 12 0 R >>] >>",
		"<< /Subtype /Link >>", pdftest.Stream("/Type /XObject", "")))
	e := tree.Children[0]
	var got []string
	for _, c := range e.Content {
		s := fmt.Sprintf("kind %d page %d mcid %d", c.Kind, c.Page, c.MCID)
		if c.Stream != nil {
			s += fmt.Sprintf(" stream %d", c.Stream.Object)
		}
		if c.Object != nil {
			s += fmt.Sprintf(" object %d", c.Object.Object)
		}
		got = append(got, s)
	}
	want := []string{"kind 0 page 1 mcid 0", "kind 0 page 1 mcid 1 stream 12", "kind 1 page 1 mcid 0 object 11", "kind 2 page 0 mcid 0 object 12"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || len(e.Children) != 1 || tree.Gap() != nil {
		t.Errorf("got %q, gap %+v", got, tree.Gap())
	}

	for _, test := range []struct{ kid, gap string }{
		{"-1", WhyBadMCID},
		{"<< /Type /MCR >>", WhyBadMCID},
		{"<< /Type /MCR /MCID 99 0 R >>", WhyMissing},
		{"<< /Type /OBJR >>", WhyBadKid},
		{"<< /Type /OBJR /Obj 99 0 R >>", WhyMissing},
		{"<< /Type /MCR /MCID 0 /Stm 99 0 R >>", WhyMissing},
		{"<< /Type /MCR /MCID 0 /Stm 10 0 R >>", WhyWrongType},
		{"<< /Type /MCR /MCID 0 /Stm 11 0 R >>", WhyWrongType},
		{"<< /Type /MCR /MCID 0 /Pg 99 0 R >>", WhyMissing},
		{"<< /Type /MCR /MCID 0 /Pg 10 0 R >>", WhyWrongType},
		{"<< /Type /MCR /MCID 0 /Pg << /Type /Page >> >>", WhyWrongType},
		{"<< /Type /MCR /MCID 0 /Pg 3 0 R /Pg 3 0 R >>", WhyDuplicateKey},
		{"<< /Type /OBJR /Obj 13 0 R /Pg 99 0 R >>", WhyMissing},
		{"0 /Pg 99 0 R", WhyMissing},
		{"<< /Type /OBJR /Obj 12 0 R >>", ""}, // Subtype is null
		{"<< /Type /OBJR /Obj 13 0 R >>", ""},
		{"<< /Type /OBJR /Obj 14 0 R >>", WhyMissing},
		{"<< /Type /OBJR /Obj 15 0 R >>", WhyMissing},
		{"<< /Type /OBJR /Obj 16 0 R >>", WhyWrongType},
	} {
		tree := readTree(t, damagedIf(test.gap, document("/K << /S /P /K "+test.kid+" >>", "",
			"42", "<< /A 1 >>", "<< /Subtype null >>", "<< /Subtype /Link >>",
			"<< /Type 99 0 R /Subtype /Link >>", "<< /Subtype 99 0 R >>", "<< /Subtype 7 >>")))
		e := tree.Children[0]
		if gapReason(e.Gap()) != test.gap {
			t.Errorf("%s: got gap %+v", test.kid, tree.Gap())
		}
		annotation := len(e.Content) == 1 && e.Content[0].Kind == Annotation
		if want := strings.Contains(test.kid, "/Obj 13 "); annotation != want {
			t.Errorf("%s: annotation is %v", test.kid, annotation)
		}
	}
}

// A reference may lead to another reference. It means the object at the end.
func TestReferenceToReference(t *testing.T) {
	tree := readTree(t, document("/K 14 0 R", mark(0, "/X Do"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", mark(1, show("abc"))),
		"10 0 R", "3 0 R", "<< /Subtype /Link >>", "15 0 R",
		"<< /S /P /Pg 12 0 R /K [0 << /Type /MCR /MCID 1 /Stm 11 0 R >> << /Type /OBJR /Obj 16 0 R >>] >>", "13 0 R"))
	e := tree.Children[0]
	if tree.Gap() != nil || len(e.Content) != 3 {
		t.Fatalf("got %+v, gap %+v", e, tree.Gap())
	}
	for _, c := range e.Content {
		if c.Page != 1 {
			t.Errorf("got page %d", c.Page)
		}
	}
	if stream, object := e.Content[1].Stream, e.Content[2].Object; stream.Object != 10 || object.Object != 13 || e.Ref.Object != 15 {
		t.Errorf("got stream %v, object %v, element %v", stream, object, e.Ref)
	}
	if l, _ := locate(t, e); l.Text != "abc" {
		t.Errorf("got %+v", l)
	}
}

// A small file can hold any number of references that need the proof.
func TestManyUndefinedReferences(t *testing.T) {
	objects := make([]string, 8_000)
	for i := range objects {
		objects[i] = "0"
	}
	tree := readTree(t, document("", "", objects...))
	last := reference(pdf.Ref{Object: 8_009, Generation: 1}) // it has generation 0
	start := time.Now()
	for range 4_000_000 {
		if v, reason := tree.source.resolve(last); v.Kind != "" || reason != "" {
			t.Fatalf("got %+v, %q", v, reason)
		}
	}
	took := time.Since(start)
	t.Logf("took %v", took)
	if took > 5*time.Second { // the host may be busy
		t.Errorf("took %v", took)
	}
}

func TestDeepTree(t *testing.T) {
	var objects []string
	for i := range 1000 {
		objects = append(objects, fmt.Sprintf("<< /S /Div /K %d 0 R >>", i+11))
	}
	tree := readTree(t, document("/K 10 0 R", "", append(objects, "<< /S /P >>")...))
	last := tree.Elements[len(tree.Elements)-1]
	if len(tree.Elements) != maxDepth+1 {
		t.Errorf("got %d elements", len(tree.Elements))
	}
	if gap := tree.Children[0].Gap(); gap == nil || gap.Reason != WhyDepthLimit || gap.Element != last {
		t.Errorf("got gap %+v", gap)
	}
	if l, _ := locate(t, last); strings.Count(l.StructPath, "/") != 0 || l.Object == "" {
		t.Errorf("got path %q", l.StructPath)
	}
}

// Every level names the next one twice, which makes 2^60 paths to the last.
func TestSharedKidsAreVisitedOnce(t *testing.T) {
	var objects []string
	for i := range 60 {
		objects = append(objects, fmt.Sprintf("<< /S /Div /K [%d 0 R %d 0 R] >>", i+11, i+11))
	}
	tree := readTree(t, document("/K 10 0 R", "", append(objects, "<< /S /P >>")...))
	if len(tree.Elements) != 61 || gapReason(tree.Gap()) != WhySharedKid {
		t.Errorf("got %d elements, gap %+v", len(tree.Elements), tree.Gap())
	}
}

func TestNodeLimit(t *testing.T) {
	// The reader refuses one array of that length, so there are 20 of them.
	kid := "<< /S /Div /K [" + strings.Repeat("0 ", 30_000) + "] >>"
	objects := []string{""}
	kids := ""
	for i := range 20 {
		objects = append(objects, kid)
		kids += fmt.Sprintf("%d 0 R ", i+11)
	}
	objects[0] = "<< /S /Document /K [" + kids + "] >>"
	tree := readTree(t, document("/K 10 0 R", "", objects...))
	if len(tree.contents)+len(tree.Elements) != maxNodes {
		t.Errorf("got %d content items and %d elements", len(tree.contents), len(tree.Elements))
	}
	first, last := tree.Elements[1], tree.Elements[len(tree.Elements)-1]
	if gapReason(tree.Children[0].Gap()) != WhyNodeLimit || first.Gap() != nil || gapReason(last.Gap()) != WhyNodeLimit {
		t.Errorf("got gaps %+v, %+v, %+v", tree.Gap(), first.Gap(), last.Gap())
	}
}

// A reference to an object that the file does not define means null.
func TestUndefinedObjectIsNull(t *testing.T) {
	const undefined = " 99 0 R"
	data := document("/ClassMap"+undefined+" /RoleMap"+undefined+" /K [10 0 R"+undefined+"]", "",
		"<< /S /Figure /Pg 3 0 R /Alt"+undefined+" /ID"+undefined+" /A [99 0 R << /O /Table /Scope 99 0 R >>] /C [/Head 99 0 R] /K [99 0 R 0 << /Type /MCR /MCID 1 /Stm 99 0 R /Pg 99 0 R >>] >>")
	tree := readTree(t, data)
	e := tree.Children[0]
	if tree.Gap() != nil || len(tree.Elements) != 1 || e.Type != "Figure" || e.Alt.State != Absent || e.ID.State != Absent {
		t.Errorf("got %+v, gap %+v", e, tree.Gap())
	}
	if got := e.Attribute("Table", "Scope"); got.State != Absent {
		t.Errorf("got %+v", got)
	}
	if len(e.Content) != 2 || *e.Content[1] != (Content{Page: 1, MCID: 1, element: e, index: 1}) {
		t.Errorf("got %+v", e.Content)
	}
	if tree := readTree(t, damaged(data)); tree.Gap() == nil || tree.Children[0].Alt.Why != WhyMissing {
		t.Errorf("damaged file: got gap %+v, %+v", tree.Gap(), tree.Children[0].Alt)
	}

	// Object 11 in different states. Each file is otherwise intact.
	for _, test := range []struct {
		name, ref, old, new string
		want                Entry
	}{
		{"defined", "11 0 R", "", "", Entry{State: Present, Value: "x", Readable: true}},
		{"other generation", "11 1 R", "", "", Entry{State: Absent}},
		{"after the last object", "13 0 R", "", "", Entry{State: Absent}},
		{"no entry in the table", "13 0 R", "/Size 13", "/Size 14", Entry{Why: WhyMissing}},
	} {
		data := document("/K 10 0 R", "", "<< /S /Figure /Alt "+test.ref+" >>", "(x)", "null")
		data = bytes.Replace(data, []byte(test.old), []byte(test.new), 1)
		if got := readTree(t, data).Children[0].Alt; got != test.want {
			t.Errorf("%s: got %+v", test.name, got)
		}
	}
}

// The cross-reference table leads to another object than it says.
func TestUnprovenObjectIsNotAbsent(t *testing.T) {
	data := document("/K << /S /Figure /Alt 10 0 R /K 11 0 R >>", "", "(x)", "<< /S /P >>")
	data = bytes.Replace(data, []byte("\n10 0 obj"), []byte("\n70 0 obj"), 1)
	data = bytes.Replace(data, []byte("\n11 0 obj"), []byte("\n71 0 obj"), 1)
	e := readTree(t, data).Children[0]
	if e.Alt != (Entry{Why: WhyUnreadable}) || gapReason(e.Gap()) != WhyUnreadable {
		t.Errorf("got %+v, gap %+v", e.Alt, e.Gap())
	}
}

// Many places refer to one large object, which must not be read for each.
func TestSharedObjectsAreReadOnce(t *testing.T) {
	const n = 8_000
	keys := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "/K%d 0 ", i)
		}
		return b.String()
	}
	repeat := func(s string) string { return strings.Repeat(s, n) }
	// The reader refuses one array with that many elements, so there are eight.
	const cells = "/K [12 0 R 13 0 R 14 0 R 15 0 R 16 0 R 17 0 R 18 0 R 19 0 R]"
	objects := func(first, second, element string) []string {
		list := []string{first, second}
		for range 8 {
			list = append(list, "["+strings.Repeat(element, n/8)+"]")
		}
		return list
	}
	headers := repeat("11 0 R ")
	classes := "/H [" + strings.Repeat("11 0 R ", 15) + "] "
	for _, test := range []struct {
		name, root string
		objects    []string
		elements   int
		headers    State
	}{
		{"attribute value", cells, objects("<< /O /Table /Headers ["+headers+"] >>", "(a)", "<< /S /TD /A 10 0 R >>"), n, Present},
		{"attribute value behind a reference", cells, objects("["+headers+"]", "(a)", "<< /S /TD /A << /O /Table /Headers 10 0 R >> >>"), n, Present},
		{"attribute value without references", cells, objects("<< /O /Table /Headers ["+repeat("(a)")+"] >>", "null", "<< /S /TD /A 10 0 R >>"), n, Present},
		{"list of attribute objects", cells, objects("["+headers+"]", "<< /O /Layout >>", "<< /S /TD /A 10 0 R >>"), n, Absent},
		{"list of class names", "/ClassMap << /H << /O /Layout >> >> " + cells, objects("["+repeat("/H ")+"]", "null", "<< /S /TD /C 10 0 R >>"), n, Absent},
		{"class", "/ClassMap << /H [" + headers + "] >> " + cells, objects("null", "<< /O /Layout >>", "<< /S /TD /C /H >>"), n, Absent},
		{"attribute object with a duplicate key", cells, objects("<< /O /Layout /K0 1 "+keys(n)+">>", "null", "<< /S /TD /A 10 0 R >>"), n, Absent},
		// 15 classes with 15 objects each make 225 for each of the elements.
		{"short arrays", "/ClassMap << " + classes + ">> " + cells, objects("["+strings.Repeat("/H ", 15)+"]", "<< /O /Layout >>", "<< /S /TD /C 10 0 R >>"), n, Absent},
		{"kid with a duplicate key", "/K [" + repeat("10 0 R ") + "]", []string{"<< /S /P /K0 1 " + keys(n) + ">>"}, 1, Absent},
	} {
		data := document(test.root, "", test.objects...)
		start := time.Now()
		tree := readTree(t, data)
		for _, e := range tree.Elements {
			if a := e.Attribute("Table", "Headers"); a.State != test.headers || a.State == Present && len(a.Value.Array) != n {
				t.Fatalf("%s: got %d %q", test.name, a.State, a.Why)
			}
			for i := range 12 { // as several rules would
				e.Attribute("Table", fmt.Sprint(i))
			}
		}
		took := time.Since(start)
		t.Logf("%s: %d bytes took %v", test.name, len(data), took)
		if len(tree.Elements) != test.elements || took > 2*time.Second { // the host may be busy
			t.Errorf("%s: got %d elements in %v", test.name, len(tree.Elements), took)
		}
	}
}

// The tree is shared, and what a stopped call could not read is read again.
func TestTreeOfDocument(t *testing.T) {
	doc, err := Open(t.Context(), document("/ClassMap << /Row [10 0 R] >> /K << /S /TH /C /Row >>", "", "<< /O /Table /Scope /Row >>"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	first, err := doc.Tree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if got := first.Elements[0].Attribute("Table", "Scope"); got.State != Unknown || !errors.Is(first.Err(), context.Canceled) {
		t.Errorf("after a stop: got %+v, %v", got, first.Err())
	}
	second, err := doc.Tree(t.Context())
	if err != nil || first != second {
		t.Fatalf("got another tree, %v", err)
	}
	if got := second.Elements[0].Attribute("Table", "Scope"); got.Value.Name != "Row" || second.Err() != nil {
		t.Errorf("got %+v, %v", got, second.Err())
	}
}

// stopping is a context that is cancelled after a number of questions.
type stopping struct {
	context.Context
	left int
}

func (c *stopping) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// A stop at any place, also in the proof that an object is not defined, must not
// look like a property of the file, and the next question gets the full answer.
func TestStopWhileProving(t *testing.T) {
	stopped, answered := 0, 0
	for n := range 60 {
		doc, err := Open(t.Context(), document("/K << /S /TH /A << /O /Table /Scope 99 0 R >> >>", ""))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Tree(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, ctx := range []context.Context{&stopping{t.Context(), n}, t.Context()} {
			tree, err := doc.Tree(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got := tree.Elements[0].Attribute("Table", "Scope")
			switch err := tree.source.stop; {
			case errors.Is(err, context.Canceled) && got.State == Unknown && ctx != t.Context():
				stopped++
			case err == nil && got.State == Absent:
				answered++
			default:
				t.Errorf("%d: got %+v, %v", n, got, err)
			}
		}
	}
	if stopped == 0 || answered <= 60 { // the second question is always answered
		t.Errorf("stopped %d, answered %d", stopped, answered)
	}
}

func TestLongRoleMapChain(t *testing.T) {
	var roles, kids strings.Builder
	for i := range 20_000 {
		fmt.Fprintf(&roles, "/T%d /T%d ", i, i+1)
		fmt.Fprintf(&kids, "<< /S /T%d >> ", i)
	}
	tree := readTree(t, document("/RoleMap 10 0 R /K 11 0 R", "", "<< "+roles.String()+"/T20000 /P >>", "["+kids.String()+"]"))
	for _, e := range tree.Elements {
		if e.Type != "P" {
			t.Fatalf("%s: got %q %q", e.OriginalType, e.Type, e.TypeWhy)
		}
	}
}

func TestReadTreeCancelled(t *testing.T) {
	doc, err := pdf.Read(t.Context(), document("/K << /S /P >>", ""))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if tree, err := buildTree(ctx, doc); tree != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, %v", tree, err)
	}
}
