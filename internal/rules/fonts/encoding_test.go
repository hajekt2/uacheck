package fonts

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// encodingRules runs the rules of this file: DeclaredEncoding, StandardGlyphNames and
// NoEncoding. An answer is the outcome and the codes of the findings.
func encodingRules(t *testing.T, data []byte) ([3]string, [3]rule.Result) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	var got [3]string
	var results [3]rule.Result
	for i, run := range []func(context.Context, *facts.Document) (rule.Result, error){DeclaredEncoding, StandardGlyphNames, NoEncoding} {
		r, err := run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		got[i] = string(r.Outcome)
		for j := range r.Findings {
			got[i] += " " + r.Findings[j].Code
			r.Findings[j].RuleID = r.RuleID
		}
		if err := r.Complete(t.Context()); err != nil {
			t.Errorf("%s: %v", got[i], err)
		}
		results[i] = r
	}
	return got, results
}

const (
	idle       = "not_applicable"
	unreadable = "undecided " + facts.WhyUnreadable
	noEncoding = "fail encoding-missing"
	noBase     = "fail base-encoding-missing"
	notAllowed = "fail encoding-not-allowed"
	unlisted   = "fail glyph-name-not-listed"
	present    = "fail encoding-present"
)

// Object 9 is a reference to itself, 10 is WinAnsiEncoding, 11 a dictionary with that and
// 12 a name for a glyph. 99 does not exist.
func encoded(encoding, descriptor string) []byte {
	return onePage(show, trueType+" "+encoding, descriptor, resources, "9 0 R", "/WinAnsiEncoding", "<< /BaseEncoding 10 0 R /Differences 13 0 R >>", "/g12", "[65 12 0 R]", "<< /BaseEncoding /WinAnsiEncoding >>")
}

