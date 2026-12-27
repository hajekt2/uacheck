package headings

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

// tocFile is a file with three pages, objects 3 to 5, of 600 by 800. Object 10 is the
// font. Objects of the caller start at 12.
type tocFile struct {
	catalog string // more entries of the catalog
	page    string // of every page
	count   int    // of the page tree, if it is wrong
	kids    []string
	objects []string
	content [3]strings.Builder
	mcids   [3]int
}

// object adds an object and returns a reference to it.
func (f *tocFile) object(value string) string {
	f.objects = append(f.objects, value)
	return fmt.Sprintf("%d 0 R", 11+len(f.objects))
}

// text shows a line of text of 10 units on a page, from 50 units to the right, and
// returns it as the kid of an element. The text can have escapes of a string.
func (f *tocFile) text(page, y int, text string) string { return f.textAt(page, 50, y, text) }

func (f *tocFile) textAt(page, x, y int, text string) string {
	mcid := f.mcids[page-1]
	f.mcids[page-1]++
	fmt.Fprintf(&f.content[page-1], "/P << /MCID %d >> BDC BT /F 10 Tf %d %d Td (%s) Tj ET EMC\n", mcid, x, y, text)
	return fmt.Sprintf("<< /Type /MCR /Pg %d 0 R /MCID %d >> ", 2+page, mcid)
}

func (f *tocFile) add(kids ...string) *tocFile {
	f.kids = append(f.kids, kids...)
	return f
}

// heading adds an H1 with this text.
func (f *tocFile) heading(page, y int, text string) *tocFile {
	return f.add(kid("H1", f.text(page, y, text)))
}

// link returns a link annotation with these entries as the kid of an element.
func (f *tocFile) link(entries string) string {
	return "<< /Type /OBJR /Pg 3 0 R /Obj " + f.object("<< /Type /Annot /Subtype /Link /Rect [0 0 1 1] "+entries+" >>") + " >> "
}

// entry returns a TOCI with this text on the first page and one link.
func (f *tocFile) entry(text, link string) string {
	return kid("TOCI", kid("Reference", kid("Link", f.text(1, 700, text)+f.link(link))))
}

func (f *tocFile) toc(entries ...string) *tocFile {
	return f.add(kid("TOC", entries...))
}

func (f *tocFile) pdf() []byte {
	var pages, contents []string
	for i := range f.content {
		pages = append(pages, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Resources << /Font << /F 10 0 R >> >> %s >>", 6+i, f.page))
		contents = append(contents, pdftest.Stream("", f.content[i].String()))
	}
	return pdftest.Serialize(slices.Concat([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 9 0 R " + f.catalog + " >>",
		fmt.Sprintf("<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count %d /MediaBox [0 0 600 800] >>", cmp.Or(f.count, 3)),
	}, pages, contents, []string{
		"<< /Type /StructTreeRoot /RoleMap << /Entry /TOCI /Bad 7 >> /K [" + strings.Join(f.kids, " ") + "] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"null",
	}, f.objects))
}

func (f *tocFile) open(t *testing.T) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), f.pdf())
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func kid(name string, kids ...string) string {
	return "<< /S /" + name + " /K [" + strings.Join(kids, " ") + "] >> "
}

// leading has the outcome, the passed and warned counts, and the code of each finding,
// with the reason when there is one.
func leading(t *testing.T, f *tocFile) string {
	t.Helper()
	result, err := EntriesLeadToHeadings(t.Context(), f.open(t))
	if err != nil {
		t.Fatal(err)
	}
	if result.RuleID != "toc-entry-links-heading" || result.Counts.Failed != 0 {
		t.Fatalf("%+v", result)
	}
	got := fmt.Sprintf("%s %d/%d", result.Outcome, result.Counts.Passed, result.Counts.Warned)
	for _, finding := range result.Findings {
		if finding.Outcome != rule.OutcomeWarn && finding.Outcome != rule.OutcomeUndecided {
			t.Fatalf("finding outcome %s", finding.Outcome)
		}
		got += " " + finding.Code
		if why, ok := finding.Facts["reason"]; ok {
			got += fmt.Sprintf("(%v)", why)
		}
	}
	return got
}

const (
	leads  = "pass 1/0"
	second = "/Dest [4 0 R /Fit]" // the second page
)

func xyz(page, top int) string { return fmt.Sprintf("/Dest [%d 0 R /XYZ 40 %d null]", 2+page, top) }

