package engine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// projectionPage has the content of a page and that of the form /X, which the content
// may paint.
type projectionPage struct{ content, form string }

const (
	paintForm   = "q /X Do Q"
	singleBytes = "begincmap 1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfrange <61> <7A> <0061> endbfrange endcmap"
	doubleBytes = "begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange 1 beginbfrange <0061> <0062> <0061> endbfrange endcmap"
)

// projectionFile is a file without tags. Its pages and forms share six fonts. Named, Mapped
// and Sound have a named encoding, Mapped also the map toUnicode and Sound one that is
// sound. Symbolic has nothing but the map toUnicode, so ISO 14289-1, 7.21.7, requires it.
// Wide and Embedded are composite fonts with a predefined CMap and the map toUnicode, and
// their CIDFonts have no CIDToGIDMap. Only Embedded has a font program, so only it needs
// one (7.21.3.2).
func projectionFile(catalog, toUnicode string, pages ...projectionPage) []byte {
	const (
		firstPage  = 13
		descriptor = " /FontDescriptor << /Type /FontDescriptor /FontName /Sample /Flags 32 >>"
		simple     = "<< /Type /Font /Subtype /TrueType /BaseFont /Sample /Encoding /WinAnsiEncoding /FirstChar 97 /LastChar 98 /Widths [500 500]" + descriptor
	)
	var kids, objects []string
	for i, page := range pages {
		n := firstPage + 3*i
		kids = append(kids, fmt.Sprintf("%d 0 R", n))
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents %d 0 R /Resources << /Font 3 0 R /XObject << /X %d 0 R >> >> >>", n+1, n+2),
			pdftest.Stream("", page.content),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font 3 0 R >>", page.form))
	}
	return pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids)),
		"<< /Named 4 0 R /Mapped 5 0 R /Sound 6 0 R /Wide 7 0 R /Symbolic 10 0 R /Embedded 11 0 R >>",
		simple + " >>",
		simple + " /ToUnicode 8 0 R >>",
		simple + " /ToUnicode 9 0 R >>",
		"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /ToUnicode 8 0 R /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>] >>",
		pdftest.Stream("", toUnicode),
		pdftest.Stream("", singleBytes),
		"<< /Type /Font /Subtype /TrueType /BaseFont /Sample /FirstChar 97 /LastChar 98 /Widths [500 500] /ToUnicode 8 0 R /FontDescriptor << /Type /FontDescriptor /FontName /Sample /Flags 4 >> >>",
		"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /ToUnicode 8 0 R /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor << /Type /FontDescriptor /FontName /Sample /Flags 4 /FontFile2 12 0 R >> >>] >>",
		pdftest.FontProgram(),
	}, objects...))
}

// showText shows the characters a and b in n strings.
func showText(font string, n int) string {
	text := "(ab)"
	if font == "/Wide" || font == "/Embedded" {
		text = "<00610062>"
	}
	return "BT " + font + " 12 Tf 10 100 Td " + strings.Repeat(text+" Tj ", n) + "ET "
}

func checkResults(t *testing.T, got, want map[string]rule.Result) {
	t.Helper()
	for id, w := range want {
		if g, ok := got[id]; !ok || g.Outcome != w.Outcome || g.Counts != w.Counts {
			t.Errorf("%s is %s %+v, want %s %+v", id, g.Outcome, g.Counts, w.Outcome, w.Counts)
		}
	}
}