func TestEncodingOfAFont(t *testing.T) {
	const nonSymbolic, symbolic = "32", "4"
	for _, tt := range []struct {
		name, encoding string
		// The rules for a non-symbolic font, and the one for a symbolic font.
		declared, names, none string
	}{
		{"none", "", noEncoding, idle, "pass"},
		{"null", "/Encoding null", noEncoding, idle, "pass"},
		{"undefined", "/Encoding 99 0 R", noEncoding, idle, "pass"},
		{"unreadable", "/Encoding 9 0 R", unreadable, unreadable, unreadable},
		{"WinAnsi", "/Encoding /WinAnsiEncoding", "pass", idle, present},
		{"MacRoman", "/Encoding /MacRomanEncoding", "pass", idle, present},
		{"written with an escape", "/Encoding /WinAnsi#45ncoding", "pass", idle, present},
		{"indirect name", "/Encoding 10 0 R", "pass", idle, present},
		{"standard", "/Encoding /StandardEncoding", notAllowed, idle, present},
		{"expert", "/Encoding /MacExpertEncoding", notAllowed, idle, present},
		{"Identity-H", "/Encoding /Identity-H", notAllowed, idle, present},
		{"another case", "/Encoding /winansiencoding", notAllowed, idle, present},
		{"empty name", "/Encoding /", notAllowed, idle, present},
		{"string", "/Encoding (WinAnsiEncoding)", notAllowed, idle, present},
		{"array", "/Encoding [/WinAnsiEncoding]", notAllowed, idle, present},
		{"stream", "/Encoding 8 0 R", notAllowed, idle, present},
		{"dictionary with a base", "/Encoding << /BaseEncoding /MacRomanEncoding >>", "pass", idle, present},
		{"indirect dictionary", "/Encoding 14 0 R", "pass", idle, present},
		{"empty dictionary", "/Encoding << >>", noBase, idle, present},
		{"null base", "/Encoding << /BaseEncoding null >>", noBase, idle, present},
		{"undefined base", "/Encoding << /BaseEncoding 99 0 R >>", noBase, idle, present},
		{"unreadable base", "/Encoding << /BaseEncoding 9 0 R >>", unreadable, idle, present},
		{"another base", "/Encoding << /BaseEncoding /StandardEncoding >>", notAllowed, idle, present},
		{"base that is no name", "/Encoding << /BaseEncoding 5 >>", notAllowed, idle, present},

		{"listed names", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /A /Aacute 200 /alpha /zukatakana] >>", "pass", "pass", present},
		{"listed name with an escape", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /#41acute] >>", "pass", "pass", present},
		{"names without a base", "/Encoding << /Differences [65 /A] >>", noBase, "pass", present},
		{"another name", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /A /g12] >>", "pass", unlisted, present},
		{"another name and base", "/Encoding << /BaseEncoding /StandardEncoding /Differences [65 /g12] >>", notAllowed, unlisted, present},
		{"another name in another object", "/Encoding 11 0 R", "pass", unlisted, present},
		{"empty name", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /] >>", "pass", unlisted, present},
		{"empty array", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [] >>", "pass", "pass", present},
		{"no names", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 (A) null 66] >>", "pass", "pass", present},
		{"null Differences", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences null >>", "pass", idle, present},
		{"Differences that is no array", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences /g12 >>", "pass", idle, present},
		{"unreadable Differences", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences 9 0 R >>", "pass", unreadable, present},
		{"unreadable name", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 9 0 R /A] >>", "pass", unreadable, present},
		{"another name after an unreadable one", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 9 0 R /g12] >>", "pass", unlisted, present},
		{"another name after a mistake", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [/A 300 /A 65 /A 65 (x) /g12] >>", "pass", unlisted, present},
	} {
		if got, _ := encodingRules(t, encoded("/FontDescriptor 7 0 R "+tt.encoding, "/Flags "+nonSymbolic)); got != [3]string{tt.declared, tt.names, idle} {
			t.Errorf("%s, non-symbolic: %q", tt.name, got)
		}
		if got, _ := encodingRules(t, encoded("/FontDescriptor 7 0 R "+tt.encoding, "/Flags "+symbolic)); got != [3]string{idle, idle, tt.none} {
			t.Errorf("%s, symbolic: %q", tt.name, got)
		}
	}
}

// The flags do not say which kind of font it is. A wrong Encoding is wrong for both kinds,
// and what is right for both passes.
func TestEncodingOfAFontOfUnknownKind(t *testing.T) {
	for _, kind := range []struct{ name, font, descriptor, why string }{
		{"no descriptor", "", "", facts.WhyNoDescriptor},
		{"null descriptor", "/FontDescriptor null", "", facts.WhyNoDescriptor},
		{"undefined descriptor", "/FontDescriptor 99 0 R", "", facts.WhyNoDescriptor},
		{"damaged descriptor", "/FontDescriptor 9 0 R", "", facts.WhyUnreadable},
		{"no flags", "/FontDescriptor 7 0 R", "", facts.WhyNoFlags},
		{"null flags", "/FontDescriptor 7 0 R", "/Flags null", facts.WhyNoFlags},
		{"flags that are no integer", "/FontDescriptor 7 0 R", "/Flags 32.0", facts.WhyInvalidFlags},
		{"flags that are a string", "/FontDescriptor 7 0 R", "/Flags (32)", facts.WhyInvalidFlags},
		{"negative, with the non-symbolic bit", "/FontDescriptor 7 0 R", "/Flags -5", facts.WhyInvalidFlags},
		{"negative, with the symbolic bit", "/FontDescriptor 7 0 R", "/Flags -33", facts.WhyInvalidFlags},
		{"first above 32 bits", "/FontDescriptor 7 0 R", "/Flags 4294967296", facts.WhyInvalidFlags},
		{"above 32 bits, with the non-symbolic bit", "/FontDescriptor 7 0 R", "/Flags 4294967328", facts.WhyInvalidFlags},
		{"above 32 bits, with the symbolic bit", "/FontDescriptor 7 0 R", "/Flags 4294967300", facts.WhyInvalidFlags},
		{"above 64 bits", "/FontDescriptor 7 0 R", "/Flags 99999999999999999999999", facts.WhyInvalidFlags},
		{"zero", "/FontDescriptor 7 0 R", "/Flags 0", facts.WhyNeitherFlags},
		{"all 32 bits", "/FontDescriptor 7 0 R", "/Flags 4294967295", facts.WhyBothFlags},
		{"damaged flags", "/FontDescriptor 7 0 R", "/Flags 9 0 R", facts.WhyUnreadable},
		{"two flags", "/FontDescriptor 7 0 R", "/Flags 32 /Flags 4", facts.WhyUnreadable},
		{"both bits", "/FontDescriptor 7 0 R", "/Flags 36", facts.WhyBothFlags},
		{"neither bit", "/FontDescriptor 7 0 R", "/Flags 2", facts.WhyNeitherFlags},
	} {
		unknown := "undecided " + kind.why
		for _, tt := range []struct {
			name, encoding string
			want           [3]string
		}{
			{"none", "", [3]string{unknown, idle, "pass"}},
			{"WinAnsi", "/Encoding /WinAnsiEncoding", [3]string{"pass", idle, unknown}},
			{"standard", "/Encoding /StandardEncoding", [3]string{notAllowed, idle, unknown}},
			{"no base", "/Encoding << >>", [3]string{noBase, idle, unknown}},
			{"listed names", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /A] >>", [3]string{"pass", "pass", unknown}},
			{"another name", "/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /g12] >>", [3]string{"pass", unlisted, unknown}},
			{"unreadable", "/Encoding 9 0 R", [3]string{unreadable, unreadable, unreadable}},
		} {
			got, results := encodingRules(t, encoded(kind.font+" "+tt.encoding, kind.descriptor))
			if got != tt.want {
				t.Errorf("%s, %s: got %q, want %q", kind.name, tt.name, got, tt.want)
			}
			for _, r := range results {
				for _, f := range r.Findings {
					if tt.name != "unreadable" && !strings.Contains(f.Message, unclear[kind.why]) {
						t.Errorf("%s, %s: %s", kind.name, tt.name, f.Message)
					}
				}
			}
		}
	}
	// Other bits of the flags do not matter. The last two have all 32 but one.
	for flags, want := range map[string]string{"/Flags 262178": "pass", "/Flags 262148": idle, "/Flags 10 0 R": "pass", "/Flags 4294967291": "pass", "/Flags 4294967263": idle} {
		data := onePage(show, trueType+" /FontDescriptor 7 0 R /Encoding /WinAnsiEncoding", flags, resources, "null", "32")
		if got, _ := encodingRules(t, data); got[0] != want {
			t.Errorf("%s: %q", flags, got)
		}
	}
}

// Nothing says which of two values counts.
func TestEncodingWrittenTwice(t *testing.T) {
	const twice, unread = "undecided " + facts.WhyDuplicateKey, "undecided " + facts.WhyUnreadable
	for _, tt := range []struct {
		name, encoding string
		want           [3]string
	}{
		{"BaseEncoding", "<< /BaseEncoding /WinAnsiEncoding /BaseEncoding /StandardEncoding >>", [3]string{twice, idle, idle}},
		{"Differences", "<< /BaseEncoding /WinAnsiEncoding /Differences [65 /A] /Differences [65 /g12] >>", [3]string{"pass", twice, idle}},
	} {
		data := onePage(show, trueType+" /FontDescriptor 7 0 R /Encoding 9 0 R", "/Flags 32", resources, tt.encoding)
		if got, _ := encodingRules(t, data); got != tt.want {
			t.Errorf("%s: %q", tt.name, got)
		}
	}
	data := onePage(show, trueType+" /FontDescriptor 7 0 R /Encoding /WinAnsiEncoding /Encoding null", "/Flags 32", resources)
	if got, _ := encodingRules(t, data); got != [3]string{unread, unread, unread} {
		t.Errorf("Encoding: %q", got)
	}
}

func TestEncodingByTypeOfFont(t *testing.T) {
	const other, noType = " /Encoding /StandardEncoding /FontDescriptor 7 0 R", "undecided " + facts.WhyNoType
	for font, want := range map[string][3]string{
		"/Subtype /TrueType":               {notAllowed, idle, idle},
		"/Subtype /Type1":                  {idle, idle, idle},
		"/Subtype /MMType1":                {idle, idle, idle},
		"/Subtype /Type3 /CharProcs << >>": {idle, idle, idle},
		"/Subtype /Other":                  {idle, idle, idle},
		"/BaseFont /Sample":                {noType, noType, noType},
		"/Subtype 9 0 R":                   {noType, noType, noType},
		"/Subtype /Type0 /DescendantFonts [<< /Subtype /CIDFontType2 /FontDescriptor 7 0 R >>]": {idle, idle, idle},
	} {
		if got, _ := encodingRules(t, onePage(show, font+other, "/Flags 32", resources, "9 0 R")); got != want {
			t.Errorf("%s: %q", font, got)
		}
	}
}

// 7.21.1 applies the requirements to every font that is used, also in mode 3. The fonts
// here are a non-symbolic one without an Encoding.
func TestEncodingByUse(t *testing.T) {
	form := func(entries, content string) string {
		return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+entries, content)
	}
	with := func(entries string) string { return "/Resources << /Font << /F 6 0 R >> " + entries + " >>" }
	const invisible = "undecided " + facts.WhyInvisibleFontUnresolved
	for _, tt := range []struct {
		name, want, content, page string
		others                    []string
	}{
		{"shown", noEncoding, show, resources, nil},
		{"only in the resources", idle, "BT ET", resources, nil},
		{"selected", idle, "BT /F 9 Tf ET", resources, nil},
		{"no characters", idle, "BT /F 9 Tf () Tj ET", resources, nil},
		{"invisible", noEncoding, "BT /F 9 Tf 3 Tr (A) Tj ET", resources, nil},
		{"unknown mode", noEncoding, "BT /F 9 Tf 9 Tr (A) Tj ET", resources, nil},
		{"font that is not there", "undecided " + facts.WhyFontUnresolved, "BT /G 9 Tf (A) Tj ET", resources, nil},
		{"invisible, font that is not there", invisible, "BT /G 9 Tf 3 Tr (A) Tj ET", resources, nil},
		{"both", "undecided " + facts.WhyFontUnresolved + " " + facts.WhyInvisibleFontUnresolved, "BT /G 9 Tf (A) Tj 3 Tr (A) Tj ET", resources, nil},
		{"syntax error after it", noEncoding + " " + facts.WhyContentInvalid, show + " foo", resources, nil},
		{"form", noEncoding, "/X Do", "/Resources << /XObject << /X 9 0 R >> >>", []string{form(resources, show)}},
		{"form that is not painted", idle, "", with("/XObject << /X 9 0 R >>"), []string{form(resources, show)}},
		{"annotation", noEncoding, "", resources + " /Annots [<< /Type /Annot /Subtype /Widget /Rect [0 0 9 9] /AP << /N 9 0 R >> >>]", []string{form(resources, show)}},
		{"pattern", useUnknown, "", with("/Pattern << /P 9 0 R >>"), []string{pdftest.Stream("/PatternType 1 "+resources, show)}},
		{"soft mask", useUnknown, "", with("/ExtGState << /G << /SMask << /G 9 0 R >> >> >>"), []string{form(resources, show)}},
	} {
		if got, _ := encodingRules(t, onePage(tt.content, trueType+" /FontDescriptor 7 0 R", "/Flags 32", tt.page, tt.others...)); got[0] != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got[0], tt.want)
		}
	}
	// A right font passes there, and unclear flags are a reason of their own.
	pattern := pdftest.Stream("/PatternType 1 "+resources, show)
	for _, tt := range []struct {
		flags, encoding string
		want            [3]string
	}{
		{"/Flags 32", "/WinAnsiEncoding", [3]string{"pass", idle, idle}},
		{"/Flags 32", "<< /Differences [65 /g12] >>", [3]string{useUnknown, useUnknown, idle}},
		{"/Flags 4", "/WinAnsiEncoding", [3]string{idle, idle, useUnknown}},
		{"/Flags 36", "/StandardEncoding", [3]string{useUnknown, idle, "undecided " + facts.WhyBothFlags}},
	} {
		if got, _ := encodingRules(t, onePage("", trueType+" /FontDescriptor 7 0 R /Encoding "+tt.encoding, tt.flags, with("/Pattern << /P 9 0 R >>"), pattern)); got != tt.want {
			t.Errorf("pattern, %s %s: got %q, want %q", tt.flags, tt.encoding, got, tt.want)
		}
	}
	// It is not known which glyph of a Type 3 font the text shows.
	glyphs := "<< /Type /Font /Subtype /Type3 /FontBBox [0 0 9 9] /FontMatrix [1 0 0 1 0 0] /CharProcs << /a 10 0 R >> " + resources + " >>"
	for font, want := range map[string]string{"": useUnknown, "/Encoding /WinAnsiEncoding": "pass"} {
		data := onePage("BT /T 9 Tf (A) Tj ET", trueType+" /FontDescriptor 7 0 R "+font, "/Flags 32", "/Resources << /Font << /T 9 0 R >> >>", glyphs, pdftest.Stream("", "9 0 d0 "+show))
		if got, _ := encodingRules(t, data); got[0] != want {
			t.Errorf("unknown glyph, %q: got %q, want %q", font, got[0], want)
		}
	}
}

// Nothing tells whether a pattern or soft mask that resources name is painted. That proves
// no use of its font, and takes nothing from a use that is certain, on the same page or
// another one. The finding is on a page where the font is certainly used.
func TestEncodingPerhapsPainted(t *testing.T) {
	const (
		fonts     = "/Resources << /Font << /F 9 0 R >> "
		tiling    = "/Contents 6 0 R " + fonts + "/Pattern << /P 10 0 R >> >>"
		hidden    = "/Contents 6 0 R " + fonts + "/Pattern << /P 11 0 R >> >>"
		mask      = "/Contents 6 0 R " + fonts + "/ExtGState << /G << /SMask << /G 12 0 R >> >> >> >>"
		shown     = "/Contents 7 0 R " + fonts + ">>"
		invisible = "/Contents 8 0 R " + fonts + ">>"
		blank     = "/Contents 6 0 R " + fonts + ">>"
		textMode3 = "BT /F 9 Tf 3 Tr (A) Tj ET"
	)
	and := func(page, with string) string { return strings.Replace(page, "6 0 R", with, 1) }
	for _, tt := range []struct {
		name, want, first, second string
		pages                     []int
		embedding                 string
		embeddingPages            []int
	}{
		{"pattern", useUnknown, tiling, blank, []int{1}, useUnknown, []int{1}},
		{"soft mask", useUnknown, mask, blank, []int{1}, useUnknown, []int{1}},
		{"both pages", useUnknown, tiling, mask, []int{1, 2}, useUnknown, []int{1, 2}},
		{"invisible text in a pattern", useUnknown, hidden, blank, []int{1}, idle, nil},
		{"shown on the same page", notAllowed, and(tiling, "7 0 R"), blank, []int{1}, noProgram, []int{1}},
		{"shown on another page", notAllowed, tiling, shown, []int{2}, noProgram, []int{2}},
		{"soft mask, shown on another page", notAllowed, mask, shown, []int{2}, noProgram, []int{2}},
		{"invisible on the same page", notAllowed, and(tiling, "8 0 R"), blank, []int{1}, useUnknown, []int{1}},
		{"invisible on another page", notAllowed, tiling, invisible, []int{2}, useUnknown, []int{1}},
		{"soft mask, invisible on another page", notAllowed, mask, invisible, []int{2}, useUnknown, []int{1}},
		{"shown and invisible", notAllowed, invisible, shown, []int{1, 2}, noProgram, []int{2}},
	} {
		for _, swap := range []bool{false, true} {
			pages := []string{tt.first, tt.second}
			on := func(list []int) []int {
				list = slices.Clone(list)
				if swap {
					for i := range list {
						list[i] = 3 - list[i]
					}
					slices.Sort(list)
				}
				return list
			}
			if swap {
				slices.Reverse(pages)
			}
			// The first of these is object 6.
			data := pdftest.Annotated("", pages, pdftest.Stream("", ""), pdftest.Stream("", show), pdftest.Stream("", textMode3),
				"<< /Type /Font "+trueType+" /Encoding /StandardEncoding /FontDescriptor << /Flags 32 >> >>",
				pdftest.Stream("/PatternType 1 "+fonts+">>", show),
				pdftest.Stream("/PatternType 1 "+fonts+">>", textMode3),
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+fonts+">>", show))
			got, results := encodingRules(t, data)
			f := results[0].Findings
			if want := on(tt.pages); got[0] != tt.want || len(f) != 1 || !slices.Equal(f[0].Facts["pages"].([]int), want) || !slices.Contains(want, f[0].Location.Page) {
				t.Errorf("%s, swapped %v: got %q %+v, want %q on %v", tt.name, swap, got[0], f, tt.want, want)
			}
			if tt.name == "shown and invisible" && len(f) == 1 && f[0].Location.Page != on([]int{2})[0] {
				t.Errorf("%s, swapped %v: page %d", tt.name, swap, f[0].Location.Page)
			}
			embedding, result := check(t, data)
			if embedding != tt.embedding || len(tt.embeddingPages) > 0 && (len(result.Findings) != 1 || result.Findings[0].Location.Page != on(tt.embeddingPages)[0]) {
				t.Errorf("%s, swapped %v: embedding is %q %+v, want %q", tt.name, swap, embedding, result.Findings, tt.embedding)
			}
		}
	}
}

// What is not known about one font or page hides no failure of another.
func TestEncodingFailureStands(t *testing.T) {
	const (
		descriptor = "/FontDescriptor << /Type /FontDescriptor /Flags 32 >>"
		wrong      = "<< /Type /Font /Subtype /TrueType /BaseFont /A " + descriptor + " /Encoding << /Differences [65 /g12] >> >>"
		damaged    = "<< /Type /Font /Subtype /TrueType /BaseFont /B " + descriptor + " /Encoding 9 0 R >>"
	)
	page := func(n string) string { return "/Contents 6 0 R /Resources << /Font << /F " + n + " 0 R >> >>" }
	for _, pages := range [][]string{{page("7"), page("8")}, {page("8"), page("7")}, {page("7"), "/Contents 9 0 R"}, {"/Contents 9 0 R", page("7")}} {
		_, results := encodingRules(t, pdftest.Annotated("", pages, pdftest.Stream("", show), wrong, damaged, "9 0 R"))
		for _, r := range results[:2] {
			if r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Failed: 1}) || len(r.Findings) != 2 {
				t.Errorf("%s: %+v", pages, r)
			}
		}
	}
}

