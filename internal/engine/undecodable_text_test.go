package engine

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// textFile is a tagged file with two pages whose text uses one font for each way
// to find Unicode values. The structure tree refers to content by number, by
// marked-content reference and by object reference. The changes are pairs of a text that occurs once and its
// replacement.
func textFile(t *testing.T, changes ...string) []byte {
	t.Helper()
	const codes = " begincmap 1 begincodespacerange <00> <FF> endcodespacerange "
	metrics := " /FirstChar 97 /LastChar 122 /Widths [" + strings.Repeat("500 ", 26) + "] /FontDescriptor << /Type /FontDescriptor /FontName /Sample /Flags 32 >> >>"
	source := strings.Join([]string{
		"<< /Type /Catalog /Pages 2 0 R /Lang (en) /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [6 0 R 8 0 R] /Count 2 /MediaBox [0 0 200 200] /Resources << /Font << /Named 10 0 R /Mapped 11 0 R /Repeated 12 0 R /Wide 13 0 R >> >> >>",
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree 5 0 R >>",
		"<< /Type /StructElem /S /Document /P 3 0 R /K [17 0 R 18 0 R 19 0 R 20 0 R 21 0 R 22 0 R 23 0 R] >>",
		"<< /Nums [0 [17 0 R 18 0 R 19 0 R] 1 [20 0 R 21 0 R 22 0 R] 2 23 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 7 0 R /StructParents 0 >>",
		"/P << /MCID 0 >> BDC BT /Named 12 Tf 10 150 Td (one) Tj [(two) -50 (six)] TJ ET EMC\n" +
			"/P << /MCID 1 >> BDC BT /Wide 12 Tf 10 100 Td <00010002> Tj ET EMC\n" +
			"/Figure << /MCID 2 >> BDC 10 10 20 20 re f EMC\n" +
			"/Artifact BMC 0 0 5 5 re f EMC\n",
		"<< /Type /Page /Parent 2 0 R /Contents 9 0 R /StructParents 1 /Annots [24 0 R] >>",
		"/P << /MCID 0 >> BDC BT /Mapped 12 Tf 10 150 Td (ab) Tj ET EMC\n" +
			"/Span << /MCID 1 >> BDC BT /Repeated 12 Tf 10 100 Td (c) Tj ET EMC\n" +
			"/Figure << /MCID 2 >> BDC 10 10 20 20 re f EMC\n",
		"<< /Type /Font /Subtype /TrueType /BaseFont /Sample /Encoding /WinAnsiEncoding" + metrics,
		"<< /Type /Font /Subtype /TrueType /BaseFont /Sample /Encoding /WinAnsiEncoding /ToUnicode 14 0 R" + metrics,
		"<< /Type /Font /Subtype /Type1 /BaseFont /Sample /Encoding /WinAnsiEncoding /ToUnicode 15 0 R" + metrics,
		"<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding /Identity-H /ToUnicode 16 0 R /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample /CIDToGIDMap /Identity /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>] >>",
		codes + "2 beginbfchar <61> <0061> <62> <0062> endbfchar endcmap ",
		// The strict reader refuses a map with the same code twice.
		codes + "2 beginbfchar <63> <0063> <63> <0063> endbfchar endcmap ",
		" begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange 1 beginbfrange <0001> <0002> <0078> endbfrange endcmap ",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 6 0 R /K 0 >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Pg 6 0 R /K [1] >>",
		"<< /Type /StructElem /S /Figure /P 4 0 R /Pg 6 0 R /K 2 /Alt (first) >>",
		"<< /Type /StructElem /S /P /P 4 0 R /K << /Type /MCR /Pg 8 0 R /MCID 0 >> >>",
		"<< /Type /StructElem /S /Span /P 4 0 R /Pg 8 0 R /K 1 >>",
		"<< /Type /StructElem /S /Figure /P 4 0 R /Pg 8 0 R /K 2 /Alt (second) >>",
		"<< /Type /StructElem /S /Link /P 4 0 R /Pg 8 0 R /K << /Type /OBJR /Obj 24 0 R >> >>",
		"<< /Type /Annot /Subtype /Link /Rect [10 50 60 60] /Contents (link) /StructParent 2 >>",
	}, "\x00")
	for i := 0; i < len(changes); i += 2 {
		if n := strings.Count(source, changes[i]); n != 1 {
			t.Fatalf("%q occurs %d times, want once", changes[i], n)
		}
		source = strings.Replace(source, changes[i], changes[i+1], 1)
	}
	objects := strings.Split(source, "\x00")
	for _, number := range []int{7, 9, 14, 15, 16} {
		objects[number-1] = pdftest.Stream("", objects[number-1])
	}
	return pdftest.Serialize(objects)
}