// The first f ends the path, so a stroke right after it stands where no such operator is
// allowed (ISO 32000-1, 8.2, figure 9). What the page shows is not certain then. Rules
// about content do not judge the page, also when the mistake is in a form that it paints.
// The fonts and codes of its text are still read, also after the mistake, so rules about a
// font judge them, and say "not applicable" only when no text uses such a font.
func TestTextBesideMisplacedOperator(t *testing.T) {
	const (
		box       = "10 10 20 20 re f "
		misplaced = box + "s "
		sound     = box + "40 10 m 50 20 l s "
		noUnicode = `BT /Named 12 Tf (\001) Tj ET `
	)
	named := func(n int, paths string) projectionPage {
		return projectionPage{paintForm, showText("/Named", n) + paths}
	}
	idle := rule.Result{Outcome: rule.OutcomeNotApplicable}
	pass := func(n int) rule.Result { return rule.Result{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: n}} }
	fail := func(n int) rule.Result { return rule.Result{Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: n}} }
	// These rules compare a CIDFont with a CMap other than Identity, and no font here has one.
	collections := []string{"composite-font-ordering-matches", "composite-font-registry-matches", "composite-font-supplement-not-lower"}
	for _, tt := range []struct {
		name, catalog string
		pages         []projectionPage
		skipped       bool
		// The fonts of all pages, the language of their text, all content, the embedded
		// CIDFont and its CMap.
		unicode, language, content, cidToGID, cmap rule.Result
	}{
		// Each page has two paths beside its text. Native content-marking and
		// content-language rules both treat an empty-path stroke (re f s) as
		// painting nothing and continue scanning the rest of the page.
		{"sound", "", []projectionPage{named(2, sound), named(3, sound), named(4, sound)}, false, pass(1), fail(9), fail(15), idle, idle},
		{"first page", "", []projectionPage{named(2, misplaced), named(3, sound), named(4, sound)}, true, pass(1), fail(9), fail(14), idle, idle},
		{"page between", "", []projectionPage{named(2, sound), named(3, misplaced), named(4, sound)}, true, pass(1), fail(9), fail(14), idle, idle},
		{"last page", "", []projectionPage{named(2, sound), named(3, sound), named(4, misplaced)}, true, pass(1), fail(9), fail(14), idle, idle},
		{"two pages", "", []projectionPage{named(2, misplaced), named(3, sound), named(4, misplaced)}, true, pass(1), fail(9), fail(13), idle, idle},
		{"every page", "", []projectionPage{named(2, misplaced), named(3, misplaced)}, true, pass(1), fail(5), fail(7), idle, idle},
		{"on the page itself", "", []projectionPage{named(2, sound), {showText("/Named", 3) + misplaced, ""}}, true, pass(1), fail(5), fail(8), idle, idle},
		{"language, sound", "/Lang (en)", []projectionPage{named(2, sound), named(3, sound)}, false, pass(1), pass(5), fail(9), idle, idle},
		{"language", "/Lang (en)", []projectionPage{named(2, sound), named(3, misplaced)}, true, pass(1), pass(5), fail(8), idle, idle},
		{"composite font, sound", "", []projectionPage{named(2, sound), {paintForm, showText("/Wide", 3) + sound}}, false, pass(2), fail(5), fail(9), idle, pass(1)},
		{"composite font on a sound page", "", []projectionPage{{paintForm, showText("/Wide", 2)}, named(3, misplaced)}, true, pass(2), fail(5), fail(6), idle, pass(1)},
		{"composite font on the skipped page", "", []projectionPage{named(2, sound), {paintForm, showText("/Wide", 3) + misplaced}}, true, pass(2), fail(5), fail(8), idle, pass(1)},
		{"embedded font, sound", "", []projectionPage{named(2, sound), {paintForm, showText("/Embedded", 3) + sound}}, false, pass(2), fail(5), fail(9), fail(1), pass(1)},
		{"embedded font after the mistake", "", []projectionPage{named(2, sound), {misplaced + showText("/Embedded", 3), ""}}, true, pass(2), fail(5), fail(8), fail(1), pass(1)},
		{"embedded font after the mistake in a form", "", []projectionPage{named(2, sound), {paintForm, misplaced + showText("/Embedded", 3)}}, true, pass(2), fail(5), fail(8), fail(1), pass(1)},
		{"code without a character after the mistake", "", []projectionPage{named(2, sound), {misplaced + noUnicode, ""}}, true, fail(1), fail(3), fail(6), idle, idle},
		{"code without a character after the mistake in a form", "", []projectionPage{named(2, sound), {paintForm, misplaced + noUnicode}}, true, fail(1), fail(3), fail(6), idle, idle},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := runOn(t, projectionFile(tt.catalog, doubleBytes, tt.pages...))
			want := map[string]rule.Result{
				"document-marked-tagged":           fail(1),
				"text-maps-to-unicode":             tt.unicode,
				"text-runs-declare-their-language": tt.language,
				"content-tagged-or-artifact":       tt.content,
				"tagged-content-not-artifact":      idle,
				"no-reference-xobjects":            pass(len(tt.pages)),
				"cidtogidmap-entry-present":        tt.cidToGID,
				"cmap-predefined-or-embedded":      tt.cmap,
				// Nothing is embedded, so there is no other CMap and no second writing mode.
				"cmap-references-only-predefined-cmaps": idle,
				"cmap-writing-mode-consistent":          idle,
			}
			for _, id := range collections {
				want[id] = idle
			}
			// The order of path and painting operators is no part of what pdf-syntax checks.
			if syntax := got["pdf-syntax"].Outcome; syntax != rule.OutcomePass {
				t.Errorf("pdf-syntax is %s", syntax)
			}
			checkResults(t, got, want)
			if tt.cidToGID.Outcome == rule.OutcomeFail {
				checkFinding(t, got["cidtogidmap-entry-present"], "cidtogidmap-missing", "11 0 R", 2)
			}
			if tt.unicode.Outcome == rule.OutcomeFail {
				checkFinding(t, got["text-maps-to-unicode"], "code-without-unicode", "4 0 R", 2)
			}
			// Whether a font is embedded does not depend on the paths.
			var fonts []string
			for _, f := range got["fonts-embedded"].Findings {
				fonts = append(fonts, f.Code+" "+f.Location.Object)
			}
			wantFonts := []string{facts.WhyNoProgram + " 4 0 R"}
			if strings.HasPrefix(tt.name, "composite") {
				wantFonts = append(wantFonts, facts.WhyNoDescriptor+" 7 0 R")
			}
			slices.Sort(fonts)
			slices.Sort(wantFonts)
			if !slices.Equal(fonts, wantFonts) {
				t.Errorf("fonts-embedded gives %q, want %q", fonts, wantFonts)
			}
		})
	}
	// A syntax error is different: what follows it is not read, so there may be any font.
	t.Run("font behind a syntax error", func(t *testing.T) {
		got := runOn(t, projectionFile("", doubleBytes, named(2, sound), projectionPage{"] " + showText("/Embedded", 3), ""}))
		for _, id := range append(collections, "cidtogidmap-entry-present", "cmap-predefined-or-embedded", "text-maps-to-unicode") {
			passed := 0
			if id == "text-maps-to-unicode" {
				passed = 1
			}
			if r := got[id]; r.Outcome != rule.OutcomeUndecided || r.Counts != (rule.Counts{Passed: passed}) || len(r.Findings) != 1 || r.Findings[0].Code != facts.WhyContentInvalid || r.Findings[0].Location.Page != 2 {
				t.Errorf("%s is %s %+v %+v, want undecided for page 2", id, r.Outcome, r.Counts, r.Findings)
			}
		}
	})
}

