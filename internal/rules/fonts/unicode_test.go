package fonts

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func unicodeRule(t *testing.T, data []byte) (string, rule.Result) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Unicode(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(r.Outcome)
	for i := range r.Findings {
		got += " " + r.Findings[i].Code
		r.Findings[i].RuleID = r.RuleID
	}
	if err := r.Complete(t.Context()); err != nil {
		t.Errorf("%s: %v", got, err)
	}
	return got, r
}

const (
	noMap        = "fail unicode-map-missing"
	badMap       = "fail unicode-map-invalid"
	notInMap     = "fail code-not-in-unicode-map"
	noUnicode    = "fail code-without-unicode"
	partOfMap    = "undecided " + facts.WhyMapPart
	rowOutside   = "undecided " + facts.WhyOutsideSpace
	unseparated  = "undecided " + facts.WhyCodesUnread
	builtIn      = "undecided " + facts.WhyBuiltIn
	noCollection = "undecided collection-map-not-available"
	type1        = "/Subtype /Type1 /BaseFont /Sample"
	winAnsi      = " /Encoding /WinAnsiEncoding"
)

// mapsAB maps the one-byte codes A and B of a simple font, and mapsWideAB the same codes of
// two bytes.
const (
	mapsAB     = "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfrange <41> <42> <0041> endbfrange "
	mapsWideAB = "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfrange <0041> <0042> <0041> endbfrange "
)

func cidFont(entries, collection string) string {
	return "/Subtype /Type0 /BaseFont /Sample /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample " + collection + " >>] " + entries
}

func systemInfo(registry, ordering string) string {
	return info("("+registry+")", "("+ordering+")", "0")
}

func text(codes string) string { return "BT /F 9 Tf " + codes + " Tj ET" }

// Object 9 maps A and B. 10 does the same and then has something that is not understood, 11
// is no CMap that can be decoded, 12 a reference to itself, and 13 a CMap for the two-byte
// codes up to 0x7fff. 14 and 15 are 9 and 10 for two-byte codes.
func withMaps(content, font, descriptor string) []byte {
	return onePage(content, font, descriptor, resources, pdftest.Stream("", mapsAB+"endcmap"), pdftest.Stream("", mapsAB+"/Other usecmap endcmap"),
		pdftest.Stream("/Filter /FlateDecode", "damaged"), "12 0 R", pdftest.Stream("", "begincmap 1 begincodespacerange <0000> <7fff> endcodespacerange endcmap"),
		pdftest.Stream("", mapsWideAB+"endcmap"), pdftest.Stream("", mapsWideAB+"/Other usecmap endcmap"))
}

func TestUnicodeOfSimpleFonts(t *testing.T) {
	const described, symbolic, nonSymbolic = " /FontDescriptor 7 0 R", "/Flags 4", "/Flags 32"
	differences := func(base, names string) string {
		return " /Encoding << " + base + " /Differences [65 " + names + "] >>"
	}
	const base = "/BaseEncoding /WinAnsiEncoding"
	for _, tt := range []struct{ name, codes, font, descriptor, want string }{
		{"WinAnsiEncoding", "(A)", type1 + winAnsi, "", "pass"},
		{"MacRomanEncoding", "(A)", type1 + " /Encoding /MacRomanEncoding", "", "pass"},
		{"MacExpertEncoding", "(0)", type1 + " /Encoding /MacExpertEncoding", "", "pass"},
		{"code without a character", "<0d>", type1 + winAnsi, "", noUnicode},
		{"code without a character in the map", "<0d>", type1 + winAnsi + " /ToUnicode 9 0 R", "", noUnicode},
		{"unused code of WinAnsiEncoding", "<81>", type1 + winAnsi, "", "pass"},
		{"unused code of MacRomanEncoding", "<ad>", type1 + " /Encoding /MacRomanEncoding", "", noUnicode},
		{"code of MacExpertEncoding", "(A)", type1 + " /Encoding /MacExpertEncoding", "", noUnicode},
		{"as the base", "(AB)", type1 + differences(base, "/Aacute"), "", "pass"},
		{"another name for a code that is not used", "(B)", type1 + differences(base, "/g12"), "", "pass"},
		{"another name", "(A)", type1 + differences(base, "/g12"), "", noUnicode},
		{"another name in the map", "(A)", type1 + differences(base, "/g12") + " /ToUnicode 9 0 R", "", "pass"},
		{"another name in a map with a part", "(C)", type1 + differences(base, "/A /B /g12") + " /ToUnicode 9 0 R", "", noUnicode},

		{"listed names", "(AB)", type1 + differences("", "/A /alpha"), "", "pass"},
		{"names of the Symbol font", "(AB)", type1 + differences("", "/Upsilon1 /registerserif"), symbolic, "pass"},
		{"a name that is not listed", "(AB)", type1 + differences("", "/A /g12"), "", noMap},
		{"uni names", "(A)", type1 + differences("", "/uni0041"), "", noMap},
		{"names and a code without one", "(AC)", type1 + differences("", "/A") + described, symbolic, builtIn},
		{"names, but a failure too", "(AC)", type1 + differences("", "/g12") + described, symbolic, noMap},
		{"standard font", "(A)", "/Subtype /Type1 /BaseFont /Helvetica", "", "undecided " + facts.WhyMethod},
		{"standard font with a map", "(A)", "/Subtype /Type1 /BaseFont /Helvetica /ToUnicode 9 0 R", "", "pass"},
		{"standard font without a character", "<0d>", "/Subtype /Type1 /BaseFont /Helvetica", "", noMap},
		{"another font without anything", "(A)", type1, "", builtIn},
		{"another font with a map", "(A)", type1 + " /ToUnicode 9 0 R", "", "pass"},
		{"built-in names and a map without the code", "(C)", type1 + " /ToUnicode 9 0 R", "", builtIn},
		{"unknown encoding", "(A)", type1 + " /Encoding /Other", "", "undecided " + facts.WhyUnknownEncoding},
		{"unreadable encoding", "(A)", type1 + " /Encoding 12 0 R", "", unreadable},
		{"unreadable encoding with a map", "(A)", type1 + " /Encoding 12 0 R /ToUnicode 9 0 R", "", "pass"},
		{"unreadable name", "(AB)", type1 + differences(base, "/A 12 0 R"), "", unreadable},
		{"Type 3", "(A)", "/Subtype /Type3 /CharProcs << >>" + differences("", "/A"), "", "pass"},
		{"Type 3 with other names", "(A)", "/Subtype /Type3 /CharProcs << >>" + differences("", "/g1"), "", noMap},

		{"non-symbolic TrueType", "(A)", trueType + winAnsi + described, nonSymbolic, "pass"},
		{"non-symbolic TrueType with another name", "(A)", trueType + differences(base, "/g12") + described, nonSymbolic, noUnicode},
		{"symbolic TrueType", "(A)", trueType + described, symbolic, noMap},
		{"symbolic TrueType with a map", "(A)", trueType + described + " /ToUnicode 9 0 R", symbolic, "pass"},
		{"symbolic TrueType with a map without the code", "(AC)", trueType + described + " /ToUnicode 9 0 R", symbolic, notInMap},
		{"symbolic TrueType with WinAnsiEncoding", "(A)", trueType + winAnsi + described, symbolic, "pass"},
		{"TrueType of an unknown kind", "(A)", trueType + described, "", "undecided " + facts.WhyNoFlags},
	} {
		if got, _ := unicodeRule(t, withMaps(text(tt.codes), tt.font, tt.descriptor)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Object 9 of withMaps maps A and B. ISO 14289-1, 7.21.7, looks at the names of the glyphs that
// text uses, and any name in the Adobe Glyph List will do. ISO 32000-1, 9.10.2, looks at the
// whole Differences array, and only at the names of two sets.
func TestUnicodeMethodOfGlyphNames(t *testing.T) {
	const (
		unclear = "undecided " + facts.WhyMethod
		winBase = "/BaseEncoding /WinAnsiEncoding"
		span    = "/Span << /ActualText (x) >> BDC "
		toMap   = " /ToUnicode 9 0 R"
	)
	named := func(subtype, base, names string) string {
		return "/Subtype /" + subtype + " /BaseFont /Sample /Encoding << " + base + " /Differences [" + names + "] >>"
	}
	for _, tt := range []struct{ name, content, font, descriptor, want string }{
		{"Latin", text("(A)"), named("Type1", "", "65 /A"), "", "pass"},
		{"Latin and Symbol", text("(ABC)"), named("Type1", "", "65 /Euro /Upsilon1 /zcaron"), "", "pass"},
		{"only a name that neither has", text("(A)"), named("Type1", "", "65 /Acyrillic"), "", unclear},
		{"such a name for another code", text("(A)"), named("Type1", "", "65 /A /Acyrillic"), "", unclear},
		{"name in no list for another code", text("(A)"), named("Type1", "", "65 /A /g12"), "", unclear},
		{"such a name before it", text("(A)"), named("Type1", "", "1 /g12 65 /A"), "", unclear},
		{".notdef for another code", text("(A)"), named("Type1", "", "65 /A /.notdef"), "", unclear},
		{"name of the expert set", text("(A)"), named("Type1", "", "65 /Asmall"), "", unclear},
		{"name in no list", text("(B)"), named("Type1", "", "65 /A /g12"), "", noMap},
		{"both", text("(AB)"), named("Type1", "", "65 /Acyrillic /g12"), "", noMap},
		{"Type 3", text("(A)"), named("Type3", "/CharProcs << >>", "65 /A /Acyrillic"), "", unclear},
		{"multiple master", text("(A)"), named("MMType1", "", "65 /A /Acyrillic"), "", unclear},

		{"code of StandardEncoding", text("(B)"), named("Type1", "", "65 /A") + " /FontDescriptor 7 0 R", "/Flags 32", "pass"},
		{"code of StandardEncoding beside such a name", text("(B)"), named("Type1", "", "65 /Acyrillic") + " /FontDescriptor 7 0 R", "/Flags 32", unclear},
		{"empty array", text("(B)"), named("Type1", "", "") + " /FontDescriptor 7 0 R", "/Flags 32", unclear},
		{"StandardEncoding by name", text("(B)"), type1 + " /Encoding /StandardEncoding", "", unclear},

		// A predefined encoding is a way of its own, also for the names that Differences puts in.
		{"predefined encoding beside such a name", text("(B)"), named("Type1", winBase, "65 /Acyrillic"), "", "pass"},
		{"predefined encoding beside a name in no list", text("(B)"), named("Type1", winBase, "65 /g12"), "", "pass"},
		{"changed code", text("(A)"), named("Type1", winBase, "65 /Aacute"), "", "pass"},
		{"changed code with such a name", text("(A)"), named("Type1", winBase, "65 /Acyrillic"), "", "pass"},
		{"changed code beside such a name", text("(A)"), named("Type1", winBase, "65 /A /Acyrillic"), "", "pass"},
		{"changed code of MacRomanEncoding", text("(A)"), named("Type1", "/BaseEncoding /MacRomanEncoding", "65 /Acyrillic"), "", "pass"},
		{"changed code of MacExpertEncoding", text("(A)"), named("Type1", "/BaseEncoding /MacExpertEncoding", "65 /Acyrillic"), "", "pass"},
		{"changed code of StandardEncoding", text("(A)"), named("Type1", "/BaseEncoding /StandardEncoding", "65 /Acyrillic"), "", unclear},
		{"changed code with a name that is not there", text("(A)"), named("Type1", winBase, "65 99 0 R"), "", "undecided " + facts.WhyUnknownEncoding},
		{"changed code with two names", text("(A)"), named("Type1", winBase, "65 /Acyrillic 65 /B"), "", "undecided " + facts.WhyConflict},
		{"changed code with a name in no list", text("(A)"), named("Type1", winBase, "65 /g12"), "", noUnicode},
		{"TrueType, changed code with such a name", text("(A)"), named("TrueType", winBase, "65 /Acyrillic") + " /FontDescriptor 7 0 R", "/Flags 32", "pass"},
		{"TrueType without a base", text("(B)"), named("TrueType", "", "65 /A") + " /FontDescriptor 7 0 R", "/Flags 32", "pass"},
		{"TrueType without a base beside such a name", text("(B)"), named("TrueType", "", "65 /Acyrillic") + " /FontDescriptor 7 0 R", "/Flags 32", unclear},

		{"map", text("(A)"), named("Type1", "", "65 /Acyrillic") + toMap, "", "pass"},
		{"map without the code", text("(AC)"), named("Type1", "", "65 /Acyrillic /g12 /Acyrillic") + toMap, "", unclear},
		{"map without the code, Latin name", text("(AC)"), named("Type1", "", "65 /A /B /C") + toMap, "", "pass"},
		{"replaced", span + text("(A)") + " EMC", named("Type1", "", "65 /Acyrillic"), "", "pass"},
		{"replaced once", span + text("(A)") + " EMC " + text("(A)"), named("Type1", "", "65 /Acyrillic"), "", unclear},
		{"replaced name in no list", span + text("(B)") + " EMC " + text("(A)"), named("Type1", winBase, "65 /A /g12"), "", "undecided predefined-encoding-changed"},
		{"replaced, but the font needs a map", span + text("(B)") + " EMC", named("Type1", "", "65 /A /g12"), "", noMap},

		{"unclear and a code without a character", text("(AB)"), named("TrueType", "", "65 /Acyrillic /g12") + " /FontDescriptor 7 0 R", "/Flags 32", noUnicode},
		{"unclear and a control code", text("<410d>"), named("TrueType", "", "65 /Acyrillic") + " /FontDescriptor 7 0 R", "/Flags 32", noUnicode},
	} {
		got, r := unicodeRule(t, withMaps(tt.content, tt.font, tt.descriptor))
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
			continue
		}
		if got == unclear && r.Findings[0].Facts["code_count"] != 1 {
			t.Errorf("%s: %+v", tt.name, r.Findings[0].Facts)
		}
		if strings.HasPrefix(tt.name, "unclear and") && (r.Counts.Failed != 1 || r.Findings[0].Facts["code_count"] != 1) {
			t.Errorf("%s: only the certain code belongs to the failure: %+v", tt.name, r.Findings[0].Facts)
		}
	}
}

// A font whose method is unclear hides no failure of another one.
func TestUnicodeUnclearMethodBesideAFailure(t *testing.T) {
	const unclear, broken = "<< /Type /Font " + type1 + " /Encoding << /Differences [65 /A /Acyrillic] >> >>", "<< /Type /Font " + type1 + " /Encoding << /Differences [65 /g12] >> >>"
	for _, fonts := range [][2]string{{unclear, broken}, {broken, unclear}} {
		data := pdftest.Annotated("", []string{"/Contents 5 0 R /Resources << /Font << /F 6 0 R /G 7 0 R >> >>"}, pdftest.Stream("", show+" BT /G 9 Tf (A) Tj ET"), fonts[0], fonts[1])
		if got, r := unicodeRule(t, data); r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Failed: 1}) || len(r.Findings) != 2 || !strings.Contains(got, facts.WhyMethod) {
			t.Errorf("%s %+v", got, r.Counts)
		}
	}
}