// The heading of these files is on the second page, from about 398 to 409.
func TestEntryDestinations(t *testing.T) {
	names := "/Names << /Dests << /Names [(a) [4 0 R /XYZ 40 420 0] (b) << /D [4 0 R /Fit] >> (c) [5 0 R /Fit] (two) [4 0 R /Fit] (two) [5 0 R /Fit] (null) null] >> >> /Dests << /old [4 0 R /Fit] >>"
	goTo := func(d string) string { return "/A << /S /GoTo " + d + " >>" }
	for _, tt := range []struct{ name, link, want string }{
		{"whole page", second, leads},
		{"page in the window", "/Dest [4 0 R /FitB]", leads},
		{"left edge", "/Dest [4 0 R /FitV 300]", leads},
		{"no height", "/Dest [4 0 R /XYZ 0 null 0]", leads},
		{"at the heading", xyz(2, 410), leads},
		{"in the heading", xyz(2, 400), leads},
		{"above the heading", xyz(2, 600), leads},
		{"a line below the heading", xyz(2, 388), leads},
		{"below the heading", xyz(2, 380), "warn 0/1 heading-out-of-view"},
		{"width below the heading", "/Dest [4 0 R /FitH 300]", "warn 0/1 heading-out-of-view"},
		{"rectangle around it", "/Dest [4 0 R /FitR 0 380 600 420]", leads},
		{"rectangle, corners swapped", "/Dest [4 0 R /FitR 600 420 0 380]", leads},
		{"rectangle below it", "/Dest [4 0 R /FitR 0 100 600 300]", "warn 0/1 heading-out-of-view"},
		{"rectangle above it", "/Dest [4 0 R /FitR 0 500 600 700]", "warn 0/1 heading-out-of-view"},
		{"go-to action", goTo("/D [4 0 R /XYZ 40 420 0]"), leads},
		{"name in the tree", "/Dest (a)", leads},
		{"name in an action", goTo("/D (b)"), leads},
		{"old name", "/Dest /old", leads},
		{"other page", xyz(3, 420), "warn 0/1 heading-on-other-page"},
		{"name of another page", "/Dest (c)", "warn 0/1 heading-on-other-page"},

		{"no destination", "", "warn 0/1 destination-missing"},
		{"no D", goTo(""), "warn 0/1 destination-missing"},
		{"undefined name", "/Dest (nowhere)", "warn 0/1 destination-missing"},
		{"undefined old name", "/Dest /nowhere", "warn 0/1 destination-missing"},
		{"name for nothing", "/Dest (null)", "warn 0/1 destination-missing"},
		{"null page", "/Dest [null /Fit]", "warn 0/1 destination-page-invalid"},
		{"not a page", "/Dest [10 0 R /Fit]", "warn 0/1 destination-page-invalid"},

		{"page number", "/Dest [1 /Fit]", "undecided 0/0 destination-unknown(destination-page-unknown)"},
		{"ambiguous name", "/Dest (two)", "undecided 0/0 destination-unknown(destination-name-ambiguous)"},
		{"string for an old name", "/Dest (old)", "undecided 0/0 destination-unknown(destination-name-not-found)"},
		{"old name for a string", "/Dest /a", "undecided 0/0 destination-unknown(destination-name-not-found)"},
		{"unknown view", "/Dest [4 0 R /Other]", "undecided 0/0 destination-unknown(destination-invalid)"},
		{"two destinations", "/Dest [4 0 R /Fit] /Dest [5 0 R /Fit]", "undecided 0/0 destination-unknown(duplicate-key)"},
		{"no type of action", "/A << /D [4 0 R /Fit] >>", "undecided 0/0 destination-unknown(action-type-missing)"},
		{"web page", "/A << /S /URI /URI (https://example.com/) >>", "undecided 0/0 leads-outside"},
		{"other document", "/A << /S /GoToR /F (b.pdf) /D [0 /Fit] >>", "undecided 0/0 leads-outside"},
		{"script", "/A << /S /JavaScript /JS (this.pageNum = 1) >>", "undecided 0/0 leads-outside"},
		{"go-to action and another", goTo("/D [4 0 R /Fit] /Next << /S /GoTo /D [5 0 R /Fit] >>"), "undecided 0/0 more-actions"},
		{"go-to action elsewhere and one to the heading", goTo("/D [5 0 R /Fit] /Next << /S /GoTo /D [4 0 R /Fit] >>"), "undecided 0/0 more-actions"},
		{"go-to action and a web page", goTo("/D [4 0 R /Fit] /Next [<< /S /URI /URI (https://example.com/) >>]"), "undecided 0/0 more-actions"},
		{"go-to action and what is unread", goTo("/D [5 0 R /Fit] /Next 7"), "undecided 0/0 more-actions"},
		{"go-to action without D and another", goTo("/Next << /S /GoTo /D [4 0 R /Fit] >>"), "undecided 0/0 more-actions"},
		{"go-to action and nothing", goTo("/D [4 0 R /Fit] /Next null"), leads},
		{"named action beside a destination", "/A << /S /Named /N /NextPage >> " + second, "undecided 0/0 leads-outside"},
	} {
		f := &tocFile{catalog: names}
		f.toc(f.entry("Fees 2", tt.link)).heading(2, 400, "Fees")
		if got := leading(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A structure destination names an element (ISO 32000-2, 12.3.2.3).
func TestEntryStructureDestination(t *testing.T) {
	const unclear = "undecided 0/0 structure-destination"
	for _, tt := range []struct{ name, link, want string }{
		{"heading and its page", "/A << /S /GoTo /SD [# /Fit] /D [4 0 R /Fit] >>", leads},
		{"heading and another page", "/A << /S /GoTo /SD [# /Fit] /D [5 0 R /Fit] >>", unclear},
		{"heading and a place past it", "/A << /S /GoTo /SD [# /Fit] /D [4 0 R /XYZ 0 100 0] >>", unclear},
		{"heading and no page", "/A << /S /GoTo /SD [# /Fit] /D [null /Fit] >>", unclear},
		{"heading and an undefined name", "/A << /S /GoTo /SD [# /Fit] /D (nowhere) >>", unclear},
		{"heading and what is unread", "/A << /S /GoTo /SD [# /Fit] /D 7 >>", unclear},
		{"name of the heading", "/Dest (sd)", leads},
		{"old name of the heading", "/Dest /sd", leads},
		{"name of the heading and its page", "/Dest (both)", leads},
		{"name of the heading and another page", "/Dest (apart)", unclear},
		{"name of the heading in an action", "/A << /S /GoTo /D (apart) >>", unclear},
		{"name of another heading", "/Dest (terms)", unclear},
		{"name of what is no element", "/Dest (none)", "undecided 0/0 destination-unknown(destination-missing)"},
		{"old name for a string", "/Dest /apart", "undecided 0/0 destination-unknown(destination-name-not-found)"},
		{"old name for a string without a page", "/Dest /terms", "undecided 0/0 destination-unknown(destination-name-not-found)"},
		{"heading without D", "/A << /S /GoTo /SD [# /Fit] >>", leads},
		{"instead of the page", "/Dest [# /Fit]", leads},
		{"other heading", "/A << /S /GoTo /SD [@ /Fit] /D [4 0 R /Fit] >>", unclear},
		{"name of a structure destination", "/A << /S /GoTo /SD (a) >>", "undecided 0/0 destination-unknown(destination-missing)"},
		{"not an element, without D", "/A << /S /GoTo /SD [10 0 R /Fit] >>", "undecided 0/0 destination-unknown(destination-missing)"},
		{"not an element", "/A << /S /GoTo /SD [10 0 R /Fit] /D [4 0 R /Fit] >>", leads},
		{"not an element, and another page", "/A << /S /GoTo /SD [10 0 R /Fit] /D [5 0 R /Fit] >>", unclear},
		{"unread, and another page", "/A << /S /GoTo /SD 7 /D [5 0 R /Fit] >>", unclear},
	} {
		f := &tocFile{}
		fees := f.object(kid("H1", f.text(2, 400, "Fees")))
		terms := f.object(kid("H1", f.text(3, 400, "Terms")))
		target := strings.NewReplacer("#", fees, "@", terms)
		f.catalog = target.Replace("/Names << /Dests << /Names [(sd) << /SD [# /Fit] >> (both) << /SD [# /Fit] /D [4 0 R /Fit] >> (apart) << /SD [# /Fit] /D [5 0 R /Fit] >> (terms) << /SD [@ /Fit] >> (none) << /SD [10 0 R /Fit] >>] >> >> /Dests << /sd << /SD [# /Fit] >> >>")
		f.toc(f.entry("Fees 2", target.Replace(tt.link))).add(fees, terms)
		if got := leading(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Every link leads to the second page with the heading. Another one is on the third.
func TestEntryWording(t *testing.T) {
	const (
		alike = "undecided 0/0 heading-worded-differently"
		// No other entry shows that the table is one of headings.
		none = "undecided 0/0 other-list"
	)
	for _, tt := range []struct{ entry, heading, other, want string }{
		{"Fees", "Fees", "", leads},
		{"Fees ............ 12", "Fees", "", leads},
		{"Fees............12", "Fees", "", leads},
		{"Fees . . . . . iv", "Fees", "", leads},
		{"Fees p. 12", "Fees", "", leads},
		{"Fees 3-12", "Fees", "", leads},
		{"Fees A-5", "Fees", "", leads},
		{"FEES 12", "Fees", "", leads},
		{"3.1 Fees 12", "3.1 Fees", "", leads},
		{"3.1 Fees 12", "3.1. Fees", "", leads},
		{"3.1 Fees 12", "Fees", "", leads},
		{"Fees 12", "3.1 Fees", "", leads},
		{"12 3.1 Fees", "3.1 Fees", "", leads},
		{"12 Fees", "Fees", "", leads},
		{"IV. Fees 12", "Fees", "", leads},
		{"Chapter 1 1", "Chapter 1", "Chapter 1.1", leads},
		{"Table 11 ... 5", "Table 11", "Table 1", leads},
		{"R\\351sum\\351 5", "Resume", "", leads},
		{"Low- cost flights 5", "Lowcost flights", "", leads},
		{"FAQ\\222s 4", "FAQ's", "", leads},
		{"Report 2025 12", "Report 2025", "", leads},
		{"New rules for all 4", "NEWS New rules for all of us", "", leads},
		{"100 5", "100", "", leads},
		{"Summary 5", "S U M M A R Y", "", leads}, // tracked
		{"S U M M A R Y 5", "Summary", "", leads},
		{"Terms and fees 5", "T E R M S A N D F E E S", "", leads},
		{"Introduction 5", "I ntroduction", "", leads}, // a drop cap
		{"I ntroduction 5", "Introduction", "", leads},
		{"2 Introduction 5", "2 I ntroduction", "", leads},
		{"Introduction 5", "2 I ntroduction", "", leads},
		{"2 I ntroduction 5", "Introduction", "", leads},

		{"3.1 Fees 12", "3.2 Fees", "", alike},
		{"3.1 Fees 12", "3.2 Fees", "3.1 Fees", alike},
		{"Table 11 5", "Table 1", "", alike},
		{"Fees and terms 12", "About fees", "", alike},
		{"Fees explained 12", "Fees", "", alike},
		{"FAQ\\222s 4", "FAQ", "", alike},
		{"Statement 12", "Statements", "", alike},
		{"FAQ 12", "FAQs", "", alike},
		{"Fees 12", "What fees we ask for", "", alike}, // one word says too little
		{"Summary 5", "N E W S S U M M A R Y", "", alike},
		{"Introduction 5", "News I ntroduction", "", alike},
		{"I ntroduction 5", "News introduction", "", alike},

		{"Fees 2", "Fees", "Fees 2", "undecided 0/0 entry-ambiguous"},
		{"3.2 Fees", "Fees", "3.2 Fees", "undecided 0/0 entry-ambiguous"},
		{"Fees", "3.2 Fees", "Fees", "undecided 0/0 entry-ambiguous"},
		{"3.2 Fees 12", "Fees", "3.2 Fees", "undecided 0/0 entry-ambiguous"},
		{"Fees 12", "3.2 Fees", "Fees", "undecided 0/0 entry-ambiguous"},
		{"12 Fees", "Fees", "12 Fees", "undecided 0/0 entry-ambiguous"},
		{"12 3.1 Fees", "Fees", "3.1 Fees", "undecided 0/0 entry-ambiguous"},
		{"3.1 Fees", "Fees", "12 3.1 Fees", "undecided 0/0 entry-ambiguous"},
		{"12 3.1 Fees", "3.1 Fees", "12 3.1 Fees", "undecided 0/0 entry-ambiguous"},
		{"3.1 Fees", "12 3.1 Fees", "3.1 Fees", "undecided 0/0 entry-ambiguous"},
		{"A new approach 14", "3 A new approach", "A new approach", "undecided 0/0 entry-ambiguous"},
		{"3 A new approach 14", "A new approach", "3 A new approach", "undecided 0/0 entry-ambiguous"},
		{"12 3.1 Fees", "3.1 Fees", "Fees", leads},
		{"3 A new approach 14", "3 A new approach", "A new approach", leads},
		{"2 I ntroduction", "2 Introduction", "Introduction", leads},
		{"3.2 Fees 12", "3.2 Fees", "Fees", leads},
		{"Fees 12", "Fees", "3.2 Fees", leads},
		{"3.2 Fees 12", "Fees", "4.1 Fees", leads},

		{"Fees 12", "Contact", "Fees", "warn 0/1 heading-on-other-page"},
		{"Fees 12", "Contact", "", none},
		{"\\001", "Fees", "", "undecided 0/0 entry-text-unknown(text-undecodable)"},
		{" ", "Fees", "", "undecided 0/0 entry-text-unknown"},
		{"....", "Fees", "", "undecided 0/0 entry-text-unknown"},
		{"Fees 12", "\\001", "", "undecided 0/0 heading-text-unknown(text-undecodable)"},
		{"Fees 12", "\\001", "Fees", "undecided 0/0 heading-text-unknown(text-undecodable)"},
	} {
		f := &tocFile{}
		f.toc(f.entry(tt.entry, second)).heading(2, 400, tt.heading)
		if tt.other != "" {
			f.heading(3, 400, tt.other)
		}
		if got := leading(t, f); got != tt.want {
			t.Errorf("%q to %q, not %q: got %q, want %q", tt.entry, tt.heading, tt.other, got, tt.want)
		}
	}
}

func TestReadingsLeadingPageAndSectionLabel(t *testing.T) {
	list, ok := parts("12 3.1 Fees")
	if !ok {
		t.Fatal("parts failed")
	}
	titles := readings(list)
	if len(titles) != 3 {
		t.Fatalf("len(titles) = %d, want 3: %+v", len(titles), titles)
	}
	if titles[0].whole != "12 3.1fees" || titles[0].short != "" {
		t.Errorf("titles[0] = {whole:%q short:%q}, want whole %q and empty short", titles[0].whole, titles[0].short, "12 3.1fees")
	}
	if titles[1].name != "3.1fees" || titles[1].short != "3.1fees" || titles[1].whole != "12 3.1fees" {
		t.Errorf("titles[1] = {name:%q short:%q whole:%q}, want name/short %q and whole %q", titles[1].name, titles[1].short, titles[1].whole, "3.1fees", "12 3.1fees")
	}
	if titles[2].name != "12 3.1fees" || titles[2].whole != "12 3.1fees" || titles[2].short != "" {
		t.Errorf("titles[2] = {name:%q whole:%q short:%q}, want name/whole %q and empty short", titles[2].name, titles[2].whole, titles[2].short, "12 3.1fees")
	}
}

// What an entry and its heading say can be spread over elements, or be replaced.
func TestEntryParts(t *testing.T) {
	spoken := func(name, text, kids string) string {
		return "<< /S /" + name + " /ActualText (" + text + ") /K [" + kids + "] >> "
	}
	for _, tt := range []struct {
		name  string
		build func(f *tocFile) (entry, heading string)
		want  string
	}{
		{"label, leader and page number apart", func(f *tocFile) (string, string) {
			return kid("TOCI", kid("Lbl", f.text(1, 700, "3.1")), kid("Reference", kid("Link", f.text(1, 700, "Fees")+f.link(second)), kid("NonStruct", f.text(1, 700, "....")), f.text(1, 700, "12"))),
				kid("H2", kid("Lbl", f.text(2, 400, "3.1")), f.text(2, 400, "Fees"))
		}, leads},
		{"a word as the label", func(f *tocFile) (string, string) {
			return kid("TOCI", kid("Lbl", f.text(1, 700, "Chapter 1")), kid("Link", f.text(1, 700, "Fees 12")+f.link(second))), kid("H1", f.text(2, 400, "Fees"))
		}, leads},
		{"a word as the label of the heading", func(f *tocFile) (string, string) {
			return f.entry("Fees 12", second), kid("H1", kid("Lbl", f.text(2, 400, "Chapter 1")), f.text(2, 400, "Fees"))
		}, leads},
		{"different labels in one text", func(f *tocFile) (string, string) {
			return f.entry("Chapter 1 Refunds 12", second), kid("H1", kid("Lbl", f.text(2, 400, "Chapter 2")), f.text(2, 400, "Refunds"))
		}, "undecided 0/0 heading-worded-differently"},
		{"a word as the label, and a heading with it elsewhere", func(f *tocFile) (string, string) {
			return kid("TOCI", kid("Lbl", f.text(1, 700, "Chapter 1")), kid("Link", f.text(1, 700, "Fees 12")+f.link(second))),
				kid("H1", f.text(2, 400, "Fees")) + kid("H1", f.text(3, 400, "Chapter 1 Fees"))
		}, "undecided 0/0 entry-ambiguous"},
		{"a word as the label of the heading, and one without it elsewhere", func(f *tocFile) (string, string) {
			return f.entry("Fees 12", second), kid("H1", kid("Lbl", f.text(2, 400, "Chapter 1")), f.text(2, 400, "Fees")) + kid("H1", f.text(3, 400, "Fees"))
		}, "undecided 0/0 entry-ambiguous"},
		{"different labels", func(f *tocFile) (string, string) {
			return kid("TOCI", kid("Lbl", f.text(1, 700, "Chapter 1")), kid("Link", f.text(1, 700, "Refunds 12")+f.link(second))), kid("H1", kid("Lbl", f.text(2, 400, "Chapter 2")), f.text(2, 400, "Refunds"))
		}, "undecided 0/0 heading-worded-differently"},
		{"remark outside the link", func(f *tocFile) (string, string) {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)), kid("P", f.text(1, 690, "What we ask for"))), kid("H1", f.text(2, 400, "Fees"))
		}, leads},
		{"replacement text", func(f *tocFile) (string, string) {
			return kid("TOCI", spoken("Link", "Fees", f.text(1, 700, "\\001")+f.link(second))), kid("H1", spoken("Span", "Fees", f.text(2, 400, "\\001")))
		}, leads},
		{"replacement text on one side", func(f *tocFile) (string, string) {
			return f.entry("Fees", second), spoken("H1", "What we ask for", f.text(2, 400, "Fees"))
		}, leads},
		{"heading with two lines", func(f *tocFile) (string, string) {
			return f.entry("Fees and refunds 12", second), kid("H1", f.text(2, 400, "Fees and"), f.text(2, 388, "refunds"))
		}, leads},
		{"generic heading", func(f *tocFile) (string, string) {
			return f.entry("Fees 12", second), kid("H", f.text(2, 400, "Fees"))
		}, leads},
		{"heading in the entry", func(f *tocFile) (string, string) {
			return kid("TOCI", kid("H3", kid("Link", f.text(1, 700, "Fees 12")+f.link(second)))), kid("H1", f.text(2, 400, "Fees"))
		}, leads},
		{"Private in the entry", func(f *tocFile) (string, string) {
			return kid("TOCI", kid("Private", f.text(1, 700, "Draft")), kid("Link", f.text(1, 700, "Fees 12")+f.link(second))), kid("H1", f.text(2, 400, "Fees"))
		}, leads},
		{"heading that is only an image", func(f *tocFile) (string, string) {
			f.content[1].WriteString("/P << /MCID 0 >> BDC 50 400 50 50 re f EMC\n")
			return f.entry("Fees 12", second), "<< /S /H1 /Pg 4 0 R /K 0 >>"
		}, "undecided 0/0 heading-text-unknown(no-text)"},
		{"empty heading", func(f *tocFile) (string, string) {
			return f.entry("Fees 12", second), kid("H1") + kid("H1", f.text(2, 400, "Fees"))
		}, leads},
		{"heading on two pages", func(f *tocFile) (string, string) {
			return f.entry("Fees and refunds 12", second), kid("H1", f.text(1, 20, "Fees and"), f.text(2, 750, "refunds"))
		}, leads},
	} {
		f := &tocFile{}
		entry, heading := tt.build(f)
		if got := leading(t, f.toc(entry).add(heading)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestEntryLinks(t *testing.T) {
	const third = "/Dest [5 0 R /Fit]"
	for _, tt := range []struct {
		name  string
		entry func(f *tocFile) string
		want  string
	}{
		{"no link", func(f *tocFile) string { return kid("TOCI", f.text(1, 700, "Fees")) }, "not_applicable 0/0"},
		{"empty entry", func(f *tocFile) string { return kid("TOCI") }, "not_applicable 0/0"},
		{"annotation without a Link", func(f *tocFile) string { return kid("TOCI", kid("Reference", f.text(1, 700, "Fees")+f.link(second))) }, "not_applicable 0/0"},
		{"Link without an annotation", func(f *tocFile) string { return kid("TOCI", kid("Link", f.text(1, 700, "Fees"))) }, "undecided 0/0 link-annotation-unknown"},
		{"Link with another annotation", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+"<< /Type /OBJR /Pg 3 0 R /Obj "+f.object("<< /Type /Annot /Subtype /Text /Rect [0 0 1 1] >>")+" >>"))
		}, "undecided 0/0 link-annotation-unknown"},
		{"one annotation for each line", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)+f.link(second)))
		}, leads},
		{"annotation of an unreadable type", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)+"<< /Type /OBJR /Pg 3 0 R /Obj "+f.object("<< /Type /Annot /Subtype 5 >>")+" >>"))
		}, "undecided 0/0 link-annotation-unknown(wrong-type)"},
		{"second line leads elsewhere", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)+f.link(third)))
		}, "warn 0/1 heading-on-other-page"},
		{"second line goes on to another action", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link("/A << /S /GoTo /D [4 0 R /Fit] >>")+f.link("/A << /S /GoTo /D [4 0 R /Fit] /Next << /S /URI >> >>")))
		}, "undecided 0/0 more-actions"},
		{"second line leads elsewhere, the first perhaps", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link("/A << /S /GoTo /SD 7 /D [5 0 R /Fit] >>")+f.link("/A << /S /GoTo /D [5 0 R /Fit] >>")))
		}, "warn 0/1 heading-on-other-page"},
		{"two links", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)), kid("Link", f.text(1, 700, "12")+f.link(second)))
		}, leads},
		{"two links, one elsewhere", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)), kid("Link", f.text(1, 700, "12")+f.link(third)))
		}, "undecided 0/0 several-links"},
		{"two links, one empty", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)), kid("Link"))
		}, leads},
		{"something unread in the entry", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)), "<< /Type /Other >>")
		}, "undecided 0/0 entry-text-unknown(kid-invalid) kid-invalid"},
		{"unknown type in the entry", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees")+f.link(second)), kid("Bad"))
		}, "undecided 0/0 entry-text-unknown(wrong-type) wrong-type"},
		{"custom type", func(f *tocFile) string {
			return kid("Entry", kid("Link", f.text(1, 700, "Fees")+f.link(second)))
		}, leads},
		{"nested entries", func(f *tocFile) string {
			return kid("TOCI", kid("Link", f.text(1, 700, "Fees 2")+f.link(second)),
				kid("TOC", f.entry("Refunds 2", second), kid("TOCI", f.text(1, 700, "Other")), f.entry("Terms 2", second)))
		}, "warn 2/1 heading-on-other-page"},
		{"links only in the entry below", func(f *tocFile) string {
			return kid("TOCI", f.text(1, 700, "Part one"), kid("TOC", f.entry("Fees 2", second)))
		}, leads},
	} {
		f := &tocFile{}
		f.toc(tt.entry(f)).heading(2, 400, "Fees").heading(2, 300, "Refunds").heading(3, 400, "Terms")
		if got := leading(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// The first entry leads to a heading, so the table is one of headings.
func TestEntryPlaces(t *testing.T) {
	good := func(f *tocFile) string { return f.entry("Contact 3", "/Dest [5 0 R /Fit]") }
	for _, tt := range []struct {
		name  string
		build func(f *tocFile)
		want  string
	}{
		{"no heading matches", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second)).heading(2, 400, "Terms")
		}, "warn 1/1 heading-not-on-page"},
		{"heading with a figure", func(f *tocFile) {
			f.toc(good(f), f.entry("1 Fees 2", second)).add(kid("H1", f.text(2, 400, "1"), "<< /S /Figure /Alt (Fees) >>"))
		}, "undecided 1/0 heading-has-graphic"},
		{"heading with a figure that says nothing", func(f *tocFile) {
			f.toc(good(f), f.entry("1 Fees 2", second)).add(kid("H1", f.text(2, 400, "1"), kid("Figure")))
		}, "undecided 1/0 heading-has-graphic"},
		{"heading with a description", func(f *tocFile) {
			f.toc(good(f), f.entry("1 Fees 2", second)).add("<< /S /H1 /Alt (1 Fees) /K " + f.text(2, 400, "1") + " >>")
		}, "undecided 1/0 heading-has-graphic"},
		{"heading that is only a description", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second)).add("<< /S /H1 /Pg 4 0 R /Alt (Fees) >>")
		}, "undecided 1/0 heading-text-unknown(no-text)"},
		{"heading with something drawn", func(f *tocFile) {
			f.content[1].WriteString("/P << /MCID 0 >> BDC 80 400 50 10 re f EMC\n")
			f.mcids[1]++
			f.toc(good(f), f.entry("1 Fees 2", second)).add(kid("H1", f.text(2, 400, "1"), "<< /Type /MCR /Pg 4 0 R /MCID 0 >>"))
		}, "undecided 1/0 heading-has-graphic"},
		{"heading with a figure elsewhere", func(f *tocFile) {
			f.toc(good(f), f.entry("1 Fees 2", second)).heading(2, 400, "Terms").add(kid("H1", f.text(3, 400, "1"), "<< /S /Figure /Alt (Fees) >>"))
		}, "warn 1/1 heading-not-on-page"},
		{"entry with a figure", func(f *tocFile) {
			f.toc(good(f), kid("TOCI", kid("Link", f.text(1, 700, "1")+"<< /S /Figure /Alt (Fees) >>"+f.link(second)))).heading(2, 400, "Terms")
		}, "undecided 1/0 entry-text-unknown(no-text)"},
		{"a word of many headings", func(f *tocFile) {
			f.toc(good(f), f.entry("Report on fees 2", second)).heading(2, 400, "Report on terms").heading(2, 300, "Report on refunds").heading(3, 300, "Report on costs").heading(3, 200, "Report on flights")
		}, "warn 1/1 heading-not-on-page"},
		{"a word of a few headings", func(f *tocFile) {
			f.toc(good(f), f.entry("Report on fees 2", second)).heading(2, 400, "Report on terms").heading(2, 300, "Report on refunds").heading(3, 300, "Report on costs")
		}, "undecided 1/0 heading-worded-differently"},
		{"out of view, and another heading is unread", func(f *tocFile) {
			f.toc(f.entry("Fees 2", xyz(2, 300))).heading(2, 400, "Fees").heading(2, 200, "\\001")
		}, "undecided 0/0 headings-unknown(text-undecodable)"},
		{"title in another word", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second)).heading(2, 400, "Coffees")
		}, "warn 1/1 heading-not-on-page"},
		{"short title in spaced letters", func(f *tocFile) {
			f.toc(good(f), f.entry("Fee 2", second)).heading(2, 400, "C O F F E E S")
		}, "warn 1/1 heading-not-on-page"},
		{"text that begins with a longer word", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second)).add(kid("P", f.text(2, 400, "Feesible")))
		}, "warn 1/1 page-without-heading"},
		{"numbered title and other text", func(f *tocFile) {
			f.toc(good(f), f.entry("3.1 Fees 2", second)).add(kid("P", f.text(2, 400, "Terms")))
		}, "warn 1/1 page-without-heading"},
		{"page without a heading", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second))
		}, "warn 1/1 page-without-heading"},
		{"title in a paragraph", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second)).add(kid("P", f.text(2, 400, "Fees")))
		}, "warn 1/1 title-not-heading"},
		{"caption", func(f *tocFile) {
			f.toc(good(f), f.entry("Figure 1 Costs 2", second)).add(kid("Figure", kid("Caption", kid("P", f.text(2, 400, "Figure 1: Costs in 2025")))))
		}, "undecided 1/0 leads-to-caption"},
		{"caption in small capitals", func(f *tocFile) {
			f.toc(good(f), f.entry("Figure 1 Costs 2", second)).add(kid("Figure", kid("Caption", kid("P", f.text(2, 400, "F IGURE 1 C OSTS")))))
		}, "undecided 1/0 leads-to-caption"},
		{"list of figures without captions", func(f *tocFile) {
			f.toc(good(f)).toc(f.entry("Figure 1 Costs 2", second)).add(kid("P", f.text(2, 400, "Figure 1 Costs")))
		}, "undecided 1/0 other-list"},
		{"entry outside a table", func(f *tocFile) {
			f.add(good(f), f.entry("Fees 2", second))
		}, "warn 1/1 page-without-heading"},
		{"end of the page before", func(f *tocFile) {
			f.toc(f.entry("Contact 3", xyz(2, 390))).add(kid("P", f.text(2, 400, "End of the chapter")))
		}, "undecided 0/0 heading-on-next-page"},
		{"text after the place on the page before", func(f *tocFile) {
			f.toc(f.entry("Contact 3", xyz(2, 420))).add(kid("P", f.text(2, 400, "End of the chapter")))
		}, "warn 0/1 heading-on-other-page"},
		{"another heading first", func(f *tocFile) {
			f.toc(f.entry("Refunds 2", xyz(2, 610))).heading(2, 600, "Fees").heading(2, 400, "Refunds")
		}, "undecided 0/0 other-heading-first"},
		{"another heading first in the other column", func(f *tocFile) {
			f.toc(f.entry("Refunds 2", xyz(2, 610))).add(kid("H1", f.textAt(2, 300, 600, "Fees"))).heading(2, 400, "Refunds")
		}, leads},
		{"another heading right above", func(f *tocFile) {
			f.toc(f.entry("Refunds 2", xyz(2, 610))).heading(2, 600, "Fees").heading(2, 580, "Refunds")
		}, leads},
		{"top of the page", func(f *tocFile) {
			f.toc(f.entry("Refunds 2", xyz(2, 800))).heading(2, 600, "Fees").heading(2, 400, "Refunds")
		}, leads},
		{"another heading above the place", func(f *tocFile) {
			f.toc(f.entry("Refunds 2", xyz(2, 550))).heading(2, 600, "Fees").heading(2, 400, "Refunds")
		}, leads},
		{"the same title twice", func(f *tocFile) {
			f.toc(f.entry("Fees 2", xyz(2, 420))).heading(2, 600, "Fees").heading(2, 400, "Fees")
		}, leads},
		{"turned page", func(f *tocFile) {
			f.page = "/Rotate 90"
			f.toc(f.entry("Fees 2", xyz(2, 420))).heading(2, 400, "Fees")
		}, "undecided 0/0 page-turned"},
		{"turned page, shown whole", func(f *tocFile) {
			f.page = "/Rotate 90"
			f.toc(f.entry("Fees 2", second)).heading(2, 400, "Fees")
		}, leads},
		{"turned page, in the window", func(f *tocFile) {
			f.page = "/Rotate 270"
			f.toc(f.entry("Fees 2", "/Dest [4 0 R /FitB]")).heading(2, 400, "Fees")
		}, leads},
		{"turned page, from the left", func(f *tocFile) {
			f.page = "/Rotate 90"
			f.toc(f.entry("Fees 2", "/Dest [4 0 R /XYZ 500 null 0]"), f.entry("Fees 2", "/Dest [4 0 R /FitV 500]"), f.entry("Fees 2", "/Dest [4 0 R /FitBV 500]")).heading(2, 400, "Fees")
		}, "undecided 0/0 page-turned page-turned page-turned"},
		{"turned page, no place", func(f *tocFile) {
			f.page = "/Rotate 270"
			f.toc(f.entry("Fees 2", "/Dest [4 0 R /XYZ null null 0]"), f.entry("Fees 2", "/Dest [4 0 R /FitH null]"), f.entry("Fees 2", "/Dest [4 0 R /FitR 0 0 600 800]")).heading(2, 400, "Fees")
		}, "undecided 0/0 page-turned page-turned page-turned"},
		{"whole turn", func(f *tocFile) {
			f.page = "/Rotate 360"
			f.toc(f.entry("Fees 2", xyz(2, 420))).heading(2, 400, "Fees")
		}, leads},
		{"unreadable turn", func(f *tocFile) {
			f.page = "/Rotate (90)"
			f.toc(f.entry("Fees 2", xyz(2, 420))).heading(2, 400, "Fees")
		}, "undecided 0/0 page-turned"},
		{"heading without a place", func(f *tocFile) {
			f.toc(f.entry("Fees 2", xyz(2, 420))).add("<< /S /H1 /Pg 4 0 R /ActualText (Fees) >>")
		}, "undecided 0/0 heading-place-unknown(nothing-painted)"},
		{"page not known in a cut page tree", func(f *tocFile) {
			f.count = 9
			f.toc(f.entry("Fees 2", "/Dest [null /Fit]")).heading(2, 400, "Fees")
		}, "undecided 0/0 destination-unknown(destination-page-unknown)"},
		{"no heading at all", func(f *tocFile) {
			f.toc(f.entry("Fees 2", second), f.entry("Terms 2", second)).add(kid("P", f.text(2, 400, "Fees")))
		}, "undecided 0/0 no-headings no-headings"},
		{"unread element elsewhere", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second)).add("<< /Type /Other >>")
		}, "undecided 1/0 headings-unknown(kid-invalid) kid-invalid"},
		{"unread element elsewhere, out of view", func(f *tocFile) {
			f.toc(f.entry("Fees 2", xyz(2, 300))).heading(2, 400, "Fees").add("<< /Type /Other >>")
		}, "undecided 0/0 headings-unknown(kid-invalid) kid-invalid"},
		{"unread element in Private", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second)).add(kid("Private", "<< /Type /Other >>"))
		}, "warn 1/1 page-without-heading"},
		{"heading without a page", func(f *tocFile) {
			f.toc(good(f), f.entry("Fees 2", second)).add("<< /S /H1 /K 7 >>")
		}, "undecided 1/0 headings-unknown(page-unknown)"},
		{"unreadable page", func(f *tocFile) {
			f.toc(f.entry("Fees 2", second)).heading(2, 400, "Fees")
			f.content[1].WriteString("BT /F 10 Tf (")
		}, leads},
	} {
		f := &tocFile{}
		tt.build(f)
		f.heading(3, 400, "Contact")
		if tt.name == "no heading at all" {
			f.kids = f.kids[:len(f.kids)-1]
		}
		if got := leading(t, f); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A finding is about the entry, and says the pages but quotes nothing.
func TestEntryFinding(t *testing.T) {
	f := &tocFile{}
	f.toc(f.entry("Confidential wording 2", second)).heading(3, 400, "Confidential wording")
	result, err := EntriesLeadToHeadings(t.Context(), f.open(t))
	if err != nil || len(result.Findings) != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	finding := result.Findings[0]
	l, _, err := finding.Target.Locate(t.Context())
	if err != nil || l.StructPath != "/TOC[1]/TOCI[1]" || l.Page != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	if finding.Facts["page"] != 2 || finding.Facts["heading_page"] != 3 || len(finding.Facts) != 2 || strings.Contains(finding.Message, "onfidential") {
		t.Fatalf("%+v", finding)
	}
}

type stopAfter struct {
	context.Context
	left int
}

func (c *stopAfter) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// A stop at any time gives an error, and never an answer that lacks something.
func TestEntryStop(t *testing.T) {
	f := &tocFile{}
	f.toc(f.entry("Contact 3", "/Dest [5 0 R /Fit]"), f.entry("Fees 2", xyz(2, 420)), f.entry("Terms 2", second), f.entry("Rest 2", second)).
		heading(2, 400, "Fees").heading(3, 400, "Contact").heading(3, 300, "Terms").add(kid("P", f.text(2, 300, "Rest")))
	data := f.pdf()
	const want = "warn {2 2 0} [heading-on-other-page title-not-heading]"
	stopped := 0
	for after := 0; ; after++ {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Context(&stopAfter{t.Context(), after})
		for _, ctx := range []context.Context{ctx, t.Context()} {
			result, err := EntriesLeadToHeadings(ctx, doc)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				stopped++
				continue
			}
			var codes []string
			for _, finding := range result.Findings {
				codes = append(codes, finding.Code)
			}
			if got := fmt.Sprint(result.Outcome, " ", result.Counts, " ", codes); got != want {
				t.Fatalf("after %d: got %q, want %q", after, got, want)
			}
		}
		if stopped <= after {
			break
		}
	}
	if stopped < 100 {
		t.Fatalf("only %d stops", stopped)
	}
}

