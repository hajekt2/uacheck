package engine

import (
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The font of a page uses an unknown name of a CMap. The rules that need the characters or
// the CMap are undecided, and only those: the font is embedded, and the content is marked.
func TestUnreadFontLeavesRulesUndecided(t *testing.T) {
	undecided := ruleAnswer{outcome: rule.OutcomeUndecided}
	expectAnswers(t, runOn(t, pdftest.KoreanText("Adobe-Korea1-2")), map[string]ruleAnswer{
		"content-tagged-or-artifact":            passes(3),
		"artifact-content-not-tagged":           passes(1),
		"figure-alternative-text":               nothingToCheck,
		"document-title-not-path":               passes(1),
		"marked-content-sits-legal-position":    nothingToCheck,
		"fonts-embedded":                        passes(1),
		"cmap-predefined-or-embedded":           fails(1),
		"cmap-references-only-predefined-cmaps": undecided,
		"composite-font-ordering-matches":       undecided,
		textUnicode:                             undecided,
		"tagged-text-not-only-whitespace":       undecided,
		"text-contrast":                         undecided,
	})
}

// A name escape spells the same key, so /#50 is the permissions key and an escaped
// /Encrypt still names the encryption dictionary.
func TestPermissionsKeyWithEscapedNames(t *testing.T) {
	fixture := string(readFile(t, "../rules/document/testdata/encrypted-permissions-key-present.pdf"))
	for _, tt := range []struct{ permissions, encrypt string }{
		{"/P -4", "/Encrypt"}, {"/#50 -4", "/Encrypt"}, {"/P -4", "/Encr#79pt"}, {"/#50 -4", "/#45ncrypt"},
	} {
		text := strings.Replace(fixture, "/P -4", tt.permissions, 1)
		text = strings.Replace(text, "/Encrypt 4 0 R", tt.encrypt+" 4 0 R", 1)
		// Object 4 is the last one, so only the offset of the table moves.
		text = strings.Replace(text, "startxref\n409\n", fmt.Sprintf("startxref\n%d\n", 409+len(tt.permissions)-len("/P -4")), 1)
		if got := runOn(t, []byte(text))["encryption-permissions-present"].Outcome; got != rule.OutcomePass {
			t.Errorf("%s %s: %s", tt.permissions, tt.encrypt, got)
		}
	}
}

// An escaped ")" in a string, followed by "<" or "%", must not hide the /P key
// after it. The /O and /U values are those of the standard security handler for an
// empty user password (ISO 32000-1, algorithms 2 to 4).
func TestPermissionsKeyAfterStrings(t *testing.T) {
	const fixtureO = "<c92422687facee686e373f10b5c7d04738053152f7e2ee30e11c69ec442576ab>"
	const fixtureU = "<57bfdc47da9899a662a3b82680dc05b36aac7581b29791d5f00e5cb4f1a99eb6>"
	const o153, u153 = "91d2beec1a041bb72925ba5972cb551cf8a58c9179e23fe7744a451351529742", "c85e1e2442c1932dc7a6067de849848e62346281f5c9197d1bfd93f15dac7e1c"
	const o199, u199 = "59849776c6c381682925feb76b518a5f3030d5b9db2ba636b0ffd53cb0e92523", "33155b3e14030dd242689c8ffcef7b429faeb68f617c0dcc2452e97c3e2980e8"
	literal := func(hexValue string) string {
		raw, err := hex.DecodeString(hexValue)
		if err != nil {
			t.Fatal(err)
		}
		return "(" + strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`, "\r", `\r`, "\n", `\n`).Replace(string(raw)) + ")"
	}
	for name, dict := range map[string]string{
		"angle bracket":  "/Extra (a\\) < b) /P -4 /Q <00> /Length 40 /O " + fixtureO + " /U " + fixtureU,
		"percent":        "/Extra (x\\) %) /P -4\n/Length 40 /O " + fixtureO + " /U " + fixtureU,
		"first literal":  "/Length 40 /O " + literal(o153) + " /P -4 /U <" + u153 + ">\n",
		"second literal": "/Length 40 /O " + literal(o199) + " /P -4 /U <" + u199 + ">\n",
		"hexadecimal":    "/Length 40 /O <" + o153 + "> /P -4 /U <" + u153 + ">\n",
	} {
		var pdf, xref strings.Builder
		pdf.WriteString("%PDF-1.4\n")
		for i, body := range []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << >> >>",
			"<< /Filter /Standard /V 1 /R 2 " + dict + " >>",
		} {
			fmt.Fprintf(&xref, "%010d 00000 n \n", pdf.Len())
			fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, body)
		}
		start := pdf.Len()
		fmt.Fprintf(&pdf, "xref\n0 5\n0000000000 65535 f \n%strailer\n<< /Size 5 /Root 1 0 R /Encrypt 4 0 R /ID [<73796e74686574696331><73796e74686574696331>] >>\nstartxref\n%d\n%%%%EOF\n", xref.String(), start)
		if got := runOn(t, []byte(pdf.String()))["encryption-permissions-present"].Outcome; got != rule.OutcomePass {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// References to object 0 (0 0 R) in repaired files must never be written into
// Location.Object and trigger engine rule-result-invalid errors.
func TestStructureIntegrityZeroObjectRefNeverErrors(t *testing.T) {
	// Prepend a comment after the PDF header without adjusting xref offsets so
	// pdf.Read repairs the file and treats 0 0 R as missing (not proven null).
	corruptXref := func(objects []string) []byte {
		data := pdftest.Serialize(objects)
		return []byte(strings.Replace(string(data), "\n", "\n% shifted\n", 1))
	}
	cases := []struct {
		name    string
		objects []string
		rules   []string
	}{
		{
			name: "struct-tree-root-0-0-R",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 0 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			},
			rules: []string{"parent-tree-matches-pages", "structure-elements-know-their-parent", "structure-elements-well-formed"},
		},
		{
			name: "parent-tree-0-0-R",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
				"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree 0 0 R >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
			},
			rules: []string{"parent-tree-matches-pages"},
		},
		{
			name: "parent-tree-kid-0-0-R",
			objects: []string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /StructParents 0 >>",
				"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Kids [0 0 R] >> >>",
				"<< /Type /StructElem /S /P /P 4 0 R /Pg 3 0 R /K [0] >>",
			},
			rules: []string{"parent-tree-matches-pages"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			results := runOn(t, corruptXref(tc.objects))
			for _, id := range tc.rules {
				got := results[id]
				if got.Outcome != rule.OutcomeUndecided {
					t.Fatalf("%s: got outcome %s (findings=%+v), want undecided (never error/rule-result-invalid)", id, got.Outcome, got.Findings)
				}
				for _, f := range got.Findings {
					if f.Location.Object == "0 0 R" {
						t.Fatalf("%s: finding leaked invalid Location.Object %q", id, f.Location.Object)
					}
				}
			}
		})
	}
}

// Simultaneous undecided reasons on an OBJR's /Pg and its StructParent or
// ParentTree entry must use distinct finding codes so engine validation never
// rejects the rule with rule-result-invalid (duplicate finding ID).
func TestStructureIntegrityOBJRUndecidedCodesNeverCollide(t *testing.T) {
	corruptXref := func(objects []string) []byte {
		data := pdftest.Serialize(objects)
		return []byte(strings.Replace(string(data), "\n", "\n% shifted\n", 1))
	}
	cases := []struct {
		name string
		data []byte
	}{
		{
			name: "objr-dup-pg-and-dup-struct-parent",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
				"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
				"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R /Pg 3 0 R /Pg 3 0 R >>] >>",
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 /StructParent 0 >>",
			}),
		},
		{
			name: "owner-dup-pg-and-dup-struct-parent",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
				"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
				"<< /Type /StructElem /S /Link /P 4 0 R /Pg 3 0 R /Pg 3 0 R /K [<< /Type /OBJR /Obj 6 0 R >>] >>",
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 /StructParent 0 >>",
			}),
		},
		{
			name: "objr-pg-unlisted-dup-type-and-dup-struct-parent",
			data: pdftest.Serialize([]string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
				"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 5 0 R] >> >>",
				"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R /Pg 7 0 R >>] >>",
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 /StructParent 0 >>",
				"<< /Type /Page /Type /Page >>",
			}),
		},
		{
			name: "repaired-pg-0-0-R-and-nums-0-0-R",
			data: corruptXref([]string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
				"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 0 0 R] >> >>",
				"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R /Pg 0 0 R >>] >>",
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
			}),
		},
		{
			name: "repaired-pg-99-0-R-and-nums-98-0-R",
			data: corruptXref([]string{
				"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [6 0 R] >>",
				"<< /Type /StructTreeRoot /K [5 0 R] /ParentTree << /Nums [0 98 0 R] >> >>",
				"<< /Type /StructElem /S /Link /P 4 0 R /K [<< /Type /OBJR /Obj 6 0 R /Pg 99 0 R >>] >>",
				"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
			}),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			results := runOn(t, tc.data)
			got := results["parent-tree-matches-pages"]
			if got.Outcome != rule.OutcomeUndecided {
				t.Fatalf("parent-tree-matches-pages: got outcome %s (findings=%+v), want undecided (never error/rule-result-invalid)", got.Outcome, got.Findings)
			}
			ids := map[string]bool{}
			for _, f := range got.Findings {
				if ids[f.ID] {
					t.Fatalf("duplicate finding ID %q in %+v", f.ID, got.Findings)
				}
				ids[f.ID] = true
			}
		})
	}
}