const shownFonts = 4

// withAlt gives both figures the same alternative text.
func withAlt(alt string, changes ...string) []string {
	return append([]string{"(first)", alt, "(second)", alt}, changes...)
}

func readText(t *testing.T, data []byte) (*pdf.StructureFacts, *pdf.ContentFacts) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := doc.PDF.StructureSyntax(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	content, err := doc.PDF.ContentSyntaxOperatorState(t.Context(), tree)
	if err != nil {
		t.Fatal(err)
	}
	return tree, content
}

// The value of a text string is unknown when its bytes do not decode (ISO 32000-1,
// 7.9.2.2). That says nothing about the rest of the file, so the reader goes on, the
// links between tags and content stay, and only rules about the text itself can be
// undecided. One byte that is no character of PDFDocEncoding (Annex D.2) leaves the
// other bytes readable, so then these rules decide too. Which language malformed
// Unicode text has is left open here.
func TestUndecodableTextStringChangesNothingElse(t *testing.T) {
	readable := textFile(t)
	wantTree, wantContent := readText(t, readable)
	if !wantTree.Complete || len(wantTree.Diagnostics) > 0 || !wantContent.Complete || len(wantContent.Links) == 0 {
		t.Fatalf("the readable file is not sound: %+v %+v", wantTree.Diagnostics, wantContent.Diagnostics)
	}
	want := runOn(t, readable)
	for name, tt := range map[string]struct {
		alt, problem string
		malformed    bool
	}{
		"zero byte at the end": {`(Sample\000)`, "pdfdoc_undefined_byte", false},
		"byte without meaning": {`(Sam\255ple)`, "pdfdoc_undefined_byte", false},
		"half a UTF-16 unit":   {"<FEFF005300>", "utf16_truncated_unit", true},
		"half a UTF-16 pair":   {"<FEFF0053D800>", "utf16_unpaired_surrogate", true},
		"malformed UTF-8":      {"<EFBBBF53C2>", "utf8_invalid", true},
	} {
		t.Run(name, func(t *testing.T) {
			data := textFile(t, withAlt(tt.alt)...)
			tree, content := readText(t, data)
			if !tree.Complete || len(tree.Nodes) != len(wantTree.Nodes) {
				t.Errorf("the tree has %d nodes, complete %t, want all %d", len(tree.Nodes), tree.Complete, len(wantTree.Nodes))
			}
			checkUnknownTexts(t, tree, tt.problem)
			if !content.Complete || !reflect.DeepEqual(content.Links, wantContent.Links) {
				t.Errorf("links %+v with %+v, want %+v", content.Links, content.Diagnostics, wantContent.Links)
			}
			got := runOn(t, data)
			if len(got) != len(want) {
				t.Errorf("%d results, want %d", len(got), len(want))
			}
			for id, w := range want {
				if tt.malformed && id == "alternative-text-declares-language" {
					continue
				}
				if tt.malformed && (id == "alternative-text-not-path" || id == "figure-alternative-text") {
					w = rule.Result{Outcome: rule.OutcomeUndecided}
				}
				if g := got[id]; g.Outcome != w.Outcome || g.Counts != w.Counts {
					t.Errorf("%s is %s %+v, want %s %+v", id, g.Outcome, g.Counts, w.Outcome, w.Counts)
				}
			}
		})
	}
}

// checkUnknownTexts expects that the alternative text of the two figures is the only
// text of the tree that is unknown.
func checkUnknownTexts(t *testing.T, tree *pdf.StructureFacts, problem string) {
	t.Helper()
	unknown := 0
	for _, node := range tree.Nodes {
		for key, field := range node.Fields {
			if field.TextError == "" {
				continue
			}
			if unknown++; key != "Alt" || field.State != "present" || field.Text != nil || !strings.Contains(field.TextError, problem) {
				t.Errorf("%s of %s: %+v, want an unknown text because of %s", key, node.Path, field, problem)
			}
		}
	}
	if unknown != 2 || !slices.Equal(structureCodes(tree), []string{"text_string_invalid"}) {
		t.Errorf("%d unknown texts and %+v, want one for each figure", unknown, tree.Diagnostics)
	}
}