func checkFinding(t *testing.T, r rule.Result, code, object string, page int) {
	t.Helper()
	if len(r.Findings) != 1 || r.Findings[0].Code != code || r.Findings[0].Location.Object != object || r.Findings[0].Location.Page != page {
		t.Errorf("%s gives %+v, want one %s for %s on page %d", r.RuleID, r.Findings, code, object, page)
	}
}

// The strict reader refuses a map with a definition that lacks the slash of its name. A
// simple font then has its map read once more, where a word without a meaning is
// skipped. The symbolic font needs the map (ISO 14289-1, 7.21.7), so only codes that it
// proves count, and only a map that was read in full shows that one is missing. A code of
// a simple font has one byte, so rows of two bytes do not have it, and a row of one byte
// outside every codespace range proves nothing. The other font needs no map: its encoding
// gives the characters when the map does not (7.2, ISO 32000-1, 9.10.2). The CMap rules
// are about composite fonts only.
func TestSecondReadOfRefusedMap(t *testing.T) {
	const (
		slash    = "/CIDSystemInfo <<"
		noSlash  = "CIDSystemInfo <<"
		oneByte  = "<00> <FF>"
		twoByte  = "<0000> <FFFF>"
		both     = "2 beginbfchar <61> <0061> <62> <0062> endbfchar"
		other    = "2 beginbfchar <61> <0061> <63> <0063> endbfchar"
		short    = "3 beginbfchar <61> <0061> <62> <0062> endbfchar"
		wide     = "2 beginbfchar <0061> <0061> <0062> <0062> endbfchar"
		refused  = "cmap_operator_unsupported"
		sound    = 2 // strings in another font
		repeated = 3
	)
	body := func(info, space, rows string) string {
		return "/CIDInit /ProcSet findresource begin 12 dict begin begincmap " + info + " /Registry (Sample) /Ordering (Sample) /Supplement 0 >> def " +
			"/CMapName /Sample def /CMapType 2 def 1 begincodespacerange " + space + " endcodespacerange " + rows +
			" endcmap CMapName currentdict /CMap defineresource pop end end"
	}
	for _, tt := range []struct {
		name, toUnicode, state, problem string
		// What the symbolic font gets, and the reason when that is not a pass.
		outcome rule.Outcome
		code    string
	}{
		{"sound map", body(slash, oneByte, both), "parsed", "", rule.OutcomePass, ""},
		{"no slash", body(noSlash, oneByte, both), "refused", refused, rule.OutcomePass, ""},
		{"no slash and a code missing", body(noSlash, oneByte, other), "refused", refused, rule.OutcomeFail, "code-not-in-unicode-map"},
		{"no slash and a row missing", body(noSlash, oneByte, short), "refused", refused, rule.OutcomeUndecided, facts.WhyUnreadable},
		{"no slash and another map", body(noSlash, oneByte, "/Other usecmap "+both), "refused", refused, rule.OutcomeUndecided, facts.WhyMapPart},
		{"no slash and a procedure", body(noSlash, oneByte, "{ } "+both), "refused", refused, rule.OutcomeUndecided, facts.WhyUnreadable},
		{"no slash and no end", strings.Replace(body(noSlash, oneByte, both), "endcmap", "", 1), "refused", refused, rule.OutcomeUndecided, facts.WhyUnreadable},
		{"no slash and rows of two bytes", body(noSlash, twoByte, wide), "refused", refused, rule.OutcomeFail, "code-not-in-unicode-map"},
		{"no slash and ranges of two bytes", body(noSlash, twoByte, both), "refused", refused, rule.OutcomePass, ""},
		{"no slash and code outside 1-byte range", body(noSlash, "<00> <60>", both), "refused", refused, rule.OutcomeUndecided, facts.WhyOutsideSpace},
	} {
		for _, font := range []struct {
			name, object string
			symbolic     bool
		}{
			{"/Symbolic", "10 0 R", true},
			{"/Mapped", "5 0 R", false},
		} {
			t.Run(tt.name+font.name, func(t *testing.T) {
				data := projectionFile("", tt.toUnicode, projectionPage{showText(font.name, repeated) + showText("/Sound", sound), ""})
				checkFirstRead(t, data, tt.state, tt.problem)
				unicode := rule.Result{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 2}}
				nonSymbolic, isSymbolic := unicode, rule.Result{Outcome: rule.OutcomeNotApplicable}
				if font.symbolic {
					nonSymbolic.Counts.Passed, isSymbolic = 1, rule.Result{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}}
					switch tt.outcome {
					case rule.OutcomeFail:
						unicode = rule.Result{Outcome: tt.outcome, Counts: rule.Counts{Passed: 1, Failed: 1}}
					case rule.OutcomeUndecided:
						unicode = rule.Result{Outcome: tt.outcome, Counts: rule.Counts{Passed: 1}}
					}
				}
				got := runOn(t, data)
				checkResults(t, got, map[string]rule.Result{
					"text-maps-to-unicode": unicode,
					// The map changes nothing else.
					"text-runs-declare-their-language":             {Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: repeated + sound}},
					"content-tagged-or-artifact":                   {Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: repeated + sound}},
					"non-symbolic-truetype-font-declares-encoding": nonSymbolic,
					"symbolic-truetype-font-declares-no-encoding":  isSymbolic,
					"fonts-embedded":                               {Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: 2}},
					"cmap-predefined-or-embedded":                  {Outcome: rule.OutcomeNotApplicable},
					"cmap-references-only-predefined-cmaps":        {Outcome: rule.OutcomeNotApplicable},
					"composite-font-ordering-matches":              {Outcome: rule.OutcomeNotApplicable},
				})
				if unicode.Outcome != rule.OutcomePass {
					checkFinding(t, got["text-maps-to-unicode"], tt.code, font.object, 1)
				}
				var missing []string
				for _, f := range got["fonts-embedded"].Findings {
					missing = append(missing, f.Location.Object)
				}
				if want := []string{font.object, "6 0 R"}; !slices.Equal(missing, want) {
					t.Errorf("fonts without a program are %q, want %q", missing, want)
				}
			})
		}
	}
}

