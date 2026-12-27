package fonts

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// cmapRules runs the rules of cmap.go: EmbeddedCMap, SameWritingMode and
// PredefinedReferences. An answer is the outcome and the codes of the findings.
func cmapRules(t *testing.T, data []byte) ([3]string, [3]rule.Result) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	var got [3]string
	var results [3]rule.Result
	for i, run := range []func(context.Context, *facts.Document) (rule.Result, error){EmbeddedCMap, SameWritingMode, PredefinedReferences} {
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

// cmapData is a CMap file with these definitions.
func cmapData(definitions string) string {
	return "/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CMapName /Sample def /CMapType 1 def " + definitions +
		" 1 begincodespacerange <0000> <FFFF> endcodespacerange 1 begincidrange <0000> <FFFF> 0 endcidrange endcmap CMapName currentdict /CMap defineresource pop end end"
}

// cmap is a stream with these entries and a CMap file with these definitions.
func cmap(entries, definitions string) string {
	return pdftest.Stream("/Type /CMap /CMapName /Sample "+entries, cmapData(definitions))
}

// namedCMap has this name in its dictionary and data.
func namedCMap(name, entries, definitions string) string {
	return pdftest.Stream("/Type /CMap /CMapName /"+name+" "+entries, strings.Replace(cmapData(definitions), "/Sample", "/"+name, 1))
}

func composite(encoding string) string {
	return "/Subtype /Type0 /BaseFont /Sample " + encoding + " /DescendantFonts [<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Sample >>]"
}

const (
	notEmbeddedCMap = "fail cmap-not-embedded"
	invalidCMap     = "fail cmap-invalid"
	noBaseCMap      = "fail base-cmap-not-embedded"
	otherModes      = "fail writing-modes-differ"
	unidentified    = "undecided base-cmap-not-identified"
	unclearBase     = "undecided base-cmap-name-unclear"
	otherReference  = "fail cmap-reference-not-predefined"
	unclearSyntax   = "undecided cmap-syntax-unknown"
	unreadableCMap  = "undecided " + facts.WhyUnreadable
)

// These have to be all names of Table 118 and no others that a producer may know.
func TestPredefinedCMaps(t *testing.T) {
	if len(predefined) != 61 || len(slices.Compact(slices.Sorted(slices.Values(predefined)))) != 61 {
		t.Errorf("%d names", len(predefined))
	}
	for _, name := range append([]string{"Identity-H", "Identity-V", "H", "V", "90ms-RKSJ-V", "Identity#2DH"}, predefined...) {
		if got, _ := cmapRules(t, onePage(show, composite("/Encoding /"+name), "", resources)); got != [3]string{"pass", idle, idle} {
			t.Errorf("%s: %q", name, got)
		}
	}
	// The last ones are in later standards or in the collections of Adobe only.
	for _, name := range []string{"", "h", "Identity", "identity-h", "Identity-H ", "WinAnsiEncoding", "83pv-RKSJ-V", "90pv-RKSJ-V", "KSCpc-EUC-V", "UniJIS-UTF8-H", "UniJIS2004-UTF16-H", "UniJISX0213-UTF32-H", "Adobe-Japan1-UCS2", "GBT-H", "Hojo-H", "Adobe-Korea1-2"} {
		written := strings.ReplaceAll(name, " ", "#20")
		if got, _ := cmapRules(t, onePage(show, composite("/Encoding /"+written), "", resources)); got != [3]string{notEmbeddedCMap, idle, "undecided cmap-not-embedded"} {
			t.Errorf("%q: %q", name, got)
		}
	}
}

// Object 9 is the stream in Encoding, 10 a reference to itself, 11 another CMap named Other,
// 12 one with the name of a predefined one in its dictionary only, 13 no CMap, 14 the name H,
// 15 a CMap without a name, 16 one whose name is not clear, 17 one named H in both places, and 99 does not exist.
func TestCMapOfAFont(t *testing.T) {
	const embedded = "/Encoding 9 0 R"
	ok := [3]string{"pass", "pass", "pass"}
	for _, tt := range []struct {
		name, encoding, stream string
		want                   [3]string // embedded, writing mode, references
	}{
		{"none", "", "null", [3]string{"fail cmap-missing", idle, idle}},
		{"null", "/Encoding null", "null", [3]string{"fail cmap-missing", idle, idle}},
		{"undefined", "/Encoding 99 0 R", "null", [3]string{"fail cmap-missing", idle, idle}},
		{"unreadable", "/Encoding 10 0 R", "null", [3]string{unreadableCMap, unreadableCMap, unreadableCMap}},
		{"indirect name", "/Encoding 14 0 R", "null", [3]string{"pass", idle, idle}},
		{"string", "/Encoding (Identity-H)", "null", [3]string{invalidCMap, idle, idle}},
		{"array", "/Encoding [/Identity-H]", "null", [3]string{invalidCMap, idle, idle}},
		{"dictionary without data", embedded, "<< /Type /CMap /CMapName /Identity-H >>", [3]string{invalidCMap, idle, idle}},

		{"embedded", embedded, cmap("", ""), ok},
		{"without Type and CMapName", embedded, pdftest.Stream("", cmapData("")), ok},
		{"empty data", embedded, pdftest.Stream("/Type /CMap /CMapName /Identity-H", ""), [3]string{invalidCMap, idle, idle}},
		{"other data", embedded, pdftest.Stream("/Type /CMap /CMapName /Sample /WMode 1", "BT (begincmap) Tj ET"), [3]string{invalidCMap, idle, idle}},
		{"other data that cannot be understood", embedded, pdftest.Stream("/Type /CMap /CMapName /Sample", ")"), [3]string{unreadableCMap, unreadableCMap, unreadableCMap}},
		{"unknown format", embedded, pdftest.Stream("/Type /CMap /Filter /DCTDecode", cmapData("")), [3]string{unreadableCMap, unreadableCMap, unreadableCMap}},
		{"damaged data", embedded, pdftest.Stream("/Type /CMap /Filter /FlateDecode", cmapData("")), [3]string{unreadableCMap, unreadableCMap, unreadableCMap}},
		{"data in another file", embedded, cmap("/F (other)", ""), [3]string{"fail cmap-external", idle, "undecided cmap-external"}},

		{"both horizontal", embedded, cmap("/WMode 0", "/WMode 0 def"), ok},
		{"both vertical", embedded, cmap("/WMode 1", "/WMode 1 def"), ok},
		{"both the same wrong number", embedded, cmap("/WMode 2", "/WMode 2 def"), ok},
		{"horizontal, none in the data", embedded, cmap("/WMode 0", ""), ok},
		{"horizontal, none in the dictionary", embedded, cmap("", "/WMode 0 def"), ok},
		{"horizontal, null in the dictionary", embedded, cmap("/WMode null", "/WMode 0 def"), ok},
		{"vertical in the dictionary", embedded, cmap("/WMode 1", "/WMode 0 def"), [3]string{"pass", otherModes, "pass"}},
		{"vertical in the data", embedded, cmap("/WMode 0", "/WMode 1 def"), [3]string{"pass", otherModes, "pass"}},
		{"vertical in the dictionary, none in the data", embedded, cmap("/WMode 1", ""), [3]string{"pass", otherModes, "pass"}},
		{"vertical in the data, none in the dictionary", embedded, cmap("", "/WMode 1 def"), [3]string{"pass", otherModes, "pass"}},
		{"dictionary has no integer", embedded, cmap("/WMode 0.0", "/WMode 0 def"), [3]string{"pass", "fail writing-mode-invalid", "pass"}},
		{"dictionary unreadable", embedded, cmap("/WMode 10 0 R", "/WMode 0 def"), [3]string{"pass", unreadableCMap, "pass"}},
		{"calculated in the data", embedded, cmap("/WMode 0", "/WMode 1 dup pop def"), [3]string{"pass", unclearSyntax, "pass"}},
		{"unknown operator", embedded, cmap("/WMode 0", "/A (B) foo"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"mistake after the WMode", embedded, cmap("/WMode 0", "/WMode 1 def )"), [3]string{unreadableCMap, unreadableCMap, unreadableCMap}},
		{"another WMode by a calculated name", embedded, cmap("/WMode 0", "/WMode 0 def (WMode) cvn 1 def"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"the same, other dictionary", embedded, cmap("/WMode 1", "/WMode 0 def (WMode) cvn 1 def"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"another WMode by a string", embedded, cmap("/WMode 0", "/WMode 0 def (WMode) 1 def"), [3]string{"pass", unclearSyntax, "pass"}},
		{"the same, other dictionary", embedded, cmap("/WMode 1", "/WMode 0 def (WMode) 1 def"), [3]string{"pass", unclearSyntax, "pass"}},
		{"calculated name after another base", embedded, cmap("/WMode 0", "/Other usecmap (WMode) cvn 1 def"), [3]string{noBaseCMap, unclearSyntax, otherReference}},
		{"calculated name before another base", embedded, cmap("/WMode 0", "(WMode) cvn 1 def /Other usecmap"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"usecmap with another meaning", embedded, cmap("", "/usecmap /pop load def /Other usecmap"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"the same, base in the dictionary", embedded, cmap("/UseCMap /Other", "/usecmap /pop load def /Other usecmap"), [3]string{noBaseCMap, unclearSyntax, otherReference}},
		{"another predefined base in the data", embedded, cmap("/UseCMap /KSC-EUC-H", "/KSCms-UHC-H usecmap"), [3]string{unidentified, "pass", "pass"}},
		{"another predefined base in the data, one missing", embedded, cmap("/UseCMap /Other", "/H usecmap"), [3]string{noBaseCMap, "pass", otherReference}},
		{"two predefined bases in the data", embedded, cmap("/UseCMap /H", "/H usecmap /V usecmap"), [3]string{unidentified, "pass", "pass"}},
		{"predefined base in the data, no CMap in the dictionary", embedded, cmap("/UseCMap 5", "/H usecmap"), [3]string{unidentified, "pass", "fail cmap-reference-invalid"}},
		{"predefined base in the data, unreadable one in the dictionary", embedded, cmap("/UseCMap 10 0 R", "/H usecmap"), [3]string{unreadableCMap, unreadableCMap, unreadableCMap}},
		{"form feed in a comment before a WMode", embedded, cmap("/WMode 0", "% x\f/WMode 1 def\n"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"form feed in a comment before a reference", embedded, cmap("", "% x\f/Missing usecmap\n"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"form feed in a comment, base in the dictionary", embedded, cmap("/UseCMap /Other", "% x\f/Missing usecmap\n"), [3]string{noBaseCMap, unclearSyntax, otherReference}},
		{"def redefined by a string", embedded, cmap("/WMode 0", "(def) {} def /WMode 1 def"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"the same, other dictionary", embedded, cmap("/WMode 1", "(def) {} def /WMode 1 def"), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"reference in a procedure after a stray bracket", embedded, cmap("", "] { /Missing usecmap } ["), [3]string{unclearSyntax, unclearSyntax, unclearSyntax}},
		{"reference before a stray bracket", embedded, cmap("", "/Other usecmap ] ["), [3]string{noBaseCMap, unclearSyntax, otherReference}},
		{"named WMode", embedded, namedCMap("WMode", "/WMode 0", "/WMode 0 def"), ok},
		{"named WMode, other modes", embedded, namedCMap("WMode", "/WMode 1", "/WMode 0 def"), [3]string{"pass", otherModes, "pass"}},
		{"named usecmap", embedded, namedCMap("usecmap", "", ""), ok},

		{"predefined base", embedded, cmap("/UseCMap /H", "/H usecmap"), ok},
		{"predefined base in the dictionary", embedded, cmap("/UseCMap /H", ""), ok},
		{"predefined base in the data", embedded, cmap("", "/H usecmap"), [3]string{unidentified, "pass", "pass"}},
		{"null base", embedded, cmap("/UseCMap null", ""), ok},
		{"other base", embedded, cmap("/UseCMap /Other", "/Other usecmap"), [3]string{noBaseCMap, "pass", otherReference}},
		{"other base in the dictionary", embedded, cmap("/UseCMap /Other", ""), [3]string{noBaseCMap, "pass", otherReference}},
		{"other base in the data", embedded, cmap("", "/Other usecmap"), [3]string{noBaseCMap, "pass", otherReference}},
		{"other base in the data only", embedded, cmap("/UseCMap /H", "/Other usecmap"), [3]string{noBaseCMap, "pass", otherReference}},
		{"other base, unreadable data", embedded, pdftest.Stream("/UseCMap /Other /Filter /DCTDecode", ""), [3]string{noBaseCMap, unreadableCMap, otherReference}},
		{"other base, data in another file", embedded, cmap("/F (other) /UseCMap /Other", ""), [3]string{"fail cmap-external", idle, otherReference}},
		{"base that is not named", embedded, cmap("", "(H) usecmap"), [3]string{unclearSyntax, "pass", unclearSyntax}},
		{"base of another type", embedded, cmap("/UseCMap 5", ""), [3]string{"pass", "pass", "fail cmap-reference-invalid"}},
		{"unreadable base", embedded, cmap("/UseCMap 10 0 R", ""), [3]string{unreadableCMap, unreadableCMap, unreadableCMap}},
		{"unreadable base, another in the data", embedded, cmap("/UseCMap 10 0 R", "/Other usecmap"), [3]string{unreadableCMap, unreadableCMap, otherReference}},
		{"embedded base", embedded, cmap("/UseCMap 11 0 R", "/Other usecmap"), [3]string{"pass", otherModes, otherReference}},
		{"embedded base, another in the data", embedded, cmap("/UseCMap 11 0 R", "/Missing usecmap"), [3]string{"fail base-cmaps-differ", otherModes, otherReference}},
		{"embedded base, predefined one in the data", embedded, cmap("/UseCMap 11 0 R", "/H usecmap"), [3]string{unidentified, otherModes, otherReference}},
		{"embedded base with two names", embedded, cmap("/UseCMap 12 0 R", "/Sample usecmap"), [3]string{unclearBase, "pass", otherReference}},
		{"embedded base with two others", embedded, cmap("/UseCMap 12 0 R", "/Missing usecmap"), [3]string{"fail base-cmaps-differ", "pass", otherReference}},
		{"embedded base without a name, one in the data", embedded, cmap("/UseCMap 15 0 R", "/Missing usecmap"), [3]string{unclearBase, "pass", otherReference}},
		{"embedded base, one name unclear", embedded, cmap("/UseCMap 16 0 R", "/Missing usecmap"), [3]string{unclearBase, "pass", otherReference}},
		{"embedded base with the name of a predefined one", embedded, cmap("/UseCMap 12 0 R", "/H usecmap"), [3]string{unclearBase, "pass", "undecided cmap-reference-copy"}},
		{"embedded base with a predefined name twice", embedded, cmap("/UseCMap 17 0 R", "/H usecmap"), [3]string{"pass", "pass", "undecided cmap-reference-copy"}},
		{"embedded base without a name", embedded, cmap("/UseCMap 13 0 R", ""), [3]string{invalidCMap, "pass", otherReference}},
		{"builds on itself", embedded, cmap("/UseCMap 9 0 R", ""), [3]string{"pass", "pass", otherReference}},
	} {
		data := onePage(show, composite(tt.encoding), "", resources, tt.stream, "10 0 R",
			namedCMap("Other", "", "/WMode 1 def"), pdftest.Stream("/Type /CMap /CMapName /H", cmapData("")), pdftest.Stream("", ""), "/H",
			pdftest.Stream("", "begincmap endcmap"), pdftest.Stream("/CMapName /Other", "begincmap /CMapName (Missing) def endcmap"), namedCMap("H", "", ""))
		if got, _ := cmapRules(t, data); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A wrong CMap further down fails too, and a circle or long chain ends.
func TestCMapsThatBuildOnOthers(t *testing.T) {
	chain := func(length int, last string) []byte {
		objects := []string{}
		for i := range length - 1 {
			objects = append(objects, pdftest.Stream(fmt.Sprintf("/CMapName /H /UseCMap %d 0 R", 10+i), cmapData("")))
		}
		return onePage(show, composite("/Encoding 9 0 R"), "", resources, append(objects, pdftest.Stream(last, cmapData("")))...)
	}
	const undecided = "undecided cmap-reference-copy"
	for _, tt := range []struct {
		name   string
		length int
		last   string
		want   [3]string
	}{
		{"three", 3, "/CMapName /H", [3]string{"pass", "pass", undecided}},
		{"three, other base", 3, "/CMapName /H /UseCMap /Other", [3]string{noBaseCMap, "pass", otherReference}},
		{"three, other writing mode", 3, "/CMapName /H /WMode 1", [3]string{"pass", otherModes, undecided}},
		{"circle", 3, "/CMapName /H /UseCMap 10 0 R", [3]string{"pass", "pass", undecided}},
		{"longest", 8, "/CMapName /H /WMode 1", [3]string{"pass", otherModes, undecided}},
		{"longer", 9, "/CMapName /H /WMode 1", [3]string{"undecided cmap-chain-limit", "undecided cmap-chain-limit", undecided}},
	} {
		if got, _ := cmapRules(t, chain(tt.length, tt.last)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Nothing says which of two values counts.
func TestCMapEntryWrittenTwice(t *testing.T) {
	const twice = "undecided " + facts.WhyDuplicateKey
	for entries, want := range map[string][3]string{
		"/WMode 0 /WMode 1":             {unreadableCMap, unreadableCMap, unreadableCMap}, // the reader refuses the data then
		"/UseCMap /H /UseCMap /Other":   {unreadableCMap, unreadableCMap, twice},
		"/UseCMap /Other /WMode 0 /A 1": {noBaseCMap, "pass", otherReference},
	} {
		if got, _ := cmapRules(t, onePage(show, composite("/Encoding 9 0 R"), "", resources, cmap(entries, ""))); got != want {
			t.Errorf("%s: got %q, want %q", entries, got, want)
		}
	}
}

// 7.21.1 applies the clause to every font that text uses, also in mode 3. Other fonts have no
// such CMap, and a ToUnicode CMap is not one.
func TestCMapsByFontAndUse(t *testing.T) {
	const bad = "/Encoding 9 0 R"
	broken := cmap("/WMode 1 /UseCMap /Other", "")
	wrong, nothing := [3]string{noBaseCMap, otherModes, otherReference}, [3]string{idle, idle, idle}
	perhaps := [3]string{useUnknown, useUnknown, useUnknown}
	noType := "undecided " + facts.WhyNoType
	pattern := "/Resources << /Pattern << /P 10 0 R >> >>"
	for _, tt := range []struct {
		name, content, font, page string
		want                      [3]string
	}{
		{"shown", show, composite(bad), resources, wrong},
		{"invisible", "BT /F 9 Tf 3 Tr (A) Tj ET", composite(bad), resources, wrong},
		{"no characters", "BT /F 9 Tf () Tj ET", composite(bad), resources, nothing},
		{"only in the resources", "", composite(bad), resources, nothing},
		{"pattern", "", composite(bad), pattern, perhaps},
		{"pattern, right", "", composite("/Encoding /Identity-V"), pattern, [3]string{"pass", idle, idle}},
		{"simple font", show, trueType + " " + bad, resources, nothing},
		{"no type", show, "/BaseFont /Sample " + bad, resources, [3]string{noType, noType, noType}},
		{"ToUnicode", show, composite("/Encoding /Identity-H /ToUnicode 9 0 R"), resources, [3]string{"pass", idle, "undecided tounicode-reference"}},
		{"ToUnicode with a name", show, composite("/Encoding /Identity-H /ToUnicode /Other"), resources, [3]string{"pass", idle, idle}},
	} {
		if got, _ := cmapRules(t, onePage(tt.content, tt.font, "", tt.page, broken, pdftest.Stream("/PatternType 1 "+resources, show))); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// An embedded base can be a copy of the predefined CMap whose name it has, unless something
// shows that it is not. Its mappings are not looked at.
func TestCopyOfAPredefinedCMap(t *testing.T) {
	const perhaps, not = "undecided cmap-reference-copy", otherReference
	for _, tt := range []struct{ name, base, want string }{
		{"horizontal", namedCMap("Identity-H", "/WMode 0", "/WMode 0 def"), perhaps},
		{"horizontal by default", namedCMap("Identity-H", "", ""), perhaps},
		{"vertical", namedCMap("Identity-V", "/WMode 1", "/WMode 1 def"), perhaps},
		{"vertical name, horizontal", namedCMap("Identity-V", "/WMode 0", "/WMode 0 def"), not},
		{"vertical name, horizontal by default", namedCMap("V", "", ""), not},
		{"horizontal name, vertical", namedCMap("90ms-RKSJ-H", "/WMode 1", "/WMode 1 def"), not},
		{"vertical name, horizontal data", namedCMap("Identity-V", "/WMode 1", "/WMode 0 def"), not},
		{"vertical name, no mode in the data", namedCMap("Identity-V", "/WMode 1", ""), not},
		{"horizontal name, vertical data", namedCMap("Identity-H", "/WMode 0", "/WMode 1 def"), not},
		{"vertical name, horizontal data, unreadable dictionary", namedCMap("Identity-V", "/WMode 11 0 R", "/WMode 0 def"), not},
		{"vertical name, horizontal data, no integer in the dictionary", namedCMap("Identity-V", "/WMode /A", "/WMode 0 def"), not},
		{"vertical name, unclear data, horizontal dictionary", namedCMap("Identity-V", "/WMode 0", "/WMode 0 def foo"), perhaps},
		{"vertical name, horizontal dictionary only", namedCMap("Identity-V", "/WMode 0", "/WMode 1 def"), perhaps},
		{"vertical name, unclear mode", namedCMap("Identity-V", "/WMode 0", "/WMode 0 def (WMode) 1 def"), perhaps},
		{"vertical name, unreadable data", pdftest.Stream("/CMapName /Identity-V /Filter /DCTDecode", ""), perhaps},
		{"no CMap", pdftest.Stream("/CMapName /Identity-H", ""), not},
		{"two predefined names, one possible", strings.Replace(namedCMap("H", "", ""), "/H", "/V", 1), perhaps},
		{"name in the data only", pdftest.Stream("", "begincmap /CMapName /H def endcmap"), perhaps},
		{"name in the data only, vertical", pdftest.Stream("/WMode 1", "begincmap /CMapName /H def /WMode 1 def endcmap"), not},
		{"vertical name, horizontal, another name unclear", pdftest.Stream("/CMapName /V", "begincmap /CMapName (H) def endcmap"), "undecided cmap-reference-unnamed"},
	} {
		if got, _ := cmapRules(t, onePage(show, composite("/Encoding 9 0 R"), "", resources, cmap("/UseCMap 10 0 R", ""), tt.base, "11 0 R")); got[2] != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got[2], tt.want)
		}
	}
}

// The clause does not say whether it is about ToUnicode, so a reference there that would be
// wrong elsewhere is undecided. Nothing else in ToUnicode has an answer.
func TestToUnicodeReferences(t *testing.T) {
	const reference = "undecided tounicode-reference"
	for _, tt := range []struct{ name, stream, want string }{
		{"none", cmap("", ""), idle},
		{"predefined", cmap("/UseCMap /H", "/H usecmap"), idle},
		{"other writing modes", cmap("/WMode 1", "/WMode 0 def"), idle},
		{"embedded", cmap("/UseCMap 10 0 R", "/Other usecmap"), reference},
		{"embedded, in the dictionary", cmap("/UseCMap 10 0 R", ""), reference},
		{"only in the data", cmap("", "/Other usecmap"), reference},
		{"another name", cmap("/UseCMap /Other", ""), reference},
		{"no name", cmap("/UseCMap 5", ""), reference},
		{"perhaps a copy", cmap("/UseCMap 11 0 R", ""), "undecided cmap-reference-copy"},
		{"unclear", cmap("", "(Other) usecmap"), unclearSyntax},
		{"calculated", cmap("", "/Other <757365636D6170> cvx exec"), unclearSyntax},
		{"in a procedure", cmap("", "{ /Other usecmap } exec"), unclearSyntax},
		{"unclear in the data, base in the dictionary", cmap("/UseCMap /Other", "foo"), reference},
		{"put together", cmap("", "/Other 7 string dup 0 (use) putinterval dup 3 (cmap) putinterval cvn cvx exec"), unclearSyntax},
		{"name with spaces", pdftest.Stream("", strings.Replace(cmapData(""), "/Sample", "/A B C", 1)), unclearSyntax},
		{"without begincmap", pdftest.Stream("/UseCMap /Other", ""), reference},
		{"without begincmap, unclear", pdftest.Stream("", "foo"), unclearSyntax},
		{"definitions in a dictionary", cmap("", "/CIDSystemInfo << /Registry (A) def /Ordering (B) def /Supplement 0 def >> def"), idle},
		{"unreadable", pdftest.Stream("/Filter /DCTDecode", ""), unreadableCMap},
		{"unreadable, with a base", pdftest.Stream("/UseCMap /Other /Filter /DCTDecode", ""), reference},
		{"no CMap", pdftest.Stream("", ""), idle},
		{"no stream", "/Other", idle},
		{"no value", "null", idle},
	} {
		run := func(encoding, content, page string) [3]string {
			got, _ := cmapRules(t, onePage(content, composite(encoding+" /ToUnicode 9 0 R"), "", page, tt.stream, namedCMap("Other", "", ""), namedCMap("H", "", ""), cmap("", ""), cmap("/WMode 1 /UseCMap /Missing", ""), pdftest.Stream("/PatternType 1 "+resources, show)))
			return got
		}
		if got := run("/Encoding /Identity-H", show, resources); got != [3]string{"pass", idle, tt.want} {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if got := run("/Encoding /Identity-H", "", resources); got != [3]string{idle, idle, idle} {
			t.Errorf("%s, not used: %q", tt.name, got)
		}
		// An embedded CMap without a reference passes only when ToUnicode has none either.
		want := tt.want
		if want == idle {
			want = "pass"
		}
		if got := run("/Encoding 12 0 R", show, resources); got != [3]string{"pass", "pass", want} {
			t.Errorf("%s, embedded CMap: got %q, want %q", tt.name, got, want)
		}
		if got := run("/Encoding 13 0 R", show, resources); got != [3]string{noBaseCMap, otherModes, otherReference} {
			t.Errorf("%s: it hides a failure: %q", tt.name, got)
		}
	}
}

// What is not known about one font or page hides no failure of another.
func TestCMapFailureStands(t *testing.T) {
	font := func(n int) string { return "<< /Type /Font " + composite(fmt.Sprintf("/Encoding %d 0 R", n)) + " >>" }
	page := func(n string) string { return "/Contents 6 0 R /Resources << /Font << /F " + n + " 0 R >> >>" }
	for _, pages := range [][]string{{page("7"), page("8")}, {page("8"), page("7")}, {page("7"), "/Contents 10 0 R"}, {"/Contents 10 0 R", page("7")}} {
		_, results := cmapRules(t, pdftest.Annotated("", pages, pdftest.Stream("", show), font(9), font(10), cmap("/WMode 1 /UseCMap /Other", ""), "10 0 R"))
		for _, r := range results {
			if r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Failed: 1}) || len(r.Findings) != 2 {
				t.Errorf("%s: %+v", pages, r)
			}
		}
	}
}

func TestCMapFindings(t *testing.T) {
	page := func(content, fonts string) string {
		return "/Contents " + content + " /Resources << /Font << " + fonts + " >> >>"
	}
	font := func(name, encoding string) string {
		return "<< /Type /Font /Subtype /Type0 /BaseFont /" + name + " /Encoding " + encoding + " /DescendantFonts [<< /Subtype /CIDFontType2 >>] >>"
	}
	// Two fonts share the CMap in object 11.
	objects := []string{pdftest.Stream("", "BT /F 9 Tf 3 Tr (A) Tj ET"), pdftest.Stream("", show), font("ABCDEF+First", "11 0 R"), font("Second", "11 0 R"), cmap("/WMode 1 /UseCMap /Own#20CMap", "/WMode 0 def")}
	_, results := cmapRules(t, pdftest.Annotated("", []string{page("7 0 R", "/F 9 0 R"), page("8 0 R", "/F 10 0 R"), page("7 0 R", "/F 9 0 R")}, objects...))
	for i, r := range results {
		if r.Counts != (rule.Counts{Failed: 2}) || len(r.Findings) != 2 || r.Findings[0].ID == r.Findings[1].ID {
			t.Fatalf("%+v", r)
		}
		f := r.Findings[0]
		if l := f.Location; l.On != rule.OnFont || l.Page != 1 || l.Font != "ABCDEF+First" || l.Object != "9 0 R" || f.IDMayMove || r.Findings[1].Location.Page != 2 {
			t.Errorf("%+v", f)
		}
		if pages, _ := f.Facts["pages"].([]int); !slices.Equal(pages, []int{1, 3}) || f.Facts["only_invisible_text"] != true || r.Findings[1].Facts["only_invisible_text"] != nil {
			t.Errorf("%+v", f.Facts)
		}
		if strings.Contains(f.Message, "Own") || strings.Contains(f.Message, "First") {
			t.Errorf("the message quotes the document: %s", f.Message)
		}
		switch {
		case i == 0 && f.Facts["cmap"] != "Own CMap", i != 0 && f.Facts["cmap_object"] != "11 0 R",
			i == 1 && (f.Facts["dictionary_wmode"] != int64(1) || f.Facts["data_wmode"] != int64(0) || f.Facts["cmap"] != "Sample"),
			i == 2 && f.Facts["cmap"] != "Own CMap":
			t.Errorf("%+v", f.Facts)
		}
	}
	// The ID survives another export, with other objects and another tag of the subset.
	objects[2] = strings.Replace(objects[2], "ABCDEF", "GHIJKL", 1)
	objects[2] = strings.Replace(objects[2], "11 0 R", "9 0 R", 1)
	_, again := cmapRules(t, pdftest.Annotated("", []string{page("5 0 R", "/F 7 0 R")}, objects...))
	for i, r := range again {
		if len(r.Findings) != 1 || r.Findings[0].ID != results[i].Findings[0].ID || r.Findings[0].Location.Object != "7 0 R" {
			t.Errorf("%+v", r)
		}
	}
}
