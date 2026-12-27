package fonts

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// cidRules runs the rules of cid.go: SameRegistry, SameOrdering, SupplementNotLower and
// GlyphMap. An answer is the outcome and the codes of the findings.
func cidRules(t *testing.T, data []byte) ([4]string, [4]rule.Result) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	var got [4]string
	var results [4]rule.Result
	for i, run := range []func(context.Context, *facts.Document) (rule.Result, error){SameRegistry, SameOrdering, SupplementNotLower, GlyphMap} {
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

// info is a CIDSystemInfo.
func info(registry, ordering, supplement string) string {
	return "/CIDSystemInfo << /Registry " + registry + " /Ordering " + ordering + " /Supplement " + supplement + " >>"
}

// withCIDFont is a composite font with the CMap in object 9 and a CIDFont with these entries.
func withCIDFont(cidFont string) string {
	return "/Subtype /Type0 /BaseFont /Sample /Encoding 9 0 R /DescendantFonts [<< /Type /Font /BaseFont /Sample " + cidFont + " >>]"
}

const (
	noRegistry   = "fail registry-missing"
	noOrdering   = "fail ordering-missing"
	registries   = "fail registries-differ"
	orderings    = "fail orderings-differ"
	low          = "fail supplement-lower"
	noSupplement = "undecided supplement-missing"
	negative     = "undecided supplement-negative"
	twiceWritten = "undecided " + facts.WhyDuplicateKey
	array        = "undecided cid-system-info-array"
)

// Objects 10 to 15 are a reference to itself, the string Adobe, the string GB1, the number 2,
// a CIDSystemInfo and one with two values of Registry. Object 99 does not exist.
func TestCharacterCollections(t *testing.T) {
	gb1 := info("(Adobe)", "(GB1)", "2")
	for _, tt := range []struct {
		name, font, cmap string
		want             [3]string // registry, ordering, supplement
	}{
		{"same", gb1, gb1, [3]string{"pass", "pass", "pass"}},
		{"higher supplement", info("(Adobe)", "(GB1)", "3"), gb1, [3]string{"pass", "pass", "pass"}},
		{"lower supplement", info("(Adobe)", "(GB1)", "1"), gb1, [3]string{"pass", "pass", low}},
		{"both the first supplement", info("(A)", "(B)", "0"), info("(A)", "(B)", "0"), [3]string{"pass", "pass", "pass"}},
		{"other registry", info("(Other)", "(GB1)", "2"), gb1, [3]string{registries, "pass", "pass"}},
		{"other ordering", info("(Adobe)", "(CNS1)", "2"), gb1, [3]string{"pass", orderings, "pass"}},
		{"everything wrong", info("(Other)", "(CNS1)", "1"), gb1, [3]string{registries, orderings, low}},
		{"other case", info("(adobe)", "(Gb1)", "2"), gb1, [3]string{registries, orderings, "pass"}},
		{"spaces", info("(Adobe )", "( GB1)", "2"), gb1, [3]string{registries, orderings, "pass"}},
		{"longer", info("(Adobe\\000)", "(GB12)", "2"), gb1, [3]string{registries, orderings, "pass"}},
		{"other bytes above ASCII", info("(A\\351)", "(\\200)", "2"), info("(A\\352)", "(\\201)", "2"), [3]string{registries, orderings, "pass"}},
		{"same bytes above ASCII", info("(A\\351)", "<80>", "2"), info("<41E9>", "(\\200)", "2"), [3]string{"pass", "pass", "pass"}},
		{"hexadecimal and escaped", info("<41646F6265>", "(G\\1021)", "2"), gb1, [3]string{"pass", "pass", "pass"}},
		{"both empty", info("()", "()", "0"), info("()", "<>", "0"), [3]string{"pass", "pass", "pass"}},
		{"indirect values", info("11 0 R", "12 0 R", "13 0 R"), gb1, [3]string{"pass", "pass", "pass"}},
		{"indirect dictionary", "/CIDSystemInfo 14 0 R", gb1, [3]string{"pass", "pass", "pass"}},

		{"none in the CIDFont", "", gb1, [3]string{noRegistry, noOrdering, noSupplement}},
		{"none in the CMap", gb1, "", [3]string{noRegistry, noOrdering, noSupplement}},
		{"none in both", "", "", [3]string{noRegistry, noOrdering, noSupplement}},
		{"null", "/CIDSystemInfo null", gb1, [3]string{noRegistry, noOrdering, noSupplement}},
		{"undefined", "/CIDSystemInfo 99 0 R", gb1, [3]string{noRegistry, noOrdering, noSupplement}},
		{"empty dictionary", "/CIDSystemInfo << >>", gb1, [3]string{noRegistry, noOrdering, noSupplement}},
		{"array in the CIDFont", "/CIDSystemInfo [14 0 R]", gb1, [3]string{noRegistry, noOrdering, noSupplement}},
		{"array in the CMap", gb1, "/CIDSystemInfo [14 0 R]", [3]string{array, array, array}},
		{"array in the CMap, none in the CIDFont", "", "/CIDSystemInfo [14 0 R]", [3]string{noRegistry, noOrdering, array}},
		{"name in the CMap", gb1, "/CIDSystemInfo /Adobe-GB1-2", [3]string{noRegistry, noOrdering, noSupplement}},
		{"names", info("/Adobe", "/GB1", "2"), info("/Adobe", "/GB1", "2"), [3]string{noRegistry, noOrdering, "pass"}},
		{"undefined values", info("99 0 R", "null", "99 0 R"), gb1, [3]string{noRegistry, noOrdering, noSupplement}},

		{"unreadable in the CIDFont", "/CIDSystemInfo 10 0 R", gb1, [3]string{unreadable, unreadable, unreadable}},
		{"unreadable in the CMap", gb1, "/CIDSystemInfo 10 0 R", [3]string{unreadable, unreadable, unreadable}},
		{"unreadable in the CMap, none in the CIDFont", "", "/CIDSystemInfo 10 0 R", [3]string{noRegistry, noOrdering, unreadable}},
		{"unreadable in the CIDFont, none in the CMap", "/CIDSystemInfo 10 0 R", "", [3]string{noRegistry, noOrdering, unreadable}},
		{"one unreadable value", info("10 0 R", "(CNS1)", "1"), gb1, [3]string{unreadable, orderings, low}},
		{"unreadable values", info("10 0 R", "10 0 R", "10 0 R"), gb1, [3]string{unreadable, unreadable, unreadable}},
		{"written twice", "/CIDSystemInfo 15 0 R", gb1, [3]string{twiceWritten, orderings, "pass"}},

		{"real supplement", info("(Adobe)", "(GB1)", "2.0"), gb1, [3]string{"pass", "pass", noSupplement}},
		{"string supplement", info("(Adobe)", "(GB1)", "(2)"), gb1, [3]string{"pass", "pass", noSupplement}},
		{"supplement that is too large to read", info("(Adobe)", "(GB1)", "99999999999999999999"), gb1, [3]string{"pass", "pass", unreadable}},
		{"supplement above 32 bits", info("(Adobe)", "(GB1)", "4294967296"), gb1, [3]string{"pass", "pass", "pass"}},
		{"negative and lower", info("(Adobe)", "(GB1)", "-1"), info("(Adobe)", "(GB1)", "0"), [3]string{"pass", "pass", low}},
		{"negative in the CMap", info("(Adobe)", "(GB1)", "0"), info("(Adobe)", "(GB1)", "-1"), [3]string{"pass", "pass", negative}},
		{"negative in both", info("(Adobe)", "(GB1)", "-1"), info("(Adobe)", "(GB1)", "-1"), [3]string{"pass", "pass", negative}},
	} {
		got, _ := cidRules(t, onePage(show, withCIDFont("/Subtype /CIDFontType0 "+tt.font), "", resources, cmap(tt.cmap, ""), "10 0 R", "(Adobe)", "(GB1)", "2", "<< /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>", "<< /Registry (Adobe) /Registry (Other) /Ordering (CNS1) /Supplement 2 >>"))
		if got != [4]string{tt.want[0], tt.want[1], tt.want[2], idle} {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Only the name Identity-H or Identity-V in Encoding makes the values free.
func TestCollectionByEncoding(t *testing.T) {
	const embedded = "/Encoding 9 0 R"
	three := func(answer string) [3]string { return [3]string{answer, answer, answer} }
	missing := func(supplement string) [3]string { return [3]string{noRegistry, noOrdering, supplement} }
	for _, tt := range []struct {
		name, encoding, stream string
		want, without          [3]string // for a CIDFont with Other, X and 0, and for one without CIDSystemInfo
	}{
		{"Identity-H", "/Encoding /Identity-H", "null", three(idle), three(idle)},
		{"Identity-V", "/Encoding /Identity-V", "null", three(idle), three(idle)},
		{"escaped name", "/Encoding /Identity#2DV", "null", three(idle), three(idle)},
		{"indirect name", embedded, "/Identity-H", three(idle), three(idle)},
		{"another name", "/Encoding /Identity", "null", three("undecided cmap-not-embedded"), missing("undecided cmap-not-embedded")},
		{"not embedded", "/Encoding /Private-H", "null", three("undecided cmap-not-embedded"), missing("undecided cmap-not-embedded")},
		{"none", "", "null", three("undecided cmap-missing"), missing("undecided cmap-missing")},
		{"no CMap", "/Encoding (Identity-H)", "null", three("undecided cmap-invalid"), missing("undecided cmap-invalid")},
		{"dictionary", embedded, "<< " + info("(Other)", "(X)", "0") + " >>", three("undecided cmap-invalid"), missing("undecided cmap-invalid")},
		{"unreadable", "/Encoding 10 0 R", "null", three(unreadable), three(unreadable)},
		{"embedded with the name Identity-H", embedded, namedCMap("Identity-H", info("(Adobe)", "(Identity)", "1"), ""), [3]string{registries, orderings, low}, missing(noSupplement)},
		{"unreadable data", embedded, pdftest.Stream("/Filter /DCTDecode "+info("(Other)", "(X)", "0"), ""), three("pass"), missing(noSupplement)},
		{"data in another file", embedded, cmap("/F (other) "+info("(Other)", "(X)", "1"), ""), [3]string{"pass", "pass", low}, missing(noSupplement)},
		{"only the dictionary counts", embedded, cmap(info("(Other)", "(X)", "0"), "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >> def"), three("pass"), missing(noSupplement)},
		{"base with another collection", embedded, cmap("/UseCMap /H "+info("(Other)", "(X)", "0"), "/H usecmap"), three("pass"), missing(noSupplement)},
		{"predefined", "/Encoding /GBK-EUC-H", "null", [3]string{registries, orderings, low}, missing(noSupplement)},
	} {
		font := func(entries string) string {
			return strings.Replace(withCIDFont("/Subtype /CIDFontType0 "+entries), embedded, tt.encoding, 1)
		}
		for entries, want := range map[string][3]string{info("(Other)", "(X)", "0"): tt.want, "": tt.without} {
			got, _ := cidRules(t, onePage(show, font(entries), "", resources, tt.stream, "10 0 R"))
			if got != [4]string{want[0], want[1], want[2], idle} {
				t.Errorf("%s, %q: got %q, want %q", tt.name, entries, got, want)
			}
		}
	}
}

// Every predefined CMap has the collection that ISO 32000-1, Table 119, gives it.
func TestPredefinedCollections(t *testing.T) {
	used := map[string]bool{}
	for _, name := range predefined {
		if strings.HasPrefix(name, "Identity-") {
			continue
		}
		key := strings.TrimSuffix(name[:len(name)-1], "-")
		c, found := collections[key]
		if used[key] = true; !found || c != collectionOf(name) {
			t.Errorf("%s has no collection", name)
			continue
		}
		run := func(registry, ordering string, supplement int64) string {
			got, _ := cidRules(t, onePage(show, strings.Replace(withCIDFont("/Subtype /CIDFontType0 "+info(registry, ordering, fmt.Sprint(supplement))), "9 0 R", "/"+name, 1), "", resources))
			return strings.Join(got[:3], ", ")
		}
		if got := run("(Adobe)", "("+c.ordering+")", c.highest); got != "pass, pass, pass" {
			t.Errorf("%s: %s", name, got)
		}
		if got := run("(adobe)", "(Identity)", c.lowest-1); got != strings.Join([]string{registries, orderings, low}, ", ") {
			t.Errorf("%s with other values: %s", name, got)
		}
		if got := run("(Adobe)", "("+c.ordering+")", c.lowest); c.lowest < c.highest && got != "pass, pass, undecided supplement-by-version" {
			t.Errorf("%s with the first supplement: %s", name, got)
		}
	}
	if !maps.Equal(used, func() map[string]bool {
		all := map[string]bool{}
		for key := range collections {
			all[key] = true
		}
		return all
	}()) {
		t.Errorf("%d of %d collections belong to a predefined CMap", len(used), len(collections))
	}
	// Some rows of the table, as it is printed.
	for name, want := range map[string]collection{
		"GBpc-EUC-V": {"GB1", 0, 0}, "UniGB-UCS2-H": {"GB1", 2, 4}, "HKscs-B5-V": {"CNS1", 3, 3}, "UniCNS-UTF16-H": {"CNS1", 4, 4},
		"H": {"Japan1", 1, 1}, "V": {"Japan1", 1, 1}, "EUC-V": {"Japan1", 1, 1}, "90ms-RKSJ-H": {"Japan1", 2, 2}, "UniJIS-UCS2-HW-V": {"Japan1", 2, 4},
		"UniJIS-UTF16-H": {"Japan1", 5, 5}, "KSCms-UHC-HW-H": {"Korea1", 1, 1}, "UniKS-UTF16-V": {"Korea1", 2, 2},
	} {
		if got := collectionOf(name); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A predefined CMap whose Supplement depends on the version of PDF has no single value, so the
// finding has both bounds, whatever the outcome.
func TestSupplementEvidence(t *testing.T) {
	const ranged = "/UniGB-UCS2-H"
	for _, tt := range []struct {
		name, encoding, supplement, want string
		values                           map[string]any
	}{
		{"below every version", ranged, "1", low, map[string]any{"cmap_supplement_min": int64(2), "cmap_supplement_max": int64(4)}},
		{"enough for some versions", ranged, "3", "undecided supplement-by-version", map[string]any{"cmap_supplement_min": int64(2), "cmap_supplement_max": int64(4)}},
		{"no number in the CIDFont", ranged, "null", noSupplement, map[string]any{"cmap_supplement_min": int64(2), "cmap_supplement_max": int64(4)}},
		{"one value in Table 119", "/GBK-EUC-H", "1", low, map[string]any{"cmap_supplement": int64(2)}},
		{"embedded CMap", "9 0 R", "1", low, map[string]any{"cmap_supplement": int64(2)}},
	} {
		font := strings.Replace(withCIDFont("/Subtype /CIDFontType0 "+info("(Adobe)", "(GB1)", tt.supplement)), "9 0 R", tt.encoding, 1)
		got, results := cidRules(t, onePage(show, font, "", resources, cmap(info("(Adobe)", "(GB1)", "2"), "")))
		if got[2] != tt.want || len(results[2].Findings) != 1 {
			t.Errorf("%s: got %q, want %q", tt.name, got[2], tt.want)
			continue
		}
		f := results[2].Findings[0]
		values := map[string]any{}
		for key, value := range f.Facts {
			if strings.HasPrefix(key, "cmap_supplement") {
				values[key] = value
			}
		}
		if !maps.Equal(values, tt.values) {
			t.Errorf("%s: got %v, want %v", tt.name, values, tt.values)
		}
		if strings.Contains(f.Message, "PDF 1.") || strings.Contains(f.Message, "PDF 2.") {
			t.Errorf("%s: the message names a version: %s", tt.name, f.Message)
		}
	}
}

// Only a CIDFont has a CIDSystemInfo to compare (ISO 32000-1, Tables 117 and 121). Another
// dictionary in DescendantFonts proves nothing with values that happen to be right or wrong.
// Objects 10 to 13 are a reference to itself, a CMap without CIDSystemInfo, and the names of
// the two types.
func TestDescendantType(t *testing.T) {
	const (
		noType = "undecided " + facts.WhyNoType
		right  = "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>"
		wrong  = "/CIDSystemInfo << /Registry (Other) /Ordering (X) /Supplement 1 >>"
		ranged = "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 3 >>"
		glyphs = " /FontDescriptor 7 0 R /CIDToGIDMap /Identity"
	)
	all := func(answer string) [4]string { return [4]string{answer, answer, answer, answer} }
	passes := [4]string{"pass", "pass", "pass", idle}
	for _, tt := range []struct {
		name, encoding, cidFont string
		want                    [4]string
	}{
		{"CIDFontType0", "/GBK-EUC-H", "/Subtype /CIDFontType0 " + right, passes},
		{"CIDFontType2", "/GBK-EUC-H", "/Subtype /CIDFontType2 " + right + glyphs, [4]string{"pass", "pass", "pass", "pass"}},
		{"indirect name", "/GBK-EUC-H", "/Subtype 12 0 R " + right, passes},
		{"simple font", "/GBK-EUC-H", "/Subtype /TrueType " + right, all(noType)},
		{"composite font", "/GBK-EUC-H", "/Subtype /Type0 " + right, all(noType)},
		{"no Subtype", "/GBK-EUC-H", right, all(noType)},
		{"null", "/GBK-EUC-H", "/Subtype null " + right, all(noType)},
		{"string", "/GBK-EUC-H", "/Subtype (CIDFontType0) " + right, all(noType)},
		{"other case", "/GBK-EUC-H", "/Subtype /CIDFonttype0 " + right, all(noType)},
		{"unreadable", "/GBK-EUC-H", "/Subtype 10 0 R " + right, all(unreadable)},
		{"written twice", "/GBK-EUC-H", "/Subtype /CIDFontType0 /Subtype /CIDFontType2 " + right, all(unreadable)},
		{"wrong values", "/GBK-EUC-H", "/Subtype /TrueType " + wrong, all(noType)},
		{"no values", "/GBK-EUC-H", "/Subtype /TrueType", all(noType)},
		{"between the versions", "/UniGB-UCS2-H", "/Subtype /TrueType " + ranged, all(noType)},
		{"nothing in the CMap either", "11 0 R", "/Subtype /TrueType", [4]string{noRegistry, noOrdering, noType, noType}},
		{"Identity-H", "/Identity-H", "/Subtype /TrueType " + wrong, [4]string{idle, idle, idle, noType}},
		{"Identity-V", "/Identity-V", "/Subtype 10 0 R " + wrong, [4]string{idle, idle, idle, unreadable}},
	} {
		font := strings.Replace(withCIDFont(tt.cidFont), "9 0 R", tt.encoding, 1)
		got, results := cidRules(t, onePage(show, font, "/FontFile2 8 0 R", resources, "null", "10 0 R", cmap("", ""), "/CIDFontType0"))
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		for _, r := range results[:3] {
			for _, f := range r.Findings {
				for key := range f.Facts {
					if key != "cid_font_object" && strings.HasPrefix(key, "cid_font_") && tt.want[0] != "pass" {
						t.Errorf("%s: %s reports %s of something that is no CIDFont", tt.name, r.RuleID, key)
					}
				}
			}
		}
	}
}

// A font whose descendant is no CIDFont hides no failure of another one, in either order.
func TestDescendantTypeBesideFailure(t *testing.T) {
	font := func(cidFontType, info string) string {
		return "<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding /GBK-EUC-H /DescendantFonts [<< /Subtype /" + cidFontType + " " + info + " >>] >>"
	}
	wrong := font("CIDFontType0", info("(Other)", "(X)", "1"))
	unknown := font("TrueType", info("(Adobe)", "(GB1)", "2"))
	pages := []string{"/Contents 6 0 R /Resources << /Font << /F 7 0 R >> >>", "/Contents 6 0 R /Resources << /Font << /F 8 0 R >> >>"}
	for failingPage, fonts := range map[int][]string{1: {wrong, unknown}, 2: {unknown, wrong}} {
		_, results := cidRules(t, pdftest.Annotated("", pages, append([]string{pdftest.Stream("", show)}, fonts...)...))
		for _, r := range results[:3] {
			if r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Failed: 1}) || len(r.Findings) != 2 {
				t.Errorf("%s: %+v", r.RuleID, r)
				continue
			}
			for _, f := range r.Findings {
				if failed := f.Location.Page == failingPage; failed != (f.Outcome == rule.OutcomeFail) || !failed && f.Code != facts.WhyNoType {
					t.Errorf("%s: page %d has %s %s", r.RuleID, f.Location.Page, f.Outcome, f.Code)
				}
			}
		}
	}
}

// DescendantFonts can be an array in an object stream. The rules have to reach the CIDFont
// through it.
func TestDescendantsInObjectStream(t *testing.T) {
	for _, tt := range []struct {
		name, cidFont string
		want          [4]string
	}{
		{"right", info("(Adobe)", "(GB1)", "2") + " /CIDToGIDMap /Identity", [4]string{"pass", "pass", "pass", "pass"}},
		{"wrong", info("(Other)", "(X)", "1"), [4]string{registries, orderings, low, "fail cidtogidmap-missing"}},
	} {
		data := pdftest.CompressedDocument([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F 5 0 R >> >> >>",
			pdftest.Stream("", show),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding 9 0 R /DescendantFonts 6 0 R >>",
			"[7 0 R]",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample /FontDescriptor << /Type /FontDescriptor /FontName /Sample /Flags 4 /FontFile2 8 0 R >> " + tt.cidFont + " >>",
			pdftest.Stream("", ""),
			cmap(info("(Adobe)", "(GB1)", "2"), ""),
		}, 6)
		if bytes.Contains(data, []byte("\n6 0 obj")) || !bytes.Contains(data, []byte("/Type /ObjStm")) {
			t.Fatal("the array is not in an object stream")
		}
		got, results := cidRules(t, data)
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
			continue
		}
		for _, r := range results {
			if tt.name == "right" && r.Counts != (rule.Counts{Passed: 1}) || tt.name == "wrong" && (r.Counts != (rule.Counts{Failed: 1}) || r.Findings[0].Facts["cid_font_object"] != "7 0 R") {
				t.Errorf("%s: %+v", tt.name, r)
			}
		}
	}
}

// Object 9 is a CMap, 10 a reference to itself, 11 a stream, 12 a CIDFont, 13 a FontFile3 of
// another type, 14 the name Identity, and 99 does not exist.
func TestGlyphMaps(t *testing.T) {
	const (
		missing, invalid = "fail cidtogidmap-missing", "fail cidtogidmap-invalid"
		trueType         = "/Subtype /CIDFontType2 /FontDescriptor 7 0 R "
		program          = "/FontFile2 8 0 R"
	)
	for _, tt := range []struct{ name, cidFont, descriptor, want string }{
		{"Identity", trueType + "/CIDToGIDMap /Identity", program, "pass"},
		{"escaped name", trueType + "/CIDToGIDMap /#49dentity", program, "pass"},
		{"indirect name", trueType + "/CIDToGIDMap 14 0 R", program, "pass"},
		{"stream", trueType + "/CIDToGIDMap 11 0 R", program, "pass"},
		{"none", trueType, program, missing},
		{"null", trueType + "/CIDToGIDMap null", program, missing},
		{"undefined", trueType + "/CIDToGIDMap 99 0 R", program, missing},
		{"other name", trueType + "/CIDToGIDMap /Identity-H", program, invalid},
		{"other case", trueType + "/CIDToGIDMap /identity", program, invalid},
		{"string", trueType + "/CIDToGIDMap (Identity)", program, invalid},
		{"dictionary", trueType + "/CIDToGIDMap << >>", program, invalid},
		{"indirect dictionary", trueType + "/CIDToGIDMap 12 0 R", program, invalid},
		{"array", trueType + "/CIDToGIDMap [/Identity]", program, invalid},
		{"unreadable", trueType + "/CIDToGIDMap 10 0 R", program, unreadable},

		{"not embedded", trueType, "", idle},
		{"not embedded, wrong name", trueType + "/CIDToGIDMap /Other", "", idle},
		{"no descriptor", "/Subtype /CIDFontType2", "", idle},
		{"OpenType program", trueType, "/FontFile3 15 0 R", missing},
		{"unreadable program", trueType, "/FontFile2 10 0 R", unreadable},
		{"unreadable program, right", trueType + "/CIDToGIDMap /Identity", "/FontFile2 10 0 R", "pass"},
		{"program of another type", trueType, "/FontFile3 13 0 R", "undecided " + facts.WhyOtherProgram},
		{"program without a type", trueType, "/FontFile3 11 0 R", "undecided " + facts.WhyNoProgramType},

		{"Type 0", strings.Replace(trueType, "Type2", "Type0", 1), "/FontFile3 13 0 R", idle},
		{"Type 0 with another name", strings.Replace(trueType, "Type2", "Type0", 1) + "/CIDToGIDMap /Other", "/FontFile3 13 0 R", idle},
		{"no type", "/FontDescriptor 7 0 R", program, "undecided " + facts.WhyNoType},
		{"no CIDFont type", "/Subtype /TrueType /FontDescriptor 7 0 R", program, "undecided " + facts.WhyNoType},
		{"unreadable type", "/Subtype 10 0 R /FontDescriptor 7 0 R", program, unreadable},
	} {
		got, _ := cidRules(t, onePage(show, withCIDFont(tt.cidFont), tt.descriptor, resources, "/Identity-H", "10 0 R", pdftest.Stream("", ""), "<< /Type /Font >>", pdftest.Stream("/Subtype /CIDFontType0C", ""), "/Identity", pdftest.Stream("/Subtype /OpenType", "")))
		if got != [4]string{idle, idle, idle, tt.want} {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Without a CIDFont there is nothing to compare. That is no pass, and does not mean that the
// rules do not apply.
func TestMalformedDescendants(t *testing.T) {
	const none, right = "undecided " + facts.WhyNoDescendant, "/Subtype /CIDFontType2 /FontDescriptor 7 0 R /CIDToGIDMap /Identity /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>"
	for _, tt := range []struct{ name, descendants, want string }{
		{"right", "/DescendantFonts [<< " + right + " >>]", "pass"},
		{"indirect", "/DescendantFonts 11 0 R", "pass"},
		{"missing", "", none},
		{"null", "/DescendantFonts null", none},
		{"empty", "/DescendantFonts []", none},
		{"no array", "/DescendantFonts << " + right + " >>", none},
		{"null in it", "/DescendantFonts [null]", none},
		{"undefined in it", "/DescendantFonts [99 0 R]", none},
		{"name in it", "/DescendantFonts [/Sample]", none},
		{"stream in it", "/DescendantFonts [8 0 R]", none},
		{"two", "/DescendantFonts [12 0 R 12 0 R]", "undecided " + facts.WhySeveralDescendants},
		{"unreadable", "/DescendantFonts 10 0 R", unreadable},
		{"unreadable in it", "/DescendantFonts [10 0 R]", unreadable},
		{"two values of each entry", "/DescendantFonts [13 0 R]", twiceWritten},
	} {
		got, _ := cidRules(t, onePage(show, "/Subtype /Type0 /BaseFont /Sample /Encoding /GBK-EUC-H "+tt.descendants, "/FontFile2 8 0 R", resources, "null", "10 0 R", "[12 0 R]", "<< "+right+" >>", "<< "+right+right+" >>"))
		if got != [4]string{tt.want, tt.want, tt.want, tt.want} {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// 7.21.1 applies the clauses to every font that text uses, also in mode 3. The appearance of
// an annotation is content too.
func TestCIDFontsByUse(t *testing.T) {
	font := withCIDFont("/Subtype /CIDFontType2 /FontDescriptor 7 0 R " + info("(Other)", "(X)", "0"))
	wrong := [4]string{registries, orderings, low, "fail cidtogidmap-missing"}
	all := func(answer string) [4]string { return [4]string{answer, answer, answer, answer} }
	for _, tt := range []struct {
		name, content, font, page string
		want                      [4]string
	}{
		{"shown", show, font, resources, wrong},
		{"invisible", "BT /F 9 Tf 3 Tr (A) Tj ET", font, resources, wrong},
		{"no characters", "BT /F 9 Tf () Tj ET", font, resources, all(idle)},
		{"only in the resources", "", font, resources, all(idle)},
		{"appearance", "", font, "/Annots [<< /Type /Annot /Subtype /Stamp /Rect [1 1 9 9] /AP << /N 10 0 R >> >>]", wrong},
		{"pattern", "", font, "/Resources << /Pattern << /P 11 0 R >> >>", all(useUnknown)},
		{"simple font", show, trueType, resources, all(idle)},
		{"no type", show, strings.Replace(font, "/Subtype /Type0", "", 1), resources, all("undecided " + facts.WhyNoType)},
		{"content with a mistake after it", show + " )", font, resources, [4]string{
			wrong[0] + " " + facts.WhyContentInvalid, wrong[1] + " " + facts.WhyContentInvalid, wrong[2] + " " + facts.WhyContentInvalid, wrong[3] + " " + facts.WhyContentInvalid,
		}},
	} {
		got, _ := cidRules(t, onePage(tt.content, tt.font, "/FontFile2 8 0 R", tt.page, cmap(info("(Adobe)", "(GB1)", "2"), ""),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] "+resources, show), pdftest.Stream("/PatternType 1 "+resources, show)))
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// What is not known about one font hides no failure of another, in any order. A font on two
// pages is one finding, and so is one whose CIDFont another font shares.
func TestCIDFindings(t *testing.T) {
	page := func(content, font string) string {
		return "/Contents " + content + " /Resources << /Font << /F " + font + " >> >>"
	}
	font := func(name, cidFont string) string {
		return "<< /Type /Font /Subtype /Type0 /BaseFont /" + name + " /Encoding 15 0 R /DescendantFonts [" + cidFont + "] >>"
	}
	pages := []string{page("8 0 R", "10 0 R"), page("9 0 R", "12 0 R"), page("9 0 R", "11 0 R"), page("8 0 R", "10 0 R")}
	objects := []string{ // from object 8
		pdftest.Stream("", "BT /F 9 Tf 3 Tr (A) Tj ET"), pdftest.Stream("", show),
		font("ABCDEF+First", "13 0 R"), font("Second", "13 0 R"), font("Third", "16 0 R"),
		"<< /Type /Font /Subtype /CIDFontType2 /FontDescriptor << /FontFile2 14 0 R >> /CIDToGIDMap /Private " + info("(Pri#vate)", "(Own)", "1") + " >>",
		pdftest.Stream("", ""), cmap(info("(Adobe)", "(GB1)", "2"), ""), "16 0 R",
	}
	_, results := cidRules(t, pdftest.Annotated("", pages, objects...))
	for i, r := range results {
		if r.Outcome != rule.OutcomeFail || r.Counts != (rule.Counts{Failed: 2}) || len(r.Findings) != 3 || r.Findings[1].Outcome != rule.OutcomeUndecided {
			t.Fatalf("%d: %+v", i, r)
		}
		f := r.Findings[0]
		if l := f.Location; l.On != rule.OnFont || l.Page != 1 || l.Font != "ABCDEF+First" || l.Object != "10 0 R" || f.IDMayMove || r.Findings[2].Location.Page != 3 || f.ID == r.Findings[2].ID {
			t.Errorf("%+v", f)
		}
		if used, _ := f.Facts["pages"].([]int); !slices.Equal(used, []int{1, 4}) || f.Facts["only_invisible_text"] != true || f.Facts["cid_font_object"] != "13 0 R" {
			t.Errorf("%+v", f.Facts)
		}
		want := []map[string]any{
			{"cid_font_registry": "Pri#23vate", "cmap_registry": "Adobe", "cmap_object": "15 0 R"}, {"cid_font_ordering": "Own", "cmap_ordering": "GB1"},
			{"cid_font_supplement": int64(1), "cmap_supplement": int64(2)}, {},
		}[i]
		for key, value := range want {
			if f.Facts[key] != value {
				t.Errorf("%s: got %v, want %v", key, f.Facts[key], value)
			}
		}
		for _, quoted := range []string{"Pri", "Own", "First", "GB1"} {
			if strings.Contains(f.Message, quoted) {
				t.Errorf("the message quotes the document: %s", f.Message)
			}
		}
	}
}
