package engine

import (
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// seed is a small whole document for FuzzRun. The rule with this outcome shows that the
// document has what it is a seed for.
type seed struct {
	name    string
	data    []byte
	rule    string
	outcome rule.Outcome
}

// fuzzSeeds are documents as producers write them, each with one more thing to read: ways
// to tag text and lists, fonts and their encodings, forms, annotations, and ways to store
// the objects.
func fuzzSeeds(t testing.TB) []seed {
	t.Helper()
	// The other objects are the font F, its CMap and its program.
	const (
		fonts   = "/Font << /F 8 0 R >>"
		winAnsi = "/Encoding /WinAnsiEncoding /ToUnicode 9 0 R"
	)
	plain := pdftest.EmbeddedFont(32, 10, winAnsi)
	with := func(font string, others ...string) []string {
		return append([]string{font, pdftest.Stream("", pdftest.ASCIIToUnicode), pdftest.FontProgram()}, others...)
	}
	type element = pdftest.Element
	text := func(role string, id int) element { return element{Role: role, Content: []int{id}} }
	in := func(role string, kids ...element) element { return element{Role: role, Kids: kids} }
	objects := func(page pdftest.Page, tags []element, others []string) []string {
		return pdftest.DocumentObjects([]pdftest.Page{page}, []element{in("Document", tags...)}, others...)
	}
	document := func(content string, tags []element, others []string) []byte {
		return pdftest.SerializeWithInfo(objects(pdftest.Page{Resources: fonts, Content: content}, tags, others), 5)
	}
	// line paints a text as the marked content with this number.
	line := func(tag string, id int, text string) string {
		return fmt.Sprintf("/%s << /MCID %d >> BDC BT /F 12 Tf 20 %d Td (%s) Tj ET EMC\n", tag, id, 370-20*id, text)
	}
	// inline paints each of the parts on one line, as the marked contents from 0 on.
	inline := func(parts ...string) (string, element) {
		p := in("P")
		content := "BT /F 12 Tf 20 300 Td\n"
		for i, part := range parts {
			content += fmt.Sprintf("/Span << /MCID %d >> BDC (%s) Tj EMC\n", i, part)
			p.Kids = append(p.Kids, text("Span", i))
		}
		return content + "ET\n", p
	}
	words, wordTags := inline("The ", "ferry ", "leaves ", "at ", "noon.")
	characters, characterTags := inline(strings.Split("Quay 7", "")...)
	item := func(id int) element { return in("LI", text("Lbl", id), text("LBody", id+1)) }
	numbering := func(kind string, kids ...element) element {
		return element{Role: "L", Entries: "/A << /O /List /ListNumbering /" + kind + " >>", Kids: kids}
	}
	items := line("Lbl", 0, "I.") + line("LBody", 1, "Tickets") + line("Lbl", 2, "II.") + line("LBody", 3, "Boarding")

	paragraph, tag := line("P", 0, "Timetable"), []element{text("P", 0)}
	complete := objects(pdftest.Page{Resources: fonts, Content: paragraph}, tag, with(plain))
	var compressed []int
	for i, object := range complete {
		if !strings.Contains(object, "stream\n") {
			compressed = append(compressed, i+1)
		}
	}
	encrypted, err := pdftest.EncryptPermissions(t.Context(), pdftest.SerializeWithInfo(complete, 5), 2, true, 0xfffffffc)
	if err != nil {
		t.Fatal(err)
	}

	// Two figures have the marked content of one form. The parent tree can name one of them.
	figure := element{Role: "Figure", Entries: "/Alt (Pier) /A << /O /Layout /BBox [20 20 80 60] >> /K << /Type /MCR /Stm 11 0 R /MCID 0 >>"}
	sharedForm := objects(
		pdftest.Page{Resources: "/XObject << /X 11 0 R >>", Content: "q 1 0 0 1 20 20 cm /X Do Q q 1 0 0 1 20 120 cm /X Do Q\n/Artifact BMC 20 10 m 200 10 l S EMC\n"},
		[]element{figure, figure},
		with(plain, pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 60 40] /StructParents 1 /Resources << >>", "/Figure << /MCID 0 >> BDC 0 1 1 0 k 0 0 60 40 re f EMC\n")))
	sharedForm[2] = strings.Replace(sharedForm[2], "/Nums [0 [] ", "/Nums [0 [] 1 [16 0 R] ", 1)
	const pass, fail, warn, undecided = rule.OutcomePass, rule.OutcomeFail, rule.OutcomeWarn, rule.OutcomeUndecided
	return []seed{
		{"text in one element", document(paragraph, tag, with(plain)), textUnicode, pass},
		{"an element for each word", document(words, []element{wordTags}, with(plain)), "span-element-placement", pass},
		{"an element for each character", document(characters, []element{characterTags}, with(plain)), "tagged-text-not-only-whitespace", pass},
		{"text drawn as paths", document("/Span << /MCID 0 >> BDC 20 300 m 20 320 l 40 320 l 30 310 l f EMC\n",
			[]element{{Role: "P", Kids: []element{{Role: "Span", Entries: "/ActualText (Pier)", Content: []int{0}}}}}, with(plain)), "actualtext-declares-language", pass},
		{"content in another order than painted", document(line("P", 0, "at noon.")+line("P", 1, "The ferry ")+line("P", 2, "leaves "),
			[]element{{Role: "P", Content: []int{1, 2, 0}}}, with(plain)), parentTree, pass},
		{"list with Roman numbers", document(items, []element{numbering("UpperRoman", item(0), item(2))}, with(plain)), "list-item-one-body", pass},
		{"list with a caption", document(items+line("Caption", 4, "Before you travel"), []element{numbering("UpperRoman", text("Caption", 4), item(0), item(2))}, with(plain)), "li-element-placement", pass},
		{"list item without a body", document(line("Lbl", 0, "Tickets"), []element{numbering("None", in("LI", text("Lbl", 0)))}, with(plain)), "list-item-one-body", fail},
		{"list in a list", document(items, []element{numbering("UpperRoman", in("LI", text("Lbl", 0), element{Role: "LBody", Content: []int{1}, Kids: []element{numbering("UpperRoman", item(2))}}))}, with(plain)), "l-element-placement", pass},
		{"table", document(line("TH", 0, "Pier")+line("TH", 1, "Time")+line("TD", 2, "West")+line("TD", 3, "Noon"), []element{in("Table",
			in("TR", element{Role: "TH", Entries: "/A << /O /Table /Scope /Column >>", Content: []int{0}}, text("TH", 1)), in("TR", text("TD", 2), text("TD", 3)))}, with(plain)), "table-header-association", fail},
		{"marked content of a form used twice", pdftest.SerializeWithInfo(sharedForm, 5), parentTree, warn},
		{"path without a tag", document(paragraph+"20 100 40 40 re f\n", tag, with(plain)), "content-tagged-or-artifact", fail},
		{"font without a descriptor", document(paragraph, tag, with("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica "+winAnsi+" >>")), "fonts-embedded", fail},
		{"non-symbolic font without an encoding", document(paragraph, tag, with(pdftest.EmbeddedFont(32, 10, "/ToUnicode 9 0 R"))), "non-symbolic-truetype-font-declares-encoding", fail},
		{"symbolic font with an encoding", document(paragraph, tag, with(pdftest.EmbeddedFont(4, 10, "/Encoding /Other /ToUnicode 9 0 R"))), "symbolic-truetype-font-declares-no-encoding", fail},
		{"characters of a collection", pdftest.SerializeWithInfo(objects(
			pdftest.Page{Resources: fonts + " /ColorSpace << /C [/ICCBased 11 0 R] >>", Content: "/P << /MCID 0 >> BDC BT /C cs 0.2 scn /F 12 Tf 0.1 Tc 1.5 Tw 20 300 Td [<03610362> -20 <0370>] TJ 0 Tc 0 Tw <0371> Tj ET EMC\n"},
			tag, with(pdftest.EmbeddedCIDFont("Japan1", 4, 10, "/Encoding /Identity-H"), pdftest.Stream("/N 1 /Alternate /DeviceGray", "no profile"))), 5), textUnicode, undecided},
		{"unknown name of a CMap", pdftest.KoreanText("Adobe-Korea1-2"), "cmap-predefined-or-embedded", fail},
		{"link and form field", pdftest.SerializeWithInfo(objects(
			pdftest.Page{Entries: "/Annots [11 0 R 12 0 R]", Resources: fonts, Content: line("Link", 0, "Timetable")},
			[]element{in("P", element{Role: "Link", Content: []int{0}, Annotations: []int{11}}, element{Role: "Form", Annotations: []int{12}})},
			with(plain,
				"<< /Type /Annot /Subtype /Link /Rect [20 365 80 380] /Contents (Timetable) /StructParent 1 /A << /S /URI /URI (https://example.test/) >> >>",
				"<< /Type /Annot /Subtype /Widget /Rect [20 300 80 320] /FT /Tx /T (pier) /TU (Name of the pier) /StructParent 2 >>")), 5), "widget-annotation-tagged-form", pass},
		{"objects in an object stream", pdftest.CompressedDocument(complete, compressed...), textUnicode, pass},
		{"encrypted", encrypted, "encryption-permissions-present", pass},
	}
}
