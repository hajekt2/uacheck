package layout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/annotations"
	"ua1.dev/uacheck/internal/rules/lists"
	"ua1.dev/uacheck/internal/rules/tables"
	"ua1.dev/uacheck/internal/rules/text"
	"ua1.dev/uacheck/internal/rules/toc"
)

func TestDocumentPlacement(t *testing.T) {
	docRule := map[string]ruleFunc{"Document": Document}

	// Directly under StructTreeRoot passes, including multiple top-level Document roots.
	for _, tt := range []struct {
		name, kids, want string
		counts           rule.Counts
	}{
		{"single root", element("Document"), "pass", rule.Counts{Passed: 1}},
		{"multiple roots", element("Document") + element("Document"), "pass", rule.Counts{Passed: 2}},
		{"fragment with Part root", element("Part", element("P")), none, rule.Counts{}},
		{"fragment with Art root", element("Art", element("P")), none, rule.Counts{}},
		{"fragment with Sect root", element("Sect", element("P")), none, rule.Counts{}},
		{"fragment with Div root", element("Div", element("P")), none, rule.Counts{}},
		{"fragment with P root", element("P"), none, rule.Counts{}},
		// NonStruct is not transparent for Document: literal tree root is checked.
		{"wrapped in NonStruct", element("NonStruct", element("Document")), "warn document-not-root@/NonStruct/Document", rule.Counts{Warned: 1}},
		{"wrapped in NonStruct chain", element("NonStruct", element("NonStruct", element("Document"))), "warn document-not-root@/NonStruct/NonStruct/Document", rule.Counts{Warned: 1}},
		{"nested in Document", element("Document", element("Document")), "warn document-not-root@/Document/Document", rule.Counts{Passed: 1, Warned: 1}},
		{"nested via NonStruct in Document", element("Document", element("NonStruct", element("Document"))), "warn document-not-root@/Document/NonStruct/Document", rule.Counts{Passed: 1, Warned: 1}},
		{"nested in list", element("L", element("Document")), "warn document-not-root@/L/Document", rule.Counts{Warned: 1}},
		{"nested in list via NonStruct", element("L", element("NonStruct", element("Document"))), "warn document-not-root@/L/NonStruct/Document", rule.Counts{Warned: 1}},
		// Even an unmapped or looped parent is still an element, not the structure tree root.
		{"unmapped parent", element("Mine", element("Document")), "warn document-not-root@/Mine/Document", rule.Counts{Warned: 1}},
		{"looped parent", element("Loop", element("Document")), "warn document-not-root@/Loop/Document", rule.Counts{Warned: 1}},
		{"unmapped then NonStruct", element("Mine", element("NonStruct", element("Document"))), "warn document-not-root@/Mine/NonStruct/Document", rule.Counts{Warned: 1}},
		{"non-standard NonStruct spelling", element("nonstruct", element("Document")), "warn document-not-root@/nonstruct/Document", rule.Counts{Warned: 1}},
		// Placement attributes on parent are not demanded.
		{"unread parent layout", element("Span /A 7 0 R", element("Document")), "warn document-not-root@/Span/Document", rule.Counts{Warned: 1}},
		{"unknown parent layout", element(placed("Span", "Odd"), element("Document")), "warn document-not-root@/Span/Document", rule.Counts{Warned: 1}},
		// Hidden below Private.
		{"below Private", element("Private", element("Document")), none, rule.Counts{}},
		{"deep below Private", element("Private", element("Sect", element("Document"))), none, rule.Counts{}},
	} {
		result := run(t, Document, tt.kids)
		if got := answer(result); got != tt.want || result.Counts != tt.counts {
			t.Errorf("%s: got %q %+v, want %q %+v", tt.name, got, result.Counts, tt.want, tt.counts)
		}
	}

	// Conformance-owned parents leave Document to the parent's conformance rule.
	check(t, docRule, "Document", []sample{
		{"table", "Table", none},
		{"row", "Table|TR", none},
		{"head", "Table|THead", none},
		{"body", "Table|TBody", none},
		{"foot", "Table|TFoot", none},
		{"table of contents", "TOC", none},
		{"list item", "L|LI", none},
		{"ruby", "Ruby", none},
		{"table through NonStruct", "Table|NonStruct", none},
		{"list item through NonStruct", "L|LI|NonStruct", none},
	})

	// All other standard parents warn document-not-root.
	for _, parent := range []string{
		"Part", "Art", "Sect", "Div", "BlockQuote", "Caption", "TOCI", "Index",
		"P", "H", "H1", "H6", "H12", "L", "Lbl", "LBody", "TH", "TD",
		"Span", "Quote", "Note", "Reference", "BibEntry", "Code", "Link", "Annot",
		"Ruby|RB", "Ruby|RT", "Ruby|RP", "Warichu", "Warichu|WT", "Warichu|WP",
		"Figure", "Formula", "Form",
	} {
		path := "/" + strings.ReplaceAll(parent, "|", "/") + "/Document"
		check(t, docRule, "Document", []sample{{parent, parent, "warn document-not-root@" + path}})
	}
}

func TestPartPlacement(t *testing.T) {
	partRule := map[string]ruleFunc{"Part": Part}

	check(t, partRule, "Part", []sample{
		{"top", "", "warn element-at-top-level@/Part"},
		{"grouped at top", "NonStruct", "warn element-at-top-level@/NonStruct/Part"},
		{"double NonStruct at top", "NonStruct|NonStruct", "warn element-at-top-level@/NonStruct/NonStruct/Part"},
		{"under Document", "Document", "pass"},
		{"under Document via NonStruct", "Document|NonStruct", "pass"},
		{"list", "L", "fail parent-not-suitable@/L/Part"},
		{"list via NonStruct", "L|NonStruct", "fail parent-not-suitable@/L/NonStruct/Part"},
		// Conformance-owned parents.
		{"table", "Table", none},
		{"row", "Table|TR", none},
		{"head", "Table|THead", none},
		{"body", "Table|TBody", none},
		{"foot", "Table|TFoot", none},
		{"table of contents", "TOC", none},
		{"list item", "L|LI", none},
		{"ruby", "Ruby", none},
		{"row via NonStruct", "TR|NonStruct", none},
		// No standard parent type or hidden.
		{"no standard type", "Mine", none},
		{"looped parent", "Loop", none},
		{"non-standard NonStruct spelling", "nonstruct", none},
		{"below no standard type via NonStruct", "Mine|NonStruct", none},
		{"below Private", "Private|Document", none},
		{"below Private via NonStruct", "Private|NonStruct", none},
		// Placement attributes are not demanded.
		{"block Span", placed("Span", "Block"), "warn part-not-in-document@/Span/Part"},
		{"unknown Span layout", placed("Span", "Odd"), "warn part-not-in-document@/Span/Part"},
		{"unread Span layout", "Span /A 7 0 R", "warn part-not-in-document@/Span/Part"},
		{"block Warichu", placed("Warichu", "Block"), "warn part-not-in-document@/Warichu/Part"},
	})

	// Nested Part inside Part warns on the inner Part.
	res := run(t, Part, element("Document", element("Part", element("Part"))))
	if got := answer(res); got != "warn part-not-in-document@/Document/Part/Part" || res.Counts != (rule.Counts{Passed: 1, Warned: 1}) {
		t.Errorf("nested Part: got %q %+v", got, res.Counts)
	}

	// All other standard parents warn part-not-in-document.
	for _, parent := range []string{
		"Art", "Sect", "Div", "BlockQuote", "Caption", "TOCI", "Index",
		"P", "H", "H1", "H6", "H12", "Lbl", "LBody", "TH", "TD",
		"Span", "Quote", "Note", "Reference", "BibEntry", "Code", "Link", "Annot",
		"Ruby|RB", "Ruby|RT", "Ruby|RP", "Warichu", "Warichu|WT", "Warichu|WP",
		"Figure", "Formula", "Form",
	} {
		path := "/" + strings.ReplaceAll(parent, "|", "/") + "/Part"
		check(t, partRule, "Part", []sample{{parent, parent, "warn part-not-in-document@" + path}})
	}

	// Top-level Part uses conditional complete-document / fragment guidance.
	topRes := run(t, Part, element("Part"))
	if answer(topRes) != "warn element-at-top-level@/Part" {
		t.Fatalf("top Part: got %q", answer(topRes))
	}
	msg := topRes.Findings[0].Message
	if !strings.Contains(msg, "complete document") || !strings.Contains(msg, "fragment") {
		t.Errorf("top Part message lacks conditional fragment guidance: %q", msg)
	}
}

func TestPrivatePlacement(t *testing.T) {
	privRule := map[string]ruleFunc{"Private": Private}

	check(t, privRule, "Private", []sample{
		{"top", "", "pass"},
		{"grouped at top", "NonStruct", "pass"},
		{"double NonStruct at top", "NonStruct|NonStruct", "pass"},
		// All nine containers that hold only their own parts fail Private.
		{"table", "Table", "fail parent-not-suitable@/Table/Private"},
		{"row", "Table|TR", "fail parent-not-suitable@/Table/TR/Private"},
		{"head", "Table|THead", "fail parent-not-suitable@/Table/THead/Private"},
		{"body", "Table|TBody", "fail parent-not-suitable@/Table/TBody/Private"},
		{"foot", "Table|TFoot", "fail parent-not-suitable@/Table/TFoot/Private"},
		{"list", "L", "fail parent-not-suitable@/L/Private"},
		{"table of contents", "TOC", "fail parent-not-suitable@/TOC/Private"},
		{"ruby", "Ruby", "fail parent-not-suitable@/Ruby/Private"},
		{"warichu", "Warichu", "fail parent-not-suitable@/Warichu/Private"},
		{"table via NonStruct", "Table|NonStruct", "fail parent-not-suitable@/Table/NonStruct/Private"},
		{"list via NonStruct", "L|NonStruct", "fail parent-not-suitable@/L/NonStruct/Private"},
		// Unmapped or looped parent has no standard type.
		{"no standard type", "Mine", none},
		{"looped parent", "Loop", none},
		{"non-standard NonStruct spelling", "nonstruct", none},
		{"below no standard type via NonStruct", "Mine|NonStruct", none},
		// Placement attributes are not demanded.
		{"unread Span layout", "Span /A 7 0 R", "pass"},
		{"unknown Span layout", placed("Span", "Odd"), "pass"},
	})

	// All other 38 standard parents pass Private.
	for _, parent := range []string{
		"Document", "Part", "Art", "Sect", "Div", "BlockQuote", "Caption", "TOCI", "Index",
		"P", "H", "H1", "H6", "H12", "L|LI", "Lbl", "LBody", "TH", "TD",
		"Span", "Quote", "Note", "Reference", "BibEntry", "Code", "Link", "Annot",
		"Ruby|RB", "Ruby|RT", "Ruby|RP", "Warichu|WT", "Warichu|WP",
		"Figure", "Formula", "Form",
	} {
		check(t, privRule, "Private", []sample{{parent, parent, "pass"}})
	}

	// Descendants of Private (including nested Private, broken kids, unknown types) are not
	// traversed or reported.
	for _, tt := range []struct {
		name, kids, want string
		counts           rule.Counts
	}{
		{"nested Private at top", element("Private", element("Private")), "pass", rule.Counts{Passed: 1}},
		{"nested Private in Table inside Private", element("Private", element("Table", element("Private"))), "pass", rule.Counts{Passed: 1}},
		{"nested Private via NonStruct", element("Private", element("NonStruct", element("Private"))), "pass", rule.Counts{Passed: 1}},
		{"unreadable kid inside Private", element("Private", "7 0 R"), "pass", rule.Counts{Passed: 1}},
		{"missing type inside Private", element("Private", "<< /K [] >>"), "pass", rule.Counts{Passed: 1}},
		{"multiple top Private", element("Private") + element("Private"), "pass", rule.Counts{Passed: 2}},
	} {
		res := run(t, Private, tt.kids)
		if got := answer(res); got != tt.want || res.Counts != tt.counts {
			t.Errorf("%s: got %q %+v, want %q %+v", tt.name, got, res.Counts, tt.want, tt.counts)
		}
	}
}