func TestEncodingFindings(t *testing.T) {
	page := func(content, fonts string) string {
		return "/Contents " + content + " /Resources << /Font << " + fonts + " >> >>"
	}
	font := func(name, encoding string) string {
		return "<< /Type /Font /Subtype /TrueType /BaseFont /" + name + " /FontDescriptor << /Flags 32 >> /Encoding " + encoding + " >>"
	}
	objects := []string{
		pdftest.Stream("", "BT /F 9 Tf 3 Tr (A) Tj ET"), pdftest.Stream("", show),
		font("ABCDEF+Sample", "<< /BaseEncoding /Own#20Encoding /Differences [65 /g1 /g2 /g1 /A /g#2F3 /g4 /g5 /g6 /g7 /g8 /g9 /g10 /g11 /"+strings.Repeat("g", 300)+"] >>"),
		font("Other", "/WinAnsiEncoding"),
	}
	_, results := encodingRules(t, pdftest.Annotated("", []string{page("7 0 R", "/F 9 0 R"), page("8 0 R", "/F 10 0 R"), page("7 0 R", "/F 9 0 R")}, objects...))
	base, names := results[0], results[1]
	if base.Counts != (rule.Counts{Passed: 1, Failed: 1}) || len(base.Findings) != 1 || len(names.Findings) != 1 {
		t.Fatalf("%+v\n%+v", base, names)
	}
	f := base.Findings[0]
	if l := f.Location; l.On != rule.OnFont || l.Page != 1 || l.Font != "ABCDEF+Sample" || l.Object != "9 0 R" || f.IDMayMove {
		t.Errorf("%+v", f)
	}
	if pages, _ := f.Facts["pages"].([]int); !slices.Equal(pages, []int{1, 3}) || f.Facts["page_count"] != 2 || f.Facts["only_invisible_text"] != true || f.Facts["encoding"] != "Own Encoding" {
		t.Errorf("%+v", f.Facts)
	}
	listed, _ := names.Findings[0].Facts["glyph_names"].([]string)
	if want := []string{"g1", "g2", "g#2F3", "g4", "g5", "g6", "g7", "g8", "g9", "g10"}; !slices.Equal(listed, want) || names.Findings[0].Facts["glyph_name_count"] != 12 {
		t.Errorf("%+v", names.Findings[0].Facts)
	}
	for _, f := range []rule.Finding{f, names.Findings[0]} {
		if strings.Contains(f.Message, "Own") || strings.Contains(f.Message, "g1") {
			t.Errorf("the message quotes the document: %s", f.Message)
		}
	}

	// The ID survives another export, with other objects and another tag of the subset.
	objects[2] = strings.Replace(objects[2], "ABCDEF", "GHIJKL", 1)
	_, again := encodingRules(t, pdftest.Annotated("", []string{page("5 0 R", "/F 7 0 R")}, objects...))
	if len(again[0].Findings) != 1 || again[0].Findings[0].ID != f.ID || again[0].Findings[0].Location.Object != "7 0 R" {
		t.Errorf("%+v", again[0])
	}

	// A page that shows the font is the better place.
	_, results = encodingRules(t, pdftest.Annotated("", []string{page("7 0 R", "/F 9 0 R"), page("8 0 R", "/F 9 0 R"), ""}, objects...))
	f = results[0].Findings[0]
	if pages, _ := f.Facts["pages"].([]int); f.Location.Page != 2 || !slices.Equal(pages, []int{1, 2}) || f.Facts["only_invisible_text"] != nil {
		t.Errorf("%+v", f)
	}
}