// checkFirstRead looks at what the strict reader says about the map in object 8, for both
// simple fonts that have it.
func checkFirstRead(t *testing.T, data []byte, state, problem string) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	content, err := doc.PDF.ContentSyntaxOperatorState(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fonts := 0
	for _, r := range content.Fonts.Resources {
		refs := r.ToUnicode.Slot.References
		if len(refs) != 1 || refs[0].Ref.Object != 8 || string(r.Fields["Subtype"].Value.Name) != "TrueType" {
			continue
		}
		fonts++
		if first := r.ToUnicode; first.State != state || strings.Join(first.Diagnostics, " ") != problem {
			t.Errorf("the first read gives %s %q, want %s %q", first.State, first.Diagnostics, state, problem)
		}
	}
	if fonts != 2 {
		t.Errorf("%d fonts with the map, want 2", fonts)
	}
}

// Text that moves many characters apart has far more operands than operators. The limit
// of a content read must not count the operands, or the rules lose the text of the last
// pages. A form matters because the order of its operators has to be known, so a read
// without that order is no replacement. A number of texts or fonts can be right although
// the end is lost, so a last text with a code that has no character (ISO 14289-1, 7.2)
// must fail.
func TestTextWithManyOperandsCountsCompletely(t *testing.T) {
	const arrays, inArray = 1_500, 2
	show := func(font, text, last string) string {
		return "BT " + font + " 12 Tf " + strings.Repeat("["+text+strings.Repeat(" -1 0", 12)+" "+text+"] TJ ", arrays) + last + "ET"
	}
	file := func(form bool, last string) []byte {
		pages := []projectionPage{{show("/Named", "(ab)", ""), ""}, {show("/Sound", "(ab)", ""), ""}, {show("/Embedded", "<00610062>", last), ""}}
		if form {
			pages[2] = projectionPage{paintForm, pages[2].content}
		}
		return projectionFile("", doubleBytes, pages...)
	}
	for _, tt := range []struct {
		name string
		form bool
		last string
		late int // texts in last, which all lack a character
	}{
		{"pages", false, "", 0},
		{"pages and a form", true, "", 0},
		{"code without a character at the end", false, `/Named 12 Tf (\001) Tj `, 1},
		{"code without a character at the end of a form", true, `/Named 12 Tf (\001) Tj `, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := file(tt.form, tt.last)
			doc, err := facts.Open(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			full, err := doc.PDF.ContentSyntaxWithTrace(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(full.Diagnostics, func(d pdf.ContentDiagnostic) bool { return d.Code == "content_work_limit" }) {
				t.Fatalf("a read that keeps the operands reaches no limit, so this file shows nothing: %+v", full.Diagnostics)
			}
			const texts = 3 * arrays * inArray
			const textOps = 3 * arrays
			got := runOn(t, data)
			checkResults(t, got, map[string]rule.Result{
				"text-runs-declare-their-language": {Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: texts + tt.late}},
				"content-tagged-or-artifact":       {Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: textOps + tt.late}},
				"cidtogidmap-entry-present":        {Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: 1}},
				"cmap-predefined-or-embedded":      {Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}},
			})
			if syntax := got["pdf-syntax"]; syntax.Outcome != rule.OutcomePass {
				t.Errorf("pdf-syntax is %s", syntax.Outcome)
			}
			// One answer for each of the three fonts.
			unicode := rule.Result{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 3}}
			if tt.late > 0 {
				unicode = rule.Result{Outcome: rule.OutcomeFail, Counts: rule.Counts{Passed: 2, Failed: 1}}
			}
			checkResults(t, got, map[string]rule.Result{"text-maps-to-unicode": unicode})
			if tt.late > 0 {
				r := got["text-maps-to-unicode"]
				checkFinding(t, r, "code-without-unicode", "4 0 R", 3)
				if len(r.Findings) == 1 && !reflect.DeepEqual(r.Findings[0].Facts["codes"], []string{"0x01"}) {
					t.Errorf("codes are %v", r.Findings[0].Facts["codes"])
				}
			}
		})
	}
}
