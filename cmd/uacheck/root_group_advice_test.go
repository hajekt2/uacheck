package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// rootGroupPDF builds a PDF/UA-1 compliant document with one heading, one link
// annotation (object 8), and caller-supplied structure elements starting at object 9.
// mcidHolders maps MCID 0..n-1 to the element object holding each marked-content sequence.
// linkHolder is the element object holding the Link OBJR (StructParent 1).
func rootGroupPDF(content string, mcidHolders []int, linkHolder int, elements ...string) []byte {
	const linkAnnot = "<< /Type /Annot /Subtype /Link /Rect [20 140 120 160] /F 4 /Contents (Reference link) /StructParent 1 /A << /S /URI /URI (https://example.test/) >> >>"
	return rootGroupPDFWithAnnot(content, linkAnnot, mcidHolders, linkHolder, elements...)
}

func rootGroupPDFWithAnnot(content, annotDict string, mcidHolders []int, annotHolder int, elements ...string) []byte {
	var mcidRefs []string
	for _, obj := range mcidHolders {
		mcidRefs = append(mcidRefs, fmt.Sprintf("%d 0 R", obj))
	}
	refs := strings.NewReplacer(
		"{link}", "<< /Type /OBJR /Pg 4 0 R /Obj 8 0 R >>",
		"{annot}", "<< /Type /OBJR /Pg 4 0 R /Obj 8 0 R >>",
		"{m0}", "<< /Type /MCR /Pg 4 0 R /MCID 0 >>",
		"{m1}", "<< /Type /MCR /Pg 4 0 R /MCID 1 >>",
		"{m2}", "<< /Type /MCR /Pg 4 0 R /MCID 2 >>",
		"{m3}", "<< /Type /MCR /Pg 4 0 R /MCID 3 >>",
		"{m4}", "<< /Type /MCR /Pg 4 0 R /MCID 4 >>",
		"{m5}", "<< /Type /MCR /Pg 4 0 R /MCID 5 >>",
	)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Lang (en-US) /Metadata 7 0 R /ViewerPreferences << /DisplayDocTitle true >> >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /StructTreeRoot /K [] /ParentTree << /Nums [0 [%s] 1 %d 0 R] >> /ParentTreeNextKey 2 >>", strings.Join(mcidRefs, " "), annotHolder),
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /Font << /F 6 0 R >> >> /Annots [8 0 R] /Tabs /S /StructParents 0 >>",
		pdftest.Stream("", content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
		annotDict,
	}
	var top []string
	for i, e := range elements {
		if strings.Contains(e, "/P 3 0 R ") {
			top = append(top, fmt.Sprintf("%d 0 R", 9+i))
		}
		objects = append(objects, refs.Replace(e))
	}
	objects[2] = strings.Replace(objects[2], "/K []", "/K ["+strings.Join(top, " ")+"]", 1)
	return pdftest.Serialize(objects)
}