func structureCodes(tree *pdf.StructureFacts) []string {
	var codes []string
	for _, d := range tree.Diagnostics {
		codes = append(codes, d.Code)
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

func contentCodes(content *pdf.ContentFacts) []string {
	var codes []string
	for _, d := range content.Diagnostics {
		codes = append(codes, d.Code)
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// Beside alternative text that does not decode, only the encodings and maps of the fonts
// and the replacement text decide whether the text has Unicode values (ISO 14289-1, 7.2 and
// 7.21.7). An ActualText matters for a code without a character only.
func TestUnicodeOfTextBesideUndecodableText(t *testing.T) {
	const (
		kids    = "/K [17 0 R 18 0 R 19 0 R 20 0 R 21 0 R 22 0 R 23 0 R]"
		without = "/K [17 0 R 18 0 R 19 0 R 20 0 R 22 0 R 23 0 R]"
		second  = "20 0 R 21 0 R 22 0 R] 2"
	)
	pass := rule.Result{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: shownFonts}}
	fail := rule.Result{Outcome: rule.OutcomeFail, Counts: rule.Counts{Passed: shownFonts - 1, Failed: 1}}
	undecided := rule.Result{Outcome: rule.OutcomeUndecided, Counts: rule.Counts{Passed: shownFonts - 1}}
	bare := []string{"(c) Tj", `(\001) Tj`} // it has no character in WinAnsiEncoding
	replaced := func(changes ...string) []string {
		return slices.Concat(bare, []string{"/S /Span", "/S /Span /ActualText (c)"}, changes)
	}
	for _, tt := range []struct {
		name    string
		changes []string
		// Besides the alternative text.
		structure, content []string
		want               rule.Result
	}{
		{"every kind of font", nil, nil, nil, pass},
		{"map without a code that the encoding has", []string{" <62> <0062>", " <64> <0064>"}, nil, nil, pass},
		{"map with a code twice but without the one shown", []string{"<63> <0063> <63> <0063>", "<64> <0064> <64> <0064>"}, nil, nil, pass},
		{"map of a composite font without a code", []string{"<0001> <0002> <0078>", "<0001> <0001> <0078>"}, nil, nil, fail},
		{"code without a character in the encoding", []string{"(two)", `(tw\001)`}, nil, nil, fail},
		{"code without a character in map and encoding", bare, nil, nil, fail},

		// An entry of the parent tree that leads to no content does not matter.
		{"parent tree entry that no page has", []string{"2 23 0 R]", "2 23 0 R 7 [17 0 R]]"}, nil, []string{"parent_tree_context_unobserved"}, pass},
		{"parent tree entry without content", []string{second, "20 0 R 21 0 R 22 0 R 20 0 R] 2"}, nil, []string{"parent_tree_mcid_unobserved"}, pass},
		{"both and replaced text", replaced("2 23 0 R]", "2 23 0 R 7 [17 0 R]]", second, "20 0 R 21 0 R 22 0 R 20 0 R] 2"), nil,
			[]string{"parent_tree_context_unobserved", "parent_tree_mcid_unobserved"}, pass},

		// The structure tree leads from the tag with ActualText to the text.
		{"replaced text", replaced(), nil, nil, pass},
		{"replaced text that the parent tree does not have", replaced(second, "20 0 R null 22 0 R] 2"), nil, []string{"parent_tree_entry_missing"}, pass},
		// Only the parent tree leads to it, so the two trees disagree about the replacement.
		{"replaced by a tag outside the tree", replaced(kids, without), nil, []string{"mcid_unreferenced", "parent_tree_structure_mismatch"}, undecided},
		{"tag outside the tree and no replacement", append([]string{kids, without}, bare...), nil, []string{"mcid_unreferenced", "parent_tree_structure_mismatch"}, fail},
		{"tag with a replacement that is not linked to the text", replaced(kids, without, second, "20 0 R null 22 0 R] 2"), nil, []string{"mcid_unreferenced", "parent_tree_entry_missing"}, fail},
		{"replaced by a tag without a page", replaced("/Pg 8 0 R /K 1", "/K 1"), nil, []string{"structure_context_unavailable"}, undecided},
		{"tag without a page and no replacement", append([]string{"/Pg 8 0 R /K 1", "/K 1"}, bare...), nil, []string{"structure_context_unavailable"}, fail},

		// A problem of the tree matters only when the replacement does.
		{"tag that is missing", []string{kids, strings.Replace(kids, "]", " 99 0 R]", 1)}, []string{"dangling_reference"}, []string{"linkage_inconclusive"}, pass},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := textFile(t, withAlt(`(Sample\000)`, tt.changes...)...)
			tree, content := readText(t, data)
			if got, want := structureCodes(tree), append(tt.structure, "text_string_invalid"); !slices.Equal(got, want) || tree.Complete != (len(tt.structure) == 0) {
				t.Errorf("structure problems %q, complete %t, want %q", got, tree.Complete, want)
			}
			if got := contentCodes(content); !slices.Equal(got, tt.content) || !content.Parsed {
				t.Errorf("content problems %q, parsed %t, want %q", got, content.Parsed, tt.content)
			}
			results := runOn(t, data)
			if got := results["text-maps-to-unicode"]; got.Outcome != tt.want.Outcome || got.Counts != tt.want.Counts {
				t.Errorf("text is %s %+v, want %s %+v", got.Outcome, got.Counts, tt.want.Outcome, tt.want.Counts)
			}
			if got := results["figure-alternative-text"]; got.Outcome != rule.OutcomePass || got.Counts != (rule.Counts{Passed: 2}) {
				t.Errorf("figures are %s %+v, want both passed", got.Outcome, got.Counts)
			}
		})
	}
}

// Every string of a long text counts, on each page and up to the last one, so a limit must
// not end the search without a word. Replaced text stays out of it at any length.
func TestUnicodeOfLongText(t *testing.T) {
	const first, second, last = 20_000, 15_000, 5_000
	// Strings with no number between them are one string. Few strings in each array make
	// the operators many too.
	show := func(text string, n int) string {
		return strings.Repeat("["+strings.Repeat(text+" -50 ", 4)+"] TJ ", n/4)
	}
	long := []string{"(one) Tj", show("(one)", first), "(ab) Tj", show("(ab)", second), "(c) Tj", show("(c)", last-4) + `[(\001)] TJ`}
	for _, tt := range []struct {
		name    string
		changes []string
		want    rule.Result
	}{
		{"all shown", nil, rule.Result{Outcome: rule.OutcomeFail, Counts: rule.Counts{Passed: shownFonts - 1, Failed: 1}}},
		{"last part replaced", []string{"/S /Span", "/S /Span /ActualText (c)"}, rule.Result{Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: shownFonts}}},
	} {
		data := textFile(t, withAlt(`(Sample\000)`, append(tt.changes, long...)...)...)
		got := outcomeOf(t, data, "text-maps-to-unicode")
		if got.Outcome != tt.want.Outcome || got.Counts != tt.want.Counts {
			t.Errorf("%s: %s %+v, want %s %+v", tt.name, got.Outcome, got.Counts, tt.want.Outcome, tt.want.Counts)
		}
	}
}

// Content marked as an artifact must not be tagged too (ISO 14289-1, 7.1). The parent
// tree shows that, even for a tag outside the tree. A content number alone is no tag.
func TestArtifactLinkedOutsideTheTree(t *testing.T) {
	artifact := []string{"/P << /MCID 0 >> BDC BT /Named", "/Artifact << /MCID 0 >> BDC BT /Named", "/K [17 0 R 18 0 R", "/K [18 0 R"}
	for _, tt := range []struct {
		name    string
		changes []string
		want    rule.Outcome
	}{
		{"linked", artifact, rule.OutcomeFail},
		{"not linked", append(slices.Clone(artifact), "[17 0 R 18 0 R 19 0 R]", "[null 18 0 R 19 0 R]"), rule.OutcomePass},
	} {
		results := runOn(t, textFile(t, withAlt(`(Sample\000)`, tt.changes...)...))
		for _, id := range []string{"artifact-content-not-tagged", "tagged-content-not-artifact"} {
			if got := results[id].Outcome; got != tt.want {
				t.Errorf("%s: %s is %s, want %s", tt.name, id, got, tt.want)
			}
		}
	}
}