// Private findings identify the Private element itself without exposing text from Private
// or its descendants, including on kid-shared findings and role aliases.
func TestPrivateDoesNotExposeText(t *testing.T) {
	pageContent := "/H1 << /MCID 0 >> BDC BT /F 12 Tf (Visible Heading) Tj ET EMC " +
		"/P << /MCID 1 >> BDC BT /F 12 Tf (Secret Descendant) Tj ET EMC " +
		"/Private << /MCID 2 >> BDC BT /F 12 Tf (Secret Direct) Tj ET EMC"

	// Private with descendant text inside Table, and Private with direct text inside L.
	// In pdftest.Tagged, page 1 is object 5 and font is /F.
	raw := pdftest.Tagged(
		"/RoleMap << /AppData /Private >> /K << /S /Document /K ["+
			"<< /S /H1 /Pg 5 0 R /K 0 >> "+
			"<< /S /Table /K [<< /S /TR /K << /S /TD >> >> << /S /Private /ID (priv-1) /K << /S /P /Pg 5 0 R /K 1 >> >>] >> "+
			"<< /S /L /K [<< /S /AppData /Pg 5 0 R /ID (priv-2) /K 2 >>] >>"+
			"] >>",
		[]string{pageContent},
	)
	doc, err := facts.Open(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Private(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &res)
	if res.Outcome != rule.OutcomeFail || res.Counts != (rule.Counts{Failed: 2}) || len(res.Findings) != 2 {
		t.Fatalf("got %s %+v %+v", res.Outcome, res.Counts, res.Findings)
	}
	f0, f1 := res.Findings[0], res.Findings[1]
	if f0.Location.On != rule.OnElement || f0.Location.StructPath != "/Document[1]/Table[1]/Private[1]" ||
		f0.Location.ElementID != "priv-1" || f0.Location.Page != 1 || f0.Location.Under != "Visible Heading" ||
		f0.Location.Text != "" {
		t.Errorf("descendant Private location: %+v", f0.Location)
	}
	if f1.Location.On != rule.OnElement || f1.Location.StructPath != "/Document[1]/L[1]/AppData[1]" ||
		f1.Location.ElementID != "priv-2" || f1.Location.Page != 1 || f1.Location.Text != "" ||
		!slices.Equal(f1.Location.MCIDs, []int{2}) {
		t.Errorf("direct Private alias location: %+v", f1.Location)
	}
	if f0.ID == "" || f1.ID == "" || f0.ID == f1.ID {
		t.Errorf("finding IDs not distinct: %q, %q", f0.ID, f1.ID)
	}

	// Shared Private element (ListedAgain): kid-shared finding also withholds text.
	sharedRaw := pdftest.Tagged(
		"/K [<< /S /Sect /K 7 0 R >> << /S /L /K 7 0 R >>]",
		[]string{pageContent},
		"<< /S /Private /K << /S /P /Pg 5 0 R /K 1 >> >>",
	)
	sharedDoc, err := facts.Open(t.Context(), sharedRaw)
	if err != nil {
		t.Fatal(err)
	}
	sharedRes, err := Private(t.Context(), sharedDoc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &sharedRes)
	if sharedRes.Outcome != rule.OutcomeUndecided || len(sharedRes.Findings) != 1 || sharedRes.Findings[0].Code != facts.WhySharedKid {
		t.Fatalf("shared Private: got %s %+v", sharedRes.Outcome, sharedRes.Findings)
	}
	if loc := sharedRes.Findings[0].Location; loc.Text != "" || loc.Object != "7 0 R" || loc.StructPath != "/Sect[1]/Private[1]" {
		t.Errorf("shared Private location leaked or wrong: %+v", loc)
	}

	// Two Private elements with different descendant text in the same L get distinct IDs and empty Text.
	twoRaw := pdftest.Tagged(
		"/K << /S /L /K [<< /S /Private /K << /S /P /Pg 5 0 R /K 1 >> >> << /S /Private /K << /S /P /Pg 5 0 R /K 2 >> >>] >>",
		[]string{pageContent},
	)
	twoDoc, err := facts.Open(t.Context(), twoRaw)
	if err != nil {
		t.Fatal(err)
	}
	twoRes, err := Private(t.Context(), twoDoc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &twoRes)
	if len(twoRes.Findings) != 2 || twoRes.Findings[0].Location.Text != "" || twoRes.Findings[1].Location.Text != "" ||
		twoRes.Findings[0].ID == twoRes.Findings[1].ID {
		t.Errorf("two Private findings: %+v", twoRes.Findings)
	}

	// Enclosing elements (nested Document, Part, heading, and Link with OBJR) withhold
	// Private text from both Location.Text and Location.Under while keeping visible text.
	enclosingContent := "/H1 << /MCID 0 >> BDC BT /F 12 Tf (Public) Tj ET EMC " +
		"/Private << /MCID 1 >> BDC BT /F 12 Tf (HiddenHeading) Tj ET EMC " +
		"/P << /MCID 2 >> BDC BT /F 12 Tf (VisibleDoc) Tj ET EMC " +
		"/Private << /MCID 3 >> BDC BT /F 12 Tf (SecretDoc) Tj ET EMC " +
		"/Private << /MCID 4 >> BDC BT /F 12 Tf (SecretPart) Tj ET EMC " +
		"/Link << /MCID 5 >> BDC BT /F 12 Tf (VisibleLink) Tj ET EMC " +
		"/Private << /MCID 6 >> BDC BT /F 12 Tf (SecretLink) Tj ET EMC " +
		"/Private << /MCID 7 >> BDC BT /F 12 Tf (OnlyPrivateHeading) Tj ET EMC"
	const objr = "<< /Type /OBJR /Pg 5 0 R /Obj 7 0 R >>"
	enclosingRaw := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /StructTreeRoot /RoleMap << /AppData /Private >> /K << /S /Document /K [" +
			"<< /S /H1 /K [<< /S /Span /Pg 5 0 R /K 0 >> << /S /AppData /Pg 5 0 R /K 1 >>] >> " +
			"<< /S /Sect /K [" +
			"<< /S /Document /K [<< /S /Private /K << /S /P /Pg 5 0 R /K 3 >> >> << /S /P /Pg 5 0 R /K 2 >>] >> " +
			"<< /S /Part /K << /S /AppData /Pg 5 0 R /K 4 >> >> " +
			"<< /S /P /K << /S /Link /K [<< /S /Part /K [<< /S /Private /Pg 5 0 R /K 6 >> << /S /Span /Pg 5 0 R /K 5 >>] >> " + objr + "] >> >>" +
			"] >> " +
			"<< /S /H1 /K << /S /Private /Pg 5 0 R /K 7 >> >> " +
			"<< /S /L /K << /S /Private /Pg 5 0 R /K 4 >> >>" +
			"] >> >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Annots [7 0 R] /Resources << /Font << /F 4 0 R >> >> >>",
		pdftest.Stream("", enclosingContent),
		"<< /Type /Annot /Subtype /Link /Rect [10 10 90 25] /A << /S /URI /URI (https://example.test) >> >>",
	})
	enclosingDoc, err := facts.Open(t.Context(), enclosingRaw)
	if err != nil {
		t.Fatal(err)
	}

	docRes, err := Document(t.Context(), enclosingDoc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &docRes)
	if len(docRes.Findings) != 1 {
		t.Fatalf("enclosing Document findings: %+v", docRes.Findings)
	}
	if loc := docRes.Findings[0].Location; loc.Text != "VisibleDoc" || loc.Under != "Public" {
		t.Errorf("enclosing Document location: got %+v, want Text=VisibleDoc Under=Public", loc)
	}

	partRes, err := Part(t.Context(), enclosingDoc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &partRes)
	if len(partRes.Findings) != 2 {
		t.Fatalf("enclosing Part findings: %+v", partRes.Findings)
	}
	if loc := partRes.Findings[0].Location; loc.Text != "" || loc.Under != "Public" {
		t.Errorf("private-only Part location: got %+v, want Text=\"\" Under=Public", loc)
	}
	if loc := partRes.Findings[1].Location; loc.Text != "VisibleLink" || loc.Under != "Public" {
		t.Errorf("Part inside Link location: got %+v, want Text=VisibleLink Under=Public", loc)
	}

	privAfterPrivateH1, err := Private(t.Context(), enclosingDoc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &privAfterPrivateH1)
	if len(privAfterPrivateH1.Findings) != 1 {
		t.Fatalf("Private after private-only H1: %+v", privAfterPrivateH1.Findings)
	}
	if loc := privAfterPrivateH1.Findings[0].Location; loc.Text != "" || loc.Under != "" {
		t.Errorf("Private after private-only H1 leaked text or heading: %+v", loc)
	}

	tree, err := enclosingDoc.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var sawLink bool
	for _, e := range tree.Elements {
		if e.Type == "Link" {
			sawLink = true
			loc, _, err := e.Locate(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if loc.Text != "VisibleLink" || loc.Under != "Public" || loc.Page != 1 {
				t.Errorf("enclosing Link location: got %+v, want Page=1 Text=VisibleLink Under=Public", loc)
			}
		}
	}
	if !sawLink {
		t.Error("expected Link element in enclosing tree")
	}
}

func TestRootGroupRoleAliases(t *testing.T) {
	runRoles := func(roleMap string, check ruleFunc, kids string) rule.Result {
		t.Helper()
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << "+roleMap+" >> /K ["+kids+"]", []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		res, err := check(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, &res)
		return res
	}

	// Custom aliases map to Document, Part, Private, NonStruct, L, Table.
	const rm = "/RootDoc /Document /SectionPart /Part /ChainPart /SectionPart /HiddenData /Private /Wrap /NonStruct /MyList /L /MyTable /Table"
	for _, tt := range []struct {
		name string
		rule ruleFunc
		kids string
		want string
	}{
		{"Document alias at top", Document, element("RootDoc"), "pass"},
		{"Document alias under Wrap(NonStruct)", Document, element("Wrap", element("RootDoc")), "warn document-not-root@/Wrap/RootDoc"},
		{"Document alias under Sect", Document, element("Sect", element("RootDoc")), "warn document-not-root@/Sect/RootDoc"},
		{"Part alias under RootDoc via Wrap", Part, element("RootDoc", element("Wrap", element("ChainPart"))), "pass"},
		{"Part alias under Wrap at top", Part, element("Wrap", element("SectionPart")), "warn element-at-top-level@/Wrap/SectionPart"},
		{"Part alias under MyList", Part, element("MyList", element("SectionPart")), "fail parent-not-suitable@/MyList/SectionPart"},
		{"Part alias under MyTable owned by table", Part, element("MyTable", element("SectionPart")), none},
		{"Private alias at top via Wrap", Private, element("Wrap", element("HiddenData")), "pass"},
		{"Private alias under MyTable", Private, element("MyTable", element("HiddenData")), "fail parent-not-suitable@/MyTable/HiddenData"},
		{"Private alias hides Document", Document, element("HiddenData", element("RootDoc")), none},
		{"Private alias hides Part", Part, element("HiddenData", element("SectionPart")), none},
		{"Private alias hides nested Private", Private, element("HiddenData", element("MyTable", element("HiddenData"))), "pass"},
	} {
		if got := answer(runRoles(rm, tt.rule, tt.kids)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}

	// Standard types remapped away are not evaluated by their original rule.
	const remap = "/Document /Sect /Part /Div /Private /Span"
	for _, tt := range []struct {
		name string
		rule ruleFunc
		kids string
		want string
	}{
		{"Document remapped to Sect", Document, element("P", element("Document")), none},
		{"Part remapped to Div", Part, element("L", element("Part")), none},
		{"Private remapped to Span", Private, element("Table", element("Private")), none},
	} {
		if got := answer(runRoles(remap, tt.rule, tt.kids)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Parent is determined by K-ownership in the structure tree, not by the child's /P entry.
func TestRootGroupKOwnershipVsP(t *testing.T) {
	// In pdftest.Tagged, StructTreeRoot is object 3, extra objects start at 7.
	for _, tt := range []struct {
		name   string
		rule   ruleFunc
		rootK  string
		extras []string
		want   string
	}{
		{
			name:   "Document nested in K with P pointing to root",
			rule:   Document,
			rootK:  "7 0 R",
			extras: []string{"<< /Type /StructElem /S /Sect /K 8 0 R >>", "<< /Type /StructElem /S /Document /P 3 0 R >>"},
			want:   "warn document-not-root@/Sect/Document",
		},
		{
			name:   "Document at root in K with P pointing to element",
			rule:   Document,
			rootK:  "[7 0 R 8 0 R]",
			extras: []string{"<< /Type /StructElem /S /Sect >>", "<< /Type /StructElem /S /Document /P 7 0 R >>"},
			want:   "pass",
		},
		{
			name:   "Document at root in K without P",
			rule:   Document,
			rootK:  "7 0 R",
			extras: []string{"<< /Type /StructElem /S /Document >>"},
			want:   "pass",
		},
		{
			name:   "Part nested in Document via K with P pointing to root",
			rule:   Part,
			rootK:  "7 0 R",
			extras: []string{"<< /Type /StructElem /S /Document /K 8 0 R >>", "<< /Type /StructElem /S /Part /P 3 0 R >>"},
			want:   "pass",
		},
		{
			name:   "Part at root in K with P pointing to Private",
			rule:   Part,
			rootK:  "[7 0 R 8 0 R]",
			extras: []string{"<< /Type /StructElem /S /Private >>", "<< /Type /StructElem /S /Part /P 7 0 R >>"},
			want:   "warn element-at-top-level@/Part",
		},
		{
			name:   "Private nested in Table via K with P pointing to root",
			rule:   Private,
			rootK:  "7 0 R",
			extras: []string{"<< /Type /StructElem /S /Table /K 8 0 R >>", "<< /Type /StructElem /S /Private /P 3 0 R >>"},
			want:   "fail parent-not-suitable@/Table/Private",
		},
		{
			name:   "Private at root in K with P pointing to Table",
			rule:   Private,
			rootK:  "[7 0 R 8 0 R]",
			extras: []string{"<< /Type /StructElem /S /Table >>", "<< /Type /StructElem /S /Private /P 7 0 R >>"},
			want:   "pass",
		},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+tt.rootK, []string{""}, tt.extras...))
		if err != nil {
			t.Fatal(err)
		}
		res, err := tt.rule(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, &res)
		if got := answer(res); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Direct content (MCID, MCR, OBJR) and dropped content do not invent findings or make
// these placement rules undecided.
func TestRootGroupDirectAndDroppedContent(t *testing.T) {
	pageContent := "/P << /MCID 0 >> BDC BT /F 12 Tf (Hello) Tj ET EMC"
	for _, tt := range []struct {
		name string
		rule ruleFunc
		kids string
		want string
	}{
		{"Document with MCID and dropped content", Document, "<< /S /Document /Pg 5 0 R /K [0 -1 (bad)] >>", "pass"},
		{"Part in Document with sibling MCID and dropped content", Part, "<< /S /Document /Pg 5 0 R /K [0 -1 (bad) << /S /Part /Pg 5 0 R /K [0 << /Type /MCR /MCID -2 >>] >>] >>", "pass"},
		{"Private in Sect with direct content and dropped content", Private, "<< /S /Sect /Pg 5 0 R /K [0 (bad) << /S /Private /Pg 5 0 R /K [0 -5] >>] >>", "pass"},
		{"Private in L with sibling MCID and dropped content", Private, "<< /S /L /Pg 5 0 R /K [0 (bad) << /S /Private /K -1 >>] >>", "fail parent-not-suitable@/L/Private"},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K ["+tt.kids+"]", []string{pageContent}))
		if err != nil {
			t.Fatal(err)
		}
		res, err := tt.rule(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, &res)
		if got := answer(res); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// One-owner behavior: Document and Part yield to conformance rules that already fail
// them in the same container, while Private is ignored by all conformance rules and so
// reports its own placement in HoldsOnlyParts containers with zero duplicate conformance
// findings. Quality outcomes never alter the conformance verdict.
func TestRootGroupOneOwnerAndVerdict(t *testing.T) {
	conformanceRules := map[string]ruleFunc{
		"table":   tables.Table,
		"tr":      tables.Row,
		"thead":   tables.TableHead,
		"tbody":   tables.TableBody,
		"tfoot":   tables.TableFoot,
		"toc":     toc.Contents,
		"toci":    toc.Entry,
		"l":       lists.List,
		"li":      lists.Item,
		"ruby":    text.Ruby,
		"warichu": text.Warichu,
	}
	row := element("TR", element("TD"))

	type containerCase struct {
		name, kids, confOwner, path string
	}
	containers := func(child string) []containerCase {
		return []containerCase{
			{"Table", element("Table", row, child), "table", "/Document/Table"},
			{"TR", element("Table", element("TR", element("TD"), child)), "tr", "/Document/Table/TR"},
			{"THead", element("Table", element("THead", row, child), element("TBody", row)), "thead", "/Document/Table/THead"},
			{"TBody", element("Table", element("TBody", row, child)), "tbody", "/Document/Table/TBody"},
			{"TFoot", element("Table", element("TBody", row), element("TFoot", row, child)), "tfoot", "/Document/Table/TFoot"},
			{"TOC", element("TOC", child), "toc", "/Document/TOC"},
			{"LI", element("L", element("LI", child)), "li", "/Document/L/LI"},
			{"Ruby", element("Ruby", element("RB"), element("RT"), child), "ruby", "/Document/Ruby"},
			{"L", element("L", child), "", "/Document/L"},
			{"Warichu", element("P", element("Warichu", child)), "", "/Document/P/Warichu"},
		}
	}

	// Document and Part: conformance rule fails in the 8 owned containers and quality rule says nothing.
	for _, spec := range []struct {
		elem       string
		rule       ruleFunc
		inL, inWar string
	}{
		{"Document", Document, "warn document-not-root@", "warn document-not-root@"},
		{"Part", Part, "fail parent-not-suitable@", "warn part-not-in-document@"},
	} {
		for _, tc := range containers(element(spec.elem)) {
			full := element("Document", tc.kids)
			fullPath := tc.path + "/" + spec.elem
			var confFails []string
			for cName, cRule := range conformanceRules {
				r := run(t, cRule, full)
				for _, f := range r.Findings {
					p := strings.ReplaceAll(f.Location.StructPath, "[1]", "")
					if f.Outcome == rule.OutcomeFail && p == fullPath {
						confFails = append(confFails, cName+":"+f.Code)
					}
				}
			}
			var wantConf []string
			if tc.confOwner != "" {
				wantConf = []string{tc.confOwner + ":child-not-allowed"}
			}
			if !slices.Equal(confFails, wantConf) {
				t.Errorf("%s in %s: conformance fails %v, want %v", spec.elem, tc.name, confFails, wantConf)
			}

			r := run(t, spec.rule, full)
			var childFindings []string
			for _, f := range r.Findings {
				p := strings.ReplaceAll(f.Location.StructPath, "[1]", "")
				if p == fullPath {
					childFindings = append(childFindings, string(f.Outcome)+" "+f.Code+"@"+p)
				}
			}
			switch tc.name {
			case "L":
				if !slices.Equal(childFindings, []string{spec.inL + fullPath}) {
					t.Errorf("%s in L: got %v", spec.elem, childFindings)
				}
			case "Warichu":
				if !slices.Equal(childFindings, []string{spec.inWar + fullPath}) {
					t.Errorf("%s in Warichu: got %v", spec.elem, childFindings)
				}
			default:
				if len(childFindings) != 0 {
					t.Errorf("%s in %s duplicated conformance owner %s: %v", spec.elem, tc.name, tc.confOwner, childFindings)
				}
			}
		}
	}

	// Private: NO conformance rule fails or flags Private in any container; Private fails in all 9 HoldsOnlyParts.
	for _, tc := range containers(element("Private")) {
		full := element("Document", tc.kids)
		fullPath := tc.path + "/Private"
		for cName, cRule := range conformanceRules {
			r := run(t, cRule, full)
			for _, f := range r.Findings {
				if strings.ReplaceAll(f.Location.StructPath, "[1]", "") == fullPath {
					t.Errorf("Private in %s: conformance rule %s unexpectedly reported %+v", tc.name, cName, f)
				}
			}
		}
		r := run(t, Private, full)
		want := "fail parent-not-suitable@" + fullPath
		if tc.name == "LI" {
			want = "pass"
		}
		if got := answer(r); got != want {
			t.Errorf("Private in %s: got %q, want %q", tc.name, got, want)
		}
	}

	// Verify default conformance verdict is unaffected when Document, Part, and Private warn, fail, or are undecided.
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	var allResults []rule.Result
	for _, def := range catalogue.Definitions() {
		if def.Category == rule.Conformance {
			allResults = append(allResults, rule.Result{RuleID: def.ID, Outcome: rule.OutcomePass, Counts: rule.Counts{Passed: 1}})
		}
	}
	docRes := run(t, Document, element("Sect", element("Document")))
	partRes := run(t, Part, element("L", element("Part")))
	privRes := run(t, Private, element("Table", element("Private")))
	undecRes := run(t, Document, "7 0 R")
	if docRes.Outcome != rule.OutcomeWarn || partRes.Outcome != rule.OutcomeFail || privRes.Outcome != rule.OutcomeFail || undecRes.Outcome != rule.OutcomeUndecided {
		t.Fatalf("unexpected rule outcomes: doc=%s part=%s priv=%s undec=%s", docRes.Outcome, partRes.Outcome, privRes.Outcome, undecRes.Outcome)
	}
	withAdvice := append(slices.Clone(allResults), docRes, partRes, privRes)
	if verdict := rule.Conclude(catalogue.Definitions(), withAdvice); verdict != rule.VerdictNoFailuresFound {
		t.Errorf("conformance verdict changed by quality warn/fail: got %s", verdict)
	}
	withUndecided := append(slices.Clone(allResults), undecRes, partRes, privRes)
	if verdict := rule.Conclude(catalogue.Definitions(), withUndecided); verdict != rule.VerdictNoFailuresFound {
		t.Errorf("conformance verdict changed by quality undecided: got %s", verdict)
	}
}

// Repairs suggested by the advice resolve the finding without introducing new layout or
// conformance warnings, keep Private intact, and keep linked/annotated text together
// with its OBJR.
func TestRootGroupRepairs(t *testing.T) {
	// Verify wording invariants across all finding branches:
	// - No message claims placement advice is an ISO 14.8.4 requirement or says "may only contain".
	// - Nested Document in non-Document parents never recommends Part.
	// - Inline parents never recommend Sect or Div in place.
	// - Private advice never suggests deleting Private, keeps Private intact, and protects Link/Annot + OBJR.
	for _, tt := range []struct {
		name      string
		rule      ruleFunc
		kids      string
		needOBJR  bool
		forbidAny []string
	}{
		{"Document under NonStruct", Document, element("NonStruct", element("Document")), true, []string{"may only contain", "14.8.4", "Part", "already wraps", "unwrap this Document", "Promote it directly"}},
		{"Document in Document", Document, element("Document", element("Document")), true, []string{"may only contain", "14.8.4"}},
		{"Document in Sect", Document, element("Sect", element("Document")), true, []string{"may only contain", "14.8.4", "Part"}},
		{"Document in L", Document, element("L", element("Document")), true, []string{"may only contain", "14.8.4", "Part"}},
		{"Document in P", Document, element("P", element("Document")), true, []string{"may only contain", "14.8.4", "Part", "Sect", "Div"}},
		{"Document in Link", Document, element("Link", element("Document")), true, []string{"may only contain", "14.8.4", "Part", "Sect", "Div"}},
		{"Document in Warichu", Document, element("P", element("Warichu", element("Document"))), true, []string{"may only contain", "14.8.4", "Part", "Sect", "Div", "replace it with Span"}},
		{"Document in TOCI", Document, element("TOC", element("TOCI", element("Document"))), true, []string{"may only contain", "14.8.4", "Part", "Sect", "Div"}},
		{"Part in L", Part, element("L", element("Part")), true, []string{"may only contain", "14.8.4"}},
		{"Part in Sect", Part, element("Sect", element("Part")), true, []string{"may only contain", "14.8.4"}},
		{"Part in P", Part, element("P", element("Part")), true, []string{"may only contain", "14.8.4", "Sect", "Div"}},
		{"Part in Link", Part, element("Link", element("Part")), true, []string{"may only contain", "14.8.4", "Sect", "Div"}},
		{"Part in Warichu", Part, element("P", element("Warichu", element("Part"))), true, []string{"may only contain", "14.8.4", "Sect", "Div", "replace it with Span"}},
		{"Part in TOCI", Part, element("TOC", element("TOCI", element("Part"))), true, []string{"may only contain", "14.8.4", "Sect", "Div"}},
		{"Private in Table", Private, element("Table", element("Private")), true, []string{"may only contain", "14.8.4", "remove it", "delete"}},
		{"Private in L", Private, element("L", element("Private")), true, []string{"may only contain", "14.8.4", "remove it", "delete"}},
		{"Private in TOC", Private, element("TOC", element("Private")), true, []string{"may only contain", "14.8.4", "remove it", "delete"}},
		{"Private in Ruby", Private, element("Ruby", element("Private")), true, []string{"may only contain", "14.8.4", "remove it", "delete"}},
		{"Private in Warichu", Private, element("Warichu", element("Private")), true, []string{"may only contain", "14.8.4", "remove it", "delete"}},
	} {
		res := run(t, tt.rule, tt.kids)
		if len(res.Findings) != 1 {
			t.Fatalf("%s: expected 1 finding, got %+v", tt.name, res.Findings)
		}
		msg := res.Findings[0].Message
		if tt.needOBJR && (!strings.Contains(msg, "OBJR") || !strings.Contains(msg, "Link")) {
			t.Errorf("%s: message does not protect Link and OBJR: %q", tt.name, msg)
		}
		if strings.Contains(tt.name, "TOCI") && (!strings.Contains(msg, "Do not leave bare text") && !strings.Contains(msg, "without leaving bare text") || !strings.Contains(msg, "Link under Reference")) {
			t.Errorf("%s: TOCI guidance must warn against bare text/OBJR directly under TOCI and place Link under Reference: %q", tt.name, msg)
		}
		if (tt.name == "Document in P" || tt.name == "Document in Link" || tt.name == "Part in P" || tt.name == "Part in Link") &&
			(!strings.Contains(msg, "redundant inner P") || !strings.Contains(msg, "not around P") || !strings.Contains(msg, "separate paragraphs")) {
			t.Errorf("%s: inline guidance must unwrap redundant inner P, keep Span off P, and distinguish separate paragraphs: %q", tt.name, msg)
		}
		if (tt.name == "Document in Warichu" || tt.name == "Part in Warichu") &&
			(!strings.Contains(msg, "WP, WT and WP") || !strings.Contains(msg, "own text") ||
				!strings.Contains(msg, "never place Span, Link or Annot directly under Warichu") ||
				!strings.Contains(msg, "enclosing Link or Annot") || !strings.Contains(msg, "Link or Annot sits inside") ||
				!strings.Contains(msg, "whole Warichu text belongs to it") || !strings.Contains(msg, "inside WT")) {
			t.Errorf("%s: Warichu guidance must forbid direct Span/Link/Annot, distinguish enclosing vs inner Link/Annot, and preserve scope via WT: %q", tt.name, msg)
		}
		if tt.name == "Document under NonStruct" &&
			(!strings.Contains(msg, "only if that leaves one top-level element") ||
				!strings.Contains(msg, "combine its contents and all siblings in reading order into one top-level Document") ||
				!strings.Contains(msg, "Private")) {
			t.Errorf("%s: NonStruct root guidance must permit replacing wrapper only for a single root child, else combine into one top-level Document preserving Private and Link/OBJR: %q", tt.name, msg)
		}
		for _, bad := range tt.forbidAny {
			if strings.Contains(msg, bad) {
				t.Errorf("%s: message must not contain %q: %q", tt.name, bad, msg)
			}
		}
	}

	// End-to-end before/after repair checks across related layout and conformance rules.
	doc := func(kids ...string) string { return element("Document", kids...) }
	row := element("TR", element("TD"))
	for _, tt := range []struct {
		name         string
		broken       string
		repaired     string
		primaryRule  ruleFunc
		wantBroken   string
		checkedRules []ruleFunc
	}{
		{
			name:         "Document wrapped in NonStruct -> unwrapped at root",
			broken:       element("NonStruct", element("Document", element("P"))),
			repaired:     doc(element("P")),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/NonStruct/Document",
			checkedRules: []ruleFunc{Document, Paragraph},
		},
		{
			name:         "nested Document in Document -> replaced with Part",
			broken:       doc(element("Document", element("P"))),
			repaired:     doc(element("Part", element("P"))),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/Document/Document",
			checkedRules: []ruleFunc{Document, Part, Paragraph},
		},
		{
			name:         "nested Document in Sect -> replaced with Div",
			broken:       doc(element("Sect", element("Document", element("P")))),
			repaired:     doc(element("Sect", element("Div", element("P")))),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/Document/Sect/Document",
			checkedRules: []ruleFunc{Document, Part, Sect, Div, Paragraph},
		},
		{
			name:         "nested Document in Sect -> unwrapped",
			broken:       doc(element("Sect", element("Document", element("P")))),
			repaired:     doc(element("Sect", element("P"))),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/Document/Sect/Document",
			checkedRules: []ruleFunc{Document, Part, Sect, Paragraph},
		},
		{
			name:         "Document inside Link -> replaced with Span keeping Link intact",
			broken:       doc(element("P", element("Link", element("Document")))),
			repaired:     doc(element("P", element("Link", element("Span")))),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/Document/P/Link/Document",
			checkedRules: []ruleFunc{Document, Link, Span, Paragraph},
		},
		{
			name:         "Document in L -> Div in LBody",
			broken:       doc(element("L", element("Document", element("P")), element("LI", element("LBody")))),
			repaired:     doc(element("L", element("LI", element("LBody", element("Div", element("P")))))),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/Document/L/Document",
			checkedRules: []ruleFunc{Document, Div, Paragraph, lists.List, lists.Item},
		},
		{
			name:         "Part at root of complete document -> wrapped in Document",
			broken:       element("Part", element("P")),
			repaired:     doc(element("Part", element("P"))),
			primaryRule:  Part,
			wantBroken:   "warn element-at-top-level@/Part",
			checkedRules: []ruleFunc{Document, Part, Paragraph},
		},
		{
			name:         "Part in Sect -> replaced with Div",
			broken:       doc(element("Sect", element("Part", element("P")))),
			repaired:     doc(element("Sect", element("Div", element("P")))),
			primaryRule:  Part,
			wantBroken:   "warn part-not-in-document@/Document/Sect/Part",
			checkedRules: []ruleFunc{Document, Part, Sect, Div, Paragraph},
		},
		{
			name:         "Part in Link -> replaced with Span",
			broken:       doc(element("P", element("Link", element("Part")))),
			repaired:     doc(element("P", element("Link", element("Span")))),
			primaryRule:  Part,
			wantBroken:   "warn part-not-in-document@/Document/P/Link/Part",
			checkedRules: []ruleFunc{Document, Part, Link, Span, Paragraph},
		},
		{
			name:         "Part in L -> moved under Document",
			broken:       doc(element("L", element("Part", element("P")), element("LI", element("LBody")))),
			repaired:     doc(element("L", element("LI", element("LBody"))), element("Part", element("P"))),
			primaryRule:  Part,
			wantBroken:   "fail parent-not-suitable@/Document/L/Part",
			checkedRules: []ruleFunc{Document, Part, Paragraph, lists.List, lists.Item},
		},
		{
			name:         "Part in L -> Div in LBody",
			broken:       doc(element("L", element("Part", element("P")), element("LI", element("LBody")))),
			repaired:     doc(element("L", element("LI", element("LBody", element("Div", element("P")))))),
			primaryRule:  Part,
			wantBroken:   "fail parent-not-suitable@/Document/L/Part",
			checkedRules: []ruleFunc{Document, Part, Div, Paragraph, lists.List, lists.Item},
		},
		{
			name:         "Private in Table -> moved into TD",
			broken:       doc(element("Table", row, element("Private"))),
			repaired:     doc(element("Table", element("TR", element("TD", element("Private"))))),
			primaryRule:  Private,
			wantBroken:   "fail parent-not-suitable@/Document/Table/Private",
			checkedRules: []ruleFunc{Document, Private, tables.Table, tables.Row, tables.DataCell},
		},
		{
			name:         "Private in TOC -> moved into TOCI",
			broken:       doc(element("TOC", element("TOCI"), element("Private"))),
			repaired:     doc(element("TOC", element("TOCI", element("Private")))),
			primaryRule:  Private,
			wantBroken:   "fail parent-not-suitable@/Document/TOC/Private",
			checkedRules: []ruleFunc{Document, Private, toc.Contents, toc.Entry},
		},
		{
			name:         "Private in Ruby inside Link -> moved beside Ruby inside Link",
			broken:       doc(element("P", element("Link", element("Ruby", element("RB"), element("RT"), element("Private"))))),
			repaired:     doc(element("P", element("Link", element("Ruby", element("RB"), element("RT")), element("Private")))),
			primaryRule:  Private,
			wantBroken:   "fail parent-not-suitable@/Document/P/Link/Ruby/Private",
			checkedRules: []ruleFunc{Document, Private, Link, Paragraph, text.Ruby},
		},
		{
			name:         "Document in Warichu -> unwrap to WP/WT/WP",
			broken:       doc(element("P", element("Warichu", element("Document", element("WP"), element("WT"), element("WP"))))),
			repaired:     doc(element("P", element("Warichu", element("WP"), element("WT"), element("WP")))),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/Document/P/Warichu/Document",
			checkedRules: []ruleFunc{Document, Paragraph, text.Warichu, text.WarichuText, text.WarichuPunctuation},
		},
		{
			name:         "Part in Warichu -> unwrap to WP/WT/WP",
			broken:       doc(element("P", element("Warichu", element("Part", element("WP"), element("WT"), element("WP"))))),
			repaired:     doc(element("P", element("Warichu", element("WP"), element("WT"), element("WP")))),
			primaryRule:  Part,
			wantBroken:   "warn part-not-in-document@/Document/P/Warichu/Part",
			checkedRules: []ruleFunc{Document, Part, Paragraph, text.Warichu, text.WarichuText, text.WarichuPunctuation},
		},
		{
			name:         "Document in TOCI -> Reference/Link",
			broken:       doc(element("TOC", element("TOCI", element("Document", element("Link"))))),
			repaired:     doc(element("TOC", element("TOCI", element("Reference", element("Link"))))),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/Document/TOC/TOCI/Document",
			checkedRules: []ruleFunc{Document, Link, toc.Contents, toc.Entry, toc.OneLink},
		},
		{
			name:         "Part in TOCI -> Reference/Link",
			broken:       doc(element("TOC", element("TOCI", element("Part", element("Link"))))),
			repaired:     doc(element("TOC", element("TOCI", element("Reference", element("Link"))))),
			primaryRule:  Part,
			wantBroken:   "warn part-not-in-document@/Document/TOC/TOCI/Part",
			checkedRules: []ruleFunc{Document, Part, Link, toc.Contents, toc.Entry, toc.OneLink},
		},
		{
			name:         "Root NonStruct wrapping two Documents -> combine into one top-level Document",
			broken:       element("NonStruct", doc(element("P")), doc(element("P"))),
			repaired:     doc(element("P"), element("P")),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/NonStruct/Document document-not-root@/NonStruct/Document[2]",
			checkedRules: []ruleFunc{Document, Paragraph},
		},
		{
			name:         "Root NonStruct wrapping Document and P -> combine into one top-level Document",
			broken:       element("NonStruct", doc(element("P")), element("P")),
			repaired:     doc(element("P"), element("P")),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/NonStruct/Document",
			checkedRules: []ruleFunc{Document, Paragraph},
		},
		{
			name:         "Root NonStruct wrapping Document with sibling Document -> combine into one root Document",
			broken:       doc(element("P")) + element("NonStruct", doc(element("P"))),
			repaired:     doc(element("P"), element("P")),
			primaryRule:  Document,
			wantBroken:   "warn document-not-root@/NonStruct/Document",
			checkedRules: []ruleFunc{Document, Paragraph},
		},
		{
			name:         "Private in Warichu inside Link -> moved beside Warichu inside Link",
			broken:       doc(element("P", element("Link", element("Warichu", element("WP"), element("WT"), element("WP"), element("Private"))))),
			repaired:     doc(element("P", element("Link", element("Warichu", element("WP"), element("WT"), element("WP")), element("Private")))),
			primaryRule:  Private,
			wantBroken:   "fail parent-not-suitable@/Document/P/Link/Warichu/Private",
			checkedRules: []ruleFunc{Document, Private, Link, Paragraph, text.Warichu, text.WarichuText, text.WarichuPunctuation},
		},
	} {
		if got := answer(run(t, tt.primaryRule, tt.broken)); got != tt.wantBroken {
			t.Errorf("%s (broken): got %q, want %q", tt.name, got, tt.wantBroken)
		}
		for _, r := range tt.checkedRules {
			res := run(t, r, tt.repaired)
			if len(res.Findings) != 0 || (res.Outcome != rule.OutcomePass && res.Outcome != rule.OutcomeNotApplicable) {
				t.Errorf("%s (repaired %s): got %q", tt.name, res.RuleID, answer(res))
			}
		}
	}
}

// Before/after tests with real page content and Link annotations (OBJR) verifying that
// Document in Sect, Part inside inline Link, and Private in Warichu preserve text,
// annotation associations, intact Private subtrees, and zero duplicate conformance findings.
func TestRootGroupRepairsPreserveAssociations(t *testing.T) {
	// Build a single-page PDF with font /F (obj 4), page 1 (obj 5), content (obj 6),
	// Link annotation (obj 7), and StructTreeRoot (obj 3) with given /K.
	build := func(rootK, content string) *facts.Document {
		t.Helper()
		raw := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /StructTreeRoot /K " + rootK + " >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Annots [7 0 R] /Resources << /Font << /F 4 0 R >> >> >>",
			pdftest.Stream("", content),
			"<< /Type /Annot /Subtype /Link /Rect [10 10 90 25] /A << /S /URI /URI (https://example.test) >> >>",
		})
		doc, err := facts.Open(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	eval := func(doc *facts.Document, fn ruleFunc) rule.Result {
		t.Helper()
		res, err := fn(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, &res)
		return res
	}
	const objr = "<< /Type /OBJR /Pg 5 0 R /Obj 7 0 R >>"

	// 1. Document in Sect: replace with Div or unwrap (never Part); Link text + OBJR preserved.
	docContent := "/Link << /MCID 0 >> BDC BT /F 12 Tf (Section link) Tj ET EMC"
	docInSectBroken := build("<< /S /Document /K << /S /Sect /K << /S /Document /K << /S /P /K << /S /Link /Pg 5 0 R /K [0 "+objr+"] >> >> >> >> >>", docContent)
	if got := answer(eval(docInSectBroken, Document)); got != "warn document-not-root@/Document/Sect/Document" {
		t.Fatalf("Document in Sect broken: got %q", got)
	}
	if got := eval(docInSectBroken, annotations.TaggedLink); got.Outcome != rule.OutcomePass {
		t.Fatalf("Document in Sect broken link: got %q", answer(got))
	}
	for _, repairedK := range []string{
		"<< /S /Document /K << /S /Sect /K << /S /Div /K << /S /P /K << /S /Link /Pg 5 0 R /K [0 " + objr + "] >> >> >> >> >>",
		"<< /S /Document /K << /S /Sect /K << /S /P /K << /S /Link /Pg 5 0 R /K [0 " + objr + "] >> >> >> >>",
	} {
		repaired := build(repairedK, docContent)
		for _, fn := range []ruleFunc{Document, Part, Sect, Div, Paragraph, Link, annotations.TaggedLink} {
			res := eval(repaired, fn)
			if len(res.Findings) != 0 || (res.Outcome != rule.OutcomePass && res.Outcome != rule.OutcomeNotApplicable) {
				t.Errorf("Document in Sect repaired (%s): got %q", res.RuleID, answer(res))
			}
		}
		tree, err := repaired.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var linkLoc rule.Location
		for _, e := range tree.Elements {
			if e.Type == "Link" {
				linkLoc, _, err = e.Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if linkLoc.Text != "Section link" || linkLoc.Page != 1 {
			t.Errorf("Document in Sect repaired lost Link text/page: %+v", linkLoc)
		}
	}

	// 2. Part inside inline Link: unwrap or replace with Span in place, preserving text + OBJR.
	partContent := "/Part << /MCID 0 >> BDC BT /F 12 Tf (Read more) Tj ET EMC"
	partInLinkBroken := build("<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Part /Pg 5 0 R /K 0 >> "+objr+"] >> >> >>", partContent)
	if got := answer(eval(partInLinkBroken, Part)); got != "warn part-not-in-document@/Document/P/Link/Part" {
		t.Fatalf("Part in Link broken: got %q", got)
	}
	for _, repairedK := range []string{
		"<< /S /Document /K << /S /P /K << /S /Link /Pg 5 0 R /K [0 " + objr + "] >> >> >>",
		"<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Span /Pg 5 0 R /K 0 >> " + objr + "] >> >> >>",
	} {
		repaired := build(repairedK, partContent)
		for _, fn := range []ruleFunc{Document, Part, Span, Link, Paragraph, annotations.TaggedLink} {
			res := eval(repaired, fn)
			if len(res.Findings) != 0 || (res.Outcome != rule.OutcomePass && res.Outcome != rule.OutcomeNotApplicable) {
				t.Errorf("Part in Link repaired (%s): got %q", res.RuleID, answer(res))
			}
		}
		tree, err := repaired.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var linkLoc rule.Location
		for _, e := range tree.Elements {
			if e.Type == "Link" {
				linkLoc, _, err = e.Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if linkLoc.Text != "Read more" || linkLoc.Page != 1 {
			t.Errorf("Part in Link repaired lost Link text/page: %+v", linkLoc)
		}
	}

	// 3. Private in Warichu inside Link: move intact Private beside Warichu in Link;
	// zero duplicate conformance findings, Private text withheld, and Link text + OBJR intact.
	checkWarichuParts := func(stage string, doc *facts.Document) {
		t.Helper()
		tree, err := doc.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var link *facts.Element
		var sawPrivate, sawLinkOBJR bool
		type partGot struct {
			role string
			mcid int
			page int
			text string
		}
		var parts []partGot
		for _, e := range tree.Elements {
			switch e.Type {
			case "Link":
				link = e
				for _, c := range e.Content {
					if c.Kind == facts.Annotation && c.Object != nil && c.Object.Object == 7 {
						sawLinkOBJR = true
					}
				}
			case "Private":
				if e.ID.Value == "app-1" && len(e.Children) == 1 && e.Children[0].Hidden() {
					sawPrivate = true
				}
			case "WP", "WT":
				if link == nil || e.Parent == nil || e.Parent.Type != "Warichu" || e.Parent.Parent != link {
					t.Errorf("%s: %s is not under the Warichu beneath Link", stage, e.Type)
				}
				if len(e.Content) != 1 || e.Content[0].Kind != facts.MarkedContent {
					t.Fatalf("%s: %s expected 1 marked content item, got %+v", stage, e.Type, e.Content)
				}
				loc, _, err := e.Content[0].Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				parts = append(parts, partGot{
					role: e.Type,
					mcid: e.Content[0].MCID,
					page: loc.Page,
					text: loc.Text,
				})
			}
		}
		wantParts := []partGot{
			{role: "WP", mcid: 0, page: 1, text: "("},
			{role: "WT", mcid: 1, page: 1, text: "note"},
			{role: "WP", mcid: 2, page: 1, text: ")"},
		}
		if !slices.Equal(parts, wantParts) {
			t.Errorf("%s: decoded Warichu parts = %+v, want %+v", stage, parts, wantParts)
		}
		if !sawPrivate || !sawLinkOBJR {
			t.Errorf("%s: did not preserve intact Private (%v) and Link OBJR (%v)", stage, sawPrivate, sawLinkOBJR)
		}
		if link == nil {
			t.Fatalf("%s: missing Link element", stage)
		}
		linkLoc, _, err := link.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if linkLoc.Page != 1 || strings.Contains(linkLoc.Text, "Secret") || linkLoc.Text != "(note)" {
			t.Errorf("%s: Link location = %+v, want Page=1 Text=%q without Secret", stage, linkLoc, "(note)")
		}
	}

	warContent := "/WP << /MCID 0 >> BDC BT /F 12 Tf <28> Tj ET EMC " +
		"/WT << /MCID 1 >> BDC BT /F 12 Tf (note) Tj ET EMC " +
		"/WP << /MCID 2 >> BDC BT /F 12 Tf <29> Tj ET EMC " +
		"/P << /MCID 3 >> BDC BT /F 12 Tf (Secret app data) Tj ET EMC"
	privInWarBroken := build(
		"<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Warichu /K ["+
			"<< /S /WP /Pg 5 0 R /K 0 >> << /S /WT /Pg 5 0 R /K 1 >> << /S /WP /Pg 5 0 R /K 2 >> "+
			"<< /S /Private /ID (app-1) /K << /S /P /Pg 5 0 R /K 3 >> >>] >> "+objr+"] >> >> >>",
		warContent,
	)
	checkWarichuParts("Private in Warichu broken", privInWarBroken)
	privBrokenRes := eval(privInWarBroken, Private)
	if got := answer(privBrokenRes); got != "fail parent-not-suitable@/Document/P/Link/Warichu/Private" {
		t.Fatalf("Private in Warichu broken: got %q", got)
	}
	if privBrokenRes.Findings[0].Location.Text != "" || privBrokenRes.Findings[0].Location.ElementID != "app-1" {
		t.Errorf("Private in Warichu location leaked text or lost ID: %+v", privBrokenRes.Findings[0].Location)
	}
	// Warichu conformance rules ignore Private: zero duplicate conformance findings.
	for _, fn := range []ruleFunc{text.Warichu, text.WarichuText, text.WarichuPunctuation, annotations.TaggedLink} {
		res := eval(privInWarBroken, fn)
		if res.Outcome != rule.OutcomePass || len(res.Findings) != 0 {
			t.Errorf("Private in Warichu broken (%s) unexpectedly reported: %q", res.RuleID, answer(res))
		}
	}
	privInWarRepaired := build(
		"<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Warichu /K ["+
			"<< /S /WP /Pg 5 0 R /K 0 >> << /S /WT /Pg 5 0 R /K 1 >> << /S /WP /Pg 5 0 R /K 2 >>] >> "+
			"<< /S /Private /ID (app-1) /K << /S /P /Pg 5 0 R /K 3 >> >> "+objr+"] >> >> >>",
		warContent,
	)
	for _, fn := range []ruleFunc{Document, Private, Link, Paragraph, text.Warichu, text.WarichuText, text.WarichuPunctuation, annotations.TaggedLink} {
		res := eval(privInWarRepaired, fn)
		if len(res.Findings) != 0 || (res.Outcome != rule.OutcomePass && res.Outcome != rule.OutcomeNotApplicable) {
			t.Errorf("Private in Warichu repaired (%s): got %q", res.RuleID, answer(res))
		}
	}
	checkWarichuParts("Private in Warichu repaired", privInWarRepaired)

	// 4. Document and Part inside Warichu inside Link: replacing with Span leaves
	// warichu-element-placement undecided, whereas unwrapping to Warichu's own text or
	// WP/WT/WP clears both placement advice and Warichu conformance while keeping Link OBJR.
	warPlainContent := "/Warichu << /MCID 0 >> BDC BT /F 12 Tf (note) Tj ET EMC"
	for _, tc := range []struct {
		role     string
		rule     ruleFunc
		wantCode string
	}{
		{"Document", Document, "document-not-root"},
		{"Part", Part, "part-not-in-document"},
	} {
		// 4a. Plain Warichu text wrapped in Document/Part inside Link.
		brokenPlain := build(
			"<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Warichu /K << /S /"+tc.role+" /Pg 5 0 R /K 0 >> >> "+objr+"] >> >> >>",
			warPlainContent,
		)
		res := eval(brokenPlain, tc.rule)
		if got := answer(res); got != "warn "+tc.wantCode+"@/Document/P/Link/Warichu/"+tc.role {
			t.Fatalf("%s in Warichu broken: got %q", tc.role, got)
		}
		if strings.Contains(res.Findings[0].Message, "replace it with Span") {
			t.Errorf("%s in Warichu must not advise replacing with Span: %q", tc.role, res.Findings[0].Message)
		}
		if warBroken := eval(brokenPlain, text.Warichu); warBroken.Outcome != rule.OutcomeUndecided {
			t.Errorf("%s in Warichu broken warichu-element-placement: got %q, want undecided", tc.role, answer(warBroken))
		}
		// Replacing with Span leaves warichu-element-placement undecided (regression guard).
		badSpan := build(
			"<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Warichu /K << /S /Span /Pg 5 0 R /K 0 >> >> "+objr+"] >> >> >>",
			warPlainContent,
		)
		if warSpan := eval(badSpan, text.Warichu); warSpan.Outcome != rule.OutcomeUndecided {
			t.Errorf("%s in Warichu -> Span should keep warichu-element-placement undecided, got %q", tc.role, answer(warSpan))
		}
		// Unwrapping so Warichu holds its own text directly clears everything and keeps Link text + OBJR.
		repairedPlain := build(
			"<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Warichu /Pg 5 0 R /K 0 >> "+objr+"] >> >> >>",
			warPlainContent,
		)
		for _, fn := range []ruleFunc{Document, Part, Link, Paragraph, text.Warichu, text.WarichuText, text.WarichuPunctuation, annotations.TaggedLink} {
			r := eval(repairedPlain, fn)
			if len(r.Findings) != 0 || (r.Outcome != rule.OutcomePass && r.Outcome != rule.OutcomeNotApplicable) {
				t.Errorf("%s in Warichu plain repaired (%s): got %q", tc.role, r.RuleID, answer(r))
			}
		}
		tree, err := repairedPlain.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var sawOBJR bool
		var linkText string
		for _, e := range tree.Elements {
			if e.Type == "Link" {
				loc, _, err := e.Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				linkText = loc.Text
				for _, c := range e.Content {
					if c.Kind == facts.Annotation && c.Object != nil && c.Object.Object == 7 {
						sawOBJR = true
					}
				}
			}
		}
		if linkText != "note" || !sawOBJR {
			t.Errorf("%s in Warichu plain repaired lost Link text (%q) or OBJR (%v)", tc.role, linkText, sawOBJR)
		}

		// 4b. WP/WT/WP wrapped in Document/Part inside Warichu inside Link -> unwrap to WP/WT/WP.
		warPartsContent := "/WP << /MCID 0 >> BDC BT /F 12 Tf <28> Tj ET EMC " +
			"/WT << /MCID 1 >> BDC BT /F 12 Tf (note) Tj ET EMC " +
			"/WP << /MCID 2 >> BDC BT /F 12 Tf <29> Tj ET EMC"
		brokenParts := build(
			"<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Warichu /K << /S /"+tc.role+" /K ["+
				"<< /S /WP /Pg 5 0 R /K 0 >> << /S /WT /Pg 5 0 R /K 1 >> << /S /WP /Pg 5 0 R /K 2 >>] >> >> "+objr+"] >> >> >>",
			warPartsContent,
		)
		if got := answer(eval(brokenParts, tc.rule)); got != "warn "+tc.wantCode+"@/Document/P/Link/Warichu/"+tc.role {
			t.Fatalf("%s in Warichu (WP/WT/WP) broken: got %q", tc.role, got)
		}
		repairedParts := build(
			"<< /S /Document /K << /S /P /K << /S /Link /K [<< /S /Warichu /K ["+
				"<< /S /WP /Pg 5 0 R /K 0 >> << /S /WT /Pg 5 0 R /K 1 >> << /S /WP /Pg 5 0 R /K 2 >>] >> "+objr+"] >> >> >>",
			warPartsContent,
		)
		for _, fn := range []ruleFunc{Document, Part, Link, Paragraph, text.Warichu, text.WarichuText, text.WarichuPunctuation, annotations.TaggedLink} {
			r := eval(repairedParts, fn)
			if len(r.Findings) != 0 || (r.Outcome != rule.OutcomePass && r.Outcome != rule.OutcomeNotApplicable) {
				t.Errorf("%s in Warichu (WP/WT/WP) repaired (%s): got %q", tc.role, r.RuleID, answer(r))
			}
		}
		pTree, err := repairedParts.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var gotParts []string
		var gotOBJR bool
		for _, e := range pTree.Elements {
			if e.Type == "Link" {
				for _, c := range e.Content {
					if c.Kind == facts.Annotation && c.Object != nil && c.Object.Object == 7 {
						gotOBJR = true
					}
				}
			}
			if e.Type == "WP" || e.Type == "WT" {
				loc, _, err := e.Content[0].Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				gotParts = append(gotParts, e.Type+":"+loc.Text)
			}
		}
		if !gotOBJR || !slices.Equal(gotParts, []string{"WP:(", "WT:note", "WP:)"}) {
			t.Errorf("%s in Warichu (WP/WT/WP) repaired lost OBJR (%v) or parts (%v)", tc.role, gotOBJR, gotParts)
		}

		// 4c. Inner Link and inner Annot inside misplaced Document/Part under Warichu:
		// walk real PDF /K order (never flattening Content before Children or sorting by MCID)
		// to build a single reading-order sequence of (MCID, decoded text, enclosing Link/Annot),
		// plus OBJR ownership and holder text, verifying whole/partial preservation and catching
		// both reading-order permutations ([1, 3, Link(2)] vs [1, Link(2), 3]) and scope enlargement.
		type readingItem struct {
			mcid  int
			text  string
			assoc string
		}
		type warichuOrder struct {
			holderText string
			seq        []readingItem
			objrs      []int
		}
		buildAnnotDoc := func(rootK, content string, mcidHolders []int, annotHolder int) *facts.Document {
			t.Helper()
			var mcidRefs []string
			for _, obj := range mcidHolders {
				mcidRefs = append(mcidRefs, fmt.Sprintf("%d 0 R", obj))
			}
			pt := ""
			if len(mcidRefs) > 0 && annotHolder > 0 {
				pt = fmt.Sprintf(" /ParentTree << /Nums [0 [%s] 1 %d 0 R] >> /ParentTreeNextKey 2", strings.Join(mcidRefs, " "), annotHolder)
			}
			raw := pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
				"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
				"<< /Type /StructTreeRoot /K " + rootK + pt + " >>",
				"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
				"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Annots [7 0 R] /Resources << /Font << /F 4 0 R >> >> /StructParents 0 >>",
				pdftest.Stream("", content),
				"<< /Type /Annot /Subtype /Text /Rect [10 10 30 30] /Contents (Popup note) /StructParent 1 >>",
			})
			doc, err := facts.Open(t.Context(), raw)
			if err != nil {
				t.Fatal(err)
			}
			return doc
		}
		captureReadingOrder := func(stage string, doc *facts.Document, holderRole string) warichuOrder {
			t.Helper()
			tree, err := doc.Tree(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			// Decode each MCID via the real reader (facts.Content.Locate).
			mcidText := map[int]string{}
			var out warichuOrder
			for _, e := range tree.Elements {
				if e.Type == holderRole {
					loc, _, err := e.Locate(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					out.holderText = loc.Text
				}
				for _, c := range e.Content {
					if c.Kind == facts.MarkedContent {
						loc, _, err := c.Locate(t.Context())
						if err != nil {
							t.Fatal(err)
						}
						mcidText[c.MCID] = loc.Text
					}
				}
			}
			resolve := func(v pdf.SyntaxValue) pdf.SyntaxValue {
				for hops := 0; v.Kind == "reference" && v.Ref != nil && hops < 16; hops++ {
					obj, err := doc.PDF.SyntaxObject(t.Context(), *v.Ref)
					if err != nil {
						t.Fatalf("%s: resolve %+v: %v", stage, v.Ref, err)
					}
					v = obj
				}
				return v
			}
			var walkK func(v pdf.SyntaxValue, assoc string)
			walkK = func(v pdf.SyntaxValue, assoc string) {
				v = resolve(v)
				switch v.Kind {
				case "array":
					for _, item := range v.Array {
						walkK(item, assoc)
					}
				case "integer":
					if v.Integer != nil {
						m := int(*v.Integer)
						out.seq = append(out.seq, readingItem{mcid: m, text: mcidText[m], assoc: assoc})
					}
				case "dictionary":
					typ := resolve(v.Dict["Type"]).Name
					switch typ {
					case "MCR":
						if iv := resolve(v.Dict["MCID"]); iv.Kind == "integer" && iv.Integer != nil {
							m := int(*iv.Integer)
							out.seq = append(out.seq, readingItem{mcid: m, text: mcidText[m], assoc: assoc})
						}
					case "OBJR":
						if ref := v.Dict["Obj"]; ref.Kind == "reference" && ref.Ref != nil && assoc == holderRole {
							out.objrs = append(out.objrs, ref.Ref.Object)
						}
					default:
						nextAssoc := assoc
						if s := resolve(v.Dict["S"]).Name; s == "Link" || s == "Annot" {
							nextAssoc = s
						}
						if k, ok := v.Dict["K"]; ok {
							walkK(k, nextAssoc)
						}
					}
				}
			}
			if doc.PDF.CatalogRef == nil {
				t.Fatalf("%s: missing catalog", stage)
			}
			cat, err := doc.PDF.SyntaxObject(t.Context(), *doc.PDF.CatalogRef)
			if err != nil {
				t.Fatal(err)
			}
			root := resolve(cat.Dict["StructTreeRoot"])
			walkK(root.Dict["K"], "")
			if len(out.objrs) == 0 {
				t.Fatalf("%s: expected %s OBJR", stage, holderRole)
			}
			return out
		}
		sameOrder := func(a, b warichuOrder) bool {
			return a.holderText == b.holderText && slices.Equal(a.seq, b.seq) && slices.Equal(a.objrs, b.objrs)
		}

		innerWholeContent := "/WP << /MCID 0 >> BDC BT /F 12 Tf <28> Tj ET EMC " +
			"/WT << /MCID 1 >> BDC BT /F 12 Tf (note) Tj ET EMC " +
			"/WP << /MCID 2 >> BDC BT /F 12 Tf <29> Tj ET EMC"
		partialContent := "/WP << /MCID 0 >> BDC BT /F 12 Tf <28> Tj ET EMC " +
			"/WT << /MCID 1 >> BDC BT /F 12 Tf (see ) Tj ET EMC " +
			"/Span << /MCID 2 >> BDC BT /F 12 Tf (ref) Tj ET EMC " +
			"/WT << /MCID 3 >> BDC BT /F 12 Tf ( here) Tj ET EMC " +
			"/WP << /MCID 4 >> BDC BT /F 12 Tf <29> Tj ET EMC"

		for _, holder := range []struct {
			role      string
			buildDoc  func(rootK, content string) *facts.Document
			annotRule ruleFunc
		}{
			{"Link", build, annotations.TaggedLink},
			{"Annot", func(rootK, content string) *facts.Document { return buildAnnotDoc(rootK, content, nil, 0) }, annotations.TaggedAnnot},
		} {
			// Whole-annotation linked/annotated: broken holder already owns ALL 3 MCIDs (0, 1, 2) + OBJR.
			brokenWhole := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /Warichu /K << /S /"+tc.role+" /K << /S /"+holder.role+" /K ["+
					"<< /S /WP /Pg 5 0 R /K 0 >> << /S /WT /Pg 5 0 R /K 1 >> << /S /WP /Pg 5 0 R /K 2 >> "+objr+"] >> >> >> >> >>",
				innerWholeContent,
			)
			if got := answer(eval(brokenWhole, tc.rule)); got != "warn "+tc.wantCode+"@/Document/P/Warichu/"+tc.role {
				t.Fatalf("%s/%s in Warichu (whole) broken: got %q", holder.role, tc.role, got)
			}
			if warB := eval(brokenWhole, text.Warichu); warB.Outcome != rule.OutcomeUndecided {
				t.Errorf("%s/%s in Warichu (whole) broken warichu: got %q, want undecided", holder.role, tc.role, answer(warB))
			}
			// Bad unwrap leaving Warichu -> Link/Annot keeps warichu-element-placement undecided.
			badDirect := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /Warichu /K << /S /"+holder.role+" /K ["+
					"<< /S /WP /Pg 5 0 R /K 0 >> << /S /WT /Pg 5 0 R /K 1 >> << /S /WP /Pg 5 0 R /K 2 >> "+objr+"] >> >> >> >>",
				innerWholeContent,
			)
			if warDL := eval(badDirect, text.Warichu); warDL.Outcome != rule.OutcomeUndecided {
				t.Errorf("%s/%s direct under Warichu should keep warichu undecided, got %q", holder.role, tc.role, answer(warDL))
			}
			repairedWhole := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /"+holder.role+" /K [<< /S /Warichu /K ["+
					"<< /S /WP /Pg 5 0 R /K 0 >> << /S /WT /Pg 5 0 R /K 1 >> << /S /WP /Pg 5 0 R /K 2 >>] >> "+objr+"] >> >> >>",
				innerWholeContent,
			)
			for _, fn := range []ruleFunc{Document, Part, Link, Paragraph, text.Warichu, text.WarichuText, text.WarichuPunctuation, holder.annotRule} {
				r := eval(repairedWhole, fn)
				if len(r.Findings) != 0 || (r.Outcome != rule.OutcomePass && r.Outcome != rule.OutcomeNotApplicable) {
					t.Errorf("%s/%s whole repaired (%s): got %q", holder.role, tc.role, r.RuleID, answer(r))
				}
			}
			beforeWhole := captureReadingOrder(holder.role+"/"+tc.role+" whole before", brokenWhole, holder.role)
			afterWhole := captureReadingOrder(holder.role+"/"+tc.role+" whole after", repairedWhole, holder.role)
			wantWholeSeq := []readingItem{
				{mcid: 0, text: "(", assoc: holder.role},
				{mcid: 1, text: "note", assoc: holder.role},
				{mcid: 2, text: ")", assoc: holder.role},
			}
			if !sameOrder(beforeWhole, afterWhole) || afterWhole.holderText != "(note)" || !slices.Equal(afterWhole.seq, wantWholeSeq) || !slices.Equal(afterWhole.objrs, []int{7}) {
				t.Errorf("%s/%s whole Warichu reading order/scope changed: before=%+v after=%+v", holder.role, tc.role, beforeWhole, afterWhole)
			}
			// Scope-enlargement negative: narrow [1] vs enlarged [0, 1, 2] MUST be caught.
			oldNarrow := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /Warichu /K << /S /"+tc.role+" /K << /S /"+holder.role+" /Pg 5 0 R /K [1 "+objr+"] >> >> >> >> >>",
				innerWholeContent,
			)
			if sameOrder(captureReadingOrder(holder.role+"/"+tc.role+" old narrow", oldNarrow, holder.role), afterWhole) {
				t.Errorf("%s/%s reading-order check failed to catch enlargement from [1] to [0,1,2]", holder.role, tc.role)
			}

			// Partial-comment linked/annotated: holder owns ONLY MCID 2 ("ref") + OBJR;
			// surrounding "(", "see", "here", ")" stay unlinked in exact /K reading order.
			brokenPartial := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /Warichu /K ["+
					"<< /S /WP /Pg 5 0 R /K 0 >> "+
					"<< /S /"+tc.role+" /K [<< /S /Span /Pg 5 0 R /K 1 >> << /S /"+holder.role+" /Pg 5 0 R /K [2 "+objr+"] >> << /S /Span /Pg 5 0 R /K 3 >>] >> "+
					"<< /S /WP /Pg 5 0 R /K 4 >>] >> >> >>",
				partialContent,
			)
			if got := answer(eval(brokenPartial, tc.rule)); got != "warn "+tc.wantCode+"@/Document/P/Warichu/"+tc.role {
				t.Fatalf("%s/%s in Warichu (partial) broken: got %q", holder.role, tc.role, got)
			}
			if warBP := eval(brokenPartial, text.Warichu); warBP.Outcome != rule.OutcomeFail {
				t.Errorf("%s/%s in Warichu (partial) broken warichu: got %q, want fail no-warichu-text", holder.role, tc.role, answer(warBP))
			}
			badDirectPartial := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /Warichu /K ["+
					"<< /S /WP /Pg 5 0 R /K 0 >> "+
					"<< /S /Span /Pg 5 0 R /K 1 >> << /S /"+holder.role+" /Pg 5 0 R /K [2 "+objr+"] >> << /S /Span /Pg 5 0 R /K 3 >> "+
					"<< /S /WP /Pg 5 0 R /K 4 >>] >> >> >>",
				partialContent,
			)
			if warBDP := eval(badDirectPartial, text.Warichu); warBDP.Outcome == rule.OutcomePass {
				t.Errorf("%s/%s partial direct under Warichu should not pass warichu-element-placement", holder.role, tc.role)
			}
			repairedPartialWT := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /Warichu /K ["+
					"<< /S /WP /Pg 5 0 R /K 0 >> "+
					"<< /S /WT /Pg 5 0 R /K [1 << /S /"+holder.role+" /Pg 5 0 R /K [2 "+objr+"] >> 3] >> "+
					"<< /S /WP /Pg 5 0 R /K 4 >>] >> >> >>",
				partialContent,
			)
			for _, fn := range []ruleFunc{Document, Part, Link, Paragraph, text.Warichu, text.WarichuText, text.WarichuPunctuation, holder.annotRule} {
				r := eval(repairedPartialWT, fn)
				if len(r.Findings) != 0 || (r.Outcome != rule.OutcomePass && r.Outcome != rule.OutcomeNotApplicable) {
					t.Errorf("%s/%s partial repaired (%s): got %q", holder.role, tc.role, r.RuleID, answer(r))
				}
			}
			beforePartial := captureReadingOrder(holder.role+"/"+tc.role+" partial before", brokenPartial, holder.role)
			afterPartial := captureReadingOrder(holder.role+"/"+tc.role+" partial after", repairedPartialWT, holder.role)
			wantPartialSeq := []readingItem{
				{mcid: 0, text: "(", assoc: ""},
				{mcid: 1, text: "see", assoc: ""},
				{mcid: 2, text: "ref", assoc: holder.role},
				{mcid: 3, text: "here", assoc: ""},
				{mcid: 4, text: ")", assoc: ""},
			}
			if !sameOrder(beforePartial, afterPartial) || afterPartial.holderText != "ref" || !slices.Equal(afterPartial.seq, wantPartialSeq) || !slices.Equal(afterPartial.objrs, []int{7}) {
				t.Errorf("%s/%s partial Warichu reading order/scope changed: before=%+v after=%+v", holder.role, tc.role, beforePartial, afterPartial)
			}
			ptTree, err := repairedPartialWT.Tree(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var holderInWT bool
			for _, e := range ptTree.Elements {
				if e.Type == holder.role && e.Parent != nil && e.Parent.Type == "WT" && e.Parent.Parent != nil && e.Parent.Parent.Type == "Warichu" {
					holderInWT = true
				}
			}
			if !holderInWT {
				t.Errorf("%s/%s partial repair did not keep %s inside WT under Warichu", holder.role, tc.role, holder.role)
			}
			// Targeted reading-order mutation check: [1, 3, holder(2)] vs [1, holder(2), 3] MUST be caught!
			reorderedPartial := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /Warichu /K ["+
					"<< /S /WP /Pg 5 0 R /K 0 >> "+
					"<< /S /WT /Pg 5 0 R /K [1 3 << /S /"+holder.role+" /Pg 5 0 R /K [2 "+objr+"] >>] >> "+
					"<< /S /WP /Pg 5 0 R /K 4 >>] >> >> >>",
				partialContent,
			)
			if sameOrder(beforePartial, captureReadingOrder(holder.role+"/"+tc.role+" reordered", reorderedPartial, holder.role)) {
				t.Errorf("%s/%s reading-order check failed to catch [1, 3, %s(2)] vs [1, %s(2), 3]", holder.role, tc.role, holder.role, holder.role)
			}
			// Scope-enlargement negative: wrapping Warichu in Link/Annot for a partial comment MUST be caught.
			enlargedPartial := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /"+holder.role+" /K [<< /S /Warichu /K ["+
					"<< /S /WP /Pg 5 0 R /K 0 >> << /S /WT /Pg 5 0 R /K [1 2 3] >> << /S /WP /Pg 5 0 R /K 4 >>] >> "+objr+"] >> >> >>",
				partialContent,
			)
			if sameOrder(beforePartial, captureReadingOrder(holder.role+"/"+tc.role+" enlarged", enlargedPartial, holder.role)) {
				t.Errorf("%s/%s reading-order check failed to catch partial-comment scope enlargement", holder.role, tc.role)
			}
		}
	}

	// 5. Document and Part inside TOCI: repaired to TOC -> TOCI -> Reference -> Link(MCID + OBJR)
	// clears both placement advice and TOCI conformance rules while preserving text and OBJR.
	tociContent := "/Link << /MCID 0 >> BDC BT /F 12 Tf (Chapter 1) Tj ET EMC"
	for _, tc := range []struct {
		role     string
		rule     ruleFunc
		wantCode string
	}{
		{"Document", Document, "document-not-root"},
		{"Part", Part, "part-not-in-document"},
	} {
		brokenTOCI := build(
			"<< /S /Document /K << /S /TOC /K << /S /TOCI /K << /S /"+tc.role+" /K << /S /Link /Pg 5 0 R /K [0 "+objr+"] >> >> >> >> >>",
			tociContent,
		)
		if got := answer(eval(brokenTOCI, tc.rule)); got != "warn "+tc.wantCode+"@/Document/TOC/TOCI/"+tc.role {
			t.Fatalf("%s in TOCI broken: got %q", tc.role, got)
		}
		if tociBroken := eval(brokenTOCI, toc.Entry); tociBroken.Outcome != rule.OutcomeUndecided {
			t.Errorf("%s in TOCI broken toci-element-placement: got %q, want undecided", tc.role, answer(tociBroken))
		}
		repairedTOCI := build(
			"<< /S /Document /K << /S /TOC /K << /S /TOCI /K << /S /Reference /K << /S /Link /Pg 5 0 R /K [0 "+objr+"] >> >> >> >> >>",
			tociContent,
		)
		for _, fn := range []ruleFunc{Document, Part, Link, toc.Contents, toc.Entry, toc.OneLink, annotations.TaggedLink} {
			r := eval(repairedTOCI, fn)
			if len(r.Findings) != 0 || (r.Outcome != rule.OutcomePass && r.Outcome != rule.OutcomeNotApplicable) {
				t.Errorf("%s in TOCI repaired (%s): got %q", tc.role, r.RuleID, answer(r))
			}
		}
		tree, err := repairedTOCI.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var sawOBJR bool
		var linkText string
		for _, e := range tree.Elements {
			if e.Type == "Link" {
				loc, _, err := e.Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				linkText = loc.Text
				for _, c := range e.Content {
					if c.Kind == facts.Annotation && c.Object != nil && c.Object.Object == 7 {
						sawOBJR = true
					}
				}
			}
		}
		if linkText != "Chapter 1" || !sawOBJR {
			t.Errorf("%s in TOCI repaired lost Link text (%q) or OBJR (%v)", tc.role, linkText, sawOBJR)
		}
	}

	// 6. Root NonStruct wrapping Document: replace wrapper by Document ONLY when that leaves
	// exactly one root child (ISO 32000-1, 14.8.4.2); otherwise combine all contents and
	// siblings in reading order into one top-level Document, preserving Link + OBJR and Private.
	rootNonStructContent := "/P << /MCID 0 >> BDC BT /F 12 Tf (First) Tj ET EMC " +
		"/Link << /MCID 1 >> BDC BT /F 12 Tf (Second link) Tj ET EMC " +
		"/Private << /MCID 2 >> BDC BT /F 12 Tf (Hidden app data) Tj ET EMC"

	checkSingleRoot := func(name string, doc *facts.Document, wantParas []string, wantPrivate bool) {
		t.Helper()
		for _, fn := range []ruleFunc{Document, Paragraph, Link, Private, annotations.TaggedLink} {
			r := eval(doc, fn)
			if len(r.Findings) != 0 || (r.Outcome != rule.OutcomePass && r.Outcome != rule.OutcomeNotApplicable) {
				t.Errorf("%s (%s): got %q", name, r.RuleID, answer(r))
			}
		}
		tree, err := doc.Tree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Children) != 1 || tree.Children[0].Type != "Document" {
			t.Errorf("%s: root cardinality = %d (first=%v), want 1 Document root", name, len(tree.Children), tree.Children)
		}
		var paraTexts []string
		var sawOBJR, sawPrivate bool
		for _, e := range tree.Elements {
			switch e.Type {
			case "Document":
				if e.Parent != nil {
					t.Errorf("%s: unexpected nested Document under %s", name, e.Parent.Type)
				}
			case "P":
				if e.Hidden() {
					continue
				}
				loc, _, err := e.Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				paraTexts = append(paraTexts, loc.Text)
			case "Private":
				loc, _, err := e.Locate(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if loc.Text != "" {
					t.Errorf("%s: Private leaked text %q", name, loc.Text)
				}
				if e.ID.Value == "app-root" && e.Parent != nil && e.Parent.Type == "Document" {
					sawPrivate = true
				}
			case "Link":
				for _, c := range e.Content {
					if c.Kind == facts.Annotation && c.Object != nil && c.Object.Object == 7 {
						sawOBJR = true
					}
				}
			}
		}
		if !slices.Equal(paraTexts, wantParas) || !sawOBJR || sawPrivate != wantPrivate {
			t.Errorf("%s: paraTexts=%v (want %v) OBJR=%v private=%v (want %v)", name, paraTexts, wantParas, sawOBJR, sawPrivate, wantPrivate)
		}
	}

	// 6a. Sole Document under root NonStruct -> replacing wrapper leaves 1 root child.
	soleBroken := build(
		"<< /S /NonStruct /K << /S /Document /K [<< /S /P /Pg 5 0 R /K 0 >> << /S /Private /ID (app-root) /Pg 5 0 R /K 2 >> << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >> >>",
		rootNonStructContent,
	)
	if got := answer(eval(soleBroken, Document)); got != "warn document-not-root@/NonStruct/Document" {
		t.Fatalf("sole NonStruct->Document broken: got %q", got)
	}
	soleRepaired := build(
		"<< /S /Document /K [<< /S /P /Pg 5 0 R /K 0 >> << /S /Private /ID (app-root) /Pg 5 0 R /K 2 >> << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >>",
		rootNonStructContent,
	)
	checkSingleRoot("6a sole promotion", soleRepaired, []string{"First", "Second link"}, true)

	// Root -> NonStruct -> [Document, Document] -> must combine into 1 Document (never 2 roots).
	twoDocsBroken := build(
		"<< /S /NonStruct /K [<< /S /Document /K << /S /P /Pg 5 0 R /K 0 >> >> "+
			"<< /S /Document /K [<< /S /Private /ID (app-root) /Pg 5 0 R /K 2 >> << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >>] >>",
		rootNonStructContent,
	)
	if got := answer(eval(twoDocsBroken, Document)); got != "warn document-not-root@/NonStruct/Document document-not-root@/NonStruct/Document[2]" {
		t.Fatalf("6b two Documents in NonStruct broken: got %q", got)
	}
	twoDocsBadPromote := build(
		"[<< /S /Document /K << /S /P /Pg 5 0 R /K 0 >> >> "+
			"<< /S /Document /K [<< /S /Private /ID (app-root) /Pg 5 0 R /K 2 >> << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >>]",
		rootNonStructContent,
	)
	if badTree, err := twoDocsBadPromote.Tree(t.Context()); err != nil || len(badTree.Children) != 2 {
		t.Fatalf("6b bad promote check: err=%v roots=%d, want 2", err, len(badTree.Children))
	}
	twoDocsRepaired := build(
		"<< /S /Document /K [<< /S /P /Pg 5 0 R /K 0 >> << /S /Private /ID (app-root) /Pg 5 0 R /K 2 >> << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >>",
		rootNonStructContent,
	)
	checkSingleRoot("6b two Documents in NonStruct combined", twoDocsRepaired, []string{"First", "Second link"}, true)

	// Root -> NonStruct -> [Document, P] -> promoting leaves P bare at root; must combine into 1 Document.
	docAndPBroken := build(
		"<< /S /NonStruct /K [<< /S /Document /K << /S /P /Pg 5 0 R /K 0 >> >> "+
			"<< /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >>",
		rootNonStructContent,
	)
	if got := answer(eval(docAndPBroken, Document)); got != "warn document-not-root@/NonStruct/Document" {
		t.Fatalf("6c Document+P in NonStruct broken: got %q", got)
	}
	docAndPBadPromote := build(
		"[<< /S /Document /K << /S /P /Pg 5 0 R /K 0 >> >> "+
			"<< /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>]",
		rootNonStructContent,
	)
	if got := answer(eval(docAndPBadPromote, Paragraph)); got != "warn element-at-top-level@/P" {
		t.Errorf("6c bad promote should leave P bare at top level, got %q", got)
	}
	docAndPRepaired := build(
		"<< /S /Document /K [<< /S /P /Pg 5 0 R /K 0 >> << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >>",
		rootNonStructContent,
	)
	checkSingleRoot("6c Document+P in NonStruct combined", docAndPRepaired, []string{"First", "Second link"}, false)

	// 6d. Existing sibling Document outside NonStruct -> must combine into 1 top-level Document (never 2 roots or bare P).
	siblingBroken := build(
		"[<< /S /Document /K << /S /P /Pg 5 0 R /K 0 >> >> "+
			"<< /S /NonStruct /K << /S /Document /K [<< /S /Private /ID (app-root) /Pg 5 0 R /K 2 >> << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >> >>]",
		rootNonStructContent,
	)
	if got := answer(eval(siblingBroken, Document)); got != "warn document-not-root@/NonStruct/Document" {
		t.Fatalf("6d NonStruct sibling Document broken: got %q", got)
	}
	naiveUnwrap := build(
		"[<< /S /Document /K << /S /P /Pg 5 0 R /K 0 >> >> "+
			"<< /S /NonStruct /K << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >> >>]",
		rootNonStructContent,
	)
	if got := answer(eval(naiveUnwrap, Paragraph)); got != "warn element-at-top-level@/NonStruct/P" {
		t.Errorf("6d naive unwrap under NonStruct should trigger element-at-top-level on P, got %q", got)
	}
	siblingRepaired := build(
		"<< /S /Document /K [<< /S /P /Pg 5 0 R /K 0 >> << /S /Private /ID (app-root) /Pg 5 0 R /K 2 >> << /S /P /K << /S /Link /Pg 5 0 R /K [1 "+objr+"] >> >>] >>",
		rootNonStructContent,
	)
	checkSingleRoot("6d sibling outside NonStruct combined", siblingRepaired, []string{"First", "Second link"}, true)

	// 7. Inline Link/Annot containing Document/Part wrapping a redundant inner P("para"):
	// naive unwrap (Link -> P) and replacing with Span (Link -> Span -> P) both retain
	// p-element-placement paragraph-in-line; unwrapping both grouping and inner P (or using
	// Span around inline text only) clears both findings while keeping decoded text, MCID,
	// and OBJR under the same Link or Annot.
	paraInlineContent := "/P << /MCID 0 >> BDC BT /F 12 Tf (para) Tj ET EMC"
	buildAnnot := func(rootK, content string) *facts.Document {
		t.Helper()
		raw := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [5 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /StructTreeRoot /K " + rootK + " >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Annots [7 0 R] /Resources << /Font << /F 4 0 R >> >> >>",
			pdftest.Stream("", content),
			"<< /Type /Annot /Subtype /Text /Rect [10 10 30 30] /Contents (Popup note) >>",
		})
		doc, err := facts.Open(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	for _, holder := range []struct {
		parentRole string
		buildDoc   func(string, string) *facts.Document
		annotRule  ruleFunc
	}{
		{"Link", build, annotations.TaggedLink},
		{"Annot", buildAnnot, annotations.TaggedAnnot},
	} {
		for _, tc := range []struct {
			role     string
			rule     ruleFunc
			wantCode string
		}{
			{"Document", Document, "document-not-root"},
			{"Part", Part, "part-not-in-document"},
		} {
			broken := holder.buildDoc(
				"<< /S /Document /K << /S /P /K << /S /"+holder.parentRole+" /K [<< /S /"+tc.role+" /K << /S /P /Pg 5 0 R /K 0 >> >> "+objr+"] >> >> >>",
				paraInlineContent,
			)
			if got := answer(eval(broken, tc.rule)); got != "warn "+tc.wantCode+"@/Document/P/"+holder.parentRole+"/"+tc.role {
				t.Fatalf("%s > %s > P broken: got %q", holder.parentRole, tc.role, got)
			}
			if got := answer(eval(broken, Paragraph)); got != "pass" {
				t.Errorf("%s > %s > P broken Paragraph should pass before repair, got %q", holder.parentRole, tc.role, got)
			}
			// Naive unwrap and Span around P both trigger paragraph-in-line.
			for name, badK := range map[string]string{
				"naive-unwrap":  "<< /S /Document /K << /S /P /K << /S /" + holder.parentRole + " /K [<< /S /P /Pg 5 0 R /K 0 >> " + objr + "] >> >> >>",
				"span-around-P": "<< /S /Document /K << /S /P /K << /S /" + holder.parentRole + " /K [<< /S /Span /K << /S /P /Pg 5 0 R /K 0 >> >> " + objr + "] >> >> >>",
			} {
				bad := holder.buildDoc(badK, paraInlineContent)
				if res := eval(bad, Paragraph); res.Outcome != rule.OutcomeWarn || len(res.Findings) != 1 || res.Findings[0].Code != "paragraph-in-line" {
					t.Errorf("%s > %s > P (%s) expected paragraph-in-line, got %q", holder.parentRole, tc.role, name, answer(res))
				}
			}
			// Safe repairs: unwrap both grouping and inner P, or Span around inline content only.
			for name, goodK := range map[string]string{
				"unwrap-both": "<< /S /Document /K << /S /P /K << /S /" + holder.parentRole + " /Pg 5 0 R /K [0 " + objr + "] >> >> >>",
				"span-inline": "<< /S /Document /K << /S /P /K << /S /" + holder.parentRole + " /K [<< /S /Span /Pg 5 0 R /K 0 >> " + objr + "] >> >> >>",
			} {
				good := holder.buildDoc(goodK, paraInlineContent)
				for _, fn := range []ruleFunc{Document, Part, Paragraph, Span, Link, holder.annotRule} {
					r := eval(good, fn)
					if len(r.Findings) != 0 || (r.Outcome != rule.OutcomePass && r.Outcome != rule.OutcomeNotApplicable) {
						t.Errorf("%s > %s > P repaired (%s, %s): got %q", holder.parentRole, tc.role, name, r.RuleID, answer(r))
					}
				}
				tree, err := good.Tree(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				var gotText string
				var gotMCIDs, gotOBJRs []int
				for _, e := range tree.Elements {
					if e.Type == holder.parentRole {
						loc, _, err := e.Locate(t.Context())
						if err != nil {
							t.Fatal(err)
						}
						gotText = loc.Text
						for _, c := range e.Content {
							if c.Kind == facts.MarkedContent {
								gotMCIDs = append(gotMCIDs, c.MCID)
							}
							if c.Kind == facts.Annotation && c.Object != nil {
								gotOBJRs = append(gotOBJRs, c.Object.Object)
							}
						}
					}
					if e.Type == "Span" && e.Parent != nil && e.Parent.Type == holder.parentRole {
						for _, c := range e.Content {
							if c.Kind == facts.MarkedContent {
								gotMCIDs = append(gotMCIDs, c.MCID)
							}
						}
					}
				}
				if gotText != "para" || !slices.Equal(gotMCIDs, []int{0}) || !slices.Equal(gotOBJRs, []int{7}) {
					t.Errorf("%s > %s > P repaired (%s): text=%q mcids=%v objrs=%v", holder.parentRole, tc.role, name, gotText, gotMCIDs, gotOBJRs)
				}
			}
		}
	}
}

func TestRootGroupMissingAndBrokenStructure(t *testing.T) {
	allRules := map[string]ruleFunc{"Document": Document, "Part": Part, "Private": Private}

	// Absent, null, or undefined indirect StructTreeRoot -> not_applicable (ISO 32000-1, 7.3.10).
	// Wrong-type or damaged StructTreeRoot -> undecided.
	noRoot := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	})
	nullRoot := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot null >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	})
	undefRoot := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 99 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	})
	badRootType := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 42 >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	})
	unreadableRoot := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"3 0 R",
	})
	for name, check := range allRules {
		for _, tc := range []struct {
			kind string
			raw  []byte
			want rule.Outcome
		}{
			{"no StructTreeRoot", noRoot, rule.OutcomeNotApplicable},
			{"null StructTreeRoot", nullRoot, rule.OutcomeNotApplicable},
			{"undefined indirect StructTreeRoot", undefRoot, rule.OutcomeNotApplicable},
			{"wrong-type StructTreeRoot", badRootType, rule.OutcomeUndecided},
			{"unreadable StructTreeRoot", unreadableRoot, rule.OutcomeUndecided},
		} {
			doc, err := facts.Open(t.Context(), tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			res, err := check(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			complete(t, &res)
			if res.Outcome != tc.want {
				t.Errorf("%s %s: got %s (%+v), want %s", name, tc.kind, res.Outcome, res.Findings, tc.want)
			}
		}
	}

	// Unreadable kid, missing /S, shared kid, duplicate kid, and kid loop.
	for _, tt := range []struct {
		name string
		rule ruleFunc
		kids string
		want string
	}{
		{"Document unreadable root kid", Document, "7 0 R", "undecided object-unreadable@"},
		{"Part missing S beside warning", Part, element("Part") + "<< /K [] >>", "warn element-at-top-level@/Part type-missing@/#"},
		{"Document below missing S", Document, "<< /K [<< /S /Document >>] >>", "undecided type-missing@/#"},
		{"Private unreadable kid beside failure", Private, element("L", element("Private"), "7 0 R"), "fail parent-not-suitable@/L/Private object-unreadable@/L"},
	} {
		if got := answer(run(t, tt.rule, tt.kids)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}

	// Kid loop: Document -> Sect -> Document marks Document as shared (ListedAgain) and
	// leaves the rule undecided.
	loopRaw := pdftest.Tagged("/K 7 0 R", []string{""}, "<< /S /Document /K << /S /Sect /K 7 0 R >> >>")
	loopDoc, err := facts.Open(t.Context(), loopRaw)
	if err != nil {
		t.Fatal(err)
	}
	loopRes, err := Document(t.Context(), loopDoc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &loopRes)
	if got := answer(loopRes); got != "undecided kid-shared@/Document" || loopRes.Counts != (rule.Counts{Passed: 1}) {
		t.Errorf("kid loop: got %q %+v", got, loopRes.Counts)
	}

	// Same element listed twice under the same parent is evaluated once (no double count).
	twiceRaw := pdftest.Tagged("/K << /S /Sect /K [7 0 R 7 0 R] >>", []string{""}, "<< /S /Document >>")
	twiceDoc, err := facts.Open(t.Context(), twiceRaw)
	if err != nil {
		t.Fatal(err)
	}
	twiceRes, err := Document(t.Context(), twiceDoc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &twiceRes)
	if got := answer(twiceRes); got != "warn document-not-root@/Sect/Document" || twiceRes.Counts != (rule.Counts{Warned: 1}) {
		t.Errorf("listed twice in same parent: got %q %+v", got, twiceRes.Counts)
	}

	// Same element listed under two different parents emits kid-shared.
	sharedRaw := pdftest.Tagged("/K [7 0 R << /S /Sect /K 7 0 R >>]", []string{""}, "<< /S /Document >>")
	sharedDoc, err := facts.Open(t.Context(), sharedRaw)
	if err != nil {
		t.Fatal(err)
	}
	sharedRes, err := Document(t.Context(), sharedDoc)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, &sharedRes)
	if got := answer(sharedRes); got != "undecided kid-shared@/Document" || sharedRes.Counts != (rule.Counts{Passed: 1}) {
		t.Errorf("shared Document: got %q %+v", got, sharedRes.Counts)
	}
}

// Shown locations carry real page, struct path, object, element ID and heading context,
// and never invent a page when the element has none.
func TestRootGroupLocationsAndNoInventedPage(t *testing.T) {
	// No /Pg anywhere -> Page must remain 0 (never invented as 1).
	noPageRaw := pdftest.Tagged(
		"/K [<< /S /Sect /K 7 0 R >> << /S /L /K [8 0 R 9 0 R] >>]",
		[]string{""},
		"<< /S /Document /ID (doc-1) >>",
		"<< /S /Part /ID (part-1) >>",
		"<< /S /Private /ID (priv-1) >>",
	)
	noPageDoc, err := facts.Open(t.Context(), noPageRaw)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		rule   ruleFunc
		path   string
		object string
		elemID string
	}{
		{Document, "/Sect[1]/Document[1]", "7 0 R", "doc-1"},
		{Part, "/L[1]/Part[1]", "8 0 R", "part-1"},
		{Private, "/L[1]/Private[1]", "9 0 R", "priv-1"},
	} {
		res, err := tt.rule(t.Context(), noPageDoc)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, &res)
		if len(res.Findings) != 1 {
			t.Fatalf("%s: got %+v", res.RuleID, res.Findings)
		}
		loc := res.Findings[0].Location
		if loc.On != rule.OnElement || loc.Page != 0 || loc.StructPath != tt.path || loc.Object != tt.object || loc.ElementID != tt.elemID {
			t.Errorf("%s: got location %+v", res.RuleID, loc)
		}
	}

	// Real page on page 2 with text and heading context.
	// In pdftest.Tagged with 2 pages: page 1 is object 5, page 2 is object 7, extra objects start at 9.
	page1 := "/H1 << /MCID 0 >> BDC BT /F 12 Tf (Intro) Tj ET EMC"
	page2 := "/P << /MCID 0 >> BDC BT /F 12 Tf (Nested body) Tj ET EMC /P << /MCID 1 >> BDC BT /F 12 Tf (Part body) Tj ET EMC"
	twoPageRaw := pdftest.Tagged(
		"/K << /S /Document /K [<< /S /H1 /Pg 5 0 R /K 0 >> << /S /Sect /K [9 0 R 10 0 R] >>] >>",
		[]string{page1, page2},
		"<< /Type /StructElem /S /Document /ID (nested-doc) /K << /S /P /Pg 7 0 R /K 0 >> >>",
		"<< /Type /StructElem /S /Part /ID (nested-part) /K << /S /P /Pg 7 0 R /K 1 >> >>",
	)
	twoPageDoc, err := facts.Open(t.Context(), twoPageRaw)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		rule   ruleFunc
		path   string
		object string
		elemID string
		text   string
	}{
		{Document, "/Document[1]/Sect[1]/Document[1]", "9 0 R", "nested-doc", "Nested body"},
		{Part, "/Document[1]/Sect[1]/Part[1]", "10 0 R", "nested-part", "Part body"},
	} {
		res, err := tt.rule(t.Context(), twoPageDoc)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, &res)
		if len(res.Findings) != 1 {
			t.Fatalf("%s: got %+v", res.RuleID, res.Findings)
		}
		loc := res.Findings[0].Location
		if loc.Page != 2 || loc.StructPath != tt.path || loc.Object != tt.object || loc.ElementID != tt.elemID ||
			loc.Under != "Intro" || loc.Text != tt.text {
			t.Errorf("%s: got location %+v", res.RuleID, loc)
		}
	}
}

func TestRootGroupCancellation(t *testing.T) {
	raw := pdftest.Tagged("/K [<< /S /Sect /K [<< /S /Document >> << /S /Part >>] >> << /S /L /K << /S /Private >> >>]", []string{""})
	doc, err := facts.Open(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	for name, check := range map[string]ruleFunc{"Document": Document, "Part": Part, "Private": Private} {
		// Pre-cancelled context before running the rule.
		if _, err := check(canceled, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("%s pre-cancelled: got %v, want context.Canceled", name, err)
		}
		// Run succeeds, then Complete with a cancelled context returns context.Canceled.
		res, err := check(t.Context(), doc)
		if err != nil {
			t.Fatalf("%s run: %v", name, err)
		}
		for i := range res.Findings {
			res.Findings[i].RuleID = res.RuleID
		}
		if err := res.Complete(canceled); !errors.Is(err, context.Canceled) {
			t.Errorf("%s Complete cancelled: got %v, want context.Canceled", name, err)
		}
	}
}

// Stored structure-tree test cases for Document, Part and Private.
// Each value is "passed warned failed undecided".
// The structure tree determines placement.
//   - The /K hierarchy identifies the parent even when /P disagrees.
//   - Conformance-owned parents (Table, TR, THead, TBody, TFoot, TOC, LI, Ruby) own Document and Part.
//   - Warichu -> Part warns (not fails), matching the other layout rules.
//   - Role-map cycles resolve to no standard type rather than unknown.
//   - Non-element kids (MCID/MCR) are content, not unknown elements.
//   - Repeated kid references under the same parent are evaluated once.
var storedDocumentTrees = map[string]string{
	"empty-structure":                                                   "0 0 0 0",
	"directly-under-root":                                               "1 0 0 0",
	"under-ordinary-parent":                                             "0 1 0 0",
	"under-every-other-parent-role":                                     "0 38 0 0", // 46 minus 8 conformance-owned parents
	"raw-parent-is-the-nonstruct-element-itself":                        "0 1 0 0",
	"raw-parent-ignores-a-nonstruct-chain":                              "0 1 0 0",
	"raw-parent-ignores-a-nonstruct-alias":                              "0 1 0 0",
	"nonstruct-parent-named-by-p-while-k-places-the-target-at-the-root": "1 0 0 0", // K places at root
	"p-names-the-root-while-k-nests-under-an-element":                   "0 1 0 0", // K nests under Sect
	"p-names-an-element-while-k-places-the-target-at-the-root":          "1 0 0 0", // K places at root
	"role-map-alias-selects-the-target":                                 "1 0 0 0",
	"unattached-parent-with-unresolved-role":                            "1 0 0 0", // K places at root; /P points to unattached node
	"unmapped-parent-name-is-still-an-element":                          "0 1 0 0",
	"p-names-a-private-element":                                         "1 0 0 0", // K places at root
	"siblings-with-mixed-roles":                                         "0 1 0 0",
	"target-and-parent-attributes":                                      "0 1 0 0",
	"nested-same-role":                                                  "1 1 0 0",
	"private-subtree":                                                   "0 1 0 0",
	"private-alias-prunes-its-subtree":                                  "0 1 0 0",
	"nested-private-hides-the-inner-private":                            "0 0 0 0",
	"deep-descendant-of-private":                                        "0 0 0 0",
	"different-role":                                                    "0 0 0 0",
	"other-role-without-parent":                                         "1 0 0 0",
	"null-role-element-is-not-a-target":                                 "0 0 0 0",
	"repeated-reference":                                                "0 1 0 0", // ListedTwice under same parent counts once
	"depth-first-order-with-mixed-parents":                              "0 4 0 0",
	"missing-parent-link":                                               "0 1 0 0", // K nests under Sect
	"role-map-cycle":                                                    "0 0 0 0", // RoleMapLoop is no standard type
	"non-element-kid":                                                   "0 1 0 0", // MCID sibling is content
	"wrong-parent-type":                                                 "1 0 0 0", // K places at root
}

var storedPartTrees = map[string]string{
	"empty-structure":                                 "0 0 0 0",
	"directly-under-root":                             "0 1 0 0",
	"under-ordinary-parent":                           "0 1 0 0",
	"under-document-parent":                           "1 0 0 0",
	"under-every-grouping-parent":                     "0 1 1 0",  // L fails, Warichu warns; 7 others owned by conformance
	"under-every-other-parent":                        "0 35 0 0", // 36 minus LI (owned by li-element-placement)
	"nonstruct-wrapper-is-skipped":                    "0 1 0 0",
	"two-nonstruct-wrappers-reach-the-root":           "0 1 0 0",
	"role-map-alias-of-nonstruct-is-skipped":          "0 1 0 0",
	"role-map-alias-selects-the-target":               "0 1 0 0",
	"role-map-alias-parent-role-is-resolved":          "0 0 0 0", // parent alias resolves to Table (conformance-owned)
	"unmapped-parent-role":                            "0 0 0 0",
	"parent-entry-disagrees-with-k":                   "0 1 0 0", // K nests under Sect
	"p-names-the-root-while-k-nests-under-an-element": "0 1 0 0", // K nests under Sect
	"p-names-a-private-element":                       "0 1 0 0", // K places at root
	"siblings-with-mixed-roles":                       "0 1 0 0",
	"target-and-parent-attributes":                    "0 1 0 0",
	"nested-same-role":                                "0 2 0 0",
	"private-subtree":                                 "0 1 0 0",
	"private-alias-prunes-its-subtree":                "0 1 0 0",
	"nested-private-hides-the-inner-private":          "0 0 0 0",
	"deep-descendant-of-private":                      "0 0 0 0",
	"different-role":                                  "0 0 0 0",
	"other-role-without-parent":                       "0 1 0 0",
	"null-role-element-is-not-a-target":               "0 0 0 0",
	"repeated-reference":                              "0 1 0 0", // ListedTwice under same parent counts once
	"depth-first-order-with-mixed-parents":            "2 2 0 0",
	"missing-parent-link":                             "0 1 0 0", // K nests under Sect
	"role-map-cycle":                                  "0 0 0 0", // RoleMapLoop is no standard type
	"non-element-kid":                                 "0 1 0 0", // MCID sibling is content
	"unresolved-parent-role":                          "0 1 0 0", // K places at root
}

var storedPrivateTrees = map[string]string{
	"empty-structure":                                 "0 0 0 0",
	"directly-under-root":                             "1 0 0 0",
	"under-ordinary-parent":                           "1 0 0 0",
	"under-every-grouping-parent":                     "0 0 9 0", // all 9 HoldsOnlyParts parents fail Private
	"under-every-other-parent":                        "38 0 0 0",
	"nonstruct-wrapper-is-skipped":                    "1 0 0 0",
	"two-nonstruct-wrappers-reach-the-root":           "1 0 0 0",
	"role-map-alias-of-nonstruct-is-skipped":          "1 0 0 0",
	"role-map-alias-selects-the-target":               "1 0 0 0",
	"role-map-alias-parent-role-is-resolved":          "0 0 1 0", // parent alias resolves to Table -> fails
	"unmapped-parent-role":                            "0 0 0 0",
	"parent-entry-disagrees-with-k":                   "1 0 0 0", // K nests under Sect -> passes
	"p-names-the-root-while-k-nests-under-an-element": "1 0 0 0", // K nests under Sect -> passes
	"p-names-a-private-element":                       "2 0 0 0", // both Private elements at root -> pass
	"siblings-with-mixed-roles":                       "1 0 0 0",
	"target-and-parent-attributes":                    "1 0 0 0",
	"nested-same-role-is-pruned":                      "1 0 0 0",
	"private-subtree":                                 "2 0 0 0",
	"private-alias-prunes-its-subtree":                "2 0 0 0",
	"nested-private-hides-the-inner-private":          "1 0 0 0",
	"deep-descendant-of-private":                      "1 0 0 0",
	"different-role":                                  "0 0 0 0",
	"other-role-without-parent":                       "1 0 0 0",
	"null-role-element-is-not-a-target":               "0 0 0 0",
	"repeated-reference":                              "1 0 0 0", // ListedTwice under same parent counts once
	"depth-first-order-with-mixed-parents":            "4 0 0 0",
	"missing-parent-link":                             "1 0 0 0", // K nests under Sect -> passes
	"role-map-cycle":                                  "0 0 0 0", // RoleMapLoop is no standard type
	"non-element-kid":                                 "1 0 0 0", // MCID sibling is content
	"unresolved-parent-role":                          "1 0 0 0", // K places at root -> passes
}

// storedParagraphTrees has the answer of the advice about P for each stored tree with
// that role: passed, warned, failed and undecided. The names are the ends of the case
// names. The parent is the element that lists the P in its kids, whatever its /P says.
var storedParagraphTrees = map[string]string{
	"empty-structure":       "0 0 0 0",
	"directly-under-root":   "0 1 0 0",
	"under-ordinary-parent": "1 0 0 0",
	// TOC, Table, TR, THead, TBody, TFoot and Ruby are left to their conformance
	// rules. L fails and Warichu is a line of text.
	"under-every-grouping-parent": "0 1 1 0",
	// H, H1 to H6.
	"under-every-other-heading-and-paragraph-parent": "0 7 0 0",
	// The P in LI is left to the rule for LI.
	"under-every-other-parent":                        "17 0 0 0",
	"nonstruct-wrapper-is-skipped":                    "1 0 0 0",
	"two-nonstruct-wrappers-reach-the-root":           "0 1 0 0",
	"role-map-alias-of-nonstruct-is-skipped":          "1 0 0 0",
	"role-map-alias-selects-the-target":               "1 0 0 0",
	"role-map-alias-parent-role-is-resolved":          "0 0 0 0",
	"unmapped-parent-role":                            "0 0 0 0",
	"parent-entry-disagrees-with-k":                   "1 0 0 0",
	"p-names-the-root-while-k-nests-under-an-element": "1 0 0 0",
	"p-names-a-private-element":                       "0 1 0 0",
	"siblings-with-mixed-roles":                       "1 0 0 0",
	"target-and-parent-attributes":                    "1 0 0 0",
	// The outer P is at the top, the inner one in a paragraph.
	"nested-same-role": "0 2 0 0",
	"under-every-inline-only-parent-without-placement": "0 12 0 0",
	"under-every-inline-only-parent-with-block":        "12 0 0 0",
	// Inline warns. Start, End and Before make the Span a block.
	"under-span-with-each-non-block-placement":                      "3 1 0 0",
	"under-span-with-classmap-block":                                "1 0 0 0",
	"under-span-own-a-beats-class":                                  "0 1 0 0",
	"category-comes-from-the-selected-parent-not-a-skipped-wrapper": "1 0 0 0",
	"category-is-not-read-from-an-ancestor-above-the-parent":        "0 1 0 0",
	"unread-category-on-grouping-parent":                            "0 0 0 0",
	"unread-category-on-ruby-in-both-sets-parent":                   "0 0 0 0",
	"unread-category-on-warichu-in-both-sets-parent":                "0 0 0 1",
	"unread-category-on-heading-parent":                             "0 1 0 0",
	"unread-category-on-note-parent":                                "1 0 0 0",
	"unread-category-on-other-parent":                               "1 0 0 0",
	"private-subtree":                                               "1 0 0 0",
	"private-alias-prunes-its-subtree":                              "1 0 0 0",
	"nested-private-hides-the-inner-private":                        "0 0 0 0",
	"deep-descendant-of-private":                                    "0 0 0 0",
	"different-role":                                                "0 0 0 0",
	"other-role-without-parent":                                     "0 1 0 0",
	"null-role-element-is-not-a-target":                             "0 0 0 0",
	"repeated-reference":                                            "1 0 0 0",
	"depth-first-order-with-mixed-parents":                          "3 1 0 0",
	"missing-parent-link":                                           "1 0 0 0",
	"role-map-cycle":                                                "0 0 0 0",
	"non-element-kid":                                               "1 0 0 0",
	"unrecognized-placement-on-inline-parent":                       "0 0 0 1",
}

func TestRootGroupStoredTrees(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "special-roles-pdf-adapter", "vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			ID           string         `json:"id"`
			ConsumerRole string         `json:"consumer_role"`
			Syntax       map[string]any `json:"syntax"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}

	specs := map[string]struct {
		rule ruleFunc
		want map[string]string
		seen int
	}{
		"Document": {Document, storedDocumentTrees, 0},
		"Part":     {Part, storedPartTrees, 0},
		"Private":  {Private, storedPrivateTrees, 0},
		"P":        {Paragraph, storedParagraphTrees, 0},
	}

	for _, c := range file.Cases {
		spec, ok := specs[c.ConsumerRole]
		if !ok {
			t.Errorf("%s: no expected answers for role %q", c.ID, c.ConsumerRole)
			continue
		}
		_, name, ok := strings.Cut(c.ID, "-pdf-")
		if !ok {
			t.Fatalf("unexpected stored tree id %q", c.ID)
		}
		spec.seen++
		specs[c.ConsumerRole] = spec

		want, ok := spec.want[name]
		if !ok {
			t.Errorf("%s: missing expected answer for %q", c.ConsumerRole, name)
			continue
		}
		pdfBytes := buildStoredTreePDF(t, c.Syntax)
		doc, err := facts.Open(t.Context(), pdfBytes)
		if err != nil {
			t.Fatalf("%s/%s: open: %v", c.ConsumerRole, name, err)
		}
		res, err := spec.rule(t.Context(), doc)
		if err != nil {
			t.Fatalf("%s/%s: run: %v", c.ConsumerRole, name, err)
		}
		complete(t, &res)
		undecided := 0
		for _, f := range res.Findings {
			if f.Outcome == rule.OutcomeUndecided {
				undecided++
			}
		}
		got := fmt.Sprintf("%d %d %d %d", res.Counts.Passed, res.Counts.Warned, res.Counts.Failed, undecided)
		if got != want {
			t.Errorf("%s/%s: got %q, want %q (findings: %+v)", c.ConsumerRole, name, got, want, res.Findings)
		}
	}
	for role, spec := range specs {
		if spec.seen != len(spec.want) {
			t.Errorf("%s: checked %d stored trees, table has %d", role, spec.seen, len(spec.want))
		}
	}
}

// buildStoredTreePDF turns a stored structure-tree fixture into a minimal valid PDF.
func buildStoredTreePDF(t *testing.T, syntax map[string]any) []byte {
	t.Helper()
	nodes, _ := syntax["nodes"].(map[string]any)
	labels := make([]string, 0, len(nodes))
	for label := range nodes {
		labels = append(labels, label)
	}
	sort.Strings(labels)

	// Object numbers: 1=Catalog, 2=Pages, 3=StructTreeRoot, 4+=nodes.
	const (
		pagesObj = 2
		rootObj  = 3
		firstObj = 4
	)
	numbers := make(map[string]int, len(labels))
	for i, label := range labels {
		numbers[label] = firstObj + i
	}

	parents := map[string]string{}
	var assign func(owner string, children []any)
	assign = func(owner string, children []any) {
		for _, raw := range children {
			label := raw.(string)
			if _, seen := parents[label]; !seen {
				parents[label] = owner
				if node, ok := nodes[label].(map[string]any); ok {
					if kids, ok := node["children"].([]any); ok {
						assign(label, kids)
					}
				}
			}
		}
	}
	rootChildren, _ := syntax["root_children"].([]any)
	assign("root", rootChildren)

	ref := func(label string) string {
		if label == "root" || label == "$root" {
			return fmt.Sprintf("%d 0 R", rootObj)
		}
		return fmt.Sprintf("%d 0 R", numbers[label])
	}
	kids := func(children []any) string {
		parts := make([]string, 0, len(children))
		for _, raw := range children {
			label := raw.(string)
			node := nodes[label].(map[string]any)
			if node["kind"] == "mcid" {
				parts = append(parts, fmt.Sprintf("%d", int(node["value"].(float64))))
				continue
			}
			parts = append(parts, ref(label))
		}
		return "[ " + strings.Join(parts, " ") + " ]"
	}

	objects := make([]string, firstObj-1+len(labels))
	objects[0] = fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R /StructTreeRoot %d 0 R >>", pagesObj, rootObj)
	objects[1] = "<< /Type /Pages /Kids [] /Count 0 >>"
	root := "<< /Type /StructTreeRoot /K " + kids(rootChildren)
	if v, ok := syntax["role_map"]; ok {
		root += " /RoleMap " + storedTreeValue(t, v)
	}
	if v, ok := syntax["class_map"]; ok {
		root += " /ClassMap " + storedTreeValue(t, v)
	}
	objects[2] = root + " >>"

	for _, label := range labels {
		node := nodes[label].(map[string]any)
		idx := numbers[label] - 1
		switch node["kind"] {
		case "mcid":
			objects[idx] = "null"
		case "mcr":
			body := "<< /Type /MCR /MCID 0"
			if node["pg"] != "$absent" {
				body += fmt.Sprintf(" /Pg %d 0 R", pagesObj)
			}
			objects[idx] = body + " >>"
		case "other":
			objects[idx] = fmt.Sprintf("<< /Type /%s >>", node["type"])
		case "element":
			var b strings.Builder
			b.WriteString("<<")
			if node["type"] != "omit" {
				b.WriteString(" /Type /StructElem")
			}
			if s, ok := node["s"]; ok {
				b.WriteString(" /S " + storedTreeValue(t, s))
			}
			switch p := node["p"].(type) {
			case nil:
				if owner, ok := parents[label]; ok {
					b.WriteString(" /P " + ref(owner))
				} else {
					b.WriteString(" /P " + ref("root"))
				}
			case string:
				if p != "$absent" {
					b.WriteString(" /P " + ref(p))
				}
			}
			if children, ok := node["children"].([]any); ok {
				b.WriteString(" /K " + kids(children))
			}
			for _, pair := range []struct{ key, name string }{{"c", "C"}, {"a", "A"}} {
				if v, ok := node[pair.key]; ok {
					b.WriteString(" /" + pair.name + " " + storedTreeValue(t, v))
				}
			}
			b.WriteString(" >>")
			objects[idx] = b.String()
		default:
			t.Fatalf("unsupported stored node kind %v", node["kind"])
		}
	}
	return pdftest.Serialize(objects)
}

func storedTreeValue(t *testing.T, v any) string {
	t.Helper()
	switch val := v.(type) {
	case nil:
		return "null"
	case bool:
		return fmt.Sprintf("%t", val)
	case float64:
		return fmt.Sprintf("%d", int(val))
	case string:
		return "(" + val + ")"
	case []any:
		parts := make([]string, 0, len(val))
		for _, item := range val {
			parts = append(parts, storedTreeValue(t, item))
		}
		return "[ " + strings.Join(parts, " ") + " ]"
	case map[string]any:
		if name, ok := val["$name"]; ok {
			return "/" + name.(string)
		}
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString("<<")
		for _, k := range keys {
			b.WriteString(" /" + k + " " + storedTreeValue(t, val[k]))
		}
		b.WriteString(" >>")
		return b.String()
	default:
		t.Fatalf("unsupported stored value %T", v)
		return ""
	}
}