// Real tables have hundreds of entries. Equal titles on one page are the worst case.
func TestManyEntries(t *testing.T) {
	const n = 1_000
	different, equal := &tocFile{}, &tocFile{}
	var entries, same []string
	for i := range n {
		entries = append(entries, different.object(different.entry(fmt.Sprintf("%d Topic number %d ..... 2", i, i), second)))
		same = append(same, equal.object(equal.entry("Topic 2", xyz(2, 100))))
	}
	for i := range n {
		different.add(different.object(kid("H1", different.text(2, 400, fmt.Sprintf("%d Topic number %d", i, i)))))
		equal.add(equal.object(kid("H1", equal.text(2, 400, "Topic"))))
	}
	if got := leading(t, different.toc(entries...)); got != "pass 1000/0" {
		t.Errorf("different: %.200s", got)
	}
	if got := leading(t, equal.toc(same...)); !strings.HasPrefix(got, "warn 0/1000 heading-out-of-view") {
		t.Errorf("equal: %.200s", got)
	}
}

// Past the limit the rest is undecided.
func TestEntryMatchLimit(t *testing.T) {
	f := &tocFile{}
	f.toc(f.entry("Fees 2", xyz(2, 420))).heading(2, 400, "Fees")
	doc := f.open(t)
	index, err := readHeadings(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	entry := tree.Elements[slices.IndexFunc(tree.Elements, func(e *facts.Element) bool { return e.Type == "TOCI" })]
	for steps, want := range []string{"heading-match-limit", ""} {
		index.steps = steps
		r := entryReader{doc: doc, headingIndex: index}
		if v, err := r.judge(t.Context(), entry); err != nil || v.code != want {
			t.Errorf("%d steps: %+v %v", steps, v, err)
		}
	}
}

// Every page of a heading counts against the limit.
func TestNearestLimit(t *testing.T) {
	h := &heading{wording: wording{titles: []title{{name: "fees"}}}, pages: []int{3, 9, 1}}
	x := &headingIndex{everywhere: titleIndex{}}
	x.everywhere.add(h)
	r := entryReader{headingIndex: x}
	for steps, want := range []string{"0 0 false", "0 0 false", "0 0 false", "0 0 false", "3 3 true"} {
		x.steps = steps
		next, near, known := r.nearest(&h.wording, 2)
		if got := fmt.Sprint(next, near, known); got != want {
			t.Errorf("%d steps: got %s, want %s", steps, got, want)
		}
	}
}
