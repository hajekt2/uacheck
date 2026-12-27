package notes

import (
	"cmp"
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

// linkFile is a file with two pages. Object 3 is the first page, 4 the second and 9
// cannot be read. Objects of the caller start at 10.
type linkFile struct {
	catalog   string // more entries of the catalog
	resources string // of the first page
	content   string // of the first page
	kids      []string
	objects   []string
	count     int // of the page tree, if it is wrong
}

// object adds an object and returns a reference to it.
func (f *linkFile) object(value string) string {
	f.objects = append(f.objects, value)
	return fmt.Sprintf("%d 0 R", 9+len(f.objects))
}

// link adds a link annotation with these entries and the Link element that has it.
func (f *linkFile) link(entries string) *linkFile {
	annotation := f.object("<< /Type /Annot /Subtype /Link /Rect [0 0 1 1] " + entries + " >>")
	f.kids = append(f.kids, linkTo(annotation))
	return f
}

func (f *linkFile) note(entries ...string) *linkFile {
	f.kids = append(f.kids, note(entries...))
	return f
}

func (f *linkFile) open(t *testing.T) *facts.Document {
	t.Helper()
	objects := append([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R " + f.catalog + " >>",
		fmt.Sprintf("<< /Type /Pages /Kids [3 0 R 4 0 R] /Count %d /MediaBox [0 0 600 800] >>", cmp.Or(f.count, 2)),
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Resources << " + f.resources + " >> >>",
		"<< /Type /Page /Parent 2 0 R >>",
		"<< /Type /StructTreeRoot /RoleMap << /Footnote /Note /Jump /Link >> /K [" + strings.Join(f.kids, " ") + "] >>",
		pdftest.Stream("", f.content),
		"null",
		"null",
		"9 0 R",
	}, f.objects...)
	doc, err := facts.Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func linkTo(annotation string) string {
	return "<< /S /Link /Pg 3 0 R /K << /Type /OBJR /Obj " + annotation + " >> >>"
}

// boxed gives a note without content a page and an area.
const boxed = "/Pg 3 0 R /A << /O /Layout /BBox [100 200 300 250] >>"

func goTo(destination string) string { return "/A << /S /GoTo /D " + destination + " >>" }

func xyz(left, top string) string { return goTo("[3 0 R /XYZ " + left + " " + top + " null]") }

// referring has the outcome, the passed and warned counts, and the code and path of
// each finding, with the reason when there is one.
func referring(r rule.Result) string {
	got := fmt.Sprintf("%s %d/%d", r.Outcome, r.Counts.Passed, r.Counts.Warned)
	for _, f := range r.Findings {
		got += " " + f.Code + "@" + strings.ReplaceAll(f.Location.StructPath, "[1]", "")
		if why, ok := f.Facts["reason"]; ok {
			got += fmt.Sprintf("(%v)", why)
		}
	}
	return got
}

func judge(t *testing.T, f *linkFile) string {
	t.Helper()
	result := run(t, ReferringLink, f.open(t))
	if result.RuleID != "note-referring-link" || result.Counts.Failed != 0 || result.Validate() != nil {
		t.Fatalf("invalid result: %+v %v", result, result.Validate())
	}
	for _, finding := range result.Findings {
		if finding.Outcome != rule.OutcomeWarn && finding.Outcome != rule.OutcomeUndecided {
			t.Fatalf("finding outcome %s", finding.Outcome)
		}
	}
	return referring(result)
}

const (
	linked   = "pass 1/0"
	unlinked = "warn 0/1 note-not-linked@/Note"
)

func unknownLink(why string) string {
	return "undecided 0/0 link-destination-unknown@/Note(" + why + ")"
}

// The note is at [100 200 300 250]. A destination is widened by 4 units, and one that
// only touches the note does not reach it.
func TestReferringLinkDestinations(t *testing.T) {
	for _, tt := range []struct{ name, link, want string }{
		{"point inside", xyz("150", "225"), linked},
		{"top left corner", xyz("100", "250"), linked},
		{"real numbers", xyz("150.5", "225.5"), linked},
		{"left, within the margin", xyz("96.5", "225"), linked},
		{"left of the note by the margin", xyz("96", "225"), linked},
		{"left edge of the page", xyz("0", "225"), linked},
		{"right, within the margin", xyz("303.5", "225"), linked},
		{"right, touching", xyz("304", "225"), unlinked},
		{"right of the note", xyz("500", "225"), unlinked},
		{"below, within the margin", xyz("150", "196.5"), linked},
		{"below, touching", xyz("150", "196"), unlinked},
		{"above, within the margin", xyz("150", "253.5"), linked},
		{"above, touching", xyz("150", "254"), unlinked},
		{"axes not swapped", xyz("225", "150"), unlinked},
		{"no left", xyz("null", "225"), linked},
		{"no left, other height", xyz("null", "300"), unlinked},
		{"no top", xyz("150", "null"), unlinked},
		{"neither", xyz("null", "null"), unlinked},
		{"no zoom", goTo("[3 0 R /XYZ 150 225]"), linked},
		{"FitH", goTo("[3 0 R /FitH 225]"), linked},
		{"FitH, within the margin", goTo("[3 0 R /FitH 253.5]"), linked},
		{"FitH, other height", goTo("[3 0 R /FitH 254]"), unlinked},
		{"FitH, null", goTo("[3 0 R /FitH null]"), unlinked},
		{"FitBH", goTo("[3 0 R /FitBH 225]"), linked},
		{"FitR", goTo("[3 0 R /FitR 120 210 130 220]"), linked},
		{"FitR, corners the other way", goTo("[3 0 R /FitR 130 220 120 210]"), linked},
		{"FitR, left of the note", goTo("[3 0 R /FitR 10 210 96 220]"), unlinked},
		{"FitR, within the margin", goTo("[3 0 R /FitR 10 210 96.5 220]"), linked},
		{"FitR, below", goTo("[3 0 R /FitR 120 10 130 196]"), unlinked},
		{"FitR, left and right swapped", goTo("[3 0 R /FitR 400 210 150 220]"), linked},
		{"FitR, bottom and top swapped", goTo("[3 0 R /FitR 120 400 130 220]"), linked},
		{"FitR, around", goTo("[3 0 R /FitR 0 0 600 800]"), linked},
		{"Fit", goTo("[3 0 R /Fit]"), unlinked},
		{"FitB", goTo("[3 0 R /FitB]"), unlinked},
		{"FitV", goTo("[3 0 R /FitV 150]"), unlinked},
		{"FitBV", goTo("[3 0 R /FitBV 150]"), unlinked},
		{"other page", goTo("[4 0 R /XYZ 150 225 0]"), unlinked},
		{"Dest entry", "/Dest [3 0 R /XYZ 150 225 0]", linked},
		{"web link", "/A << /S /URI /URI (u) >>", unlinked},
		{"web link with Dest", "/A << /S /URI /URI (u) >> /Dest [3 0 R /XYZ 150 225 0]", linked},
		{"other file", "/A << /S /GoToR /F (f) /D [0 /XYZ 150 225 0] >>", unlinked},
		{"embedded file", "/A << /S /GoToE /D (x) >>", unlinked},
		{"nowhere", "", unlinked},
		{"null action", "/A null /Dest [3 0 R /XYZ 150 225 0]", linked},
		{"action wins over Dest", xyz("150", "700") + " /Dest [3 0 R /XYZ 150 225 0]", unlinked},
		{"go-to without D", "/A << /S /GoTo >> /Dest [3 0 R /XYZ 150 225 0]", unknownLink("destination-missing")},
		{"action without S", "/A << /D [3 0 R /XYZ 150 225 0] >>", unknownLink("action-type-missing")},
		{"action with a null S", "/A << /S null >> /Dest [3 0 R /XYZ 150 225 0]", unknownLink("action-type-missing")},
		{"action of another type", "/A (x) /Dest [3 0 R /XYZ 150 225 0]", unknownLink("wrong-type")},
		{"action type of another type", "/A << /S (GoTo) >>", unknownLink("wrong-type")},
		{"action given twice", "/A << /S /URI >> /A << /S /URI >>", unknownLink("duplicate-key")},
		{"action lost", "/A 9 0 R", unknownLink("object-unreadable")},
		{"D lost", goTo("9 0 R"), unknownLink("object-unreadable")},
		{"Dest lost", "/Dest 9 0 R", unknownLink("object-unreadable")},
		{"D of another type", goTo("12"), unknownLink("wrong-type")},
		{"D a dictionary", goTo("<< /D [3 0 R /Fit] >>"), unknownLink("wrong-type")},
		{"short array", goTo("[3 0 R]"), unknownLink("destination-invalid")},
		{"XYZ without top", goTo("[3 0 R /XYZ 150]"), unknownLink("destination-invalid")},
		{"FitH without top", goTo("[3 0 R /FitH]"), unknownLink("destination-invalid")},
		{"FitR with null", goTo("[3 0 R /FitR 120 null 130 220]"), unknownLink("destination-invalid")},
		{"FitR too short", goTo("[3 0 R /FitR 120 210 130]"), unknownLink("destination-invalid")},
		{"a name for a number", goTo("[3 0 R /XYZ 150 /Top 0]"), unknownLink("destination-invalid")},
		{"unknown fit", goTo("[3 0 R /Zoom 1]"), unknownLink("destination-invalid")},
		{"page number", goTo("[0 /XYZ 150 225 0]"), unknownLink("destination-page-unknown")},
		{"no page", goTo("[null /XYZ 150 225 0]"), unknownLink("destination-page-unknown")},
		{"not a page", goTo("[2 0 R /XYZ 150 225 0]"), unknownLink("destination-page-unknown")},
		{"object 0", goTo("[0 0 R /XYZ 150 225 0]"), unknownLink("destination-page-unknown")},
		{"name without Dests", goTo("/n"), unknownLink("destination-name-not-found")},
		{"string without a name tree", goTo("(n)"), unknownLink("destination-name-not-found")},
	} {
		f := (&linkFile{}).note(boxed).link(tt.link)
		if got := judge(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestReferringLinkNamedDestinations(t *testing.T) {
	const hit, away = "[3 0 R /XYZ 150 225 0]", "[3 0 R /XYZ 150 700 0]"
	tree := func(root string) string { return "/Names << /Dests " + root + " >>" }
	for _, tt := range []struct {
		name, catalog, destination, want string
		objects                          []string
	}{
		{"name", "/Dests << /n " + hit + " >>", "/n", linked, nil},
		{"name, dictionary", "/Dests << /n << /D " + hit + " >> >>", "/n", linked, nil},
		{"name, indirect", "/Dests 10 0 R", "/n", linked, []string{"<< /n 11 0 R >>", hit}},
		{"name, elsewhere", "/Dests << /n " + away + " >>", "/n", unlinked, nil},
		{"name, other key", "/Dests << /m " + hit + " >>", "/n", unknownLink("destination-name-not-found"), nil},
		{"name, given twice", "/Dests << /n " + hit + " /n " + away + " >>", "/n", unknownLink("destination-name-ambiguous"), nil},
		{"name is not a string", tree("<< /Names [(n) " + hit + "] >>"), "/n", unknownLink("destination-name-not-found"), nil},
		{"string is not a name", "/Dests << /n " + hit + " >>", "(n)", unknownLink("destination-name-not-found"), nil},
		{"string", tree("<< /Names [(m) " + away + " (n) " + hit + "] >>"), "(n)", linked, nil},
		{"string, dictionary", tree("<< /Names [(n) << /D " + hit + " >>] >>"), "(n)", linked, nil},
		{"string, in a kid", tree("10 0 R"), "(n)", linked, []string{"<< /Kids [11 0 R 12 0 R] >>", "<< /Names [(a) " + away + "] >>", "<< /Names [(n) " + hit + "] >>"}},
		{"string, wrong limits", tree("<< /Kids [<< /Limits [(x) (z)] /Names [(n) " + hit + "] >>] >>"), "(n)", linked, nil},
		{"string, value of another type", tree("<< /Names [(n) 4] >>"), "(n)", unknownLink("wrong-type"), nil},
		{"string, dictionary without D", tree("<< /Names [(n) << >>] >>"), "(n)", unknownLink("destination-missing"), nil},
		{"string, name for a destination", tree("<< /Names [(n) (n)] >>"), "(n)", unknownLink("wrong-type"), nil},
		{"string, given twice", tree("<< /Names [(n) " + hit + " (n) " + away + "] >>"), "(n)", unknownLink("destination-name-ambiguous"), nil},
		{"loop, found", tree("10 0 R"), "(n)", linked, []string{"<< /Kids [10 0 R 11 0 R] >>", "<< /Names [(n) " + hit + "] >>"}},
		{"loop, not found", tree("10 0 R"), "(z)", unknownLink("kid-loop"), []string{"<< /Kids [10 0 R] >>"}},
		{"two-node loop", tree("10 0 R"), "(z)", unknownLink("kid-loop"), []string{"<< /Kids [11 0 R] >>", "<< /Kids [10 0 R] >>"}},
		{"lost kid, found", tree("<< /Kids [9 0 R << /Names [(n) " + hit + "] >>] >>"), "(n)", linked, nil},
		{"lost kid, not found", tree("<< /Kids [9 0 R] >>"), "(n)", unknownLink("object-unreadable"), nil},
		{"null kid", tree("<< /Kids [null] >>"), "(n)", unknownLink("kid-invalid"), nil},
		{"odd names", tree("<< /Names [(m) " + hit + " (z)] >>"), "(n)", unknownLink("destination-invalid"), nil},
		{"key of another type", tree("<< /Names [/n " + hit + "] >>"), "(n)", unknownLink("wrong-type"), nil},
		{"lost root", tree("9 0 R"), "(n)", unknownLink("object-unreadable"), nil},
		{"lost names", "/Names 9 0 R", "(n)", unknownLink("object-unreadable"), nil},
	} {
		f := &linkFile{catalog: tt.catalog, objects: tt.objects}
		f.note(boxed).link(goTo(tt.destination))
		if got := judge(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestReferringLinkElements(t *testing.T) {
	const hit, miss = "/Dest [3 0 R /XYZ 150 225 0]", "/Dest [3 0 R /XYZ 150 700 0]"
	annotation := func(f *linkFile, entries string) string {
		return f.object("<< /Type /Annot /Subtype /Link /Rect [0 0 1 1] " + entries + " >>")
	}
	objr := func(refs ...string) string {
		out := ""
		for _, ref := range refs {
			out += " << /Type /OBJR /Pg 3 0 R /Obj " + ref + " >>"
		}
		return "/K [" + out + "]"
	}
	for _, tt := range []struct {
		name, want string
		build      func(f *linkFile)
	}{
		{"no link", unlinked, func(*linkFile) {}},
		{"role-mapped link", linked, func(f *linkFile) { f.kids = append(f.kids, element("Jump", objr(annotation(f, hit)))) }},
		{"annotation not in a Link", unlinked, func(f *linkFile) { f.kids = append(f.kids, element("Span", objr(annotation(f, hit)))) }},
		{"link without annotation", unlinked, func(f *linkFile) { f.kids = append(f.kids, element("Link")) }},
		{"other annotation", unlinked, func(f *linkFile) {
			f.kids = append(f.kids, element("Link", objr(f.object("<< /Type /Annot /Subtype /Text /Rect [0 0 1 1] "+hit+" >>"))))
		}},
		{"other annotation first", linked, func(f *linkFile) {
			f.kids = append(f.kids, element("Link", objr(f.object("<< /Type /Annot /Subtype /Text >>"), annotation(f, hit))))
		}},
		{"only the first link annotation", unlinked, func(f *linkFile) {
			f.kids = append(f.kids, element("Link", objr(annotation(f, miss), annotation(f, hit))))
		}},
		{"second element", linked, func(f *linkFile) { f.link(miss).link(hit) }},
		{"private link", unlinked, func(f *linkFile) { f.kids = append(f.kids, element("Private", kids(linkTo(annotation(f, hit))))) }},
		{"lost kid of a private element", unlinked, func(f *linkFile) { f.kids = append(f.kids, element("Private", "/K 9 0 R")) }},
		{"lost kid below a private element", unlinked, func(f *linkFile) { f.kids = append(f.kids, element("Private", kids(element("P", "/K 9 0 R")))) }},
		{"unreadable content beside an annotation", unknownLink("kid-invalid"), func(f *linkFile) {
			f.kids = append(f.kids, element("Link", "/K [<< /Type /OBJR /Pg 3 0 R /Obj "+annotation(f, miss)+" >> (junk)]"))
		}},
		{"object 0", unknownLink("object-unreadable"), func(f *linkFile) { f.kids = append(f.kids, element("Link", objr("0 0 R"))) }},
		{"lost annotation", unknownLink("object-unreadable"), func(f *linkFile) { f.kids = append(f.kids, element("Link", objr("9 0 R"))) }},
		{"missing annotation", unknownLink("object-unreadable"), func(f *linkFile) { f.kids = append(f.kids, element("Link", objr("999 0 R"))) }},
		{"subtype of another type", unknownLink("wrong-type"), func(f *linkFile) {
			f.kids = append(f.kids, element("Link", objr(f.object("<< /Type /Annot /Subtype (Link) >>"))))
		}},
		{"lost annotation, then a hit", linked, func(f *linkFile) { f.kids = append(f.kids, element("Link", objr("9 0 R", annotation(f, hit)))) }},
		{"unresolved and a hit", linked, func(f *linkFile) { f.link("/Dest (nowhere)").link(hit) }},
		{"lost kid of a link", "undecided 0/0 link-destination-unknown@/Note(object-unreadable) object-unreadable@/Link", func(f *linkFile) {
			f.kids = append(f.kids, element("Link", "/K 9 0 R"))
		}},
		{"lost element", "undecided 0/0 link-destination-unknown@/Note(object-unreadable) object-unreadable@", func(f *linkFile) {
			f.kids = append(f.kids, "9 0 R")
		}},
		{"element of unknown type", "undecided 0/0 link-destination-unknown@/Note(object-unreadable) object-unreadable@/#", func(f *linkFile) {
			f.kids = append(f.kids, "<< /S 9 0 R /K "+linkTo(annotation(f, hit))+" >>")
		}},
		{"lost element beside a hit", "undecided 1/0 object-unreadable@", func(f *linkFile) {
			f.link(hit)
			f.kids = append(f.kids, "9 0 R")
		}},
	} {
		f := (&linkFile{}).note(boxed)
		tt.build(f)
		if got := judge(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// What the note is judged by: its page, its area and what of it is known.
func TestReferringLinkNotes(t *testing.T) {
	const bbox = "/A << /O /Layout /BBox [100 200 300 250] >>"
	mark := func(mcid int) string {
		return fmt.Sprintf("/P << /MCID %d >> BDC 100 200 200 50 re f EMC\n", mcid)
	}
	for _, tt := range []struct {
		name, want    string
		content, note string
		resources     string
		objects       []string
	}{
		{name: "layout box", note: boxed, want: linked},
		{name: "marked content", content: mark(0), note: "/Pg 3 0 R /K 0", want: linked},
		{name: "marked content wins over the layout box", content: "/P << /MCID 0 >> BDC 100 500 10 10 re f EMC", note: "/Pg 3 0 R /K 0 " + bbox, want: unlinked},
		{name: "marked content in a child", content: mark(0), note: "/Pg 3 0 R /K << /S /P /Pg 3 0 R /K 0 >>", want: linked},
		{name: "a private child does not count", content: mark(0), note: "/Pg 3 0 R /K << /S /Private /Pg 3 0 R /K 0 >>", want: "not_applicable 0/0"},
		{
			name: "form", content: "q 1 0 0 1 100 200 cm /F Do Q", resources: "/XObject << /F 10 0 R >>",
			objects: []string{pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 50]", "/P << /MCID 0 >> BDC 0 0 200 50 re f EMC")},
			note:    "/Pg 3 0 R /K << /Type /MCR /Pg 3 0 R /Stm 10 0 R /MCID 0 >>", want: linked,
		},
		{
			name: "form elsewhere on the page", content: "q 1 0 0 1 100 600 cm /F Do Q", resources: "/XObject << /F 10 0 R >>",
			objects: []string{pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 50]", "/P << /MCID 0 >> BDC 0 0 200 50 re f EMC")},
			note:    "/Pg 3 0 R /K << /Type /MCR /Pg 3 0 R /Stm 10 0 R /MCID 0 >>", want: unlinked,
		},
		{name: "object reference", note: "/Pg 3 0 R /K << /Type /OBJR /Obj 10 0 R >>", objects: []string{"<< /Type /Annot /Subtype /Text /Rect [100 200 300 250] >>"}, want: linked},
		{
			name: "annotation without a readable box", note: "/Pg 3 0 R /K << /Type /OBJR /Obj 10 0 R >>", objects: []string{"<< /Type /Annot /Subtype /Text /Rect (x) >>"},
			want: "undecided 0/0 note-box-unknown@/Note(wrong-type)",
		},
		{name: "text that cannot be measured", resources: "/Font << /F << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >>", content: "/P << /MCID 0 >> BDC BT /F 10 Tf 100 200 Td (a) Tj ET EMC", note: "/Pg 3 0 R /K 0", want: "undecided 0/0 note-box-unknown@/Note(font-metrics-unavailable)"},
		{name: "private part without a page", content: "/P << /MCID 0 >> BDC 10 10 5 5 re f EMC", note: "/Pg 3 0 R /K [0 << /S /Private /K 1 >>]", want: unlinked},
		{name: "object that is neither annotation nor XObject", content: "/P << /MCID 0 >> BDC 10 10 5 5 re f EMC", note: "/Pg 3 0 R /K [0 << /Type /OBJR /Obj 10 0 R >>]", objects: []string{"<< /Foo 1 >>"}, want: "undecided 0/0 note-content-unknown@/Note"},
		{name: "layout box lost", note: "/Pg 3 0 R /A << /O /Layout /BBox 9 0 R >>", want: "undecided 0/0 note-box-unknown@/Note(object-unreadable)"},
		{name: "layout box malformed", note: "/Pg 3 0 R /A << /O /Layout /BBox [100 200 300] >>", want: "undecided 0/0 note-box-unknown@/Note(layout-bbox-invalid)"},
		{name: "no page", note: bbox, want: "not_applicable 0/0"},
		{name: "no area", note: "/Pg 3 0 R", want: "not_applicable 0/0"},
		{name: "marked content that paints nothing", content: "/P << /MCID 0 >> BDC EMC", note: "/Pg 3 0 R /K 0", want: "not_applicable 0/0"},
		{name: "content without a page", content: mark(0), note: "/K 0", want: "undecided 0/0 note-page-unknown@/Note"},
		{name: "a page that is none", note: "/Pg 2 0 R /K 0", want: "undecided 0/0 note-page-unknown@/Note"},
		{name: "lost kid and nothing else", note: "/K 9 0 R", want: "undecided 0/0 note-page-unknown@/Note object-unreadable@/Note"},
		{name: "lost kid, no area", note: "/Pg 3 0 R /K 9 0 R", want: "undecided 0/0 note-content-unknown@/Note object-unreadable@/Note"},
		{name: "lost kid beside a hit", content: mark(0), note: "/Pg 3 0 R /K [0 9 0 R]", want: "undecided 1/0 object-unreadable@/Note"},
		{name: "lost kid beside content elsewhere", content: "/P << /MCID 0 >> BDC 10 10 5 5 re f EMC", note: "/Pg 3 0 R /K [0 9 0 R]", want: "undecided 0/0 note-content-unknown@/Note object-unreadable@/Note"},
		{name: "a second part without a page", content: mark(0), note: "/K [<< /Type /MCR /Pg 3 0 R /MCID 0 >> 1]", want: linked},
		{name: "content missed elsewhere, part without a page", content: "/P << /MCID 0 >> BDC 10 10 5 5 re f EMC", note: "/K [<< /Type /MCR /Pg 3 0 R /MCID 0 >> 1]", want: "undecided 0/0 note-content-unknown@/Note"},
		{name: "broken page content, no area", content: "Q " + mark(1), note: "/Pg 3 0 R /K 0", want: "undecided 0/0 note-box-unknown@/Note(page-content-unreadable)"},
		{name: "broken page content, area elsewhere", content: "Q /P << /MCID 0 >> BDC 10 10 5 5 re f EMC", note: "/Pg 3 0 R /K 0", want: "undecided 0/0 note-content-unknown@/Note"},
		{name: "broken page content, hit", content: "Q " + mark(0), note: "/Pg 3 0 R /K 0", want: linked},
	} {
		f := &linkFile{content: tt.content, resources: tt.resources, objects: tt.objects}
		f.note(tt.note).link("/Dest [3 0 R /XYZ 150 225 0]")
		if got := judge(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A page that is not completely known may show more of the note than was found.
func TestReferringLinkPartlyKnownPages(t *testing.T) {
	const content = "/P << /MCID 0 >> BDC 10 10 5 5 re f EMC"
	const partial = "undecided 0/0 note-content-unknown@/Note"
	form := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /StructParents 9 0 R", "/P << /MCID 0 >> BDC EMC")
	for _, tt := range []struct {
		name, want string
		file       linkFile
		truncated  bool
	}{
		{name: "whole page", want: unlinked, file: linkFile{content: content}},
		{name: "page tree", want: partial, file: linkFile{content: content, count: 3}},
		{name: "form of unknown owner", want: partial, file: linkFile{content: content + " /F Do", resources: "/XObject << /F 10 0 R >>", objects: []string{form}}},
		{name: "truncated page", want: partial, file: linkFile{content: content}, truncated: true},
	} {
		f := &tt.file
		f.note("/Pg 3 0 R /K 0").link("/Dest [3 0 R /XYZ 150 225 0]")
		doc := f.open(t)
		if tt.truncated {
			// The reader gives a reason whenever it cuts a page off, so no file shows this alone.
			geo, err := doc.ContentGeometry(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			geo.Page(1).Truncated = true
		}
		if got := referring(run(t, ReferringLink, doc)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestReferringLinkResults(t *testing.T) {
	const hit = "/Dest [3 0 R /XYZ 150 225 0]"
	away := "/Pg 3 0 R /A << /O /Layout /BBox [100 500 300 550] >>"
	for _, tt := range []struct {
		name, want string
		kids       []string
	}{
		{"no notes", "not_applicable 0/0", []string{element("P")}},
		{"note in a private element", "not_applicable 0/0", []string{element("Private", kids(note(boxed)))}},
		{"note on the second page", "warn 0/1 note-not-linked@/Note", []string{note("/Pg 4 0 R /A << /O /Layout /BBox [100 200 300 250] >>")}},
		{"one on each page", "pass 2/0", []string{note(boxed), note("/Pg 4 0 R /A << /O /Layout /BBox [100 200 300 250] >>"), linkTo("11 0 R")}},
		{"mapped note", "pass 1/0", []string{element("Footnote", boxed)}},
		{"one of two", "warn 1/1 note-not-linked@/Note[2]", []string{note(boxed), note(away)}},
		{"equal notes", "warn 0/2 note-not-linked@/Note note-not-linked@/Note[2]", []string{note(away), note(away)}},
		{"listed twice", "pass 1/0", []string{"10 0 R 10 0 R"}},
		{"only a gap", "undecided 0/0 object-unreadable@", []string{"9 0 R "}},
		{"element of unknown type and no note", "undecided 0/0 object-unreadable@/#", []string{"<< /S 9 0 R >>"}},
		{"warn beside undecided", "warn 0/1 note-box-unknown@/Note[2](object-unreadable) note-not-linked@/Note", []string{note(away), note("/Pg 3 0 R /A << /O /Layout /BBox 9 0 R >>")}},
	} {
		f := &linkFile{kids: tt.kids, objects: []string{"<< /S /Note " + boxed + " >>", "<< /Type /Annot /Subtype /Link /Dest [4 0 R /XYZ 150 225 0] >>"}}
		if tt.name != "equal notes" {
			f.link(hit)
		}
		if got := judge(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestReferringLinkNeedsNoStructureTree(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := run(t, ReferringLink, doc); got.Outcome != rule.OutcomeNotApplicable || len(got.Findings) != 0 {
		t.Fatalf("%+v", got)
	}
}

// A warning names the page and area that were judged, and no text of the document.
func TestReferringLinkLocation(t *testing.T) {
	f := &linkFile{content: "/P << /MCID 0 /ActualText (Secret) >> BDC 100 200 30 9 re f EMC"}
	f.note("/Pg 3 0 R /K 0")
	result := run(t, ReferringLink, f.open(t))
	if len(result.Findings) != 1 {
		t.Fatalf("%+v", result)
	}
	finding := result.Findings[0]
	l := finding.Location
	if l.On != rule.OnElement || l.Page != 1 || l.StructPath != "/Note[1]" || !slices.Equal(l.MCIDs, []int{0}) || l.BBox == nil {
		t.Fatalf("location %+v", l)
	}
	if box := *l.BBox; box != [4]float64{100, 200, 130, 209} {
		t.Fatalf("box %v", box)
	}
	if strings.Contains(fmt.Sprint(finding.Message, finding.Facts), "Secret") {
		t.Fatalf("text in %+v", finding)
	}
}

func TestReferringLinkStops(t *testing.T) {
	f := &linkFile{catalog: "/Names << /Dests << /Kids [10 0 R] >> >>", objects: []string{"<< /Names [(n) [3 0 R /XYZ 150 225 0]] >>"}}
	f.note(boxed).link("/Dest (n)")
	doc := f.open(t)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReferringLink(canceled, doc); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// Stop at every check of the context; nothing partial may be kept.
	for after := 1; ; after++ {
		doc := f.open(t)
		ctx := &countdown{Context: t.Context(), left: after}
		_, err := ReferringLink(ctx, doc)
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if got := referring(run(t, ReferringLink, doc)); got != linked {
			t.Fatalf("after %d: %s", after, got)
		}
		if err == nil && ctx.left > 0 {
			break
		}
		if after > 10_000 {
			t.Fatal("never completed")
		}
	}
}

// countdown is canceled after left calls of Err.
type countdown struct {
	context.Context
	left int
}

func (c *countdown) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// Every link is at the height of every note and beside it, so each note has to be
// compared with each link. The work is bounded, and what is left is undecided.
func TestReferringLinkManyNotesAndLinks(t *testing.T) {
	const n = 5000
	f := &linkFile{}
	for i := range n {
		f.note(boxed).link(fmt.Sprintf("/Dest [3 0 R /XYZ %d 225 0]", 1000+i))
	}
	doc := f.open(t)
	result, err := ReferringLink(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]int{}
	for _, finding := range result.Findings {
		codes[finding.Code]++
	}
	compared := maxComparisons / n
	if result.Outcome != rule.OutcomeWarn || result.Counts != (rule.Counts{Warned: compared}) || codes["note-not-linked"] != compared || codes["link-match-limit"] != n-compared {
		t.Fatalf("%s %+v %v", result.Outcome, result.Counts, codes)
	}
}

// meets gives up when the budget is spent, and only then.
func TestPageAreas(t *testing.T) {
	box := facts.Rect{X0: 100, Y0: 200, X1: 300, Y1: 250}
	page := &pageAreas{}
	for i := range 100 {
		page.areas = append(page.areas, facts.Rect{X0: 400, Y0: float64(i), X1: 408, Y1: 900})
	}
	page.areas = append(page.areas, facts.Rect{X0: 150, Y0: 10, X1: 158, Y1: 205}, facts.Rect{X0: 150, Y0: 260, X1: 158, Y1: 268})
	page.sort()
	budget := 1000
	if found, searched := page.meets(box, &budget); !found || !searched || budget >= 1000 {
		t.Fatal(found, searched, budget)
	}
	budget = 3
	if found, searched := page.meets(box, &budget); found || searched || budget != 0 {
		t.Fatal(found, searched, budget)
	}
	// An area below every other one is not compared.
	budget = 1000
	if found, searched := page.meets(facts.Rect{X0: 100, Y0: 901, X1: 300, Y1: 950}, &budget); found || !searched || budget != 1000 {
		t.Fatal(found, searched, budget)
	}
	if found, searched := (*pageAreas)(nil).meets(box, &budget); found || !searched {
		t.Fatal(found, searched)
	}
	// A tall area is found behind shorter ones that end below the box.
	tall := &pageAreas{areas: []facts.Rect{{X0: 150, Y0: 0, X1: 158, Y1: 900}, {X0: 150, Y0: 100, X1: 158, Y1: 108}}}
	tall.sort()
	budget = 10
	if found, _ := tall.meets(box, &budget); !found {
		t.Fatal("tall area missed")
	}
	// The result does not depend on the order of the areas.
	for _, one := range []facts.Rect{{X0: 299, Y0: 249, X1: 307, Y1: 257}, {X0: 93, Y0: 193, X1: 101, Y1: 201}} {
		page := &pageAreas{areas: []facts.Rect{{X0: 0, Y0: 500, X1: 8, Y1: 508}, one, {X0: 0, Y0: 0, X1: 8, Y1: 8}}}
		page.sort()
		budget := 10
		if found, _ := page.meets(box, &budget); !found {
			t.Fatal(one)
		}
	}
}