func TestUnicodeOfCompositeFonts(t *testing.T) {
	const identity = "/Encoding /Identity-H "
	other, japan := systemInfo("Adobe", "Identity"), systemInfo("Adobe", "Japan1")
	for _, tt := range []struct{ name, codes, font, want string }{
		{"no map", "<0041>", cidFont(identity, other), noMap},
		{"null", "<0041>", cidFont(identity+"/ToUnicode null", other), noMap},
		{"no map and no collection", "<0041>", cidFont(identity, ""), noMap},
		{"no map and unread text", "<41>", cidFont("/Encoding /GB-EUC-H", other), noMap},
		{"name", "<0041>", cidFont(identity+"/ToUnicode /Identity-H", other), badMap},
		{"dictionary", "<0041>", cidFont(identity+"/ToUnicode << >>", other), badMap},
		{"map", "<00410042>", cidFont(identity+"/ToUnicode 14 0 R", other), "pass"},
		{"code that is not in the map", "<004100430042>", cidFont(identity+"/ToUnicode 14 0 R", other), notInMap},
		{"code that is not in the map, embedded CMap", "<00410043>", cidFont("/Encoding 13 0 R /ToUnicode 14 0 R", other), notInMap},
		{"code that is not in the map and unread text", "<0043ffff>", cidFont("/Encoding 13 0 R /ToUnicode 14 0 R", other), notInMap},
		{"unread text", "<0041ffff>", cidFont("/Encoding 13 0 R /ToUnicode 14 0 R", other), unseparated},
		{"CMap that is not in the file", "<0041>", cidFont("/Encoding /GB-EUC-H /ToUnicode 14 0 R", other), unseparated},
		{"part of a map", "<0041>", cidFont(identity+"/ToUnicode 15 0 R", other), "pass"},
		{"code that is not in the part", "<00410043>", cidFont(identity+"/ToUnicode 15 0 R", other), partOfMap},
		{"unreadable map", "<0041>", cidFont(identity+"/ToUnicode 11 0 R", other), unreadable},
		{"unreadable entry", "<0041>", cidFont(identity+"/ToUnicode 12 0 R", other), unreadable},

		{"collection", "<0041>", cidFont(identity, japan), noCollection},
		{"collection with unread text", "<41>", cidFont("/Encoding /90ms-RKSJ-H", japan), noCollection},
		{"collection with a map", "<0041>", cidFont(identity+"/ToUnicode 14 0 R", japan), "pass"},
		{"collection and a code that is not in the map", "<0043>", cidFont(identity+"/ToUnicode 14 0 R", japan), noCollection},
		{"unknown registry", "<0041>", cidFont(identity, systemInfo("Other", "Japan1")), noMap},
		{"unknown ordering", "<0041>", cidFont(identity, systemInfo("Adobe", "Japan2")), noMap},
		{"unreadable collection", "<0041>", cidFont(identity, "/CIDSystemInfo 12 0 R"), unreadable},
		{"unreadable collection with a map", "<0041>", cidFont(identity+"/ToUnicode 14 0 R", "/CIDSystemInfo 12 0 R"), "pass"},
	} {
		if got, _ := unicodeRule(t, withMaps(text(tt.codes), tt.font, "")); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// The font needs no ToUnicode CMap, but its code 13 has no character. So only an ActualText
// saves it. Object 6 is the font, 7 a form that shows the code, and 9 the element of the page.
func TestUnicodeOfReplacedText(t *testing.T) {
	const code, tail = "BT /F 9 Tf <0d> Tj ET", " /P 3 0 R /Pg 4 0 R /K 0"
	const page = "/Resources << /Font << /F 6 0 R >> /XObject << /X 7 0 R >> /Properties << /A << /ActualText (x) >> /B 99 0 R /C 8 0 R >> >> "
	in := func(tag, properties string) string {
		return "/" + tag + " << " + properties + " >> BDC " + code + " EMC"
	}
	for _, tt := range []struct{ name, content, form, element, want string }{
		{"none", code, "", "", noUnicode},
		{"artifact", in("Artifact", "/Type /Pagination"), "", "", noUnicode},
		{"invisible", "BT 3 Tr /F 9 Tf <0d> Tj ET", "", "", noUnicode},
		{"Span", in("Span", "/ActualText (x)"), "", "", "pass"},
		{"Span in the resources", "/Span /A BDC " + code + " EMC", "", "", "pass"},
		{"Span in the resources without it", "/Span /B BDC " + code + " EMC", "", "", noUnicode},
		{"Span that cannot be read", "/Span /C BDC " + code + " EMC", "", "", "undecided " + facts.WhyReplacement},
		{"empty", in("Span", "/ActualText ()"), "", "", "undecided " + facts.WhyReplacement},
		{"soft hyphen", in("Span", "/ActualText <FEFF00AD>"), "", "", "pass"},
		{"space", in("Span", "/ActualText ( )"), "", "", "pass"},
		{"damaged", in("Span", "/ActualText <FEFFD800>"), "", "", "undecided " + facts.WhyReplacement},
		{"Alt", in("Span", "/Alt (x)"), "", "", noUnicode},
		{"E", in("Span", "/E (x)"), "", "", noUnicode},
		{"null", in("Span", "/ActualText null"), "", "", noUnicode},
		{"other tag", in("P", "/ActualText (x)"), "", "", noUnicode},
		{"around another sequence", "/Span << /ActualText (x) >> BDC /P BMC " + code + " EMC EMC", "", "", "pass"},
		{"after it", in("Span", "/ActualText (x)") + " " + code, "", "", noUnicode},
		{"before it", code + " " + in("Span", "/ActualText (x)"), "", "", noUnicode},
		{"not closed", "/Span << /ActualText (x) >> BDC " + code, "", "", "undecided " + facts.WhyReplacement},
		{"around a form", "/Span << /ActualText (x) >> BDC /X Do EMC", code, "", "pass"},
		{"around a form and without it", "/Span << /ActualText (x) >> BDC /X Do EMC /X Do", code, "", noUnicode},
		{"in a form", "/X Do", in("Span", "/ActualText (x)"), "", "pass"},
		{"form without it", "/X Do", code, "", noUnicode},
		{"element", in("P", "/MCID 0"), "", "/S /P /ActualText (x)" + tail, "pass"},
		{"element with empty text", in("P", "/MCID 0"), "", "/S /P /ActualText ()" + tail, "undecided " + facts.WhyReplacement},
		{"element with a soft hyphen", in("P", "/MCID 0"), "", "/S /P /ActualText <FEFF00AD>" + tail, "pass"},
		{"element for other content", in("P", "/MCID 1"), "", "/S /P /ActualText (x)" + tail, noUnicode},
		{"element and other content", in("P", "/MCID 0") + " " + code, "", "/S /P /ActualText (x)" + tail, noUnicode},
		{"element with an Alt", in("Figure", "/MCID 0"), "", "/S /Figure /Alt (x)" + tail, noUnicode},
		{"element with an unreadable text", in("P", "/MCID 0"), "", "/S /P /ActualText 8 0 R" + tail, "undecided " + facts.WhyReplacement},
		{"element that cannot be read", in("P", "/MCID 0"), "", "/K 8 0 R", "undecided " + facts.WhyReplacement},
		{"element that cannot be read, content without a number", code, "", "/K 8 0 R", noUnicode},
		{"element above", in("P", "/MCID 0"), "", "/S /Sect /ActualText (x) /P 3 0 R /K << /S /P /P 9 0 R /Pg 4 0 R /K 0 >>", "pass"},
		{"element of a form", "/X Do", in("P", "/MCID 0"), "/S /P /ActualText (x) /P 3 0 R /K << /Type /MCR /Pg 4 0 R /Stm 7 0 R /MCID 0 >>", "pass"},
		{"element with an OBJR of a form", "/X Do", code, "/S /P /ActualText (x) /P 3 0 R /K << /Type /OBJR /Pg 4 0 R /Obj 7 0 R >>", "pass"},
	} {
		root := ""
		if tt.element == "/K 8 0 R" {
			root = "/K 8 0 R"
		} else if tt.element != "" {
			root = "/K 9 0 R"
		}
		data := pdftest.Annotated(root, []string{"/Contents 5 0 R " + page}, pdftest.Stream("", tt.content), "<< /Type /Font "+type1+winAnsi+" >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /Font << /F 6 0 R >> >>", tt.form), "8 0 R", "<< /Type /StructElem "+tt.element+" >>")
		if got, _ := unicodeRule(t, data); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// 7.21.7 has no exception for replaced text.
	if got, _ := unicodeRule(t, withMaps("/Span << /ActualText (x) >> BDC "+text("<0043>")+" EMC", cidFont("/Encoding /Identity-H", ""), "")); got != noMap {
		t.Errorf("font dictionary: %q", got)
	}
}

func TestUnicodeByUse(t *testing.T) {
	const page = "/Resources << /Font << /F 6 0 R /G 6 0 R >> /Pattern << /P 9 0 R >> >>"
	const symbolicFont = trueType + " /FontDescriptor 7 0 R"
	appearance := "/Annots [<< /Type /Annot /Subtype /Widget /Rect [0 0 9 9] /AP << /N 9 0 R >> >>]"
	for _, tt := range []struct{ name, content, page, stream, want string }{
		{"not used", "", page, "", idle},
		{"selected", "BT /F 9 Tf ET", page, "", idle},
		{"no characters", text("()"), page, "", idle},
		{"used", text("(A)"), page, "", noMap},
		{"invisible", "3 Tr " + text("(A)"), page, "", noMap},
		{"two names", text("(A)") + " BT /G 9 Tf (A) Tj ET", page, "", noMap},
		{"annotation", "", appearance, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+resources, text("(A)")), noMap},
		{"pattern that may not be painted", "", page, pdftest.Stream("/PatternType 1 "+resources, text("(A)")), useUnknown},
		{"pattern and text", text("(A)"), page, pdftest.Stream("/PatternType 1 "+resources, text("(A)")), noMap},
	} {
		if tt.stream == "" {
			tt.stream = "null"
		}
		if got, _ := unicodeRule(t, onePage(tt.content, symbolicFont, "/Flags 4", tt.page, tt.stream)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// A code that only the pattern has proves nothing, and one of the page does.
	pattern := pdftest.Stream("/PatternType 1 "+resources, text("(C)"))
	for content, want := range map[string]string{text("(A)"): useUnknown, text("(D)"): notInMap} {
		if got, _ := unicodeRule(t, onePage(content, symbolicFont+" /ToUnicode 10 0 R", "/Flags 4", page, pattern, pdftest.Stream("", mapsAB+"endcmap"))); got != want {
			t.Errorf("%s: got %q, want %q", content, got, want)
		}
	}
}

// What is not known about one font, text or page hides no failure of another.
func TestUnicodeFailureStands(t *testing.T) {
	const missing, damaged = "<< /Type /Font " + trueType + " /FontDescriptor << /Flags 4 >> >>", "<< /Type /Font " + type1 + " /Encoding 11 0 R >>"
	page := func(content, font string) string {
		return "/Contents " + content + " 0 R /Resources << /Font << /F " + font + " 0 R >> >>"
	}
	objects := []string{pdftest.Stream("", show), missing, damaged, pdftest.Stream("", "foo"), pdftest.Stream("", "endstream"), "11 0 R", pdftest.Stream("/Filter /FlateDecode", "foo")}
	for _, pages := range [][]string{
		{page("6", "7"), page("6", "8")}, {page("6", "8"), page("6", "7")},
		{page("12", "7"), page("6", "7")}, {page("6", "7"), page("12", "7")},
		{"/Contents 11 0 R", page("6", "7")}, {page("6", "7"), "/Contents 11 0 R"},
	} {
		got, result := unicodeRule(t, pdftest.Annotated("", pages, objects...))
		if result.Outcome != rule.OutcomeFail || result.Counts != (rule.Counts{Failed: 1}) || len(result.Findings) != 2 || !strings.Contains(got, "unicode-map-missing") {
			t.Errorf("%s: %s", pages, got)
		}
	}
}

func TestUnicodeFindings(t *testing.T) {
	page := func(content string) string {
		return "/Contents " + content + " 0 R " + strings.Replace(resources, "6 0 R", "9 0 R", 1)
	}
	pages := []string{page("7"), page("8"), page("8")}
	font := "<< /Type /Font " + strings.Replace(cidFont("/Encoding /Identity-H /ToUnicode 10 0 R", ""), "/Sample", "/ABCDEF+Sample", 1) + " >>"
	_, result := unicodeRule(t, pdftest.Annotated("", pages, pdftest.Stream("", text("<0041>")), pdftest.Stream("", text("<00430041ff00>")), font, pdftest.Stream("", mapsWideAB+"endcmap")))
	if len(result.Findings) != 1 || result.Counts.Failed != 1 {
		t.Fatalf("%+v", result)
	}
	f := result.Findings[0]
	if l := f.Location; l.On != rule.OnFont || l.Page != 2 || l.Font != "ABCDEF+Sample" || l.Object != "9 0 R" {
		t.Errorf("%+v", l)
	}
	if f.Code != "code-not-in-unicode-map" || fmt.Sprint(f.Facts) != "map[code_count:2 codes:[0x0043 0xff00] page_count:3 pages:[1 2 3]]" {
		t.Errorf("%s %v", f.Code, f.Facts)
	}

	// The page is where the text is that no ActualText replaces. The ID does not follow it.
	const span = "/Span << /ActualText (x) >> BDC "
	simple := "<< /Type /Font " + type1 + winAnsi + " >>"
	run := func(first, second string) rule.Finding {
		_, r := unicodeRule(t, pdftest.Annotated("", append(pages[:2:2], ""), pdftest.Stream("", first), pdftest.Stream("", second), simple))
		if len(r.Findings) != 1 {
			t.Fatalf("%+v", r)
		}
		return r.Findings[0]
	}
	late, early := run(span+text("<0d>")+" EMC", text("<0d>")), run(text("<0d>"), "")
	if late.Location.Page != 2 || early.Location.Page != 1 || late.ID != early.ID {
		t.Errorf("%+v\n%+v", late, early)
	}
	_, result = unicodeRule(t, onePage("BT 3 Tr /F 9 Tf <0d> Tj ET", type1+winAnsi, "", resources))
	if f := result.Findings[0].Facts; f["only_invisible_text"] != true || fmt.Sprint(f["codes"]) != "[0x0d]" {
		t.Errorf("%+v", result.Findings[0].Facts)
	}
}

// The parent tree leads from the code 13 on the page, in a form or in an annotation to an
// element. Object 4 is the page, 6 the font, 7 the form or appearance, 8 the element that the
// structure tree has, 9 one that it does not have, 10 a reference to itself, and 11 the
// annotation.
func TestUnicodeOfTextLinkedByTheParentTree(t *testing.T) {
	const (
		numbered = "/P << /MCID 0 >> BDC BT /F 9 Tf <0d> Tj ET EMC"
		doubt    = "undecided " + facts.WhyReplacement
		plain    = "/S /P /P 3 0 R"
		replaced = plain + " /ActualText (x)"
		content  = " /Pg 4 0 R /K 0"
	)
	for _, tt := range []struct{ name, parents, page, content, form, inTree, outside, want string }{
		{"no replacement", "/Nums [0 [9 0 R]]", "", numbered, "", plain, plain, noUnicode},
		{"replacement", "/Nums [0 [9 0 R]]", "", numbered, "", plain, replaced, doubt},
		{"replacement in a kid of the parent tree", "/Kids [<< /Kids [<< /Limits [0 0] /Nums [0 [9 0 R]] >>] >>]", "", numbered, "", plain, replaced, doubt},
		{"replacement above the element", "/Nums [0 [<< /S /Span /P 9 0 R >>]]", "", numbered, "", plain, replaced, doubt},
		{"element of the structure tree above", "/Nums [0 [9 0 R]]", "", numbered, "", replaced, "/S /P /P 8 0 R", doubt},
		{"loop above the element", "/Nums [0 [9 0 R]]", "", numbered, "", plain, "/S /P /P 9 0 R", doubt},
		{"the structure tree has another element for it", "/Nums [0 [9 0 R]]", "", numbered, "", plain + content, replaced, doubt},
		{"the structure tree has the replacement", "/Nums [0 [9 0 R]]", "", numbered, "", replaced + content, plain, "pass"},
		{"the structure tree has the replacement and nothing is linked", "", "", numbered, "", replaced + content, plain, "pass"},
		{"replacement for another number", "/Nums [0 [8 0 R 9 0 R]]", "", numbered, "", plain, replaced, noUnicode},
		{"replacement for another page", "/Nums [0 [8 0 R] 1 [9 0 R]]", "", numbered, "", plain, replaced, noUnicode},
		{"text without a number", "/Nums [0 [9 0 R]]", "", "BT /F 9 Tf <0d> Tj ET", "", plain, replaced, noUnicode},
		{"unreadable entry", "/Nums [0 10 0 R]", "", numbered, "", plain, plain, doubt},
		{"unreadable entry for another page", "/Nums [0 [8 0 R] 1 10 0 R]", "", numbered, "", plain, plain, noUnicode},
		{"unreadable parent tree", "/Kids [10 0 R]", "", numbered, "", plain, plain, doubt},
		{"unreadable parent tree and text without a number", "/Kids [10 0 R]", "", "BT /F 9 Tf <0d> Tj ET", "", plain, plain, noUnicode},
		{"text in a form", "/Nums [0 [8 0 R] 2 [9 0 R]]", "", "/X Do", numbered, plain, replaced, doubt},
		{"form", "/Nums [0 [8 0 R] 3 9 0 R]", "", "/X Do", "BT /F 9 Tf <0d> Tj ET", plain, replaced, doubt},
		{"form without a replacement", "/Nums [0 [8 0 R] 3 9 0 R]", "", "/X Do", "BT /F 9 Tf <0d> Tj ET", plain, plain, noUnicode},
		{"annotation", "/Nums [4 9 0 R]", "/Annots [11 0 R]", "", "BT /F 9 Tf <0d> Tj ET", plain, replaced, doubt},
		{"annotation without a replacement", "/Nums [4 9 0 R]", "/Annots [11 0 R]", "", "BT /F 9 Tf <0d> Tj ET", plain, plain, noUnicode},
	} {
		data := pdftest.Annotated("/K 8 0 R /ParentTree << "+tt.parents+" >>",
			[]string{"/Contents 5 0 R /StructParents 0 /Resources << /Font << /F 6 0 R >> /XObject << /X 7 0 R >> >> " + tt.page},
			pdftest.Stream("", tt.content), "<< /Type /Font "+type1+winAnsi+" >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /StructParents 2 /StructParent 3 "+resources, tt.form),
			"<< /Type /StructElem "+tt.inTree+" >>", "<< /Type /StructElem "+tt.outside+" >>", "10 0 R",
			"<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /StructParent 4 /AP << /N 7 0 R >> >>")
		if got, _ := unicodeRule(t, data); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// The fonts have an embedded program, a descriptor and widths, unlike those in the other tests.
// The CMap of the first one declares codes of two bytes for a simple font and has rows of one
// byte, which proves nothing. That font needs no ToUnicode CMap, and only its program could tell
// the characters otherwise.
func TestUnicodeOfADocument(t *testing.T) {
	wide := strings.Replace(pdftest.ASCIIToUnicode, "<00> <FF>", "<0000> <FFFF>", 1)
	for _, tt := range []struct {
		name           string
		flags          int
		encoding, cmap string
		want           string
	}{
		{"non-symbolic, codes of two bytes", 32, "", wide, "pass"},
		{"non-symbolic", 32, "", pdftest.ASCIIToUnicode, "pass"},
		{"symbolic with an encoding", 4, "/Encoding /Other", pdftest.ASCIIToUnicode, "pass"},
		{"symbolic, a code is not in the CMap", 4, "", strings.Replace(pdftest.ASCIIToUnicode, "<20> <7E>", "<21> <7E>", 1), notInMap},
	} {
		if got, _ := unicodeRule(t, document(tt.flags, tt.encoding, tt.cmap)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A document with every way to give the characters at once: a font with a map on two pages,
// one with names, a form on both pages, and a Span and an element with an ActualText. Then
// nothing is left to doubt but a font with one of the four collections.
func TestUnicodeOfAWholeDocument(t *testing.T) {
	run := func(japanese string) (string, rule.Result) {
		page := func(content int) string {
			return fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /M 8 0 R /N 9 0 R /J 10 0 R >> /XObject << /X 11 0 R >> >>", content)
		}
		return unicodeRule(t, pdftest.Annotated("/K << /Type /StructElem /S /Link /P 3 0 R /Pg 5 0 R /K 0 /ActualText (x) >>", []string{page(6), page(7)},
			pdftest.Stream("", "BT /M 9 Tf (AB) Tj ET /X Do /Span << /ActualText (x) >> BDC BT /N 9 Tf <410d> Tj ET EMC"),
			pdftest.Stream("", "BT /M 9 Tf (B) Tj ET /X Do /Link << /MCID 0 >> BDC BT /N 9 Tf <0d> Tj ET EMC "+japanese),
			"<< /Type /Font "+type1+" /ToUnicode 12 0 R >>",
			"<< /Type /Font "+type1+" /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /alpha] >> >>",
			"<< /Type /Font "+cidFont("/Encoding /Identity-H", systemInfo("Adobe", "Japan1"))+" >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /Font << /M 8 0 R >> >>", "BT /M 9 Tf (BA) Tj ET"),
			pdftest.Stream("", mapsAB+"endcmap")))
	}
	if got, r := run(""); got != "pass" || r.Counts.Passed != 2 {
		t.Errorf("%s %+v", got, r.Counts)
	}
	if got, r := run("BT /J 9 Tf <0041> Tj ET"); got != noCollection || r.Counts.Passed != 2 {
		t.Errorf("%s %+v", got, r.Counts)
	}
}

// A font counts once, however many strings it has, so the counts do not show whether the end
// of a long text was read. The codes after 40,000 strings do. An ActualText leaves out its own
// text only, and nothing hides a failure at another place, of another code or of another font.
func TestUnicodeOfLongText(t *testing.T) {
	const strs, span, end = 40_000, "/Span << /ActualText (x) >> BDC ", "EMC "
	const first, other = "<0d> Tj ", "<0e> Tj "
	in := func(font, text string) string { return "BT /" + font + " 9 Tf " + text + "ET " }
	long := in("F", strings.Repeat("[(A) 5 (B) 5 (C) 5 (D)] TJ ", strs/4))
	replaced := span + in("F", first) + end
	for _, tt := range []struct {
		name, content string
		passed        int
		codes         []string // of each font that fails
	}{
		{"sound", long, 1, nil},
		{"code at the end", long + in("F", first), 0, []string{"[0x0d]"}},
		{"replaced at the end", long + replaced, 1, nil},
		{"replaced and then not", long + replaced + in("F", first), 0, []string{"[0x0d]"}},
		{"not replaced and then replaced", long + in("F", first) + replaced, 0, []string{"[0x0d]"}},
		{"another code after the replaced one", long + replaced + in("F", other), 0, []string{"[0x0e]"}},
		{"another code before the text", in("F", other) + long + replaced, 0, []string{"[0x0e]"}},
		{"in the same text object", long + "BT /F 9 Tf " + span + first + end + other + "ET", 0, []string{"[0x0e]"}},
		{"everything replaced", strings.Repeat(replaced, strs), 1, nil},
		{"everything replaced but the last", strings.Repeat(replaced, strs) + in("F", first), 0, []string{"[0x0d]"}},
		{"long text replaced, and a code after it", span + long + in("F", first) + end + in("F", other), 0, []string{"[0x0e]"}},
		{"another font before the text", in("G", other) + long + replaced, 1, []string{"[0x0e]"}},
		{"another font after the text", long + replaced + in("G", other), 1, []string{"[0x0e]"}},
		{"both fonts at the end", long + in("F", first+other+first) + in("G", other), 0, []string{"[0x0d 0x0e]", "[0x0e]"}},
	} {
		const font = type1 + winAnsi
		page := "/Resources << /Font << /F 6 0 R /G 9 0 R >> >>"
		_, r := unicodeRule(t, onePage(tt.content, font, "", page, "<< /Type /Font "+font+" >>"))
		var codes []string
		for _, f := range r.Findings {
			codes = append(codes, fmt.Sprint(f.Facts["codes"]))
			if f.Code != "code-without-unicode" || f.Outcome != rule.OutcomeFail {
				t.Errorf("%s: %+v", tt.name, f)
			}
		}
		if r.Counts != (rule.Counts{Passed: tt.passed, Failed: len(tt.codes)}) || fmt.Sprint(codes) != fmt.Sprint(tt.codes) {
			t.Errorf("%s: %+v with the codes %s, want %d passed and %s", tt.name, r.Counts, codes, tt.passed, tt.codes)
		}
	}
}

// A row of a ToUnicode CMap proves a mapping only when the CMap has its end and nothing that was
// read of it is malformed. A named base takes no proof away from the rows before it. Another
// feature that uacheck does not read does, because it hides whether the CMap has its end.
func TestUnicodeOfUnfinishedMaps(t *testing.T) {
	const (
		start     = "begincmap 1 begincodespacerange <00> <ff> endcodespacerange "
		row       = "1 beginbfchar <41> <0041> endbfchar "
		ranged    = "1 beginbfrange <41> <42> <0041> endbfrange "
		symbolic  = type1 + " /FontDescriptor 7 0 R /ToUnicode 9 0 R"
		base      = "/Other usecmap "
		procedure = "{ pop } "
		block     = "1 beginnotdefrange <00> <1f> 0 endnotdefrange "
	)
	for _, tt := range []struct{ name, codes, stream, want string }{
		{"complete", "(A)", row + "endcmap", "pass"},
		{"complete range", "(AB)", ranged + "endcmap", "pass"},
		{"bad bytes after the end", "(A)", row + "endcmap ) <", "pass"},
		{"base", "(A)", row + base + "endcmap", "pass"},
		{"base before a range", "(AB)", ranged + base + "endcmap", "pass"},
		{"base and a sound block", "(A)", row + base + "1 beginbfchar <42> <0042> endbfchar endcmap", "pass"},
		{"code that is only after the base", "(AB)", row + base + "1 beginbfchar <42> <0042> endbfchar endcmap", partOfMap},

		{"procedure", "(A)", row + procedure + "endcmap", unreadable},
		{"end in a procedure", "(A)", row + "{ endcmap }", unreadable},
		{"base and an end in a procedure", "(A)", row + base + "{ endcmap }", unreadable},
		{"base and an open block", "(A)", row + base + "1 beginbfchar <42> <0042> endcmap", unreadable},
		{"base and a row fewer than announced", "(A)", row + base + "2 beginbfchar <42> <0042> endbfchar endcmap", unreadable},
		{"base without a name", "(A)", row + "usecmap endcmap", unreadable},
		{"block that is not read", "(A)", row + block + "endcmap", unreadable},
		{"block begun without a count", "(A)", row + "beginbfchar endcmap", unreadable},
		{"base and a block ended twice", "(A)", row + base + "endbfchar endcmap", unreadable},

		{"a row fewer than announced", "(A)", "2 beginbfchar <41> <0041> endbfchar endcmap", unreadable},
		{"no end", "(A)", row, unreadable},
		{"open block", "(A)", "1 beginbfchar <41> <0041>", unreadable},
		{"open block before the end", "(A)", "1 beginbfchar <41> <0041> endcmap", unreadable},
		{"a range fewer than announced", "(AB)", "2 beginbfrange <41> <42> <0041> endbfrange endcmap", unreadable},
		{"no end after a range", "(AB)", ranged, unreadable},
		{"open range", "(AB)", "1 beginbfrange <41> <42> <0041>", unreadable},
		{"a later block is damaged", "(A)", row + "1 beginbfchar <42> ) endbfchar endcmap", unreadable},
		{"base and no end", "(A)", row + base, unreadable},
		{"base and damage", "(A)", row + base + ") endcmap", unreadable},
		{"base and an end in a comment", "(A)", row + base + "% endcmap", unreadable},
		{"procedure and no end", "(A)", row + procedure, unreadable},
		{"code that is not in an unfinished map", "(C)", row, unreadable},
	} {
		got, _ := unicodeRule(t, onePage(text(tt.codes), symbolic, "/Flags 4", resources, pdftest.Stream("", start+tt.stream)))
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	unfinished := pdftest.Stream("", start+row)
	// Other ways to the character stay.
	for _, tt := range []struct{ name, codes, font, want string }{
		{"predefined encoding", "(A)", type1 + winAnsi, "pass"},
		{"glyph name", "(A)", type1 + " /Encoding << /Differences [65 /A] >>", "pass"},
		{"code without a character", "<0d>", type1 + winAnsi, unreadable},
		{"composite font", "<0041>", cidFont("/Encoding /Identity-H", ""), unreadable},
	} {
		if got, _ := unicodeRule(t, onePage(text(tt.codes), tt.font+" /ToUnicode 9 0 R", "", resources, unfinished)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// A failure of another font stands, and so does a pass.
	const page = "/Resources << /Font << /F 6 0 R /G 9 0 R >> >>"
	mapped := "<< /Type /Font " + type1 + " /ToUnicode 10 0 R >>"
	for _, tt := range []struct {
		name, other string
		counts      rule.Counts
	}{
		{"beside a failure", "<< /Type /Font /Subtype /TrueType /BaseFont /Sample /FontDescriptor << /Flags 4 >> >>", rule.Counts{Failed: 1}},
		{"beside a pass", "<< /Type /Font " + type1 + winAnsi + " >>", rule.Counts{Passed: 1}},
	} {
		_, r := unicodeRule(t, onePage(text("(A)")+" BT /G 9 Tf (A) Tj ET", type1+" /ToUnicode 10 0 R", "", page, tt.other, unfinished))
		if r.Counts != tt.counts {
			t.Errorf("%s: %+v", tt.name, r)
		}
	}
	// Fonts that share the map are undecided alike.
	if _, r := unicodeRule(t, onePage(text("(A)")+" BT /G 9 Tf (A) Tj ET", type1+" /ToUnicode 10 0 R", "", page, mapped, unfinished)); r.Counts != (rule.Counts{}) || len(r.Findings) != 2 {
		t.Errorf("shared: %+v", r)
	}
}

// A code is its bytes: 41 and 0041 are two codes with one value, and each needs its own row
// (ISO 32000-1, 9.7.6.2). The codes of a simple font are all one byte, so there the value of a
// row is enough.
func TestUnicodeCodeLengths(t *testing.T) {
	const (
		start   = "begincmap 2 begincodespacerange <40> <7f> <0000> <00ff> endcodespacerange "
		one     = "1 beginbfchar <41> <0041> endbfchar "
		two     = "1 beginbfchar <0041> <0062> endbfchar "
		neither = "1 beginbfchar <42> <0042> endbfchar "
		base    = "/Other usecmap "
	)
	encoding := pdftest.Stream("", start+"2 begincidchar <41> 1 <0041> 2 endcidchar endcmap")
	run := func(tounicode string, pages ...string) (string, rule.Result) {
		var list, contents []string
		font := 4 + len(pages) // then come the two CMaps and the content of each page
		for i, p := range pages {
			list = append(list, fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /F %d 0 R >> >>", font+3+i, font))
			contents = append(contents, pdftest.Stream("", text(p)))
		}
		mixed := "<< /Type /Font " + cidFont(fmt.Sprintf("/Encoding %d 0 R /ToUnicode %d 0 R", font+1, font+2), systemInfo("Adobe", "Identity")) + " >>"
		return unicodeRule(t, pdftest.Annotated("", list, append([]string{mixed, encoding, pdftest.Stream("", start+tounicode)}, contents...)...))
	}
	for _, tt := range []struct {
		name, tounicode string
		pages           []string
		want, codes     string
		page            int
	}{
		{"both", one + two + "endcmap", []string{"<410041>"}, "pass", "", 0},
		{"both, the long one first", one + two + "endcmap", []string{"<004141>"}, "pass", "", 0},
		{"only the short one", one + "endcmap", []string{"<410041>"}, notInMap, "[0x0041]", 1},
		{"only the long one", two + "endcmap", []string{"<410041>"}, notInMap, "[0x41]", 1},
		{"only the short one, the long one first", one + "endcmap", []string{"<004141>"}, notInMap, "[0x0041]", 1},
		{"only the long one, the long one first", two + "endcmap", []string{"<004141>"}, notInMap, "[0x41]", 1},
		{"neither", neither + "endcmap", []string{"<410041>"}, notInMap, "[0x41 0x0041]", 1},
		{"neither, the long one first", neither + "endcmap", []string{"<004141>"}, notInMap, "[0x41 0x0041]", 1},
		{"the other length on a later page", one + "endcmap", []string{"<41>", "<41>", "<0041>", "<410041>"}, notInMap, "[0x0041]", 3},
		{"the other length on an earlier page", two + "endcmap", []string{"<41>", "<0041>", "<004141>"}, notInMap, "[0x41]", 1},
		{"both before a base", one + two + base + "endcmap", []string{"<410041>"}, "pass", "", 0},
		{"one before a base and one after it", one + base + two + "endcmap", []string{"<410041>"}, partOfMap, "", 1},
		{"a base and only one", two + base + "endcmap", []string{"<410041>"}, partOfMap, "", 1},
		{"without an end", one + two, []string{"<410041>"}, unreadable, "", 1},
	} {
		got, r := run(tt.tounicode, tt.pages...)
		codes, page := "", 0
		if len(r.Findings) == 1 {
			page = r.Findings[0].Location.Page
		}
		if len(r.Findings) == 1 && r.Findings[0].Facts["codes"] != nil {
			f := r.Findings[0]
			codes = fmt.Sprint(f.Facts["codes"])
			if f.Facts["code_count"] != len(strings.Fields(codes)) {
				t.Errorf("%s: %v", tt.name, f.Facts)
			}
		}
		if got != tt.want || codes != tt.codes || page != tt.page {
			t.Errorf("%s: got %q with %s on page %d, want %q with %s on page %d", tt.name, got, codes, page, tt.want, tt.codes, tt.page)
		}
	}
}

// A row maps a code of its own length (ISO 32000-1, 9.7.6.2): a simple font has codes of one
// byte and Identity has codes of two. One for a code that no codespace range of the CMap has
// proves nothing, as the two contradict each other (9.10.3). A font that needs no map, or a code
// with a character from its encoding, is not touched by that. Object 9 is the ToUnicode CMap,
// which the last cases share between a simple and a composite font.
func TestUnicodeCodeLengthsOfSimpleAndIdentityFonts(t *testing.T) {
	const (
		narrow = "begincmap 1 begincodespacerange <00> <ff> endcodespacerange "
		wide   = "begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange "
		one    = "1 beginbfchar <41> <0041> endbfchar "
		two    = "1 beginbfchar <0041> <0041> endbfchar "
		base   = "/Other usecmap "
	)
	identity := cidFont("/Encoding /Identity-H /ToUnicode 9 0 R", systemInfo("Adobe", "Identity"))
	needs := trueType + " /FontDescriptor 7 0 R /ToUnicode 9 0 R"
	exempt := type1 + winAnsi + " /ToUnicode 9 0 R"
	for _, tt := range []struct{ name, codes, font, tounicode, want string }{
		{"Identity and long rows", "<0041>", identity, wide + two + "endcmap", "pass"},
		{"Identity and short rows", "<0041>", identity, narrow + one + "endcmap", notInMap},
		{"short row", "<41>", needs, narrow + one + "endcmap", "pass"},
		{"short row, long codespace", "<41>", needs, wide + one + "endcmap", "pass"},
		{"row outside of its range", "<41>", needs, "begincmap 1 begincodespacerange <00> <40> endcodespacerange " + one + "endcmap", rowOutside},
		{"row outside of its range and a base", "<41>", needs, "begincmap 1 begincodespacerange <00> <40> endcodespacerange " + one + base + "endcmap", partOfMap},
		{"row outside of its range and a predefined encoding", "<41>", exempt, wide + one + "endcmap", "pass"},
		{"long row", "<41>", needs, wide + two + "endcmap", notInMap},
		{"long row, short codespace", "<41>", needs, narrow + two + "endcmap", notInMap},
		{"long row and a predefined encoding", "<41>", exempt, wide + two + "endcmap", "pass"},
		{"long row and a code without a character", "<0d>", exempt, wide + "1 beginbfchar <000d> <0041> endbfchar endcmap", noUnicode},
		{"short row and a code without a character", "<0d>", exempt, narrow + "1 beginbfchar <0d> <0041> endbfchar endcmap", "pass"},
		{"short row, long codespace and a code without a character", "<0d>", exempt, wide + "1 beginbfchar <0d> <0041> endbfchar endcmap", "pass"},
		{"row outside of its 1-byte range and a code without a character", "<0d>", exempt, "begincmap 1 begincodespacerange <00> <0c> endcodespacerange 1 beginbfchar <0d> <0041> endbfchar endcmap", rowOutside},
		{"short row before a base", "<41>", needs, narrow + one + base + "endcmap", "pass"},
		{"long row before a base", "<41>", needs, wide + two + base + "endcmap", partOfMap},
		{"short row after a base", "<41>", needs, narrow + base + one + "endcmap", partOfMap},
		{"long row without an end", "<41>", needs, wide + two, unreadable},
	} {
		data := onePage(text(tt.codes), tt.font, "/Flags 4", resources, pdftest.Stream("", tt.tounicode))
		if got, _ := unicodeRule(t, data); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	for _, tt := range []struct{ name, tounicode, codes string }{
		{"shared, short row", narrow + one + "endcmap", "[[0x0041]]"},
		{"shared, long row", wide + two + "endcmap", "[[0x41]]"},
		{"shared, both rows", "begincmap 2 begincodespacerange <01> <ff> <0000> <00ff> endcodespacerange 2 beginbfchar <41> <0041> <0041> <0041> endbfchar endcmap", "[]"},
	} {
		data := onePage("BT /F 9 Tf <41> Tj /G 9 Tf <0041> Tj ET", needs, "/Flags 4", "/Resources << /Font << /F 6 0 R /G 10 0 R >> >>",
			pdftest.Stream("", tt.tounicode), "<< /Type /Font "+identity+" >>")
		_, r := unicodeRule(t, data)
		var codes []any
		for _, f := range r.Findings {
			codes = append(codes, f.Facts["codes"])
		}
		if fmt.Sprint(codes) != tt.codes || r.Counts.Failed != len(codes) {
			t.Errorf("%s: %+v with %v, want %s", tt.name, r.Counts, codes, tt.codes)
		}
	}
}

// A row for a code that no codespace range has leaves that code open, and only that code. A
// code without a row still fails, and another way to the character still counts for 7.2.
// Object 9 is the ToUnicode CMap.
func TestUnicodeOfRowsOutsideTheCodespace(t *testing.T) {
	const (
		upTo40 = "begincmap 1 begincodespacerange <00> <40> endcodespacerange "
		upTo41 = "begincmap 1 begincodespacerange <00> <41> endcodespacerange "
		wide   = "begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange "
		box    = "begincmap 1 begincodespacerange <2040> <307F> endcodespacerange "
		span   = "/Span << /ActualText (x) >> BDC BT /F 9 Tf <0d> Tj ET EMC"
	)
	rows := func(cmap string, codes ...string) string {
		list := ""
		for _, code := range codes {
			list += " <" + code + "> <0041>"
		}
		return fmt.Sprintf("%s%d beginbfchar%s endbfchar endcmap", cmap, len(codes), list)
	}
	identity := cidFont("/Encoding /Identity-H /ToUnicode 9 0 R", systemInfo("Adobe", "Identity"))
	needs := trueType + " /FontDescriptor 7 0 R /ToUnicode 9 0 R"
	exempt := type1 + winAnsi + " /ToUnicode 9 0 R"
	for _, tt := range []struct{ name, content, font, tounicode, want, codes, clause, ranges string }{
		{"font that needs a map with 2-byte codespace", text("<41>"), needs, rows(wide, "41"), "pass", "", "", ""},
		{"font that needs a map outside 1-byte range", text("<41>"), needs, rows(upTo40, "41"), rowOutside, "[0x41]", "7.21.7", "[<00>-<40>]"},
		{"code without a character otherwise with 2-byte codespace", text("<0d>"), exempt, rows(wide, "0d"), "pass", "", "", ""},
		{"code without a character otherwise outside 1-byte range", text("<0d>"), exempt, rows("begincmap 1 begincodespacerange <00> <0C> endcodespacerange ", "0d"), rowOutside, "[0x0d]", "7.2", "[<00>-<0C>]"},
		{"character from the encoding", text("<41>"), exempt, rows(wide, "41"), "pass", "", "", ""},
		{"beside a code that is mapped", text("<4143>"), needs, rows(upTo41, "41", "43"), rowOutside, "[0x43]", "7.21.7", "[<00>-<41>]"},
		{"beside a later code without a row", text("<4143>"), needs, rows(upTo40, "41"), notInMap, "[0x43]", "7.21.7", ""},
		{"beside an earlier code without a row", text("<3041>"), needs, rows(upTo40, "41"), notInMap, "[0x30]", "7.21.7", ""},
		{"beside a code without a character", text("<0d0c>"), exempt, rows(wide, "0d"), noUnicode, "[0x0c]", "7.2", ""},
		{"row of another length", text("<41>"), needs, rows(wide, "0041"), notInMap, "[0x41]", "7.21.7", ""},
		{"rows of both lengths with 2-byte codespace", text("<41>"), needs, rows(wide, "0041", "41"), "pass", "", "", ""},
		{"inside of the rectangle", text("<2541>"), identity, rows(box, "2541"), "pass", "", "", ""},
		{"outside of the rectangle by the second byte", text("<2580>"), identity, rows(box, "2580"), rowOutside, "[0x2580]", "7.21.7", "[<2040>-<307F>]"},
		{"outside of the rectangle by the first byte", text("<3140>"), identity, rows(box, "3140"), rowOutside, "[0x3140]", "7.21.7", "[<2040>-<307F>]"},
		{"in the rectangle without a row", text("<2042>"), identity, rows(box, "2580"), notInMap, "[0x2042]", "7.21.7", ""},
		{"a row after a base", text("<41>"), needs, rows(upTo40+"/Other usecmap ", "41"), partOfMap, "", "7.21.7", ""},
		{"replaced, no map needed", span, exempt, rows(wide, "0d"), "pass", "", "", ""},
		{"replaced, map needed with 2-byte codespace", span, needs, rows(wide, "0d"), "pass", "", "", ""},
		{"replaced, map needed outside 1-byte range", span, needs, rows("begincmap 1 begincodespacerange <00> <0C> endcodespacerange ", "0d"), rowOutside, "[0x0d]", "7.21.7", "[<00>-<0C>]"},
		{"replaced once with 2-byte codespace", span + " " + text("<0d>"), exempt, rows(wide, "0d"), "pass", "", "", ""},
		{"replaced once outside 1-byte range", span + " " + text("<0d>"), exempt, rows("begincmap 1 begincodespacerange <00> <0C> endcodespacerange ", "0d"), rowOutside, "[0x0d]", "7.2", "[<00>-<0C>]"},
	} {
		data := onePage(tt.content, tt.font, "/Flags 4", resources, pdftest.Stream("", tt.tounicode))
		got, r := unicodeRule(t, data)
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
			continue
		}
		if tt.want == "pass" {
			continue
		}
		f := r.Findings[0]
		codes, ranges := "", ""
		if f.Facts["codes"] != nil {
			codes = fmt.Sprint(f.Facts["codes"])
		}
		if f.Facts["codespace"] != nil {
			ranges = fmt.Sprint(f.Facts["codespace"])
		}
		if codes != tt.codes || ranges != tt.ranges || f.Location.Page != 1 && tt.ranges != "" || !strings.HasPrefix(f.Message, "Clause "+tt.clause+": ") {
			t.Errorf("%s: codes %s, ranges %s, page %d, %q", tt.name, codes, ranges, f.Location.Page, f.Message)
		}
		if tt.want == rowOutside && (!strings.Contains(f.Message, strings.Trim(tt.ranges, "[]")) || !strings.Contains(f.Message, "<00>-<FF>")) {
			t.Errorf("%s: the message has to say what is declared and how to repair it: %q", tt.name, f.Message)
		}
	}
	// Whether the font needs the CMap can be unknown too. Then each code with such a row is
	// named, also one that its encoding gives a character, and the message says both.
	font := type1 + " /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /g12] >> /ToUnicode 9 0 R"
	_, r := unicodeRule(t, onePage(text("(AB)"), font, "/Flags 4", resources, pdftest.Stream("", rows(upTo40, "41", "42"))))
	if len(r.Findings) != 1 || r.Findings[0].Code != facts.WhyOutsideSpace || fmt.Sprint(r.Findings[0].Facts["codes"]) != "[0x41 0x42]" || !strings.Contains(r.Findings[0].Message, "Differences changes its predefined encoding") {
		t.Errorf("unknown exemption: %+v", r.Findings)
	}
	if got, _ := unicodeRule(t, onePage(text("(AB)"), font, "/Flags 4", resources, pdftest.Stream("", rows(wide, "41", "42")))); got != "pass" {
		t.Errorf("unknown exemption with 2-byte codespace: got %q, want pass", got)
	}
	// One CMap for a simple and a composite font: with a 2-byte codespace both pass
	// (simple font accepts its 1-byte entry; composite font accepts its 2-byte entry),
	// whereas with a 1-byte codespace the composite font stays strictly outside.
	for _, tt := range []struct {
		name, codespace, code string
		passed                int
	}{
		{"wide codespace", wide, "", 2},
		{"narrow codespace", "begincmap 1 begincodespacerange <00> <FF> endcodespacerange ", "[0x0041]", 1},
	} {
		pages := []string{"/Contents 6 0 R /Resources << /Font << /F 8 0 R >> >>", "/Contents 7 0 R /Resources << /Font << /F 8 0 R /G 9 0 R >> >>"}
		data := pdftest.Annotated("", pages, pdftest.Stream("", "BT ET"), pdftest.Stream("", "BT /F 9 Tf <41> Tj /G 9 Tf <0041> Tj ET"),
			"<< /Type /Font "+trueType+" /FontDescriptor 10 0 R /ToUnicode 11 0 R >>",
			"<< /Type /Font "+cidFont("/Encoding /Identity-H /ToUnicode 11 0 R", systemInfo("Adobe", "Identity"))+" >>",
			"<< /Type /FontDescriptor /Flags 4 >>", pdftest.Stream("", rows(tt.codespace, "41", "0041")))
		_, r := unicodeRule(t, data)
		if tt.code == "" {
			if r.Outcome != rule.OutcomePass || r.Counts != (rule.Counts{Passed: tt.passed}) || len(r.Findings) != 0 {
				t.Errorf("%s: %+v %+v", tt.name, r.Counts, r.Findings)
			}
		} else if r.Counts != (rule.Counts{Passed: tt.passed}) || len(r.Findings) != 1 || r.Findings[0].Code != facts.WhyOutsideSpace || fmt.Sprint(r.Findings[0].Facts["codes"]) != tt.code || r.Findings[0].Location.Page != 2 {
			t.Errorf("%s: %+v %+v", tt.name, r.Counts, r.Findings)
		}
	}
}

// Simple fonts with a complete ToUnicode CMap declaring a 2-byte codespace (such as
// <0000>-<FFFF>) accept 1-byte entries only when the CMap is complete and sound, the
// code falls inside the 2-byte range byte-by-byte, the numeric code has no conflicting
// duplicate entries, and the mapped Unicode value is valid (not 0, U+FEFF, or U+FFFE).
// Composite fonts keep strict codespace checking.
func TestUnicodeSimpleFontTwoByteCodespaceConstraints(t *testing.T) {
	const wide = "begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange "
	const base = "/Other usecmap "
	const symTT = trueType + " /FontDescriptor 7 0 R /ToUnicode 9 0 R"
	for _, tt := range []struct{ name, codes, font, tounicode, want string }{
		{"Type1 bfchar", "<41>", type1 + " /FontDescriptor 7 0 R /ToUnicode 9 0 R", wide + "1 beginbfchar <41> <0041> endbfchar endcmap", "pass"},
		{"MMType1 bfrange", "<4142>", "/Subtype /MMType1 /BaseFont /Sample /FontDescriptor 7 0 R /ToUnicode 9 0 R", wide + "1 beginbfrange <41> <42> <0041> endbfrange endcmap", "pass"},
		{"TrueType bfrange", "<4142>", symTT, wide + "1 beginbfrange <41> <42> <0041> endbfrange endcmap", "pass"},
		{"Type3 bfchar", "<41>", "/Subtype /Type3 /CharProcs << >> /Encoding << /Differences [65 /g1] >> /ToUnicode 9 0 R", wide + "1 beginbfchar <41> <0041> endbfchar endcmap", "pass"},
		{"zero Unicode rejected", "<41>", symTT, wide + "1 beginbfchar <41> <0000> endbfchar endcmap", rowOutside},
		{"BOM U+FEFF rejected", "<41>", symTT, wide + "1 beginbfchar <41> <FEFF> endbfchar endcmap", rowOutside},
		{"U+FFFE rejected", "<41>", symTT, wide + "1 beginbfchar <41> <FFFE> endbfchar endcmap", rowOutside},
		{"ligature containing zero rejected", "<41>", symTT, wide + "1 beginbfchar <41> <00410000> endbfchar endcmap", rowOutside},
		{"conflicting duplicate A then 0 rejected", "<41>", symTT, wide + "2 beginbfchar <41> <0041> <41> <0000> endbfchar endcmap", rowOutside},
		{"conflicting duplicate 0 then A rejected", "<41>", symTT, wide + "2 beginbfchar <41> <0000> <41> <0041> endbfchar endcmap", rowOutside},
		{"conflicting duplicate A then B rejected", "<41>", symTT, wide + "2 beginbfchar <41> <0041> <41> <0042> endbfchar endcmap", rowOutside},
		{"conflicting 1-byte and 2-byte entries rejected", "<41>", symTT, wide + "2 beginbfchar <41> <0041> <0041> <0042> endbfchar endcmap", rowOutside},
		{"identical duplicate rows still pass", "<41>", symTT, wide + "2 beginbfchar <41> <0041> <41> <0041> endbfchar endcmap", "pass"},
		{"extra unmatched begincmap rejected", "<41>", symTT, wide + "begincmap 1 beginbfchar <41> <0041> endbfchar endcmap", unreadable},
		{"extra unmatched begincmap in 1-byte codespace rejected", "<41>", symTT, "begincmap 1 begincodespacerange <00> <FF> endcodespacerange begincmap 1 beginbfchar <41> <0041> endbfchar endcmap", unreadable},
		{"truncated CMap rejected", "<41>", symTT, wide + "1 beginbfchar <41> <0041> endbfchar", unreadable},
		{"partial usecmap CMap rejected", "<41>", symTT, wide + "1 beginbfchar <41> <0041> endbfchar " + base + "endcmap", partOfMap},
		{"missing entry still fails", "<4142>", symTT, wide + "1 beginbfchar <41> <0041> endbfchar endcmap", notInMap},
		{"code above 2-byte high byte rejected", "<41>", symTT, "begincmap 1 begincodespacerange <0000> <0040> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap", rowOutside},
		{"code below 2-byte low byte rejected", "<41>", symTT, "begincmap 1 begincodespacerange <0050> <00FF> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap", rowOutside},
		{"2-byte rectangle low byte excludes 0x41", "<41>", symTT, "begincmap 1 begincodespacerange <0030> <0130> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap", rowOutside},
		{"2-byte rectangle low byte includes 0x41", "<41>", symTT, "begincmap 1 begincodespacerange <0030> <0150> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap", "pass"},
		{"2-byte non-zero high-byte lower bound rejected", "<41>", symTT, "begincmap 1 begincodespacerange <0100> <FFFF> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap", rowOutside},
		{"3-byte codespace rejected", "<41>", symTT, "begincmap 1 begincodespacerange <000000> <FFFFFF> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap", rowOutside},
		{"unknown font subtype stays strict", "<41>", "/Subtype /Foo /BaseFont /Sample /FontDescriptor 7 0 R /ToUnicode 9 0 R", wide + "1 beginbfchar <41> <0041> endbfchar endcmap", rowOutside},
	} {
		data := onePage(text(tt.codes), tt.font, "/Flags 4", resources, pdftest.Stream("", tt.tounicode))
		if got, _ := unicodeRule(t, data); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}

	// Verify tounicode-no-invalid-values still catches U+0000 in 1-byte entries under <0000>-<FFFF>.
	for _, tt := range []struct {
		name, tounicode string
		wantOutcome     rule.Outcome
		wantCode        string
	}{
		{"conflicting A then 0 fails UnicodeValues", wide + "2 beginbfchar <41> <0041> <41> <0000> endbfchar endcmap", rule.OutcomeFail, "unicode-value-invalid"},
		{"conflicting 0 then A is undecided in UnicodeValues", wide + "2 beginbfchar <41> <0000> <41> <0041> endbfchar endcmap", rule.OutcomeUndecided, "unicode-value-replaced"},
	} {
		data := onePage(text("<41>"), symTT, "/Flags 4", resources, pdftest.Stream("", tt.tounicode))
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		res, err := UnicodeValues(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != tt.wantOutcome || len(res.Findings) != 1 || res.Findings[0].Code != tt.wantCode {
			t.Errorf("%s: got %s (%+v), want %s %s", tt.name, res.Outcome, res.Findings, tt.wantOutcome, tt.wantCode)
		}
	}
}

// ISO 14289-1:2014 7.7 (Matterhorn 17-003): character data inside a Formula element
// must map to Unicode just like other text; Alt on Formula does not excuse unmapped
// codes, while ActualText excuses Clause 7.2/7.7 (though never Clause 7.21.7).
func TestUnicodeInFormulaElement(t *testing.T) {
	const page = "/Resources << /Font << /F 6 0 R >> >>"
	runWithFont := func(codes, font, elemAttrs string) string {
		data := pdftest.Annotated("/K 7 0 R", []string{"/Contents 5 0 R " + page},
			pdftest.Stream("", "/Formula << /MCID 0 >> BDC BT /F 9 Tf "+codes+" Tj ET EMC"),
			"<< /Type /Font "+font+" >>",
			"<< /Type /StructElem /S /Formula "+elemAttrs+" /P 3 0 R /Pg 4 0 R /K 0 >>")
		got, _ := unicodeRule(t, data)
		return got
	}
	if got := runWithFont("<0d>", type1+winAnsi, "/Alt (x plus y)"); got != noUnicode {
		t.Errorf("unmapped character in Formula with Alt: got %q, want %q", got, noUnicode)
	}
	if got := runWithFont("(x+y)", type1+winAnsi, "/Alt (x plus y)"); got != "pass" {
		t.Errorf("mapped characters in Formula with Alt: got %q, want pass", got)
	}
	if got := runWithFont("<0d>", type1+winAnsi, "/Alt (x plus y) /ActualText (x plus y)"); got != "pass" {
		t.Errorf("unmapped character in Formula with ActualText (exempt font): got %q, want pass", got)
	}
	if got := runWithFont("(x)", trueType+" /FontDescriptor << /Type /FontDescriptor /FontName /Sample /Flags 4 >>", "/Alt (x) /ActualText (x)"); got != noMap {
		t.Errorf("symbolic font without ToUnicode in Formula with ActualText: got %q, want %q", got, noMap)
	}
}

// The ActualText of an annotation replaces what its appearance shows, and nothing that a page
// shows with the same form (ISO 32000-1, 14.9.4). Objects 4 and 5 are the pages, 6 the font, 7
// a form that shows the code 13, and 8 a form that only shows 7. Each annotation has the key of
// its position in ParentTree, and the elements come after the annotations.
func TestUnicodeOfReplacedAppearances(t *testing.T) {
	const (
		replaced, plain, same = " /ActualText (x)", " /E (x)", "same"
		paint                 = "/Artifact BMC /X Do EMC"
		doubt                 = "undecided " + facts.WhyReplacement
	)
	type drawing struct {
		page         int
		listed, tree string // the element that lists the annotation, and that of ParentTree
	}
	both := drawing{0, replaced, same}
	for _, tt := range []struct {
		name        string
		annotations []drawing
		first       string // the content of the pages
		second      string
		form        int // the appearance
		want        string
		page        int
		softMaskToo bool
	}{
		{name: "annotation", annotations: []drawing{both}, want: "pass"},
		{name: "annotation and a page", annotations: []drawing{both}, first: paint, want: noUnicode, page: 1},
		{name: "annotation and a later page", annotations: []drawing{both}, second: paint, want: noUnicode, page: 2},
		{name: "annotation and an earlier page", annotations: []drawing{{1, replaced, same}}, first: paint, want: noUnicode, page: 1},
		{name: "form in the appearance", annotations: []drawing{both}, form: 8, want: "pass"},
		{name: "form in the appearance and on a page", annotations: []drawing{both}, form: 8, second: paint, want: noUnicode, page: 2},
		{name: "two that replace it", annotations: []drawing{both, {1, replaced, same}}, want: "pass"},
		{name: "a second one without", annotations: []drawing{both, {1, plain, same}}, want: noUnicode, page: 2},
		{name: "a first one without", annotations: []drawing{{0, plain, same}, {1, replaced, same}}, want: noUnicode, page: 1},
		{name: "two on one page, one without", annotations: []drawing{both, {0, plain, same}}, want: noUnicode, page: 1},
		{name: "a second one in doubt", annotations: []drawing{both, {1, "", replaced}}, want: doubt, page: 2},
		{name: "only the parent tree", annotations: []drawing{{0, "", replaced}}, want: doubt, page: 1},
		{name: "nothing in the parent tree", annotations: []drawing{{0, replaced, ""}}, want: "pass"},
		{name: "the parent tree has another element with a text", annotations: []drawing{{0, replaced, replaced}}, want: doubt, page: 1},
		{name: "the parent tree has another element without one", annotations: []drawing{{0, replaced, plain}}, want: doubt, page: 1},
		{name: "only the other element has a text", annotations: []drawing{{0, plain, replaced}}, want: doubt, page: 1},
		{name: "no text", annotations: []drawing{{0, plain, same}}, want: noUnicode, page: 1},
		{name: "soft mask that may not be painted", annotations: []drawing{both}, softMaskToo: true, want: useUnknown, page: 1},
	} {
		if tt.form == 0 {
			tt.form = 7
		}
		var annots [2]string
		var kids, numbers []string
		var objects []string
		first := 11 + len(tt.annotations) // the number of the first element
		for key, d := range tt.annotations {
			ref := 11 + key
			annots[d.page] += fmt.Sprintf("%d 0 R ", ref)
			objects = append(objects, fmt.Sprintf("<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /StructParent %d /AP << /N %d 0 R >> >>", key, tt.form))
		}
		var elements []string
		add := func(entries string) int {
			elements = append(elements, "<< /Type /StructElem /S /Annot /P 3 0 R"+entries+" >>")
			kids = append(kids, fmt.Sprintf("%d 0 R", first+len(elements)-1))
			return first + len(elements) - 1
		}
		for key, d := range tt.annotations {
			listed := 0
			if d.listed != "" {
				listed = add(d.listed + fmt.Sprintf(" /K << /Type /OBJR /Pg %d 0 R /Obj %d 0 R >>", 4+d.page, 11+key))
			}
			switch d.tree {
			case "":
			case same:
				numbers = append(numbers, fmt.Sprintf("%d %d 0 R", key, listed))
			default:
				numbers = append(numbers, fmt.Sprintf("%d %d 0 R", key, add(d.tree)))
			}
		}
		page := func(i int, content string) string {
			state := ""
			if tt.softMaskToo && i == 0 {
				state = fmt.Sprintf(" /ExtGState << /G << /SMask << /S /Alpha /G %d 0 R >> >> >>", tt.form)
			}
			return fmt.Sprintf("/Contents %d 0 R /Annots [%s] /Resources << /Font << /F 6 0 R >> /XObject << /X 7 0 R >>%s >>", 9+i, annots[i], state)
		}
		if tt.softMaskToo {
			tt.first = "/G gs 0 0 9 9 re f"
		}
		form := func(content, resources string) string {
			return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << "+resources+" >>", content)
		}
		data := pdftest.Annotated("/K ["+strings.Join(kids, " ")+"] /ParentTree << /Nums ["+strings.Join(numbers, " ")+"] >>",
			[]string{page(0, tt.first), page(1, tt.second)}, append(append([]string{
				"<< /Type /Font " + type1 + winAnsi + " >>", form(text("<0d>"), "/Font << /F 6 0 R >>"), form("/Y Do", "/XObject << /Y 7 0 R >>"),
				pdftest.Stream("", tt.first), pdftest.Stream("", tt.second),
			}, objects...), elements...)...)
		got, r := unicodeRule(t, data)
		at := 0
		if len(r.Findings) > 0 {
			at = r.Findings[0].Location.Page
		}
		if got != tt.want || at != tt.page {
			t.Errorf("%s: got %q on page %d, want %q on page %d", tt.name, got, at, tt.want, tt.page)
		}
	}
}

// The two clauses ask different things, so a finding says which one it is about. A font that
// 7.21.7 lets do without ToUnicode can still have a code with no character, which 7.2 asks for.
func TestUnicodeNamesTheClause(t *testing.T) {
	for _, tt := range []struct{ name, codes, font, want, clause string }{
		{"a font that needs a map", "(A)", type1 + " /Encoding << /Differences [65 /g1] >>", noMap, "7.21.7"},
		{"a font that needs none", "<0d>", type1 + winAnsi, noUnicode, "7.2"},
		{"a collection", "<0041>", cidFont("/Encoding /Identity-H", systemInfo("Adobe", "Japan1")), noCollection, "7.2"},
		{"a map that lacks a code", "<00410043>", cidFont("/Encoding /Identity-H /ToUnicode 14 0 R", ""), notInMap, "7.21.7"},
	} {
		got, r := unicodeRule(t, withMaps(text(tt.codes), tt.font, ""))
		if got != tt.want || !strings.HasPrefix(r.Findings[0].Message, "Clause "+tt.clause+": ") {
			t.Errorf("%s: %s %+v", tt.name, got, r.Findings)
		}
	}
}

// What a replacement leaves of an appearance moves no other finding: a font is on the first page
// that shows it, whichever annotation there replaces its text. A form without resources of its
// own has the fonts of each page, and each page has its own answer.
func TestUnicodeOfSharedAppearances(t *testing.T) {
	const needs = trueType + " /FontDescriptor 7 0 R"
	// Objects 4 to 6 are the pages, 7 the descriptor, 8 a font that needs a map, 9 one that
	// needs none, 10 the appearance, 11 the ToUnicode CMap of 8, which lacks the code, and then
	// for each page an annotation and the element that lists it.
	run := func(first, second, form string, elements ...string) rule.Result {
		var pages, kids, numbers, objects []string
		for i, entries := range elements {
			annot, element := 12+2*i, 13+2*i
			font := first
			if i > 0 {
				font = second
			}
			pages = append(pages, fmt.Sprintf("/Annots [%d 0 R] /Resources << /Font << /F %s >> >>", annot, font))
			kids = append(kids, fmt.Sprintf("%d 0 R", element))
			numbers = append(numbers, fmt.Sprintf("%d %d 0 R", i, element))
			objects = append(objects, fmt.Sprintf("<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /StructParent %d /AP << /N 10 0 R >> >>", i),
				fmt.Sprintf("<< /Type /StructElem /S /Annot /P 3 0 R%s /K << /Type /OBJR /Pg %d 0 R /Obj %d 0 R >> >>", entries, 4+i, annot))
		}
		for len(pages) < 3 {
			pages = append(pages, "")
		}
		_, r := unicodeRule(t, pdftest.Annotated("/K ["+strings.Join(kids, " ")+"] /ParentTree << /Nums ["+strings.Join(numbers, " ")+"] >>", pages,
			append([]string{"<< /Type /FontDescriptor /Flags 4 >>", "<< /Type /Font " + needs + " /ToUnicode 11 0 R >>", "<< /Type /Font " + type1 + winAnsi + " >>",
				pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+form, text("<0d>")),
				pdftest.Stream("", mapsAB+"endcmap")}, objects...)...))
		return r
	}
	const replaced, plain, empty = " /ActualText (x)", "", " /ActualText ()"
	found := func(r rule.Result) string {
		got := fmt.Sprintf("%d passed", r.Counts.Passed)
		for _, f := range r.Findings {
			got += fmt.Sprintf(", %s %s on page %d", f.Outcome, f.Code, f.Location.Page)
		}
		return got
	}
	// The fonts of the form are its own.
	const ownRequired, ownExempt = "/Resources << /Font << /F 8 0 R >> >>", "/Resources << /Font << /F 9 0 R >> >>"
	for _, tt := range []struct {
		name, form string
		elements   []string
		want       string
	}{
		{"required map, replaced first", ownRequired, []string{replaced, plain}, "0 passed, fail code-not-in-unicode-map on page 1"},
		{"replaced, doubt, plain", ownExempt, []string{replaced, empty, plain}, "0 passed, fail code-without-unicode on page 3"},
		{"replaced, plain, doubt", ownExempt, []string{replaced, plain, empty}, "0 passed, fail code-without-unicode on page 2"},
		{"plain, replaced, plain", ownExempt, []string{plain, replaced, plain}, "0 passed, fail code-without-unicode on page 1"},
		{"replaced, replaced, doubt", ownExempt, []string{replaced, replaced, empty}, "0 passed, undecided replacement-text-unknown on page 3"},
	} {
		if got := found(run("9 0 R", "9 0 R", tt.form, tt.elements...)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// Page 1 gives the form a font whose text is replaced there, page 2 one whose text is not.
	for _, tt := range []struct {
		name, first, second string
		elements            []string
		want                string
	}{
		{"the font of the replaced page needs a map", "8 0 R", "9 0 R", []string{replaced, plain}, "0 passed, fail code-not-in-unicode-map on page 1, fail code-without-unicode on page 2"},
		{"the font of the replaced page needs none", "9 0 R", "8 0 R", []string{replaced, plain}, "1 passed, fail code-not-in-unicode-map on page 2"},
	} {
		if got := found(run(tt.first, tt.second, "", tt.elements...)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// What the tree says about a form holds on the page that it names (ISO 32000-1, 14.7.4.3,
// Table 325), and ParentTree leads to one such element only. That settles nothing about a form
// when the element does not have it, or its page is unknown, or another element has the same
// there. All this holds also when that form is, is in, or has the text of a drawing that two
// pages share.
// Objects 4 and 5 are the pages, 6 the font, 7 the form that shows the code 13, 8 a form that
// shows 7, and then the annotations and their elements, and last the elements of 7.
func TestUnicodeOfReplacementByPage(t *testing.T) {
	const (
		text7            = " /ActualText (x)"
		plain            = " /E (x)"
		first, second    = 0, 1
		onPage1, onPage2 = 1, 2
		doubt            = "undecided " + facts.WhyReplacement
	)
	type spec struct {
		shape  string      // "" for the form as the appearance, "nested", "mcid", "mask", or "do" for a page that shows it as an artifact
		named  []int       // the pages that have an element for the form, or for content in it
		text   string      // of these elements
		linked bool        // ParentTree leads from the form to the last of them
		annots [2][]string // of each page, one for each annotation, with its text
	}
	var twist string // what makes the way through ParentTree uncertain
	run := func(s spec) (string, int) {
		var objects, kids, numbers []string
		var annots [2]string
		next, key := 9, 0
		add := func(object string) int {
			objects = append(objects, object)
			next++
			return next - 1
		}
		appearance := 7
		if s.shape == "nested" {
			appearance = 8
		}
		for page, texts := range s.annots {
			for _, entries := range texts {
				annot := add(fmt.Sprintf("<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /StructParent %d /AP << /N %d 0 R >> >>", key, appearance))
				element := add(fmt.Sprintf("<< /Type /StructElem /S /Annot /P 3 0 R%s /K << /Type /OBJR /Pg %d 0 R /Obj %d 0 R >> >>", entries, 4+page, annot))
				annots[page] += fmt.Sprintf("%d 0 R ", annot)
				kids = append(kids, fmt.Sprintf("%d 0 R", element))
				numbers = append(numbers, fmt.Sprintf("%d %d 0 R", key, element))
				key++
			}
		}
		last := 0
		for _, page := range s.named {
			k := fmt.Sprintf("<< /Type /OBJR /Pg %d 0 R /Obj 7 0 R >>", 4+page)
			if s.shape == "mcid" {
				k = fmt.Sprintf("<< /Type /MCR /Pg %d 0 R /Stm 7 0 R /MCID 0 >>", 4+page)
			}
			if twist == "no page" {
				k = strings.Replace(k, fmt.Sprintf("/Pg %d 0 R ", 4+page), "", 1)
			}
			last = add("<< /Type /StructElem /S /Span /P 3 0 R" + s.text + " /K " + k + " >>")
			kids = append(kids, fmt.Sprintf("%d 0 R", last))
			if twist == "two claims" {
				other := add("<< /Type /StructElem /S /Span /P 3 0 R /K " + k + " >>")
				kids = append(kids, fmt.Sprintf("%d 0 R", other))
			}
		}
		if twist == "another element" || twist == "another content" {
			k := "[]"
			if twist == "another content" {
				k = "<< /Type /MCR /Pg 4 0 R /Stm 7 0 R /MCID 1 >>"
			}
			last = add("<< /Type /StructElem /S /Span /P 3 0 R" + s.text + " /K " + k + " >>")
			kids = append(kids, fmt.Sprintf("%d 0 R", last))
		}
		body, link := text("<0d>"), ""
		if s.shape == "mcid" {
			body = "/P << /MCID 0 >> BDC " + body + " EMC"
		}
		if s.linked && s.shape == "mcid" {
			link, numbers = "/StructParents 9 ", append(numbers, fmt.Sprintf("9 [%d 0 R]", last))
		} else if s.linked {
			link, numbers = "/StructParent 9 ", append(numbers, fmt.Sprintf("9 %d 0 R", last))
		}
		var pages []string
		for page := range 2 {
			state := ""
			if s.shape == "mask" {
				state = " /ExtGState << /G << /SMask << /S /Alpha /G 7 0 R >> >> >>"
			}
			contents := ""
			if s.shape == "do" {
				state = " /XObject << /X 7 0 R >>"
				contents = fmt.Sprintf("/Contents %d 0 R ", add(pdftest.Stream("", "/Artifact BMC /X Do EMC")))
			}
			pages = append(pages, fmt.Sprintf("%s/Annots [%s] /Resources << /Font << /F 6 0 R >>%s >>", contents, annots[page], state))
		}
		form := func(entries, content string) string {
			return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+entries, content)
		}
		got, r := unicodeRule(t, pdftest.Annotated("/K ["+strings.Join(kids, " ")+"] /ParentTree << /Nums ["+strings.Join(numbers, " ")+"] >>", pages,
			append([]string{"<< /Type /Font " + type1 + winAnsi + " >>", form(link+"/Resources << /Font << /F 6 0 R >> >>", body),
				form("/Resources << /XObject << /Y 7 0 R >> >>", "/Y Do")}, objects...)...))
		if len(r.Findings) != 1 {
			return got, 0
		}
		return got, r.Findings[0].Location.Page
	}
	check := func(name string, s spec, want string, page int) {
		t.Helper()
		if got, at := run(s); got != want || at != page {
			t.Errorf("%s: got %q on page %d, want %q on page %d", name, got, at, want, page)
		}
	}
	two := [2][]string{{plain}, {plain}}
	for _, shape := range []string{"", "nested", "mcid"} {
		check(shape+" replaced on the first page", spec{shape, []int{first}, text7, false, two}, noUnicode, onPage2)
		check(shape+" replaced on the second page", spec{shape, []int{second}, text7, false, two}, noUnicode, onPage1)
		check(shape+" linked and replaced on the first page", spec{shape, []int{first}, text7, true, two}, noUnicode, onPage2)
		check(shape+" linked and replaced on the second page", spec{shape, []int{second}, text7, true, two}, noUnicode, onPage1)
		check(shape+" replaced on both pages", spec{shape, []int{first, second}, text7, true, two}, "pass", 0)
	}
	check("artifact replaced on the first page", spec{"do", []int{first}, text7, false, [2][]string{}}, noUnicode, onPage2)
	check("artifact linked and replaced on the first page", spec{"do", []int{first}, text7, true, [2][]string{}}, noUnicode, onPage2)
	check("artifact linked and replaced on the second page", spec{"do", []int{second}, text7, true, [2][]string{}}, noUnicode, onPage1)
	check("artifact replaced on both pages", spec{"do", []int{first, second}, text7, true, [2][]string{}}, "pass", 0)
	check("soft mask replaced on the first page", spec{"mask", []int{first}, text7, false, [2][]string{}}, useUnknown, onPage2)
	check("soft mask replaced on the second page", spec{"mask", []int{second}, text7, true, [2][]string{}}, useUnknown, onPage1)
	check("soft mask replaced on both pages", spec{"mask", []int{first, second}, text7, true, [2][]string{}}, "pass", 0)
	for _, twist = range []string{"no page", "two claims", "another element", "another content"} {
		for _, shape := range []string{"", "nested", "mcid"} {
			check(shape+" linked, "+twist, spec{shape, []int{second}, text7, true, two}, doubt, onPage1)
		}
	}
	twist = ""
	check("one element for two annotations of a page", spec{"", []int{first}, text7, true, [2][]string{{plain, plain}}}, "pass", 0)
	replaced := [2][]string{{text7}, {text7}}
	check("the annotations have the text and the form none", spec{"", []int{first, second}, plain, true, replaced}, "pass", 0)
	check("the annotations have the text and the form is not named", spec{"", nil, "", false, replaced}, "pass", 0)
	check("one annotation has the text and the form none", spec{"", []int{first, second}, plain, true, [2][]string{{text7}, {plain}}}, noUnicode, onPage2)
	check("the form has the text and the annotation none", spec{"", []int{first}, text7, true, [2][]string{{plain}}}, "pass", 0)
	check("one has the text of its annotation, one that of the form", spec{"", []int{second}, text7, false, [2][]string{{text7}, {plain}}}, "pass", 0)
}

// pageFonts are the findings of the Unicode rule as far as they say where they are.
func pageFonts(r rule.Result) string {
	var all []string
	for _, f := range r.Findings {
		all = append(all, fmt.Sprintf("%s %s p%d %s", f.Outcome, f.Code, f.Location.Page, f.Location.Font))
	}
	return strings.Join(all, ", ")
}

// twoFonts is a page that shows the code A with each of its fonts, in their order. Object 5 is a
// reference to itself, and the fonts follow it.
func twoFonts(replaced bool, fonts ...string) []byte {
	var names, content strings.Builder
	objects := []string{"5 0 R"}
	for i, entries := range fonts {
		fmt.Fprintf(&names, "/F%d %d 0 R ", i, 6+i)
		fmt.Fprintf(&content, "BT /F%d 9 Tf (A) Tj ET ", i)
		objects = append(objects, "<< /Type /Font "+entries+" >>")
	}
	text := content.String()
	if replaced {
		text = "/Span << /ActualText (x) >> BDC " + text + "EMC"
	}
	page := fmt.Sprintf("/Contents %d 0 R /Resources << /Font << %s>> >>", 6+len(fonts), names.String())
	return pdftest.Annotated("", []string{page}, append(objects, pdftest.Stream("", text))...)
}

const symbolicFont = " /BaseFont /S /FontDescriptor << /Type /FontDescriptor /FontName /S /Flags 4 >>"

// badName needs a ToUnicode CMap for certain: its only glyph name is not listed.
const badName = "/Subtype /Type1 /BaseFont /Bad /Encoding << /Differences [65 /g1] >>"

// An unknown base encoding is named as the reason, also when Differences names every code that
// text shows, so that no code has one. What another font proves stays.
func TestUnicodeOfAnUnknownBaseEncoding(t *testing.T) {
	const (
		loop    = " /Encoding << /BaseEncoding 5 0 R /Differences [65 /A] >>"
		missing = " /Encoding << /BaseEncoding 99 0 R /Differences [65 /A] >>"
		g1      = " /Encoding << /BaseEncoding 5 0 R /Differences [65 /g1] >>"
		unknown = "undecided object-unreadable p1 S"
		fail    = "fail unicode-map-missing p1 Bad"
	)
	damage := func(data []byte) []byte {
		return bytes.Replace(data, []byte("startxref\n"), []byte("startxref\n1"), 1)
	}
	font := func(subtype, encoding string) string { return "/Subtype /" + subtype + symbolicFont + encoding }
	for _, tt := range []struct {
		name string
		data []byte
		want string
	}{
		{"Type 1", twoFonts(false, font("Type1", loop)), unknown},
		{"multiple master", twoFonts(false, font("MMType1", loop)), unknown},
		{"symbolic TrueType", twoFonts(false, font("TrueType", loop)), unknown},
		{"Type 3", twoFonts(false, font("Type3", loop+" /CharProcs << >>")), unknown},
		{"replaced", twoFonts(true, font("Type1", loop)), unknown},
		{"a name that is not listed, replaced", twoFonts(true, font("Type1", g1)), unknown},
		{"a name that is not listed", twoFonts(false, font("Type1", g1)), "fail code-without-unicode p1 S"},
		{"a missing object in a damaged file", damage(twoFonts(false, font("Type1", missing))), "undecided object-missing p1 S"},
		{"a missing object in a complete file", twoFonts(false, font("Type1", missing)), ""},
		{"before a proven failure", twoFonts(false, font("Type1", loop), badName), unknown + ", " + fail},
		{"after a proven failure", twoFonts(false, badName, font("Type1", loop)), fail + ", " + unknown},
	} {
		_, r := unicodeRule(t, tt.data)
		if got := pageFonts(r); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Only Type 1 and Type 3 fonts are exempt by their glyph names (ISO 14289-1, 7.21.7), with
// multiple master fonts as Type 1 (ISO 32000-1, 9.6.2.3). Listed names settle nothing about
// another Subtype. The other exemptions, a map with the code and 7.2 stay as they are.
func TestUnicodeGlyphNamesAndSubtype(t *testing.T) {
	const (
		listed  = " /Encoding << /Differences [65 /A] >>"
		g1      = " /Encoding << /Differences [65 /g1] >>"
		unknown = "undecided type-missing p1 S"
		fail    = "fail unicode-map-missing p1 Bad"
	)
	font := func(subtype, more string) string {
		if subtype != "" {
			subtype = "/Subtype /" + subtype
		}
		return subtype + symbolicFont + more
	}
	// The CMap has the codes A and B.
	mapped := func(subtype, number, code string) []byte {
		return withMaps(text("("+code+")"), font(subtype, " /Encoding << /Differences ["+number+" /"+code+"] >> /ToUnicode 9 0 R"), "")
	}
	for _, tt := range []struct {
		name string
		data []byte
		want string
	}{
		{"unknown", twoFonts(false, font("Foo", listed)), unknown},
		{"none", twoFonts(false, font("", listed)), unknown},
		{"a CIDFont used as a font", twoFonts(false, font("CIDFontType2", listed)), unknown},
		{"unknown, replaced", twoFonts(true, font("Foo", listed)), unknown},
		{"unknown, a name that is not listed", twoFonts(false, font("Foo", g1)), "fail code-without-unicode p1 S"},
		{"unknown, a name that is not listed, replaced", twoFonts(true, font("Foo", g1)), unknown},
		{"unknown with a predefined encoding", twoFonts(false, font("Foo", " /Encoding /WinAnsiEncoding")), ""},
		{"unknown with a map", mapped("Foo", "65", "A"), ""},
		{"unknown with a map that lacks the code", mapped("Foo", "67", "C"), unknown},
		{"Type 1 with a map that lacks the code", mapped("Type1", "67", "C"), ""},
		{"Type 1", twoFonts(false, font("Type1", listed)), ""},
		{"multiple master", twoFonts(false, font("MMType1", listed)), ""},
		{"Type 3", twoFonts(false, font("Type3", listed+" /CharProcs << >>")), ""},
		{"before a proven failure", twoFonts(false, font("Foo", listed), badName), unknown + ", " + fail},
		{"after a proven failure", twoFonts(false, badName, font("Foo", listed)), fail + ", " + unknown},
	} {
		_, r := unicodeRule(t, tt.data)
		if got := pageFonts(r); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A name that Differences may give a code on a predefined base settles nothing about the
// exemption by that encoding, also when an ActualText replaces the text, which excuses 7.2
// and never 7.21.7.
func TestUnicodeOfUnknownNamesOnAPredefinedBase(t *testing.T) {
	const fail = "fail unicode-map-missing p1 Bad"
	winBase := func(subtype, differences string) string {
		return "/Subtype /" + subtype + symbolicFont + " /Encoding << /BaseEncoding /WinAnsiEncoding /Differences " + differences + " >>"
	}
	type row struct {
		name string
		data []byte
		want string
	}
	var rows []row
	// Object 5 is a reference to itself, and there is no object 99.
	for name, unknown := range map[string]struct{ differences, why string }{
		"two names for a code":      {"[65 /g1 65 /g2]", "attribute-conflict"},
		"a name that is a loop":     {"[65 5 0 R]", "object-unreadable"},
		"a name that is not there":  {"[65 99 0 R]", "encoding-unknown"},
		"an array that is a loop":   {"5 0 R", "object-unreadable"},
		"no array":                  {"(x)", "wrong-type"},
		"a name that is not listed": {"[65 /g1]", ""},
	} {
		for _, replaced := range []bool{false, true} {
			want := "undecided " + unknown.why + " p1 S"
			if unknown.why == "" {
				want = "undecided predefined-encoding-changed p1 S"
				if !replaced {
					want = "fail code-without-unicode p1 S"
				}
			}
			rows = append(rows, row{fmt.Sprintf("%s, replaced %v", name, replaced), twoFonts(replaced, winBase("Type1", unknown.differences)), want})
		}
	}
	const conflict, unknown = "[65 /g1 65 /g2]", "undecided attribute-conflict p1 S"
	rows = append(rows,
		row{"multiple master", twoFonts(true, winBase("MMType1", conflict)), unknown},
		row{"another Subtype", twoFonts(true, winBase("Foo", conflict)), unknown},
		row{"TrueType", twoFonts(true, winBase("TrueType", conflict)), ""},
		row{"listed names", twoFonts(true, winBase("Type1", "[65 /A]")), ""},
		row{"a map with the code", withMaps("/Span << /ActualText (x) >> BDC "+text("(A)")+" EMC", winBase("Type1", conflict)+" /ToUnicode 9 0 R", ""), ""},
		row{"a map without the code", withMaps("/Span << /ActualText (x) >> BDC "+text("(C)")+" EMC", winBase("Type1", "[67 /g1 67 /g2]")+" /ToUnicode 9 0 R", ""), "undecided attribute-conflict p1 S"},
		row{"before a proven failure", twoFonts(true, winBase("Type1", conflict), badName), unknown + ", " + fail},
		row{"after a proven failure", twoFonts(true, badName, winBase("Type1", conflict)), fail + ", " + unknown},
	)
	for _, tt := range rows {
		_, r := unicodeRule(t, tt.data)
		if got := pageFonts(r); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		for _, f := range r.Findings {
			if f.Code != "code-without-unicode" && !strings.HasPrefix(f.Message, "Clause 7.21.7: ") {
				t.Errorf("%s: %q", tt.name, f.Message)
			}
		}
	}
}

// When it is not known whether a font is exempt, the finding still shows the codes that its
// ToUnicode CMap lacks, and the page where the first of them is. Without a CMap there are no
// codes to show.
func TestUnicodeMissingCodesOfAnOpenExemption(t *testing.T) {
	const names = " /Encoding << /Differences [65 /A 67 /C] >>"
	// Objects 4 to 6 are the pages, then their content, the font, its CMap and a loop.
	build := func(font string) []byte {
		var pages, objects []string
		for i, code := range []string{"(A)", "(A)", "(C)"} {
			pages = append(pages, fmt.Sprintf("/Contents %d 0 R /Resources << /Font << /F 10 0 R >> >>", 7+i))
			objects = append(objects, pdftest.Stream("", text(code)))
		}
		cmap := pdftest.Stream("", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <41> <0041> endbfchar endcmap")
		return pdftest.Annotated("", pages, append(objects, "<< /Type /Font "+font+" >>", cmap, "12 0 R")...)
	}
	for _, tt := range []struct{ name, font, want, codes string }{
		{"another Subtype", "/Subtype /Foo" + symbolicFont + names + " /ToUnicode 11 0 R", "undecided type-missing p3 S", "[0x43]"},
		{"an unknown base", "/Subtype /Type1" + symbolicFont + " /Encoding << /BaseEncoding 12 0 R /Differences [65 /A 67 /C] >> /ToUnicode 11 0 R", "undecided object-unreadable p3 S", "[0x43]"},
		{"another Subtype without a map", "/Subtype /Foo" + symbolicFont + names, "undecided type-missing p1 S", "<nil>"},
		{"an unknown base without a map", "/Subtype /Type1" + symbolicFont + " /Encoding << /BaseEncoding 12 0 R /Differences [65 /A 67 /C] >>", "undecided object-unreadable p1 S", "<nil>"},
	} {
		_, r := unicodeRule(t, build(tt.font))
		if got := pageFonts(r); got != tt.want {
			t.Fatalf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if got := fmt.Sprint(r.Findings[0].Facts["codes"]); got != tt.codes {
			t.Errorf("%s: codes %s, want %s", tt.name, got, tt.codes)
		}
	}
}