// The font of a whole document has a program, widths and a CMap for its characters. Those do
// not stand in for an Encoding that is missing, and do not excuse one that may not be there.
func TestEncodingOfADocument(t *testing.T) {
	for _, tt := range []struct {
		name     string
		flags    int
		encoding string
		want     [3]string
	}{
		{"non-symbolic without", 32, "", [3]string{noEncoding, idle, idle}},
		{"non-symbolic with", 32, "/Encoding /WinAnsiEncoding", [3]string{"pass", idle, idle}},
		{"symbolic without", 4, "", [3]string{idle, idle, "pass"}},
		{"symbolic with", 4, "/Encoding /Other", [3]string{idle, idle, present}},
	} {
		got, results := encodingRules(t, document(tt.flags, tt.encoding, pdftest.ASCIIToUnicode))
		if got != tt.want {
			t.Errorf("%s: %q", tt.name, got)
		}
		for _, r := range results {
			if len(r.Findings) > 0 && (r.Findings[0].Location.Page != 1 || r.Findings[0].Location.Font != "Quay") {
				t.Errorf("%s: %+v", tt.name, r.Findings[0].Location)
			}
		}
	}
}

// document has a paragraph in an embedded font with these flags and this CMap.
func document(flags int, encoding, toUnicode string) []byte {
	return pdftest.Document(
		[]pdftest.Page{{Resources: "/Font << /F 8 0 R >>", Content: "/P << /MCID 0 >> BDC BT /F 12 Tf 20 300 Td (Quay 7) Tj ET EMC\n"}},
		[]pdftest.Element{{Role: "Document", Kids: []pdftest.Element{{Role: "P", Content: []int{0}}}}},
		pdftest.EmbeddedFont(flags, 10, encoding+" /ToUnicode 9 0 R"), pdftest.Stream("", toUnicode), pdftest.FontProgram())
}
