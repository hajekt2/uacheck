package engine

import (
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// Some rules check less than their title suggests, and their description says so.
// When a rule here starts to check more, its description has to change with it.
func TestRulesDoWhatTheirDescriptionSays(t *testing.T) {
	const pass, warn, fail, idle, undecided = rule.OutcomePass, rule.OutcomeWarn, rule.OutcomeFail, rule.OutcomeNotApplicable, rule.OutcomeUndecided
	const (
		catalog        = " /Lang (en-US) /Metadata"
		page           = " /StructParents 0 >>"
		figure         = "/S /Custom /P 6 0 R /Pg 3 0 R /Alt (synthetic box)"
		other          = "/S /Custom /P 6 0 R /Pg 4 0 R /Alt (synthetic box)"
		title          = "Original test document</rdf:li>"
		part           = "<pdfuaid:part>1</pdfuaid:part>"
		identification = `xmlns:ua="http://www.aiim.org/pdfua/ns/id/" `
		object         = "<< /Type /Annot /Rect [10 10 20 20] /P 3 0 R /Entries null >>"
	)
	xmp := func(changes ...string) []string {
		metadata := func(text string) string { return pdftest.Stream("/Type /Metadata /Subtype /XML", text) }
		text := pdftest.CatalogXMP
		for i := 0; i < len(changes); i += 2 {
			text = strings.Replace(text, changes[i], changes[i+1], 1)
		}
		return []string{metadata(pdftest.CatalogXMP), metadata(text)}
	}
	cmap := pdftest.Stream("/Type /CMap /CMapName /Sample /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>", "")
	content := pdftest.Stream("", "/Custom << /MCID 0 >> BDC\nq 2 0 0 3 20 30 cm /Fm0 Do Q\nEMC\n")
	text := func(before, after string) []string {
		return []string{content, pdftest.Stream("", before+" BDC BT /F1 12 Tf (A) Tj ET "+after),
			"/XObject << /Fm0 10 0 R >> >> /Contents 8 0 R", "/Font << /F1 17 0 R >> >> /Contents 8 0 R"}
	}
	font := func(dictionary string) []string {
		return append(text("/Custom << /MCID 0 >>", "EMC"), object, dictionary)
	}
	trueType := func(entries string) []string {
		return font("<< /Type /Font /Subtype /TrueType /BaseFont /Sample /FontDescriptor << /Type /FontDescriptor /Flags 32 >> " + entries + " >>")
	}
	noFlags, symbolic := []string{"/Flags 32", ""}, []string{"/Flags 32", "/Flags 4"}
	// The text is in a marked-content sequence that starts and ends as given.
	marked := func(before, after string) []string {
		return append(text(before, after), object, "<< /Type /Font /Subtype /TrueType /BaseFont /Sample /Encoding /WinAnsiEncoding >>")
	}
	composite := func(encoding, info string) []string {
		return font("<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding " + encoding + " /DescendantFonts [<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Sample " + info + " >>] >>")
	}
	// The annotation points to the element, which does not list it.
	pointsTo := func(role string) []string {
		return []string{figure, "/S /" + role + " /P 6 0 R /Pg 3 0 R", "2 [13 0 R]", "2 [13 0 R] 3 11 0 R"}
	}
	// The element holds the annotation, and with a second role another one holds it.
	inside := func(role, outer string) []string {
		reference := "/K << /Type /OBJR /Pg 3 0 R /Obj 17 0 R >>"
		changes := append(pointsTo(role), "/K 0 >>", reference+" >>")
		if outer == "" {
			return changes
		}
		return append(changes, "/S /"+role+" /P 6 0 R", "/S /"+role+" /P 12 0 R", other, "/S /"+outer+" /P 6 0 R /Pg 4 0 R", "/K 0 >>", "/K 11 0 R >>", "[11 0 R 12 0 R]", "[12 0 R]")
	}
	noLanguage := []string{catalog, " /Metadata", "/S /Document /Lang (en-US)", "/S /Document", " /Lang (fr)", ""}
	emptyLanguage := []string{catalog, " /Lang () /Metadata", "/S /Document /Lang (en-US)", "/S /Document", " /Lang (fr)", ""}
	noOwn := []string{" /Lang (fr)", ""}                                                      // An element has it.
	onlyDocument := []string{"/S /Document /Lang (en-US)", "/S /Document", " /Lang (fr)", ""} // No element has one.
	// Where the repair of note-sits-beside-paragraph puts a note.
	blockNote := []string{figure, "/S /Note /P 6 0 R /Pg 3 0 R /A << /O /Layout /Placement /Block >>"}
	and := func(changes ...[]string) []string { return slices.Concat(changes...) }
	// The CMap of a composite font is embedded, with more entries and data as given. Another
	// one is in object 19.
	embedded := func(entries, data string) []string {
		stream := func(name, entries, data string) string {
			return pdftest.Stream("/Type /CMap /CMapName /"+name+" "+entries, "begincmap "+data+" 1 begincodespacerange <00> <FF> endcodespacerange endcmap")
		}
		return append(composite("18 0 R", ""), cmap, stream("Sample", entries, data)+"\x00"+stream("Other", "", ""))
	}
	// Two more pages, in objects 19 and 20, make the document long enough for bookmarks.
	morePages := []string{"[3 0 R 4 0 R] /Count 2", "[3 0 R 4 0 R 19 0 R 20 0 R] /Count 4",
		cmap, cmap + "\x00<< /Type /Page /Parent 2 0 R >>\x00<< /Type /Page /Parent 2 0 R >>"}
	twoHeadings := []string{figure, "/S /H1 /P 6 0 R /Pg 3 0 R", other, "/S /H2 /P 6 0 R /Pg 4 0 R"}
	// Both show the annotation in object 17.
	annotation := func(entries string) []string {
		return []string{page, " /StructParents 0 /Annots [17 0 R] >>", "/Entries null", entries}
	}
	file := func(entries string) []string {
		return []string{catalog, " /AF [<< " + entries + " >>]" + catalog}
	}
	field := func(entries string, more ...string) []string {
		return append(more, append(annotation("/Subtype /Widget /FT /Tx /T (name) "+entries), catalog, " /AcroForm << /Fields [17 0 R] >>"+catalog)...)
	}
	// The field in object 18 has the widget in object 17 as its only child.
	parent := func(entries string) []string {
		return append(annotation("/Subtype /Widget /TU (x) /Parent 18 0 R"), cmap, "<< /FT /Tx /T (name) /Kids [17 0 R] "+entries+" >>", catalog, " /AcroForm << /Fields [18 0 R] >>"+catalog)
	}
	// The field has the widgets in objects 17 and 19, which belong to the elements in
	// objects 11 and 12. The entries of these elements follow.
	twoWidgets := func(kids, first, second string) []string {
		return append(annotation("/Subtype /Widget /StructParent 3"),
			cmap, "<< /FT /Tx /T (name) /TU (x) /Kids ["+kids+"] >>\x00<< /Type /Annot /Rect [30 10 40 20] /P 3 0 R /Subtype /Widget /StructParent 4 >>",
			catalog, " /AcroForm << /Fields [18 0 R] >>"+catalog, figure, figure+first, other, other+second, "2 [13 0 R]", "2 [13 0 R] 3 11 0 R 4 12 0 R")
	}
	// The element in object 11 is in another one, which has a language.
	further := []string{"/S /Custom /P 6 0 R /Pg 3 0 R", "/S /Custom /P 20 0 R /Pg 3 0 R", "/StructParent 4 >>", "/StructParent 4 >>\x00<< /Type /StructElem /S /P /P 6 0 R /Lang (en) /K 11 0 R >>", "[11 0 R 12 0 R]", "[20 0 R 12 0 R]"}
	tree := func(entries string) []string {
		return []string{catalog, " /Names << /EmbeddedFiles << /Kids [<< /Names [(a) << " + entries + " >>] >>] >> >>" + catalog}
	}
	otherPrefix := strings.NewReplacer("xmlns:rdf", "xmlns:r", "rdf:", "r:").Replace(pdftest.CatalogXMP)
	const rdf = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	for _, tt := range []struct {
		name, id string
		outcome  rule.Outcome
		change   []string // Old and new text.
	}{
		{"no headings", "headings-present", warn, nil},
		{"above H6", "headings-present", pass, []string{figure, "/S /H7 /P 6 0 R /Pg 3 0 R"}},
		{"four pages, two headings, no bookmarks", "outline-present-headings", fail, and(twoHeadings, morePages)},
		{"two pages", "outline-present-headings", idle, twoHeadings},
		{"one heading", "outline-present-headings", idle, and(twoHeadings[:2], morePages)},
		{"headings and one bookmark", "outline-present-headings", pass, []string{figure, "/S /H1 /P 6 0 R /Pg 3 0 R", catalog, " /Outlines << /First << /Title (Other) >> >>" + catalog}},
		{"neither", "outline-present-headings", idle, nil},
		{"two in one element", "one-generic-heading-per-parent", fail, []string{figure, "/S /H /P 6 0 R /Pg 3 0 R", other, "/S /H /P 6 0 R /Pg 4 0 R"}},
		{"H and then H1", "first-numbered-heading-h1", pass, []string{figure, "/S /H /P 6 0 R /Pg 3 0 R", other, "/S /H1 /P 6 0 R /Pg 4 0 R"}},
		{"first is H7", "first-numbered-heading-h1", fail, []string{figure, "/S /H7 /P 6 0 R /Pg 3 0 R"}},
		{"first is H7", "numbered-headings-do-not-skip-level", pass, []string{figure, "/S /H7 /P 6 0 R /Pg 3 0 R"}},
		{"H9 after H7", "numbered-headings-do-not-skip-level", fail, []string{figure, "/S /H7 /P 6 0 R /Pg 3 0 R", other, "/S /H9 /P 6 0 R /Pg 4 0 R"}},
		{"H and H1", "one-heading-style-per-document", fail, []string{figure, "/S /H /P 6 0 R /Pg 3 0 R", other, "/S /H1 /P 6 0 R /Pg 4 0 R"}},
		{"no table of contents", "toc-entry-links-heading", idle, nil},
		{"entry without a link", "toc-entry-links-heading", idle, []string{figure, "/S /TOCI /P 6 0 R /Pg 3 0 R"}},
		{"link that leads nowhere", "toc-entry-links-heading", warn, and(inside("Link", "TOCI"), annotation("/Subtype /Link"))},
		{"empty Alt", "figure-alternative-text", fail, []string{figure, "/S /Custom /P 6 0 R /Pg 3 0 R /Alt ()"}},
		{"empty ActualText", "figure-alternative-text", fail, []string{figure, "/S /Custom /P 6 0 R /Pg 3 0 R /ActualText ()", other, "/S /Custom /P 6 0 R /Pg 4 0 R /ActualText ()"}},
		{"empty Alt", "formula-alternative-text", fail, []string{figure, "/S /Formula /P 6 0 R /Pg 3 0 R /Alt ()"}},
		{"only ActualText", "formula-alternative-text", fail, []string{figure, "/S /Formula /P 6 0 R /Pg 3 0 R /ActualText (x)"}},
		{"only spaces", "document-title-metadata", fail, xmp(title, "  </rdf:li>")},
		{"unregistered code", "document-language-names-known-language", warn, []string{catalog, " /Lang (qqq) /Metadata"}},
		{"known code", "document-language-names-known-language", pass, []string{catalog, " /Lang (nb-NO) /Metadata"}},
		{"underscore", "document-language-names-known-language", warn, []string{catalog, " /Lang (en_US) /Metadata"}},
		{"empty", "document-language-well-formed", pass, []string{catalog, " /Lang () /Metadata"}},
		{"no such language", "document-language-well-formed", pass, []string{catalog, " /Lang (qqqqqqqq-1) /Metadata"}},
		{"underscore", "document-language-well-formed", fail, []string{catalog, " /Lang (en_US) /Metadata"}},
		{"only a default configuration", "optional-content-configuration-name", idle, []string{catalog, " /OCProperties << /D << >> >>" + catalog}},
		{"default without a name", "optional-content-configuration-name", fail, []string{catalog, " /OCProperties << /D << >> /Configs [<< /Name (A) >>] >>" + catalog}},
		{"empty name", "optional-content-configuration-name", fail, []string{catalog, " /OCProperties << /D << /Name (A) >> /Configs [<< /Name () >>] >>" + catalog}},
		{"empty ID", "note-id", fail, []string{figure, "/S /Note /P 6 0 R /Pg 3 0 R /ID ()"}},
		{"ID", "note-id", pass, []string{figure, "/S /Note /P 6 0 R /Pg 3 0 R /ID (a)"}},
		{"a space as the ID", "note-id", pass, []string{figure, "/S /Note /P 6 0 R /Pg 3 0 R /ID ( )"}},
		{"own ID", "note-ids-unique", pass, []string{figure, "/S /Note /P 6 0 R /Pg 3 0 R /ID (a)"}},
		{"the ID of another element", "note-ids-unique", fail, []string{figure, "/S /Note /P 6 0 R /Pg 3 0 R /ID (a)", other, "/S /Custom /P 6 0 R /Pg 4 0 R /Alt (synthetic box) /ID (a)"}},
		{"no ID", "note-ids-unique", idle, []string{figure, "/S /Note /P 6 0 R /Pg 3 0 R"}},
		{"with a label", "note-label", pass, inside("Lbl", "Note")},
		{"without a label", "note-label", warn, inside("P", "Note")},
		{"in a paragraph", "note-sits-beside-paragraph", warn, inside("Note", "P")},
		{"in a span", "note-sits-beside-paragraph", pass, inside("Note", "Span")},
		{"a block after the paragraph", "note-sits-beside-paragraph", pass, blockNote},
		{"no Contents", "annotation-alternative-description", fail, annotation("/Subtype /Highlight")},
		{"empty Contents", "annotation-alternative-description", fail, annotation("/Subtype /Highlight /Contents ()")},
		{"movie with empty Contents", "annotation-alternative-description", warn, annotation("/Subtype /Movie /Contents ()")},
		{"link with empty Contents", "link-annotation-contents", fail, annotation("/Subtype /Link /Contents ()")},
		{"link without Contents", "link-annotation-contents", fail, annotation("/Subtype /Link")},
		{"link with Contents", "link-annotation-contents", pass, annotation("/Subtype /Link /Contents (Go to section)")},
		{"empty TU", "form-field-alternative-description", fail, field("/TU ()")},
		{"hidden", "form-field-alternative-description", idle, field("/F 2")},
		{"TU of the widget only", "form-field-alternative-description", fail, parent("")},
		{"TU of the field", "form-field-alternative-description", pass, parent("/TU (Your name)")},
		{"only Alt", "form-field-alternative-description", pass, field("/StructParent 3",
			figure, "/S /Form /P 6 0 R /Pg 3 0 R /Alt (Your name)", "/K 0 >>", "/K << /Type /OBJR /Pg 3 0 R /Obj 17 0 R >> >>", "2 [13 0 R]", "2 [13 0 R] 3 11 0 R")},

		{"not a number", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part>banana</pdfuaid:part>")},
		{"empty", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part></pdfuaid:part>")},
		{"another part", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part>2</pdfuaid:part>")},
		{"two parts", "pdf-ua-version-identifier-present", fail, xmp(part, part+"<pdfuaid:part>2</pdfuaid:part>")},
		{"white space", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part> 1 </pdfuaid:part>")},
		{"leading zero", "pdf-ua-version-identifier-present", pass, xmp(part, "<pdfuaid:part>01</pdfuaid:part>")},
		{"sign", "pdf-ua-version-identifier-present", pass, xmp(part, "<pdfuaid:part>+1</pdfuaid:part>")},
		{"negative", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part>-1</pdfuaid:part>")},
		{"not an integer", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part>1.0</pdfuaid:part>")},
		{"unordered array", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part><rdf:Bag><rdf:li>1</rdf:li></rdf:Bag></pdfuaid:part>")},
		{"ordered array", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part><rdf:Seq><rdf:li>1</rdf:li></rdf:Seq></pdfuaid:part>")},
		{"structure", "pdf-ua-version-identifier-present", fail, xmp(part, `<pdfuaid:part rdf:parseType="Resource"><pdfuaid:x>1</pdfuaid:x></pdfuaid:part>`)},
		{"structure in a description", "pdf-ua-version-identifier-present", fail, xmp(part, "<pdfuaid:part><rdf:Description><pdfuaid:x>1</pdfuaid:x></rdf:Description></pdfuaid:part>")},
		{"qualified", "pdf-ua-version-identifier-present", pass, xmp(part, "<pdfuaid:part> <rdf:Description> <rdf:value>1</rdf:value> <pdfuaid:q>2</pdfuaid:q> </rdf:Description> </pdfuaid:part>")},
		{"qualified as a resource", "pdf-ua-version-identifier-present", pass, xmp(part, `<pdfuaid:part rdf:parseType="Resource"> <pdfuaid:q>2</pdfuaid:q> <rdf:value>1</rdf:value> </pdfuaid:part>`)},
		{"another part, qualified", "pdf-ua-version-identifier-present", fail, xmp(part, `<pdfuaid:part rdf:parseType="Resource"><rdf:value>2</rdf:value><pdfuaid:q>1</pdfuaid:q></pdfuaid:part>`)},
		{"array as the qualified value", "pdf-ua-version-identifier-present", fail, xmp(part, `<pdfuaid:part rdf:parseType="Resource"><rdf:value><rdf:Bag><rdf:li>1</rdf:li></rdf:Bag></rdf:value></pdfuaid:part>`)},
		{"reference", "pdf-ua-version-identifier-present", fail, xmp(part, `<pdfuaid:part rdf:resource="https://example.org/">1</pdfuaid:part>`)},
		{"about two resources", "pdf-ua-version-identifier-present", fail, xmp(`rdf:about=""`, `rdf:about="urn:a"`, "</rdf:RDF>", `<rdf:Description rdf:about="urn:b"/></rdf:RDF>`)},
		{"about one resource", "pdf-ua-version-identifier-present", pass, xmp(`rdf:about=""`, `rdf:about="urn:a"`, "</rdf:RDF>", `<rdf:Description rdf:about=""/><rdf:Description rdf:about="urn:a"/></rdf:RDF>`)},
		{"twice the same", "pdf-ua-version-identifier-present", fail, xmp(part, part+part)},
		{"attribute and element", "pdf-ua-version-identifier-present", fail, xmp(`rdf:about=""`, `rdf:about="" pdfuaid:part="1"`)},
		{"in two descriptions", "pdf-ua-version-identifier-present", fail, xmp("</rdf:RDF>", `<rdf:Description xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/" pdfuaid:part="1"/></rdf:RDF>`)},
		{"amendment twice", "pdf-ua-version-identifier-present", fail, xmp(part, part+"<pdfuaid:amd>1:2020</pdfuaid:amd><pdfuaid:amd>1:2020</pdfuaid:amd>")},
		{"RDF with another prefix", "pdf-ua-version-identifier-present", pass, xmp(pdftest.CatalogXMP, otherPrefix)},
		{"RDF with another prefix", "document-title-metadata", pass, xmp(pdftest.CatalogXMP, otherPrefix)},
		{"prefix of RDF for something else", "pdf-ua-version-identifier-present", fail, xmp(rdf, "http://example.com/")},
		{"as an attribute", "pdf-ua-version-identifier-present", pass, xmp(`rdf:about=""`, `rdf:about="" pdfuaid:part="1"`, part, "")},
		{"another part as an attribute", "pdf-ua-version-identifier-present", fail, xmp(`rdf:about=""`, `rdf:about="" pdfuaid:part="2"`, part, "")},
		{"another namespace", "pdf-ua-version-identifier-present", fail, xmp("http://www.aiim.org/pdfua/ns/id/", "http://example.com/")},
		{"another prefix", "pdf-ua-version-identifier-present", fail, xmp("xmlns:pdfuaid=", "xmlns:ua=", part, "<ua:part>1</ua:part>")},
		{"amendment", "pdf-ua-version-identifier-present", pass, xmp(part, part+"<pdfuaid:amd>banana</pdfuaid:amd>")},
		{"amendment with another prefix", "pdf-ua-version-identifier-present", fail, xmp("xmlns:pdfuaid=", identification+"xmlns:pdfuaid=", part, part+"<ua:amd>1:2020</ua:amd>")},
		{"corrigendum with another prefix", "pdf-ua-version-identifier-present", fail, xmp("xmlns:pdfuaid=", identification+"xmlns:pdfuaid=", part, part+"<ua:corr>1</ua:corr>")},
		{"none", "pdf-ua-version-identifier-present", fail, xmp(part, "")},
		{"digits first", "document-language-well-formed", fail, []string{catalog, " /Lang (12-en) /Metadata"}},
		{"group of nine", "document-language-well-formed", fail, []string{catalog, " /Lang (en-abcdefghi) /Metadata"}},
		{"both names", "embedded-file-carries-names", pass, file("/Type /Filespec /F (a) /UF (a) /EF << /F 8 0 R >>")},
		{"no UF", "embedded-file-carries-names", fail, file("/Type /Filespec /F (a) /EF << /F 8 0 R >>")},
		{"null UF", "embedded-file-carries-names", fail, file("/Type /Filespec /F (a) /UF null /EF << /F 8 0 R >>")},
		{"empty names", "embedded-file-carries-names", fail, file("/Type /Filespec /F () /UF () /EF << /F 8 0 R >>")},
		{"empty UF in UTF-16", "embedded-file-carries-names", fail, file("/Type /Filespec /F (a) /UF <FEFF> /EF << /F 8 0 R >>")},
		{"white space as names", "embedded-file-carries-names", pass, file("/Type /Filespec /F ( ) /UF ( ) /EF << /F 8 0 R >>")},
		{"tree without a file", "embedded-file-carries-names", undecided, tree("/F (a) /EF << >>")},
		{"tree with a number for the file", "embedded-file-carries-names", undecided, tree("/F (a) /UF (a) /EF << /F 5 >>")},
		{"tree without EF", "embedded-file-carries-names", undecided, tree("/F (a) /UF (a)")},
		{"tree with a null EF", "embedded-file-carries-names", undecided, tree("/Type /Filespec /F (a) /UF (a) /EF null")},
		{"tree with a number for the file and a Type", "embedded-file-carries-names", undecided, tree("/Type /Filespec /F (a) /UF (a) /EF << /F 5 >>")},
		{"tree with a string", "embedded-file-carries-names", undecided, []string{catalog, " /Names << /EmbeddedFiles << /Names [(a) (b)] >> >>" + catalog}},
		{"entry that something else names first", "embedded-file-carries-names", undecided, []string{catalog, " /AF [17 0 R] /Names << /EmbeddedFiles << /Names [(a) 17 0 R] >> >>" + catalog, "/Entries null", "/Type /Filespec /F (a)"}},
		{"entry that another entry names", "embedded-file-carries-names", undecided, and(tree("/F (a) /UF (a) /EF << /F 8 0 R >> /Other 17 0 R"), []string{"/Names [(a) <<", "/Names [(b) 17 0 R (a) <<", "/Entries null", "/F (a)"})},
		{"empty tree", "embedded-file-carries-names", idle, []string{catalog, " /Names << /EmbeddedFiles << /Names [] >> >>" + catalog}},
		{"tree without a file and a failure", "embedded-file-carries-names", fail, and(file("/Type /Filespec /F (a) /EF << /F 8 0 R >>"), tree("/F (a) /EF << >>"))},
		{"no UF, and a dangling reference elsewhere", "embedded-file-carries-names", fail, file("/Type /Filespec /F (a) /EF << /F 8 0 R >> >> 99 0 R <<")},
		{"no UF, and a repeated key elsewhere", "embedded-file-carries-names", fail, and(file("/Type /Filespec /F (a) /EF << /F 8 0 R >> >> 17 0 R <<"), []string{"/Entries null", "/A 1 /A 2"})},
		{"no UF, and a Type elsewhere that cannot be read", "embedded-file-carries-names", fail, file("/Type /Filespec /F (a) /EF << /F 8 0 R >> >> << /Type 99 0 R")},
		{"no UF, and Names that cannot be read", "embedded-file-carries-names", fail, []string{catalog, " /AF << /F (a) /EF << /F 8 0 R >> >> /Names 99 0 R" + catalog}},
		{"both names, and a proven-undefined reference elsewhere", "embedded-file-carries-names", pass, file("/F (a) /UF (a) /EF << /F 8 0 R >> >> 99 0 R <<")},
		{"both names, and a proven-undefined Names", "embedded-file-carries-names", pass, []string{catalog, " /AF << /F (a) /UF (a) /EF << /F 8 0 R >> >> /Names 99 0 R" + catalog}},
		{"both names, and an unreadable reference elsewhere", "embedded-file-carries-names", undecided, and(file("/F (a) /UF (a) /EF << /F 8 0 R >> >> 17 0 R <<"), []string{object, "17 0 R"})},
		{"both names, and Names that cannot be read", "embedded-file-carries-names", undecided, []string{catalog, " /AF << /F (a) /UF (a) /EF << /F 8 0 R >> >> /Names 17 0 R" + catalog, object, "17 0 R"}},
		{"tree with a file", "embedded-file-carries-names", pass, tree("/F (a) /UF (a) /EF << /F 8 0 R >>")},
		{"no Type", "embedded-file-carries-names", fail, file("/F (a) /EF << /F 8 0 R >>")},
		{"no Type and both names", "embedded-file-carries-names", pass, file("/F (a) /UF (a) /EF << /UF 8 0 R >>")},
		{"no embedded file", "embedded-file-carries-names", idle, file("/Type /Filespec /F (a)")},
		{"other use of the key", "embedded-file-carries-names", idle, []string{"/Entries null", "/EF << /Type /Font /Subtype /Type1 >>", catalog, " /Names 17 0 R" + catalog}},

		{"none", "text-runs-declare-their-language", fail, and(trueType(""), noLanguage)},
		{"empty", "text-runs-declare-their-language", fail, and(trueType(""), emptyLanguage)},
		{"empty in UTF-16", "text-runs-declare-their-language", fail, and(trueType(""), noLanguage, []string{" /Metadata", " /Lang <FEFF> /Metadata"})},
		{"empty on the element", "text-runs-declare-their-language", fail, and(trueType(""), noLanguage, []string{figure, figure + " /Lang ()"})},
		{"tagged text in an untagged Span", "text-runs-declare-their-language", fail, and(marked("/Span << /Lang (en) >> BDC /Custom << /MCID 0 >>", "EMC EMC"), noLanguage)},
		{"tagged text in an untagged Span without a language", "text-runs-declare-their-language", pass, and(marked("/Span << /Lang () >> BDC /Custom << /MCID 0 >>", "EMC EMC"), onlyDocument)},
		{"after tagged text in an untagged Span", "text-runs-declare-their-language", pass, and(marked("/Span << /Lang (en) >> BDC /Custom << /MCID 0 >> BDC EMC /Other << >>", "EMC EMC"), noLanguage)},
		{"after tagged text in an untagged Span without a language", "text-runs-declare-their-language", fail, and(marked("/Span << /Lang () >> BDC /Custom << /MCID 0 >> BDC EMC /Other << >>", "EMC EMC"), onlyDocument)},
		{"untagged content in a Span in tagged text", "text-runs-declare-their-language", pass, and(marked("/Custom << /MCID 0 >> BDC /Span << /Lang (en) >> BDC /Other << >>", "EMC EMC EMC"), noLanguage)},
		{"on the element", "text-runs-declare-their-language", pass, and(trueType(""), noLanguage, []string{figure, figure + " /Lang (en)"})},
		{"font that cannot be read", "text-runs-declare-their-language", fail, and(composite("/Foo-H", ""), noLanguage)},
		{"replaced", "text-runs-declare-their-language", idle, and(trueType(""), []string{figure, figure + " /ActualText (x)"}, noLanguage)},
		{"empty stops the document language", "text-runs-declare-their-language", fail, and(trueType(""), []string{figure, figure + " /Lang ()"}, noOwn)},
		{"empty in UTF-16 stops the document language", "text-runs-declare-their-language", fail, and(trueType(""), []string{figure, figure + " /Lang <FEFF>"}, noOwn)},
		{"empty further out", "text-runs-declare-their-language", pass, and(trueType(""), []string{figure, figure + " /Lang (en)", "/S /Document /Lang (en-US)", "/S /Document /Lang ()"}, noOwn)},
		{"empty in the property list", "text-runs-declare-their-language", fail, and(marked("/Span << /MCID 0 /Lang () >>", "EMC"))},
		{"empty in an inner property list", "text-runs-declare-their-language", fail, and(marked("/Custom << /MCID 0 >> BDC /Span << /Lang () >>", "EMC EMC"))},
		{"after an inner property list", "text-runs-declare-their-language", pass, and(marked("/Custom << /MCID 0 >> BDC /Span << /Lang () >> BDC EMC /Span << >>", "EMC EMC"))},
		{"in the property list", "text-runs-declare-their-language", pass, and(marked("/Span << /MCID 0 /Lang (en) >>", "EMC"), noLanguage)},
		{"in an inner property list", "text-runs-declare-their-language", pass, and(marked("/Custom << /MCID 0 >> BDC /Span << /Lang (en) >>", "EMC EMC"), emptyLanguage)},
		{"empty stops the document language", "alternative-text-declares-language", fail, and([]string{figure, figure + " /Lang ()"}, noOwn)},
		{"empty further out", "alternative-text-declares-language", pass, and([]string{figure, figure + " /Lang (en)", other, other + " /Lang (en)", "/S /Document /Lang (en-US)", "/S /Document /Lang ()"}, noOwn)},
		{"empty around the element", "alternative-text-declares-language", fail, []string{"/S /Document /Lang (en-US)", "/S /Document /Lang ()", " /Lang (fr)", ""}},
		{"empty in the property list", "alternative-text-declares-language", fail, and(marked("/Span << /MCID 0 /Lang () /Alt (x) >>", "EMC"))},
		{"empty stops the document language", "actualtext-declares-language", fail, and([]string{figure, figure + " /ActualText (x) /Lang ()"}, noOwn)},
		{"empty stops the document language", "expansion-text-declares-language", fail, and([]string{figure, figure + " /E (x) /Lang ()"}, noOwn)},
		{"none", "alternative-text-declares-language", fail, noLanguage},
		{"empty", "alternative-text-declares-language", fail, emptyLanguage},
		{"none", "actualtext-declares-language", fail, and([]string{figure, figure + " /ActualText (x)"}, noLanguage)},
		{"empty", "actualtext-declares-language", fail, and([]string{figure, figure + " /ActualText (x)"}, emptyLanguage)},
		{"none", "expansion-text-declares-language", fail, and([]string{figure, figure + " /E (x)"}, noLanguage)},
		{"empty", "expansion-text-declares-language", fail, and([]string{figure, figure + " /E (x)"}, emptyLanguage)},
		{"outside the tree", "annotation-text-declares-language", fail, and(annotation("/Subtype /Highlight /Contents (x)"), noLanguage)},
		{"outside the tree with a language", "annotation-text-declares-language", pass, annotation("/Subtype /Highlight /Contents (x)")},
		{"no Contents", "annotation-text-declares-language", idle, and(annotation("/Subtype /Highlight"), noLanguage)},
		{"in the tree", "annotation-text-declares-language", fail, and(annotation("/Subtype /Highlight /Contents (x) /StructParent 3"), inside("Annot", ""), noLanguage)},
		{"empty", "annotation-text-declares-language", fail, and(annotation("/Subtype /Highlight /Contents (x) /StructParent 3"), inside("Annot", ""), emptyLanguage)},
		{"empty on the element", "annotation-text-declares-language", fail, and(annotation("/Subtype /Highlight /Contents (x) /StructParent 3"), inside("Annot /Lang ()", ""), noLanguage)},
		{"empty stops the document language", "annotation-text-declares-language", fail, and(annotation("/Subtype /Highlight /Contents (x) /StructParent 3"), inside("Annot /Lang ()", ""), noOwn)},
		{"replaced", "annotation-text-declares-language", idle, and(annotation("/Subtype /Highlight /Contents (x) /StructParent 3"), inside("Annot /ActualText (y)", ""), noLanguage)},
		{"empty ActualText does not excuse", "annotation-text-declares-language", fail, and(annotation("/Subtype /Highlight /Contents (x) /StructParent 3"), inside("Annot /ActualText ()", ""), noLanguage)},
		{"outside the tree", "form-field-text-declares-language", fail, and(field("/TU (x)"), noLanguage)},
		{"outside the tree with a language", "form-field-text-declares-language", pass, field("/TU (x)")},
		{"in the tree", "form-field-text-declares-language", fail, and(field("/TU (x) /StructParent 3"), inside("Form", ""), noLanguage)},
		{"on the element", "form-field-text-declares-language", pass, and(field("/TU (x) /StructParent 3"), inside("Form /Lang (en)", ""), noLanguage)},
		{"empty", "form-field-text-declares-language", fail, and(field("/TU (x) /StructParent 3"), inside("Form", ""), emptyLanguage)},
		{"no TU", "form-field-text-declares-language", idle, and(field("/StructParent 3"), inside("Form", ""), noLanguage)},
		{"no TU and a language", "form-field-text-declares-language", idle, and(field("/StructParent 3"), inside("Form", ""))},
		{"field above the widget", "form-field-text-declares-language", fail, and(parent("/TU (x)"), noLanguage)},
		{"empty stops the document language", "form-field-text-declares-language", fail, and(field("/TU (x) /StructParent 3"), inside("Form /Lang ()", ""), noOwn)},
		{"two widgets, the first with a language", "form-field-text-declares-language", fail, and(twoWidgets("17 0 R 19 0 R", " /Lang (en)", ""), noLanguage)},
		{"two widgets, the last with a language", "form-field-text-declares-language", fail, and(twoWidgets("19 0 R 17 0 R", " /Lang (en)", ""), noLanguage)},
		{"two widgets with a language", "form-field-text-declares-language", pass, and(twoWidgets("17 0 R 19 0 R", " /Lang (en)", " /Lang (en)"), noLanguage)},
		{"two widgets and the document language", "form-field-text-declares-language", pass, and(twoWidgets("17 0 R 19 0 R", " /Lang (en)", ""), noOwn)},
		{"two widgets, one with an empty language", "form-field-text-declares-language", fail, and(twoWidgets("17 0 R 19 0 R", "", " /Lang ()"), noOwn)},
		{"further out", "form-field-text-declares-language", undecided, and(field("/TU (x) /StructParent 3"), inside("Form", "P /Lang (en)"), noLanguage)},
		{"further out and in the document", "form-field-text-declares-language", pass, and(field("/TU (x) /StructParent 3"), inside("Form", "P /Lang (en)"), noOwn)},
		{"on the element and empty further out", "form-field-text-declares-language", pass, and(field("/TU (x) /StructParent 3"), inside("Form /Lang (en)", "P /Lang ()"), noLanguage)},
		{"empty on the element and a language further out", "form-field-text-declares-language", fail, and(field("/TU (x) /StructParent 3"), inside("Form /Lang ()", "P /Lang (en)"), noLanguage)},
		{"two widgets, one with a language from further out", "form-field-text-declares-language", undecided, and(twoWidgets("17 0 R 19 0 R", " /Lang (en)", ""), []string{catalog, " /Metadata", " /Lang (fr)", ""})},
		{"two widgets, the first further out and the last without", "form-field-text-declares-language", fail, and(twoWidgets("17 0 R 19 0 R", "", ""), noLanguage, further)},
		{"two widgets, the first without and the last further out", "form-field-text-declares-language", fail, and(twoWidgets("19 0 R 17 0 R", "", ""), noLanguage, further)},
		{"two widgets, the language of the last cannot be read", "form-field-text-declares-language", undecided, and(twoWidgets("17 0 R 19 0 R", " /Lang (en)", " /Lang 5"), noLanguage)},
		{"two widgets, the language of the first cannot be read", "form-field-text-declares-language", undecided, and(twoWidgets("19 0 R 17 0 R", " /Lang (en)", " /Lang 5"), noLanguage)},
		{"further out, next to a failure", "form-field-text-declares-language", fail, and(field("/TU (x) /StructParent 3"), inside("Form", "P /Lang (en)"), noLanguage, []string{"/Fields [17 0 R]", "/Fields [17 0 R 18 0 R]", cmap, "<< /FT /Tx /T (b) /TU (x) >>"})},
		{"group of fields", "form-field-text-declares-language", fail, and(parent("/TU (x)"), []string{"/Subtype /Widget", "/Subtype /Widget /FT /Tx /T (b)"}, noLanguage)},

		{"pop-up", "annotation-alternative-description", idle, annotation("/Subtype /Popup")},
		{"movie without Contents", "annotation-alternative-description", warn, annotation("/Subtype /Movie")},
		{"watermark without Contents", "annotation-alternative-description", warn, annotation("/Subtype /Watermark")},
		{"3D without Contents", "annotation-alternative-description", warn, annotation("/Subtype /3D")},
		{"sound without Contents", "annotation-alternative-description", fail, annotation("/Subtype /Sound")},
		{"screen without Contents", "annotation-alternative-description", warn, annotation("/Subtype /Screen")},
		{"link excluded", "annotation-alternative-description", idle, annotation("/Subtype /Link")},
		{"catalog Lang covers x-default", "metadata-text-declares-language", pass, nil},
		{"no catalog Lang with x-default", "metadata-text-declares-language", fail, noLanguage},
		{"empty catalog Lang with x-default", "metadata-text-declares-language", fail, emptyLanguage},
		{"specific xml:lang without catalog Lang", "metadata-text-declares-language", pass, and(xmp(`xml:lang="x-default"`, `xml:lang="en-US"`), noLanguage)},
		{"hidden", "annotation-tagged-annot", idle, annotation("/Subtype /Highlight /F 2")},
		{"pop-up", "annotation-tagged-annot", idle, annotation("/Subtype /Popup")},
		{"not tagged", "annotation-tagged-annot", fail, annotation("/Subtype /Highlight")},
		{"only StructParent", "annotation-tagged-annot", fail, and(annotation("/Subtype /Highlight /StructParent 3"), pointsTo("Annot"))},
		{"only StructParent", "link-annotation-tagged-link", fail, and(annotation("/Subtype /Link /StructParent 3"), pointsTo("Link"))},
		{"only StructParent", "widget-annotation-tagged-form", fail, and(field("/StructParent 3"), pointsTo("Form"))},
		{"hidden", "link-annotation-tagged-link", idle, annotation("/Subtype /Link /F 2")},
		{"in Link", "link-annotation-tagged-link", pass, and(annotation("/Subtype /Link /StructParent 3"), inside("Link", ""))},
		{"without StructParent", "link-annotation-tagged-link", pass, and(annotation("/Subtype /Link"), inside("Link", ""))},
		{"in Span in Link", "link-annotation-tagged-link", fail, and(annotation("/Subtype /Link /StructParent 3"), inside("Span", "Link"))},
		{"hidden", "widget-annotation-tagged-form", idle, field("/F 2")},
		{"in Span in Form", "widget-annotation-tagged-form", fail, and(field("/StructParent 3"), inside("Span", "Form"))},
		{"in a row", "caption-element-placement", fail, inside("Caption", "TR")},
		{"in a paragraph", "caption-element-placement", warn, inside("Caption", "P")},
		{"in the document", "caption-element-placement", pass, []string{figure, "/S /Caption /P 6 0 R /Pg 3 0 R"}},
		{"in a row", "l-element-placement", fail, inside("L", "TR")},
		{"in a paragraph", "l-element-placement", warn, inside("L", "P")},
		{"with an item", "l-element-placement", pass, inside("LI", "L")},
		{"with content", "l-element-placement", undecided, inside("L", "Div")},
		{"with a paragraph", "l-element-placement", undecided, inside("P", "L")},
		{"with a label", "l-element-placement", pass, inside("Lbl", "L")},
		{"in a list", "li-element-placement", pass, inside("LI", "L")},
		{"in a section", "li-element-placement", fail, inside("LI", "Sect")},
		{"with a paragraph", "li-element-placement", fail, inside("P", "LI")},
		{"in an item", "lbody-element-placement", pass, inside("LBody", "LI")},
		{"in a list", "lbody-element-placement", fail, inside("LBody", "L")},
		{"in a list", "lbl-element-placement", fail, inside("Lbl", "L")},
		{"in a note", "lbl-element-placement", pass, inside("Lbl", "Note")},
		{"one", "list-item-one-body", pass, inside("LBody", "LI")},
		{"in a group", "list-item-one-body", fail, inside("Div", "LI")},
		{"in a list", "toc-element-placement", fail, inside("TOC", "L")},
		{"with an entry", "toc-element-placement", pass, inside("TOCI", "TOC")},
		{"with content", "toc-element-placement", fail, inside("TOC", "Div")},
		{"with a paragraph", "toc-element-placement", fail, inside("P", "TOC")},
		{"with a label", "toc-element-placement", pass, inside("Lbl", "TOC")},
		{"in a section", "toci-element-placement", fail, inside("TOCI", "Sect")},
		{"in a list item", "toci-element-placement", fail, inside("TOCI", "LI")},
		{"with content", "toci-element-placement", fail, inside("TOCI", "TOC")},
		{"with a paragraph", "toci-element-placement", fail, inside("P", "TOCI")},
		{"with a link", "toc-entry-contains-one-link", pass, inside("Link", "TOCI")},
		{"without a link", "toc-entry-contains-one-link", warn, inside("P", "TOCI")},
		{"without an RT", "ruby-element-placement", fail, inside("RB", "Ruby")},
		{"with content", "ruby-element-placement", fail, inside("Ruby", "P")},
		{"in Ruby", "rb-element-placement", pass, inside("RB", "Ruby")},
		{"in a paragraph", "rb-element-placement", fail, inside("RB", "P")},
		{"in Ruby", "rt-element-placement", pass, inside("RT", "Ruby")},
		{"in a paragraph", "rt-element-placement", fail, inside("RT", "P")},
		{"in Ruby without an RT", "rp-element-placement", undecided, inside("RP", "Ruby")},
		{"in a paragraph", "rp-element-placement", fail, inside("RP", "P")},
		{"with content", "warichu-element-placement", pass, inside("Warichu", "P")},
		{"in the document", "warichu-element-placement", warn, inside("WT", "Warichu")},
		{"without a WT", "warichu-element-placement", fail, inside("WP", "Warichu")},
		{"in a row", "warichu-element-placement", fail, inside("Warichu", "TR")},
		{"in a list", "art-element-placement", fail, inside("Art", "L")},
		{"in a paragraph", "blockquote-element-placement", warn, inside("BlockQuote", "P")},
		{"in a heading", "div-element-placement", warn, inside("Div", "H1")},
		{"in a section", "div-element-placement", pass, inside("Div", "Sect")},
		{"in a row", "sect-element-placement", idle, inside("Sect", "TR")},
		{"in a warichu", "sect-element-placement", warn, inside("Sect", "Warichu")},
		{"in a section", "bibentry-element-placement", warn, inside("BibEntry", "Sect")},
		{"in a paragraph", "code-element-placement", pass, inside("Code", "P")},
		{"in a list item", "quote-element-placement", idle, inside("Quote", "LI")},
		{"in a list", "span-element-placement", fail, inside("Span", "L")},
		{"below no standard type", "div-element-placement", idle, inside("Div", "Mine")},
		{"below no standard type", "span-element-placement", idle, inside("Span", "Mine")},
		{"in a section", "annot-element-placement", warn, inside("Annot", "Sect")},
		{"in a table of contents", "annot-element-placement", idle, inside("Annot", "TOC")},
		{"in a paragraph", "form-element-placement", pass, inside("Form", "P")},
		{"in a list", "form-element-placement", fail, inside("Form", "L")},
		{"in a cell", "link-element-placement", pass, inside("Link", "TD")},
		{"in a ruby", "link-element-placement", idle, inside("Link", "Ruby")},
		{"in a caption", "span-element-placement", warn, inside("Span", "Caption")},
		{"in a paragraph", "h-element-placement", warn, inside("H", "P")},
		{"in a list", "h1-element-placement", fail, inside("H1", "L")},
		{"in a row", "h2-element-placement", idle, inside("H2", "TR")},
		{"in a list item", "h3-element-placement", idle, inside("H3", "LI")},
		{"in a section", "h4-element-placement", pass, inside("H4", "Sect")},
		{"in a warichu", "h5-element-placement", warn, inside("H5", "Warichu")},
		{"below no standard type", "h6-element-placement", idle, inside("H6", "Mine")},
		{"in a heading", "index-element-placement", warn, inside("Index", "H1")},
		{"in Warichu without a WP", "wt-element-placement", fail, inside("WT", "Warichu")},
		{"in Warichu without a WT", "wp-element-placement", undecided, inside("WP", "Warichu")},
		{"in a paragraph", "wp-element-placement", fail, inside("WP", "P")},

		{"by name", "non-symbolic-truetype-font-declares-encoding", pass, trueType("/Encoding /WinAnsiEncoding")},
		{"as the base", "non-symbolic-truetype-font-declares-encoding", pass, trueType("/Encoding << /BaseEncoding /MacRomanEncoding >>")},
		{"other name", "non-symbolic-truetype-font-declares-encoding", fail, trueType("/Encoding /MacExpertEncoding")},
		{"other base", "non-symbolic-truetype-font-declares-encoding", fail, trueType("/Encoding << /BaseEncoding /MacExpertEncoding >>")},
		{"no base", "non-symbolic-truetype-font-declares-encoding", fail, trueType("/Encoding << /Differences [] >>")},
		{"base not a name", "non-symbolic-truetype-font-declares-encoding", fail, trueType("/Encoding << /BaseEncoding 5 >>")},
		{"not a name", "non-symbolic-truetype-font-declares-encoding", fail, trueType("/Encoding [/WinAnsiEncoding]")},
		{"none", "non-symbolic-truetype-font-declares-encoding", fail, trueType("")},
		{"not used by text", "non-symbolic-truetype-font-declares-encoding", idle, and(trueType("/Encoding /MacExpertEncoding"), []string{"(A) Tj", "      "})},
		{"invisible", "non-symbolic-truetype-font-declares-encoding", fail, and(trueType(""), []string{">> BDC BT /F1 12 Tf (A) Tj ET", ">>BDC BT/F1 1 Tf 3 Tr(A)Tj ET"})},
		{"flags that do not decide", "non-symbolic-truetype-font-declares-encoding", undecided, and(trueType(""), noFlags)},
		{"flags that do not decide, right for both", "non-symbolic-truetype-font-declares-encoding", pass, and(trueType("/Encoding /WinAnsiEncoding"), noFlags)},
		{"flags that do not decide, wrong for both", "non-symbolic-truetype-font-declares-encoding", fail, and(trueType("/Encoding /StandardEncoding"), noFlags)},
		{"symbolic", "non-symbolic-truetype-font-declares-encoding", idle, and(trueType(""), symbolic)},
		{"composite", "non-symbolic-truetype-font-declares-encoding", idle, composite("/Foo-H", "")},
		{"listed names", "non-symbolic-truetype-names-standard", pass, trueType("/Encoding << /Differences [65 /Aacute /alpha] >>")},
		{"another name", "non-symbolic-truetype-names-standard", fail, trueType("/Encoding << /Differences [65 /Aacute /g12] >>")},
		{"name made of listed ones", "non-symbolic-truetype-names-standard", fail, trueType("/Encoding << /Differences [65 /f_i] >>")},
		{"no Differences", "non-symbolic-truetype-names-standard", idle, trueType("/Encoding /WinAnsiEncoding")},
		{"flags that do not decide, wrong for both", "non-symbolic-truetype-names-standard", fail, and(trueType("/Encoding << /Differences [65 /g12] >>"), noFlags)},
		{"symbolic", "non-symbolic-truetype-names-standard", idle, and(trueType("/Encoding << /Differences [65 /g12] >>"), symbolic)},
		{"none", "symbolic-truetype-font-declares-no-encoding", pass, and(trueType(""), symbolic)},
		{"by name", "symbolic-truetype-font-declares-no-encoding", fail, and(trueType("/Encoding /WinAnsiEncoding"), symbolic)},
		{"flags that do not decide", "symbolic-truetype-font-declares-no-encoding", undecided, and(trueType("/Encoding /WinAnsiEncoding"), noFlags)},
		{"flags that do not decide, right for both", "symbolic-truetype-font-declares-no-encoding", pass, and(trueType(""), noFlags)},
		{"non-symbolic", "symbolic-truetype-font-declares-no-encoding", idle, trueType("/Encoding /WinAnsiEncoding")},
		{"not used by text", "composite-font-registry-matches", idle, and(composite("18 0 R", ""), []string{"(A) Tj", "      "})},
		{"another ordering", "composite-font-ordering-matches", fail, composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 0 >>")},
		{"no ordering", "composite-font-ordering-matches", fail, composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Supplement 0 >>")},
		{"another registry", "composite-font-registry-matches", fail, composite("18 0 R", "/CIDSystemInfo << /Registry (Other) /Ordering (GB1) /Supplement 0 >>")},
		{"same registry", "composite-font-registry-matches", pass, composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 0 >>")},
		{"no registry", "composite-font-registry-matches", fail, composite("18 0 R", "/CIDSystemInfo << /Ordering (GB1) /Supplement 0 >>")},
		{"null registry", "composite-font-registry-matches", fail, composite("18 0 R", "/CIDSystemInfo << /Registry null /Ordering (GB1) /Supplement 0 >>")},
		{"registry not a string", "composite-font-registry-matches", fail, composite("18 0 R", "/CIDSystemInfo << /Registry /Adobe /Ordering (GB1) /Supplement 0 >>")},
		{"no CIDSystemInfo", "composite-font-registry-matches", fail, composite("18 0 R", "")},
		{"CIDSystemInfo in an array", "composite-font-registry-matches", fail, composite("18 0 R", "/CIDSystemInfo [<< /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>]")},
		{"no registry in the CMap", "composite-font-registry-matches", fail, and(composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>"), []string{"/Registry (Adobe) /Ordering (GB1) /Supplement 2 >> /Length", "/Ordering (GB1) /Supplement 2 >> /Length"})},
		{"no CIDSystemInfo in the CMap", "composite-font-registry-matches", fail, and(composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>"), []string{"/CMapName /Sample /CIDSystemInfo", "/CMapName /Sample /Other"})},
		{"no CIDFont", "composite-font-registry-matches", undecided, and(composite("18 0 R", ""), []string{"/DescendantFonts", "/Other"})},
		{"Identity without CIDSystemInfo", "composite-font-registry-matches", idle, composite("/Identity-H", "")},
		{"lower supplement", "composite-font-supplement-not-lower", fail, composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 0 >>")},
		{"no supplement", "composite-font-supplement-not-lower", undecided, composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) >>")},
		{"supplement not an integer", "composite-font-supplement-not-lower", undecided, composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2.0 >>")},
		{"negative supplement", "composite-font-supplement-not-lower", undecided, and(composite("18 0 R", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement -1 >>"), []string{"/Supplement 2 >> /Length", "/Supplement -2 >> /Length"})},
		{"unknown CMap", "fonts-embedded", fail, composite("/Foo-H", "")},
		{"no font program", "fonts-embedded", fail, trueType("/Encoding /WinAnsiEncoding")},
		{"not used by text", "fonts-embedded", idle, and(trueType(""), []string{"(A) Tj", "      "})},
		{"CMap neither predefined nor embedded", "composite-font-ordering-matches", undecided, composite("/Foo-H", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>")},
		{"predefined CMap", "composite-font-ordering-matches", pass, composite("/GBK-EUC-H", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>")},
		{"predefined CMap with another collection", "composite-font-ordering-matches", fail, composite("/GBK-EUC-H", "/CIDSystemInfo << /Registry (Other) /Ordering (CNS1) /Supplement 1 >>")},
		{"invisible", "composite-font-ordering-matches", fail, and(composite("18 0 R", "/CIDSystemInfo << /Registry (Other) /Ordering (CNS1) /Supplement 1 >>"), []string{">> BDC BT /F1 12 Tf (A) Tj ET", ">>BDC BT/F1 1 Tf 3 Tr(A)Tj ET"})},
		{"CMap neither predefined nor embedded", "composite-font-registry-matches", undecided, composite("/Foo-H", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>")},
		{"predefined CMap", "composite-font-registry-matches", pass, composite("/GBK-EUC-H", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>")},
		{"predefined CMap with another collection", "composite-font-registry-matches", fail, composite("/GBK-EUC-H", "/CIDSystemInfo << /Registry (Other) /Ordering (CNS1) /Supplement 1 >>")},
		{"invisible", "composite-font-registry-matches", fail, and(composite("18 0 R", "/CIDSystemInfo << /Registry (Other) /Ordering (CNS1) /Supplement 1 >>"), []string{">> BDC BT /F1 12 Tf (A) Tj ET", ">>BDC BT/F1 1 Tf 3 Tr(A)Tj ET"})},
		{"CMap neither predefined nor embedded", "composite-font-supplement-not-lower", undecided, composite("/Foo-H", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>")},
		{"predefined CMap", "composite-font-supplement-not-lower", pass, composite("/GBK-EUC-H", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>")},
		{"predefined CMap with another collection", "composite-font-supplement-not-lower", fail, composite("/GBK-EUC-H", "/CIDSystemInfo << /Registry (Other) /Ordering (CNS1) /Supplement 1 >>")},
		{"invisible", "composite-font-supplement-not-lower", fail, and(composite("18 0 R", "/CIDSystemInfo << /Registry (Other) /Ordering (CNS1) /Supplement 1 >>"), []string{">> BDC BT /F1 12 Tf (A) Tj ET", ">>BDC BT/F1 1 Tf 3 Tr(A)Tj ET"})},
		{"none", "cidtogidmap-entry-present", fail, and(composite("/Identity-H", ""), []string{"/CIDFontType0", "/CIDFontType2 /FontDescriptor << /FontFile2 18 0 R >>"})},
		{"Identity", "cidtogidmap-entry-present", pass, and(composite("/Identity-H", "/CIDToGIDMap /Identity"), []string{"/CIDFontType0", "/CIDFontType2 /FontDescriptor << /FontFile2 18 0 R >>"})},
		{"stream", "cidtogidmap-entry-present", pass, and(composite("/Identity-H", "/CIDToGIDMap 18 0 R"), []string{"/CIDFontType0", "/CIDFontType2 /FontDescriptor << /FontFile2 18 0 R >>"})},
		{"other name", "cidtogidmap-entry-present", fail, and(composite("/Identity-H", "/CIDToGIDMap /Other"), []string{"/CIDFontType0", "/CIDFontType2 /FontDescriptor << /FontFile2 18 0 R >>"})},
		{"not embedded", "cidtogidmap-entry-present", idle, and(composite("/Identity-H", ""), []string{"/CIDFontType0", "/CIDFontType2"})},
		{"invisible", "cidtogidmap-entry-present", fail, and(composite("/Identity-H", ""), []string{"/CIDFontType0", "/CIDFontType2 /FontDescriptor << /FontFile2 18 0 R >>"}, []string{">> BDC BT /F1 12 Tf (A) Tj ET", ">>BDC BT/F1 1 Tf 3 Tr(A)Tj ET"})},
		{"no TrueType font", "cidtogidmap-entry-present", idle, composite("/Identity-H", "/CIDToGIDMap /Other")},
		{"no CIDFont", "cidtogidmap-entry-present", undecided, and(composite("/Identity-H", ""), []string{"/DescendantFonts", "/Other"})},
		{"encoding of 7.21.7", "text-maps-to-unicode", pass, trueType("/Encoding /WinAnsiEncoding")},
		{"not used by text", "text-maps-to-unicode", idle, and(composite("/Identity-H", ""), []string{"(A) Tj", "      "})},
		{"composite without a map", "text-maps-to-unicode", fail, composite("/Identity-H", "")},
		{"composite without a map, CMap not in the file", "text-maps-to-unicode", fail, composite("/Foo-H", "")},
		{"one of the four collections", "text-maps-to-unicode", undecided, composite("/Identity-H", "/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 0 >>")},
		{"symbolic", "text-maps-to-unicode", fail, and(trueType(""), symbolic)},
		{"invisible", "text-maps-to-unicode", fail, and(trueType(""), symbolic, []string{">> BDC BT /F1 12 Tf (A) Tj ET", ">>BDC BT/F1 1 Tf 3 Tr(A)Tj ET"})},
		{"glyph name of no character", "text-maps-to-unicode", fail, trueType("/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [65 /g12] >>")},
		{"codes that nothing separates", "text-maps-to-unicode", undecided, composite("/Foo-H /ToUnicode 18 0 R", "")},
		{"not listed", "cmap-predefined-or-embedded", fail, composite("/Foo-H", "")},
		{"none", "cmap-predefined-or-embedded", fail, composite("null", "")},
		{"predefined", "cmap-predefined-or-embedded", pass, composite("/GB-EUC-H", "")},
		{"no CMap in the stream", "cmap-predefined-or-embedded", fail, composite("18 0 R", "")},
		{"embedded", "cmap-predefined-or-embedded", pass, embedded("", "")},
		{"base not in the file", "cmap-predefined-or-embedded", fail, embedded("", "/Foo-H usecmap")},
		{"base in the file", "cmap-predefined-or-embedded", pass, embedded("/UseCMap 19 0 R", "")},
		{"base in the file, another in the data", "cmap-predefined-or-embedded", fail, embedded("/UseCMap 19 0 R", "/Foo-H usecmap")},
		{"not used by text", "cmap-predefined-or-embedded", idle, and(composite("/Foo-H", ""), []string{"(A) Tj", "      "})},
		{"invisible", "cmap-predefined-or-embedded", fail, and(composite("/Foo-H", ""), []string{">> BDC BT /F1 12 Tf (A) Tj ET", ">>BDC BT/F1 1 Tf 3 Tr(A)Tj ET"})},
		{"ToUnicode", "cmap-predefined-or-embedded", idle, trueType("/ToUnicode /Foo-H")},
		{"predefined base", "cmap-predefined-or-embedded", pass, embedded("/UseCMap /GB-EUC-H", "/GB-EUC-H usecmap")},
		{"predefined base in the dictionary", "cmap-predefined-or-embedded", pass, embedded("/UseCMap /GB-EUC-H", "")},
		{"another predefined base in the data", "cmap-predefined-or-embedded", undecided, embedded("/UseCMap /GB-EUC-H", "/GBK-EUC-H usecmap")},
		{"no reference", "cmap-references-only-predefined-cmaps", pass, embedded("", "")},
		{"not embedded", "cmap-references-only-predefined-cmaps", undecided, composite("/Foo-H", "")},
		{"predefined", "cmap-references-only-predefined-cmaps", idle, composite("/GB-EUC-H", "")},
		{"UseCMap", "cmap-references-only-predefined-cmaps", pass, embedded("/UseCMap /GB-EUC-H", "/GB-EUC-H usecmap")},
		{"UseCMap not predefined", "cmap-references-only-predefined-cmaps", fail, embedded("/UseCMap /Foo-H", "")},
		{"usecmap not predefined", "cmap-references-only-predefined-cmaps", fail, embedded("", "/Foo-H usecmap")},
		{"embedded one", "cmap-references-only-predefined-cmaps", fail, embedded("/UseCMap 19 0 R", "")},
		{"embedded one with a predefined name", "cmap-references-only-predefined-cmaps", undecided, and(embedded("/UseCMap 19 0 R", ""), []string{"/CMapName /Other", "/CMapName /GB-EUC-H"})},
		{"embedded one that cannot be the predefined one", "cmap-references-only-predefined-cmaps", fail, and(embedded("/UseCMap 19 0 R", ""), []string{"/CMapName /Other", "/CMapName /GB-EUC-V"})},
		{"ToUnicode", "cmap-references-only-predefined-cmaps", idle, and(embedded("", ""), []string{"/Encoding 18 0 R", "/Encoding /GB-EUC-H /ToUnicode 18 0 R"})},
		{"ToUnicode not predefined", "cmap-references-only-predefined-cmaps", undecided, and(embedded("/UseCMap 19 0 R", ""), []string{"/Encoding 18 0 R", "/Encoding /GB-EUC-H /ToUnicode 18 0 R"})},
		{"none in both", "cmap-writing-mode-consistent", pass, embedded("", "")},
		{"same", "cmap-writing-mode-consistent", pass, embedded("/WMode 1", "/WMode 1 def")},
		{"differs", "cmap-writing-mode-consistent", fail, embedded("/WMode 1", "/WMode 0 def")},
		{"only 0 in the dictionary", "cmap-writing-mode-consistent", pass, embedded("/WMode 0", "")},
		{"only 1 in the data", "cmap-writing-mode-consistent", fail, embedded("", "/WMode 1 def")},
		{"differs in the base", "cmap-writing-mode-consistent", fail, and(embedded("/UseCMap 19 0 R", ""), []string{"/CMapName /Other", "/CMapName /Other /WMode 1"})},
		{"predefined", "cmap-writing-mode-consistent", idle, composite("/GB-EUC-V", "")},
	} {
		t.Run(tt.id+" "+tt.name, func(t *testing.T) {
			objects := append(pdftest.CatalogObjects(pdftest.CatalogXMP), object,
				cmap)
			all := strings.Join(objects, "\x00")
			for i := 0; i < len(tt.change); i += 2 {
				if !strings.Contains(all, tt.change[i]) {
					t.Fatalf("no %q in the sample", tt.change[i])
				}
				all = strings.Replace(all, tt.change[i], tt.change[i+1], 1)
			}
			objects = strings.Split(all, "\x00")
			if got := outcomeOf(t, pdftest.SerializeWithInfo(objects, 14), tt.id); got.Outcome != tt.outcome {
				t.Errorf("want %s, got %+v", tt.outcome, got)
			}
		})
	}
}

// What a font rule cannot decide about one font does not hide the failure of another.
func TestFontFailureStands(t *testing.T) {
	composite := func(encoding, info string) string {
		return "<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding " + encoding + " /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sample /FontDescriptor << /FontFile2 8 0 R >> /CIDSystemInfo " + info + " >>] >>"
	}
	const registry, ordering, supplement = "composite-font-registry-matches", "composite-font-ordering-matches", "composite-font-supplement-not-lower"
	noSupplement := composite("8 0 R", "<< /Registry (Adobe) /Ordering (GB1) >>")
	low := composite("8 0 R", "<< /Registry (Adobe) /Ordering (GB1) /Supplement 0 >>")
	unread := composite("8 0 R", "9 0 R")
	others := composite("8 0 R", "<< /Registry (Other) /Ordering (Japan1) /Supplement 2 >>")
	unembedded := composite("/Foo-H", "<< /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>")
	noCIDFont := "<< /Type /Font /Subtype /Type0 /BaseFont /Sample /Encoding 8 0 R >>"
	for _, tt := range []struct{ id, undecided, failing string }{
		{supplement, noSupplement, low},
		{supplement, unread, low},
		{supplement, unembedded, low},
		{supplement, noCIDFont, low},
		{registry, unread, others},
		{registry, unembedded, others},
		{registry, noCIDFont, others},
		{ordering, unread, others},
		{ordering, unembedded, others},
		{ordering, noCIDFont, others},
		{"cidtogidmap-entry-present", noCIDFont, low},
	} {
		run := func(fonts ...string) rule.Outcome {
			return outcomeOf(t, pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Contents 7 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Contents 7 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
				fonts[0], fonts[1],
				pdftest.Stream("", "BT /F1 12 Tf (AA) Tj ET"),
				pdftest.Stream("/Type /CMap /CMapName /Sample /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 2 >>", ""),
				"9 0 R",
			}), tt.id).Outcome
		}
		if got := run(tt.undecided, tt.undecided); got != rule.OutcomeUndecided {
			t.Errorf("%s with %s: got %s, want undecided", tt.id, tt.undecided, got)
		}
		if got := []rule.Outcome{run(tt.undecided, tt.failing), run(tt.failing, tt.undecided)}; got[0] != rule.OutcomeFail || got[1] != rule.OutcomeFail {
			t.Errorf("%s with %s: got %s, want fail in both orders", tt.id, tt.undecided, got)
		}
	}
}

// A description with a language only from further out than the element of its widget is
// undecided for a reason of its own.
func TestDescriptionLanguageOnlyFurtherOut(t *testing.T) {
	got := outcomeOf(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /AcroForm << /Fields [6 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Annots [6 0 R] >>",
		"<< /Type /StructTreeRoot /K 7 0 R /ParentTree << /Nums [0 5 0 R] >> >>",
		"<< /Type /StructElem /S /Form /P 7 0 R /Pg 3 0 R /K << /Type /OBJR /Obj 6 0 R >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (a) /TU (x) /Rect [1 1 2 2] /StructParent 0 >>",
		"<< /Type /StructElem /S /P /P 4 0 R /Lang (en) /K 5 0 R >>",
	}), "form-field-text-declares-language")
	const message = "A form field description has a language only from a tag around the element that holds its widget. uacheck cannot tell whether that language is meant for the description, so this rule was not decided."
	if got.Outcome != rule.OutcomeUndecided || got.Findings[0].Code != "description-language-only-further-out" || got.Findings[0].Message != message {
		t.Errorf("%+v", got)
	}
}

// Bit 10 covers assistive technology at every revision; bit 5 does not stand in
// for it (ISO 14289-1, 7.16).
func TestEncryptionAllowsAccessibility(t *testing.T) {
	const bit5, bit10 = 1 << 4, 1 << 9
	for _, tt := range []struct {
		revision int
		bits     uint32
		outcome  rule.Outcome
	}{
		{2, bit5, rule.OutcomeFail}, {2, bit10, rule.OutcomePass}, {3, bit5, rule.OutcomeFail}, {3, bit10, rule.OutcomePass},
	} {
		const reserved = 0xfffff0c0 // Always set.
		data, err := pdftest.EncryptPermissions(t.Context(), pdftest.Catalog(pdftest.CatalogXMP), tt.revision, true, reserved|tt.bits)
		if err != nil {
			t.Fatal(err)
		}
		if got := outcomeOf(t, data, "encryption-allows-accessibility"); got.Outcome != tt.outcome {
			t.Errorf("revision %d with bits %b: %+v", tt.revision, tt.bits, got)
		}
		if got := outcomeOf(t, data, "encryption-permissions-present"); got.Outcome != rule.OutcomePass {
			t.Errorf("revision %d with bits %b: %+v", tt.revision, tt.bits, got)
		}
	}
}

func outcomeOf(t *testing.T, data []byte, id string) rule.Result {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	results, err := Run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(results, func(r rule.Result) bool { return r.RuleID == id })
	if at < 0 {
		t.Fatalf("no rule %s", id)
	}
	return results[at]
}
