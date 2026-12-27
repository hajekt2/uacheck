package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// syntaxFile has a catalog with the entry, one page with the content, the font F,
// the form Fm and the other objects, from object 8 on.
func syntaxFile(entry, content, form string, more ...string) []byte {
	return pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R " + entry + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F 5 0 R >> /XObject << /Fm 6 0 R /Ps 7 0 R >> >> >>",
		pdftest.Stream("", content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /XObject << /Fm 6 0 R >> >>", form),
		pdftest.Stream("/Type /XObject /Subtype /PS", ""),
	}, more...))
}

func checkSyntax(t *testing.T, data []byte) rule.Result {
	t.Helper()
	r, err := Syntax(t.Context(), open(t, data))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Complete(t.Context()); err != nil {
		t.Fatalf("%v: %+v", err, r)
	}
	return r
}

// answerOf is the outcome, the counts and each finding with its page.
func answerOf(r rule.Result) string {
	var found []string
	for _, f := range r.Findings {
		found = append(found, fmt.Sprintf("%s %s %d", f.Outcome, f.Code, f.Location.Page))
	}
	return fmt.Sprintf("%s %d/%d %s", r.Outcome, r.Counts.Passed, r.Counts.Warned, strings.Join(found, ", "))
}

func TestSyntaxContent(t *testing.T) {
	const clean = "pass 2/0 "
	warn := func(code string) string { return "warn 1/1 warn " + code + " 1" }
	undecided := func(code string) string { return "undecided 1/0 undecided " + code + " 1" }
	for _, tt := range []struct{ name, content, want string }{
		{"empty", "", clean},
		{"text and paths", "q 1 0 0 1 0 0 cm BT /F 9 Tf (A) Tj [(B) -1 (C)] TJ ET 0 0 m 9 9 l S Q", clean},
		// The order of path and painting operators is not checked.
		{"paint of an ended path", "0 0 9 9 re f s", clean},
		{"close of no path", "0 0 9 9 re f h W n f s", clean},
		{"compatibility section", "BX 1 2 nonsense EX", clean},
		{"free property", "/P << /Type (own) >> BDC EMC", clean},
		// Marked content that no element refers to is a matter of the links.
		{"loose identifier", "/P << /MCID 0 >> BDC EMC", clean},
		{"identifier twice", "/P << /MCID 0 >> BDC EMC /P << /MCID 0 >> BDC EMC", clean},
		{"inline image", "BI /W 1 /H 1 /CS /G /BPC 8 ID A EI", clean},
		{"unknown operator", "0 0 m nonsense", warn("content-operator-unknown")},
		{"stray image end", "0 0 m EI", warn("content-operator-unknown")},
		{"stray image data", "ID", warn("content-operator-unknown")},
		{"stray bracket", "] 0 0 m", warn("content-operator-unknown")},
		{"bad hex", "<zz> Tj", warn("content-token-malformed")},
		{"too few operands", "0 m", warn("content-operands-invalid")},
		{"wrong operand", "/F (a) Tf", warn("content-operands-invalid")},
		{"operands without operator", "0 0", warn("content-operands-invalid")},
		{"bad number", "1.2.3 w", warn("content-token-malformed")},
		{"open string", "(abc", warn("content-truncated")},
		{"open array", "[1 2", warn("content-truncated")},
		{"q without Q", "q q Q", warn("graphics-state-unbalanced")},
		{"Q without q", "q Q Q", warn("graphics-state-unbalanced")},
		{"BT without ET", "BT", warn("text-object-unbalanced")},
		{"ET without BT", "ET", warn("text-object-unbalanced")},
		{"BT in BT", "BT BT ET ET", warn("text-object-unbalanced")},
		{"text outside", "/F 9 Tf (A) Tj", warn("text-outside-text-object")},
		{"BMC without EMC", "/P BMC", warn("marked-content-unbalanced")},
		{"EMC without BMC", "EMC", warn("marked-content-unbalanced")},
		{"crossing", "/P BMC BT EMC ET", warn("marked-content-unbalanced")},
		{"negative identifier", "/P << /MCID -1 >> BDC EMC", warn("marked-content-invalid")},
		{"unnamed properties", "/P /None BDC EMC", warn("marked-content-invalid")},
		{"MCID that is no number", "/P << /MCID (bad) >> BDC EMC", warn("marked-content-invalid")},
		{"bad name escape", "/Name#zz Do", warn("content-token-malformed")},
		{"bad name escape in an array", "BT [/A#g1] TJ ET", warn("content-token-malformed")},
		{"cut name escape", "/A# Do", warn("content-token-malformed")},
		{"bad name escape in an image", "BI /A#zz 1 ID x EI", warn("content-token-malformed")},
		{"EX without BX", "EX", warn("compatibility-unbalanced")},
		{"missing XObject", "/None Do", warn("xobject-invalid")},
		{"broken image", "BI /W 1 /W 1 ID A EI", warn("inline-image-invalid")},
		{"image filter", "BI /W 1 /H 1 /F /DCT ID A EI", undecided("content-unsupported")},
		{"PostScript XObject", "/Ps Do", undecided("content-unsupported")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The form is not painted here.
			if got := answerOf(checkSyntax(t, syntaxFile("", tt.content, ""))); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSyntaxForms(t *testing.T) {
	for _, tt := range []struct{ name, form, want string }{
		{"sound", "0 0 9 9 re f", "pass 3/0 "},
		{"broken", "nonsense", "warn 2/1 warn content-operator-unknown 1"},
		{"unbalanced", "q", "warn 2/1 warn graphics-state-unbalanced 1"},
		{"paints itself", "/Fm Do", "warn 2/1 warn form-xobject-recursion 1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := checkSyntax(t, syntaxFile("", "/Fm Do", tt.form))
			if got := answerOf(r); tt.name != "paints itself" && got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			} else if tt.name == "paints itself" && (r.Outcome != rule.OutcomeWarn || r.Findings[0].Code != "form-xobject-recursion") {
				t.Errorf("got %q", got)
			}
		})
	}
}

// Each page has one finding of a code, however often it happens, and a page that
// was not checked does not hide what was found on another.
func TestSyntaxPagesAndMixedOutcomes(t *testing.T) {
	data := pdftest.Tagged("", []string{"Q Q Q", "q", "BI /W 1 /H 1 /F /DCT ID A EI", ""})
	r := checkSyntax(t, data)
	const want = "warn 3/2 undecided content-unsupported 3, warn graphics-state-unbalanced 1, warn graphics-state-unbalanced 2"
	if got := answerOf(r); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	ids := map[string]bool{}
	for _, f := range r.Findings {
		ids[f.ID] = true
	}
	if len(ids) != len(r.Findings) {
		t.Errorf("findings share IDs: %+v", r.Findings)
	}
}

func TestSyntaxFileStructure(t *testing.T) {
	sound := string(syntaxFile("", "", ""))
	replace := func(old, new string) []byte {
		if !strings.Contains(sound, old) {
			t.Fatalf("no %q in the file", old)
		}
		return []byte(strings.Replace(sound, old, new, 1))
	}
	// The offset of an object moved back to the line end before it.
	shifted := func() []byte {
		at := strings.Index(sound, "6 0 obj")
		return replace(fmt.Sprintf("%010d 00000 n", at), fmt.Sprintf("%010d 00000 n", at-1))
	}
	warn := func(code string) string { return "warn 1/1 warn " + code + " 0" }
	for _, tt := range []struct {
		name string
		data []byte
		want string
	}{
		{"sound", []byte(sound), "pass 2/0 "},
		{"data after the end", []byte(sound + "more"), warn("xref-chain-incomplete")},
		{"wrong startxref", []byte(sound[:strings.LastIndex(sound, "startxref")] + "startxref\n17\n%%EOF\n"), warn("xref-chain-incomplete")},
		{"wrong offset", shifted(), warn("xref-entry-mismatch")},
		// startxref points at a comment before the table.
		{"table found by search", replace("\nxref\n", "\n%c\nxref\n"), warn("xref-repaired")},
		{"replaced value", syntaxFile("/X 1.2.3", "", ""), warn("object-syntax-replaced")},
		// The structure read sees the catalog, which is no part of the structure.
		{"catalog key twice", syntaxFile("/Lang (a) /Lang (b)", "", ""), "warn 2/1 warn object-syntax-error 0"},
		{"wrong destinations", syntaxFile("/Dests 5", "", ""), "warn 2/1 warn structure-syntax-error 0"},
		{"trailer key twice", replace("/Size", "/Size 8 /Size"), warn("trailer-duplicate-key")},
		{"page count", replace("/Count 1", "/Count 2"), warn("page-tree-incomplete")},
		// The reads of the objects and of the content see the repeated key too.
		{"page count twice", pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R >>",
		}), "warn 0/3 warn page-tree-incomplete 0, warn object-syntax-error 0, warn duplicate-key 1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := answerOf(checkSyntax(t, tt.data)); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// appended adds updates that change nothing to a file of syntaxFile.
func appended(data []byte, updates int) []byte {
	data = bytes.Clone(data)
	previous := bytes.LastIndex(data, []byte("\nxref\n")) + 1
	for range updates {
		at := len(data)
		data = fmt.Appendf(data, "xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 8 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", previous, at)
		previous = at
	}
	return data
}

// manyObjects is a file with a wrong offset and more objects than are compared.
func manyObjects() []byte {
	data := syntaxFile("", "", "", slices.Repeat([]string{"0"}, 30_000)...)
	at := bytes.Index(data, []byte("\n6 0 obj")) + 1
	return bytes.Replace(data, fmt.Appendf(nil, "%010d 00000 n", at), fmt.Appendf(nil, "%010d 00000 n", at-1), 1)
}

// Cross-reference data that was not compared with the objects is not a pass, and a
// reader limit is not a mistake of the file.
func TestSyntaxCrossReferenceData(t *testing.T) {
	sound := syntaxFile("", "", "")
	at := bytes.Index(sound, []byte("6 0 obj"))
	// The offset of an object moved back to the line end before it.
	shifted := bytes.Replace(sound, fmt.Appendf(nil, "%010d 00000 n", at), fmt.Appendf(nil, "%010d 00000 n", at-1), 1)
	replace := func(old, new string) []byte {
		if !bytes.Contains(sound, []byte(old)) {
			t.Fatalf("no %q in the file", old)
		}
		return bytes.Replace(sound, []byte(old), []byte(new), 1)
	}
	// The Prev of an update points into the middle of the table.
	table := bytes.LastIndex(sound, []byte("\nxref\n")) + 1
	wrongPrevious := bytes.Replace(appended(sound, 1), fmt.Appendf(nil, "/Prev %d", table), fmt.Appendf(nil, "/Prev %d", table+5), 1)
	const unverified = "undecided 1/0 undecided xref-unverified 0"
	for _, tt := range []struct {
		name, want, problem string
		data                []byte
	}{
		{"updates", "pass 2/0 ", "", appended(sound, 3)},
		// The reader follows 64 sections.
		{"wrong offset within the sections that are read", "warn 1/1 warn xref-entry-mismatch 0", "", appended(shifted, 63)},
		{"wrong offset behind more sections", unverified, "xref-revision-limit", appended(shifted, 64)},
		// The trailers are more than are read, too.
		{"more updates than are counted", unverified + ", undecided trailer-unreadable 0", "reader-limit", appended(sound, 40_000)},
		// A raw read stops after 4 MiB.
		{"a longer trailer than is read", unverified, "reader-limit", replace("/Size", strings.Repeat(" \n", 2<<20)+"/Size")},
		{"wrong Prev", "warn 1/1 warn xref-chain-incomplete 0", "", wrongPrevious},
		{"more entries than counted", "warn 1/1 warn xref-subsection-invalid 0", "", replace("xref\n0 8\n", "xref\n0 7\n")},
		{"entry outside the size", "warn 1/1 warn xref-entry-outside-size 0", "", replace("/Size 8", "/Size 7")},
		{"more objects than are compared", unverified, "", manyObjects()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := checkSyntax(t, tt.data)
			if got := answerOf(r); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if tt.problem != "" && r.Findings[0].Facts["problem"] != tt.problem {
				t.Errorf("facts %v", r.Findings[0].Facts)
			}
		})
	}
	t.Run("linearized", func(t *testing.T) {
		r := checkSyntax(t, pdftest.LinearizedTitleV2("<< /Title (Annual report) >>", nil, false))
		if len(r.Findings) != 0 {
			t.Errorf("got %q", answerOf(r))
		}
	})
}

// A dictionary with more values than are kept is a limit, not a malformed one.
func TestSyntaxContentValueLimit(t *testing.T) {
	for _, tt := range []struct {
		entries int
		want    string
	}{{49_999, "pass 2/0 "}, {50_000, "undecided 1/0 undecided content-limit 1"}} {
		var properties strings.Builder
		for i := range tt.entries {
			fmt.Fprintf(&properties, "/K%d 0 ", i)
		}
		r := checkSyntax(t, syntaxFile("", "/P << "+properties.String()+">> BDC EMC", ""))
		if got := answerOf(r); got != tt.want {
			t.Errorf("%d entries: got %q, want %q", tt.entries, got, tt.want)
		}
	}
}

// The bounds of a number tree may be indirect (ISO 32000-1, 7.3.10).
func TestSyntaxNumberTreeLimits(t *testing.T) {
	for _, tt := range []struct{ name, limits, want string }{
		{"direct", "[0 0]", "pass 3/0 "},
		{"indirect", "[10 0 R 10 0 R]", "pass 3/0 "},
		{"indirect name", "[11 0 R 11 0 R]", "warn 2/1 warn structure-syntax-error 0"},
		{"one bound", "[10 0 R]", "warn 2/1 warn structure-syntax-error 0"},
		{"undefined", "[99 0 R 99 0 R]", "undecided 2/0 undecided structure-unreadable 0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := checkSyntax(t, syntaxFile("/StructTreeRoot 8 0 R", "", "",
				"<< /Type /StructTreeRoot /ParentTree 9 0 R >>", "<< /Nums [] /Limits "+tt.limits+" >>", "0", "/x"))
			if got := answerOf(r); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSyntaxStructureTree(t *testing.T) {
	const root = "/StructTreeRoot 8 0 R"
	// Object 10 is a revision number.
	tree := func(element string) []byte {
		return syntaxFile(root, "", "", "<< /Type /StructTreeRoot /K 9 0 R >>", element, "0")
	}
	warn := "warn 2/1 warn structure-syntax-error 0"
	for _, tt := range []struct{ name, element, want, problem string }{
		{"sound", "<< /Type /StructElem /S /Document /P 8 0 R >>", "pass 3/0 ", ""},
		// An attribute object may be a stream, object 7.
		{"stream attribute", "<< /Type /StructElem /S /Document /P 8 0 R /A 7 0 R >>", "pass 3/0 ", ""},
		{"stream attribute in a list", "<< /Type /StructElem /S /Document /P 8 0 R /A [7 0 R] >>", "pass 3/0 ", ""},
		{"wrong attribute", "<< /Type /StructElem /S /Document /P 8 0 R /A 99 >>", warn, "wrong-type"},
		// A revision number may follow an attribute object (ISO 32000-1, 14.7.5.3).
		{"stream attribute with a revision", "<< /Type /StructElem /S /Document /P 8 0 R /A [7 0 R 0] >>", "pass 3/0 ", ""},
		{"stream attribute with an indirect revision", "<< /Type /StructElem /S /Document /P 8 0 R /A [7 0 R 10 0 R] >>", "pass 3/0 ", ""},
		{"stream attributes with revisions", "<< /Type /StructElem /S /Document /P 8 0 R /A [7 0 R 1 7 0 R 2] >>", "pass 3/0 ", ""},
		{"two numbers after a stream attribute", "<< /Type /StructElem /S /Document /P 8 0 R /A [7 0 R 0 0] >>", warn, "wrong-type"},
		{"number before a stream attribute", "<< /Type /StructElem /S /Document /P 8 0 R /A [0 7 0 R] >>", warn, "wrong-type"},
		{"wrong type", "<< /Type /StructElem /S /Document /P 8 0 R /Alt 7 >>", warn, "wrong-type"},
		{"key twice", "<< /Type /StructElem /S /Document /S /Part /P 8 0 R >>", warn, "duplicate-keys"},
		{"own kid", "<< /Type /StructElem /S /Document /P 8 0 R /K 9 0 R >>", warn, "cycle"},
		// An undecodable text string is a matter of its encoding, a wrong parent one of
		// the links.
		{"undecodable text", "<< /Type /StructElem /S /Document /P 8 0 R /Alt <FEFF00> >>", "pass 3/0 ", ""},
		{"wrong parent", "<< /Type /StructElem /S /Document /P 1 0 R >>", "pass 3/0 ", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := checkSyntax(t, tree(tt.element))
			if got := answerOf(r); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if tt.problem != "" && !slices.Equal(r.Findings[0].Facts["problems"].([]string), []string{tt.problem}) {
				t.Errorf("facts %v", r.Findings[0].Facts)
			}
		})
	}
	t.Run("object zero", func(t *testing.T) {
		r := checkSyntax(t, syntaxFile(root, "", "", "<< /Type /StructTreeRoot /K 0 0 R >>"))
		if len(r.Findings) != 1 {
			t.Fatalf("got %q", answerOf(r))
		}
		if object, ok := r.Findings[0].Facts["object"]; ok {
			t.Errorf("object %v", object)
		}
	})
	t.Run("more elements than are read", func(t *testing.T) {
		kids := strings.Repeat("<< /S /P /P 8 0 R >> ", 10_001)
		r := checkSyntax(t, syntaxFile(root, "", "", "<< /Type /StructTreeRoot /K ["+kids+"] >>"))
		if got, want := answerOf(r), "undecided 2/0 undecided structure-limit 0"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestSyntaxKeepsTextOfTheFileOut(t *testing.T) {
	for _, content := range []string{
		"(SECRET) SECRET",
		"/SECRET#zz Do",
		"/SECRET Do",
		"BI /F /SECRET ID A EI",
		"/SECRET /SECRET BDC EMC",
		"/P << /MCID (SECRET) >> BDC EMC",
	} {
		r := checkSyntax(t, syntaxFile("", content, ""))
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if r.Outcome == rule.OutcomePass || strings.Contains(string(data), "SECRET") {
			t.Errorf("%q: %s", content, data)
		}
	}
}

// What needs an object that cannot be resolved is not decided.
func TestSyntaxUnresolvedObjects(t *testing.T) {
	// The page has the resources. Object 5 is a form whose Subtype is missing.
	file := func(resources, content string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
			"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources " + resources + " >>",
			pdftest.Stream("", content),
			pdftest.Stream("/Type /XObject /Subtype 99 0 R /BBox [0 0 9 9]", ""),
		})
	}
	const (
		onPage = "undecided 1/0 undecided content-object-unresolved 1"
		both   = onPage + ", undecided content-object-unresolved 0"
		mark   = "/P /MC0 BDC EMC"
	)
	for _, tt := range []struct{ name, resources, content, want string }{
		{"Resources", "99 0 R", "/Fm Do", onPage},
		{"XObject dictionary", "<< /XObject 99 0 R >>", "/Fm Do", onPage},
		{"XObject", "<< /XObject << /Fm 99 0 R >> >>", "/Fm Do", onPage},
		{"XObject subtype", "<< /XObject << /Fm 5 0 R >> >>", "/Fm Do", onPage},
		{"Properties dictionary", "<< /Properties 99 0 R >>", mark, onPage},
		{"property list", "<< /Properties << /MC0 99 0 R >> >>", mark, onPage},
		{"MCID", "<< /Properties << /MC0 << /MCID 99 0 R >> >> >>", mark, both},
		// Only a name that is looked up depends on the resources. The warning also
		// stays when the same page then has something undecided.
		{"another mistake", "99 0 R", "EMC", "warn 1/1 warn marked-content-unbalanced 1, undecided content-object-unresolved 1"},
		{"inline MCID", "99 0 R", "/P << /MCID -1 >> BDC EMC", "warn 1/1 warn marked-content-invalid 1, undecided content-object-unresolved 1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := answerOf(checkSyntax(t, file(tt.resources, tt.content))); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
	// An unresolved MCID on one page does not excuse a wrong one on another.
	t.Run("another page", func(t *testing.T) {
		r := checkSyntax(t, pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 /MediaBox [0 0 200 200] >>",
			"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
			pdftest.Stream("", "/P << /MCID -1 >> BDC EMC"),
			"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Resources << /Properties << /MC0 << /MCID 99 0 R >> >> >> >>",
			pdftest.Stream("", mark),
		}))
		const want = "warn 1/1 warn marked-content-invalid 1, undecided content-object-unresolved 2, undecided content-object-unresolved 0"
		if got := answerOf(r); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

// The q and Q operators are judged after what stopped the reading of a page.
func TestSyntaxWarningAfterUndecided(t *testing.T) {
	const want = "warn 1/1 undecided content-unsupported 1, warn graphics-state-unbalanced 1"
	if got := answerOf(checkSyntax(t, syntaxFile("", "Q BI /W 1 /H 1 /F /DCT ID A EI", ""))); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSyntaxTwoPagesWithOneParentTreeKey(t *testing.T) {
	r := checkSyntax(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /MediaBox [0 0 9 9] >>",
		"<< /Type /Page /Parent 2 0 R /StructParents 0 >>",
		"<< /Type /Page /Parent 2 0 R /StructParents 0 >>",
	}))
	if got, want := answerOf(r), "pass 3/0 "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSyntaxUnreadableParts(t *testing.T) {
	t.Run("trailer", func(t *testing.T) {
		// The trailer alone has more values than the limit allows, so the entries
		// of the cross-reference data are not compared either.
		data := strings.Replace(string(syntaxFile("", "", "")), "/Size", "/X ["+strings.Repeat("1 ", 2000)+"] /Size", 1)
		limits := pdf.DefaultLimits()
		limits.Nodes = 1000
		doc, err := pdf.ReadWithLimits(t.Context(), []byte(data), limits)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Syntax(t.Context(), &facts.Document{PDF: doc})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := answerOf(r), "undecided 1/0 undecided xref-unverified 0, undecided trailer-unreadable 0"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	problem := func(t *testing.T, r rule.Result, want string) {
		t.Helper()
		f := r.Findings[len(r.Findings)-1]
		if f.Facts["problem"] != want {
			t.Errorf("facts %v", f.Facts)
		}
	}
	t.Run("page tree", func(t *testing.T) {
		doc := open(t, syntaxFile("", "", ""))
		// Without the list of its nodes, the root of the tree counts as not read.
		doc.PDF.PageNodes = nil
		r, err := Syntax(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := answerOf(r), "undecided 1/0 undecided page-tree-unreadable 0"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		problem(t, r, facts.WhyUnreadable)
	})
	// The file has a warning too, which the undecided page tree does not hide.
	t.Run("missing page tree node", func(t *testing.T) {
		data := syntaxFile("", "", "")
		at := bytes.LastIndex(data, []byte("startxref\n")) + len("startxref\n")
		doc := open(t, slices.Concat(data[:at], []byte("1"), data[at:]))
		doc.PDF.PageNodes = append(doc.PDF.PageNodes, pdf.Ref{Object: 99})
		r, err := Syntax(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := answerOf(r), "warn 1/1 warn xref-chain-incomplete 0, undecided page-tree-unreadable 0"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		problem(t, r, facts.WhyMissing)
	})
}

func TestSyntaxStops(t *testing.T) {
	doc := open(t, syntaxFile("", "q Q", ""))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Syntax(ctx, doc); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	// What a stopped run read does not stay.
	r, err := Syntax(t.Context(), doc)
	if err != nil || r.Outcome != rule.OutcomePass {
		t.Errorf("after the stop: %+v, %v", r, err)
	}
	for _, doc := range []*facts.Document{nil, {}} {
		r, err := Syntax(t.Context(), doc)
		if err != nil || r.Outcome != rule.OutcomeUndecided {
			t.Fatalf("no document: %+v, %v", r, err)
		}
		if err := r.Complete(t.Context()); err != nil {
			t.Error(err)
		}
	}
}

// A finding without a message is invalid, and findings with one code are merged,
// so every diagnostic of the reader needs a message and one outcome for its code.
func TestSyntaxReaderCodes(t *testing.T) {
	outcomes := map[string]rule.Outcome{}
	for _, problems := range []map[string]syntaxProblem{structureProblems, contentProblems} {
		for diagnostic, p := range problems {
			if p.code == "" {
				continue
			}
			if syntaxMessages[p.code] == "" {
				t.Errorf("%s: no message for %s", diagnostic, p.code)
			}
			if known, ok := outcomes[p.code]; ok && known != p.outcome {
				t.Errorf("%s: %s is %s and %s", diagnostic, p.code, known, p.outcome)
			}
			outcomes[p.code] = p.outcome
		}
	}
}