// Each of document-structure-root, part-element-placement and private-element-placement
// leaves the default conformance verdict and exit code unchanged while alone deciding
// the -fail-on quality exit code, and clears after its recommended repair while
// preserving real Link associations and intact Private structure.
func TestRootGroupAdviceIsolatedQualityExitAndRepairs(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()

	// Invisible text (3 Tr) satisfies font embedding while remaining decodable.
	docSectContent := "/H1 << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 170 Td (Overview) Tj ET EMC\n" +
		"/Link << /MCID 1 >> BDC BT /F 12 Tf 3 Tr 20 145 Td (Section link) Tj ET EMC\n"
	warContent := "/H1 << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 170 Td (Overview) Tj ET EMC\n" +
		"/WP << /MCID 1 >> BDC BT /F 12 Tf 3 Tr 20 145 Td <28> Tj ET EMC\n" +
		"/WT << /MCID 2 >> BDC BT /F 12 Tf 3 Tr 30 145 Td (note) Tj ET EMC\n" +
		"/WP << /MCID 3 >> BDC BT /F 12 Tf 3 Tr 60 145 Td <29> Tj ET EMC\n" +
		"/P << /MCID 4 >> BDC BT /F 12 Tf 3 Tr 20 120 Td (Secret app data) Tj ET EMC\n"

	cases := []struct {
		name         string
		ruleID       string
		outcome      rule.Outcome
		code         string
		broken       []byte
		repaired     []byte
		privText     bool     // assert Location.Text == "" on the broken finding
		extraAllowed []string // optional additional quality rules allowed in broken fixture only
	}{
		{
			name:    "document-in-sect",
			ruleID:  "document-structure-root",
			outcome: rule.OutcomeWarn,
			code:    "document-not-root",
			// 9:Document, 10:H1(m0), 11:Sect, 12:Document, 13:P, 14:Link(m1+link)
			broken: rootGroupPDF(docSectContent, []int{10, 14}, 14,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("Sect", "9 0 R", "", "12 0 R"),
				element("Document", "11 0 R", "", "13 0 R"),
				element("P", "12 0 R", "", "14 0 R"),
				element("Link", "13 0 R", "", "{m1} {link}"),
			),
			// Repaired: replace nested Document with Div (never Part under Sect).
			repaired: rootGroupPDF(docSectContent, []int{10, 14}, 14,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("Sect", "9 0 R", "", "12 0 R"),
				element("Div", "11 0 R", "", "13 0 R"),
				element("P", "12 0 R", "", "14 0 R"),
				element("Link", "13 0 R", "", "{m1} {link}"),
			),
		},
		{
			name:    "part-in-sect-isolated",
			ruleID:  "part-element-placement",
			outcome: rule.OutcomeWarn,
			code:    "part-not-in-document",
			// 9:Document, 10:H1(m0), 11:Sect, 12:Part, 13:P, 14:Link(m1+link)
			broken: rootGroupPDF(docSectContent, []int{10, 14}, 14,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("Sect", "9 0 R", "", "12 0 R"),
				element("Part", "11 0 R", "", "13 0 R"),
				element("P", "12 0 R", "", "14 0 R"),
				element("Link", "13 0 R", "", "{m1} {link}"),
			),
			// Repaired: replace Part with Div under Sect.
			repaired: rootGroupPDF(docSectContent, []int{10, 14}, 14,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("Sect", "9 0 R", "", "12 0 R"),
				element("Div", "11 0 R", "", "13 0 R"),
				element("P", "12 0 R", "", "14 0 R"),
				element("Link", "13 0 R", "", "{m1} {link}"),
			),
		},
		{
			name:         "part-in-inline-link",
			ruleID:       "part-element-placement",
			outcome:      rule.OutcomeWarn,
			code:         "part-not-in-document",
			extraAllowed: []string{"marked-content-sits-legal-position"},
			// 9:Document, 10:H1(m0), 11:P, 12:Link(13+link), 13:Part(m1)
			broken: rootGroupPDF(docSectContent, []int{10, 13}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Link", "11 0 R", "", "13 0 R {link}"),
				element("Part", "12 0 R", "", "{m1}"),
			),
			// Repaired: replace Part with Span in place inside Link, keeping text + OBJR together.
			repaired: rootGroupPDF(docSectContent, []int{10, 13}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Link", "11 0 R", "", "13 0 R {link}"),
				element("Span", "12 0 R", "", "{m1}"),
			),
		},
		{
			name:    "document-with-inner-p-in-link",
			ruleID:  "document-structure-root",
			outcome: rule.OutcomeWarn,
			code:    "document-not-root",
			// 9:Document, 10:H1(m0), 11:P, 12:Link(13+link), 13:Document(14), 14:P(m1)
			broken: rootGroupPDF(docSectContent, []int{10, 14}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Link", "11 0 R", "", "13 0 R {link}"),
				element("Document", "12 0 R", "", "14 0 R"),
				element("P", "13 0 R", "", "{m1}"),
			),
			// Repaired: unwrap both Document and redundant inner P so text + OBJR stay in Link.
			repaired: rootGroupPDF(docSectContent, []int{10, 12}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Link", "11 0 R", "", "{m1} {link}"),
			),
		},
		{
			name:    "part-with-inner-p-in-link",
			ruleID:  "part-element-placement",
			outcome: rule.OutcomeWarn,
			code:    "part-not-in-document",
			// 9:Document, 10:H1(m0), 11:P, 12:Link(13+link), 13:Part(14), 14:P(m1)
			broken: rootGroupPDF(docSectContent, []int{10, 14}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Link", "11 0 R", "", "13 0 R {link}"),
				element("Part", "12 0 R", "", "14 0 R"),
				element("P", "13 0 R", "", "{m1}"),
			),
			// Repaired: replace with Span around inline text only (unwrap redundant inner P).
			repaired: rootGroupPDF(docSectContent, []int{10, 13}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Link", "11 0 R", "", "13 0 R {link}"),
				element("Span", "12 0 R", "", "{m1}"),
			),
		},
		{
			name:     "private-in-warichu-inside-link",
			ruleID:   "private-element-placement",
			outcome:  rule.OutcomeFail,
			code:     "parent-not-suitable",
			privText: true,
			// 9:Document, 10:H1(m0), 11:P, 12:Link(13+link), 13:Warichu(14,15,16,17), 14:WP(m1), 15:WT(m2), 16:WP(m3), 17:Private(18), 18:P(m4)
			broken: rootGroupPDF(warContent, []int{10, 14, 15, 16, 18}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Link", "11 0 R", "", "13 0 R {link}"),
				element("Warichu", "12 0 R", "", "14 0 R 15 0 R 16 0 R 17 0 R"),
				element("WP", "13 0 R", "", "{m1}"),
				element("WT", "13 0 R", "", "{m2}"),
				element("WP", "13 0 R", "", "{m3}"),
				element("Private", "13 0 R", "/ID (app-1)", "18 0 R"),
				element("P", "17 0 R", "", "{m4}"),
			),
			// Repaired: move intact Private beside Warichu inside enclosing Link.
			repaired: rootGroupPDF(warContent, []int{10, 14, 15, 16, 18}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Link", "11 0 R", "", "13 0 R 17 0 R {link}"),
				element("Warichu", "12 0 R", "", "14 0 R 15 0 R 16 0 R"),
				element("WP", "13 0 R", "", "{m1}"),
				element("WT", "13 0 R", "", "{m2}"),
				element("WP", "13 0 R", "", "{m3}"),
				element("Private", "12 0 R", "/ID (app-1)", "18 0 R"),
				element("P", "17 0 R", "", "{m4}"),
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			badPath := writePDF(t, dir, tc.name+"-broken.pdf", tc.broken)
			goodPath := writePDF(t, dir, tc.name+"-repaired.pdf", tc.repaired)

			// Default check: verdict stays no_failures_found and exit is ExitOK; ONLY our rule has a finding.
			status, out, _ := check("-rules", "-format", "json", badPath)
			rep := decodeReport(t, out)
			if status != ExitOK || rep.Verdict != rule.VerdictNoFailuresFound {
				t.Fatalf("broken default: exit %d, verdict %s\n%s", status, rep.Verdict, out)
			}
			var own []rule.Finding
			for _, f := range rep.Findings {
				if f.RuleID == tc.ruleID {
					own = append(own, f)
				} else if !slices.Contains(tc.extraAllowed, f.RuleID) {
					t.Fatalf("unexpected extra finding: %+v", f)
				}
			}
			if len(own) != 1 || own[0].Outcome != tc.outcome || own[0].Code != tc.code {
				t.Fatalf("broken findings: want 1 finding for %s (%s %s), got %+v", tc.ruleID, tc.outcome, tc.code, rep.Findings)
			}
			f := own[0]
			if tc.privText && (f.Location.Text != "" || f.Location.ElementID != "app-1") {
				t.Errorf("Private finding leaked text or lost ElementID: %+v", f.Location)
			}
			// Isolated -fail-on quality exit code is ExitFindings.
			if qStatus, _, _ := check("-fail-on", "quality", badPath); qStatus != ExitFindings {
				t.Errorf("broken -fail-on quality: exit %d, want %d", qStatus, ExitFindings)
			}

			// Text check, show, and explain all display the rule and safe guidance.
			_, textOut, _ := check(badPath)
			if !strings.Contains(textOut, "["+tc.ruleID+"]") {
				t.Errorf("text check missing [%s]: %s", tc.ruleID, textOut)
			}
			_, shownOut, _ := show(badPath, f.ID, "-format", "json")
			shown := decodeShown(t, shownOut)
			if shown.Finding == nil || shown.Guidance == nil || shown.Finding.ID != f.ID || shown.Finding.Message != f.Message {
				t.Fatalf("show %s: %s", f.ID, shownOut)
			}
			var explained, log bytes.Buffer
			if code := runExplain([]string{tc.ruleID}, &explained, &log); code != ExitOK {
				t.Fatalf("explain %s: exit %d %s", tc.ruleID, code, log.String())
			}
			explainText := explained.String()
			for _, bad := range []string{"may only contain", "remove it"} {
				if strings.Contains(explainText, bad) || strings.Contains(f.Message, bad) {
					t.Errorf("%s contains forbidden phrase %q", tc.ruleID, bad)
				}
			}
			if tc.ruleID == "part-element-placement" && (!strings.Contains(explainText, "fragment") || !strings.Contains(explainText, "complete document")) {
				t.Errorf("explain %s missing fragment caveat:\n%s", tc.ruleID, explainText)
			}
			if tc.ruleID == "document-structure-root" || tc.ruleID == "part-element-placement" {
				if !strings.Contains(explainText, "no bare text") || !strings.Contains(explainText, "Link inside Reference") {
					t.Errorf("explain %s missing TOCI bare-content/Link-under-Reference caveat:\n%s", tc.ruleID, explainText)
				}
				if !strings.Contains(explainText, "except Warichu") || !strings.Contains(explainText, "WP, WT and WP") ||
					!strings.Contains(explainText, "never place Span, Link or Annot directly under Warichu") ||
					!strings.Contains(explainText, "Link or Annot inside") ||
					!strings.Contains(explainText, "inside WT") {
					t.Errorf("explain %s missing Warichu inner/enclosing Link/Annot caveat:\n%s", tc.ruleID, explainText)
				}
				if !strings.Contains(explainText, "redundant inner P") || !strings.Contains(explainText, "not around P") || !strings.Contains(explainText, "separate paragraphs") {
					t.Errorf("explain %s missing inline redundant-P/separate-paragraphs caveat:\n%s", tc.ruleID, explainText)
				}
			}
			if tc.ruleID == "document-structure-root" && (!strings.Contains(explainText, "only when that leaves one top-level root child") || !strings.Contains(explainText, "combine all contents and siblings in reading order into one top-level Document")) {
				t.Errorf("explain %s missing single-root NonStruct caveat:\n%s", tc.ruleID, explainText)
			}
			if tc.ruleID == "private-element-placement" && (!strings.Contains(explainText, "intact") || !strings.Contains(explainText, "without deleting")) {
				t.Errorf("explain %s missing intact Private guidance:\n%s", tc.ruleID, explainText)
			}

			// Repaired: zero findings across all 151 rules, ExitOK for both default and -fail-on quality.
			goodStatus, goodOut, _ := check("-rules", "-format", "json", goodPath)
			goodRep := decodeReport(t, goodOut)
			if goodStatus != ExitOK || goodRep.Verdict != rule.VerdictNoFailuresFound || len(goodRep.Findings) != 0 {
				t.Fatalf("repaired default: exit %d, verdict %s, findings %+v", goodStatus, goodRep.Verdict, goodRep.Findings)
			}
			if qStatus, _, _ := check("-fail-on", "quality", goodPath); qStatus != ExitOK {
				t.Errorf("repaired -fail-on quality: exit %d, want %d", qStatus, ExitOK)
			}
			// Verify link, content, and (for Warichu) Warichu conformance rules passed.
			byRule := map[string]rule.Outcome{}
			for _, r := range goodRep.Rules {
				byRule[r.RuleID] = r.Outcome
			}
			for _, mustPass := range []string{"content-tagged-or-artifact", "link-annotation-tagged-link"} {
				if byRule[mustPass] != rule.OutcomePass {
					t.Errorf("repaired %s = %s, want pass", mustPass, byRule[mustPass])
				}
			}
			if tc.privText {
				for _, mustPass := range []string{"warichu-element-placement", "wt-element-placement", "wp-element-placement", "private-element-placement"} {
					if byRule[mustPass] != rule.OutcomePass {
						t.Errorf("repaired %s = %s, want pass", mustPass, byRule[mustPass])
					}
				}
				// Verify repaired file preserved Private intact and decoded all three Warichu parts.
				doc, err := facts.Open(t.Context(), tc.repaired)
				if err != nil {
					t.Fatal(err)
				}
				tree, err := doc.Tree(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				var gotParts []string
				sawPrivate := false
				for _, e := range tree.Elements {
					if e.Type == "Private" && e.ID.Value == "app-1" && len(e.Children) == 1 && e.Children[0].Hidden() {
						sawPrivate = true
					}
					if e.Type == "WP" || e.Type == "WT" {
						loc, _, err := e.Content[0].Locate(t.Context())
						if err != nil {
							t.Fatal(err)
						}
						gotParts = append(gotParts, e.Type+":"+loc.Text)
					}
				}
				if !sawPrivate || !slices.Equal(gotParts, []string{"WP:(", "WT:note", "WP:)"}) {
					t.Errorf("repaired Private=%v, Warichu parts=%v", sawPrivate, gotParts)
				}
			}
		})
	}
}

// Repairing one misplaced Document or Part keeps the finding ID of another one stable.
func TestRootGroupFindingIDsStayStableAcrossRepairs(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	content := "/H1 << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 170 Td (Heading) Tj ET EMC\n" +
		"/P << /MCID 1 >> BDC BT /F 12 Tf 3 Tr 20 145 Td (Alpha) Tj ET EMC\n" +
		"/P << /MCID 2 >> BDC BT /F 12 Tf 3 Tr 20 120 Td (Beta) Tj ET EMC\n"

	// Two nested Document elements inside Sect, with distinct text ("Alpha" and "Beta").
	twoBroken := rootGroupPDF(content, []int{10, 12, 13}, 14,
		element("Document", "3 0 R", "", "10 0 R 11 0 R 14 0 R"),
		element("H1", "9 0 R", "", "{m0}"),
		element("Sect", "9 0 R", "", "12 0 R 13 0 R"),
		element("Document", "11 0 R", "", "{m1}"),
		element("Document", "11 0 R", "", "{m2}"),
		element("Link", "9 0 R", ownBlock, "{link}"),
	)
	// Repair the first one (Document -> Div); the second ("Beta") stays nested.
	oneRepaired := rootGroupPDF(content, []int{10, 12, 13}, 14,
		element("Document", "3 0 R", "", "10 0 R 11 0 R 14 0 R"),
		element("H1", "9 0 R", "", "{m0}"),
		element("Sect", "9 0 R", "", "12 0 R 13 0 R"),
		element("Div", "11 0 R", "", "{m1}"),
		element("Document", "11 0 R", "", "{m2}"),
		element("Link", "9 0 R", ownBlock, "{link}"),
	)

	getIDs := func(name string, raw []byte) map[string]string {
		t.Helper()
		p := writePDF(t, dir, name, raw)
		_, out, _ := check("-format", "json", p)
		ids := map[string]string{}
		for _, f := range decodeReport(t, out).Findings {
			if f.RuleID == "document-structure-root" {
				if f.IDMayMove {
					t.Errorf("%s: ID of %s marked MayMove", name, f.Location.Text)
				}
				ids[f.Location.Text] = f.ID
			}
		}
		return ids
	}

	before := getIDs("two.pdf", twoBroken)
	if len(before) != 2 || before["Alpha"] == "" || before["Beta"] == "" || before["Alpha"] == before["Beta"] {
		t.Fatalf("before IDs: %v", before)
	}
	after := getIDs("one.pdf", oneRepaired)
	if len(after) != 1 || after["Beta"] != before["Beta"] {
		t.Fatalf("after IDs: %v (want Beta=%q)", after, before["Beta"])
	}
}

// Document and Part inside Warichu wrapping an inner Annot (with real Text annotation,
// ParentTree, and OBJR): direct Warichu > Annot stays undecided, while whole Annot > Warichu
// and partial WT > Annot clear both placement advice and conformance rules and preserve text/OBJR.
func TestRootGroupWarichuInnerAnnotCLI(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	const textAnnot = "<< /Type /Annot /Subtype /Text /Rect [20 140 40 160] /F 4 /Contents (Margin note) /StructParent 1 >>"

	wholeContent := "/H1 << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 170 Td (Overview) Tj ET EMC\n" +
		"/WP << /MCID 1 >> BDC BT /F 12 Tf 3 Tr 20 145 Td <28> Tj ET EMC\n" +
		"/WT << /MCID 2 >> BDC BT /F 12 Tf 3 Tr 30 145 Td (note) Tj ET EMC\n" +
		"/WP << /MCID 3 >> BDC BT /F 12 Tf 3 Tr 60 145 Td <29> Tj ET EMC\n"
	partialContent := "/H1 << /MCID 0 >> BDC BT /F 12 Tf 3 Tr 20 170 Td (Overview) Tj ET EMC\n" +
		"/WP << /MCID 1 >> BDC BT /F 12 Tf 3 Tr 20 145 Td <28> Tj ET EMC\n" +
		"/WT << /MCID 2 >> BDC BT /F 12 Tf 3 Tr 28 145 Td (see ) Tj ET EMC\n" +
		"/Annot << /MCID 3 >> BDC BT /F 12 Tf 3 Tr 50 145 Td (ref) Tj ET EMC\n" +
		"/WT << /MCID 4 >> BDC BT /F 12 Tf 3 Tr 70 145 Td ( here) Tj ET EMC\n" +
		"/WP << /MCID 5 >> BDC BT /F 12 Tf 3 Tr 100 145 Td <29> Tj ET EMC\n"

	for _, tc := range []struct {
		role   string
		ruleID string
		code   string
	}{
		{"Document", "document-structure-root", "document-not-root"},
		{"Part", "part-element-placement", "part-not-in-document"},
	} {
		t.Run(tc.role, func(t *testing.T) {
			// Broken: Warichu -> Document/Part -> Annot(m1, m2, m3, OBJR)
			broken := rootGroupPDFWithAnnot(wholeContent, textAnnot, []int{10, 14, 14, 14}, 14,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Warichu", "11 0 R", "", "13 0 R"),
				element(tc.role, "12 0 R", "", "14 0 R"),
				element("Annot", "13 0 R", "", "{m1} {m2} {m3} {annot}"),
			)
			// Direct Annot under Warichu negative: stays undecided (ExitIncomplete).
			directBad := rootGroupPDFWithAnnot(wholeContent, textAnnot, []int{10, 13, 13, 13}, 13,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Warichu", "11 0 R", "", "13 0 R"),
				element("Annot", "12 0 R", "", "{m1} {m2} {m3} {annot}"),
			)
			// Whole repaired: Annot -> Warichu(WP, WT, WP) + OBJR.
			wholeRepaired := rootGroupPDFWithAnnot(wholeContent, textAnnot, []int{10, 14, 15, 16}, 12,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Annot", "11 0 R", "", "13 0 R {annot}"),
				element("Warichu", "12 0 R", "", "14 0 R 15 0 R 16 0 R"),
				element("WP", "13 0 R", "", "{m1}"),
				element("WT", "13 0 R", "", "{m2}"),
				element("WP", "13 0 R", "", "{m3}"),
			)
			// Partial repaired: Warichu -> [WP, WT(m2, Annot(m3 + OBJR), m4), WP].
			partialRepaired := rootGroupPDFWithAnnot(partialContent, textAnnot, []int{10, 13, 14, 16, 14, 15}, 16,
				element("Document", "3 0 R", "", "10 0 R 11 0 R"),
				element("H1", "9 0 R", "", "{m0}"),
				element("P", "9 0 R", "", "12 0 R"),
				element("Warichu", "11 0 R", "", "13 0 R 14 0 R 15 0 R"),
				element("WP", "12 0 R", "", "{m1}"),
				element("WT", "12 0 R", "", "{m2} 16 0 R {m4}"),
				element("WP", "12 0 R", "", "{m5}"),
				element("Annot", "14 0 R", "", "{m3} {annot}"),
			)

			badPath := writePDF(t, dir, tc.role+"-war-annot-broken.pdf", broken)
			dirPath := writePDF(t, dir, tc.role+"-war-annot-direct.pdf", directBad)
			wholePath := writePDF(t, dir, tc.role+"-war-annot-whole.pdf", wholeRepaired)
			partPath := writePDF(t, dir, tc.role+"-war-annot-partial.pdf", partialRepaired)

			st, out, _ := check("-rules", "-format", "json", badPath)
			rep := decodeReport(t, out)
			if st != ExitIncomplete || rep.Verdict != rule.VerdictIncomplete {
				t.Fatalf("broken: exit=%d verdict=%s", st, rep.Verdict)
			}
			var foundMsg string
			for _, f := range rep.Findings {
				if f.RuleID == tc.ruleID && f.Code == tc.code {
					foundMsg = f.Message
				}
			}
			if !strings.Contains(foundMsg, "never place Span, Link or Annot directly under Warichu") {
				t.Errorf("broken %s finding missing Annot guidance: %q", tc.ruleID, foundMsg)
			}
			if qSt, _, _ := check("-fail-on", "quality", badPath); qSt != ExitFindings {
				t.Errorf("broken -fail-on quality: exit=%d, want %d", qSt, ExitFindings)
			}

			// Direct Warichu > Annot stays incomplete/undecided.
			dSt, dOut, _ := check("-rules", "-format", "json", dirPath)
			if dSt != ExitIncomplete || decodeReport(t, dOut).Verdict != rule.VerdictIncomplete {
				t.Errorf("direct Warichu > Annot should stay incomplete, got exit=%d", dSt)
			}

			// Both whole and partial repairs pass annotation-tagged-annot and warichu-element-placement,
			// exit 0 in both default and -fail-on quality modes, and preserve decoded text and OBJR 8.
			for _, good := range []struct {
				name, path, wantText string
				raw                  []byte
			}{
				{"whole", wholePath, "(note)", wholeRepaired},
				{"partial", partPath, "ref", partialRepaired},
			} {
				gSt, gOut, _ := check("-rules", "-format", "json", good.path)
				gRep := decodeReport(t, gOut)
				if gSt != ExitOK || gRep.Verdict != rule.VerdictNoFailuresFound || len(gRep.Findings) != 0 {
					t.Fatalf("%s repaired: exit=%d verdict=%s findings=%+v", good.name, gSt, gRep.Verdict, gRep.Findings)
				}
				if qSt, _, _ := check("-fail-on", "quality", good.path); qSt != ExitOK {
					t.Errorf("%s repaired -fail-on quality: exit=%d, want %d", good.name, qSt, ExitOK)
				}
				byRule := map[string]rule.Outcome{}
				for _, r := range gRep.Rules {
					byRule[r.RuleID] = r.Outcome
				}
				for _, mustPass := range []string{"annotation-tagged-annot", "warichu-element-placement", "wt-element-placement", "wp-element-placement"} {
					if byRule[mustPass] != rule.OutcomePass {
						t.Errorf("%s repaired %s = %s, want pass", good.name, mustPass, byRule[mustPass])
					}
				}
				doc, err := facts.Open(t.Context(), good.raw)
				if err != nil {
					t.Fatal(err)
				}
				tree, err := doc.Tree(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				var gotText string
				var sawOBJR bool
				for _, e := range tree.Elements {
					if e.Type == "Annot" {
						loc, _, err := e.Locate(t.Context())
						if err != nil {
							t.Fatal(err)
						}
						gotText = loc.Text
						for _, c := range e.Content {
							if c.Kind == facts.Annotation && c.Object != nil && c.Object.Object == 8 {
								sawOBJR = true
							}
						}
					}
				}
				if gotText != good.wantText || !sawOBJR {
					t.Errorf("%s repaired Annot: text=%q (want %q), OBJR8=%v", good.name, gotText, good.wantText, sawOBJR)
				}
			}
		})
	}
}
