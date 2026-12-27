package lists

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestLabelIsLabel(t *testing.T) {
	const line = "This is a whole line of a paragraph that goes on from the page before"
	for _, tt := range []struct{ name, label, body, entries, want string }{
		{"number", "1.", line, "", "pass"},
		{"bullet", "-", "Milk", "", "pass"},
		{"term", "Editor in chief and publisher:", "Somebody", "", "pass"},
		{"term with a number", "Clause", "12", "", "pass"},
		{"line of text", line, "and ends here.", "", "warn label-holds-text"},
		{"line of text without a body", line, "", "", "warn label-holds-text"},
		{"exchanged", "Milk", "1.", "", "warn label-and-body-exchanged"},
		{"exchanged, Roman number", "Milk and eggs", "(iii)", "", "warn label-and-body-exchanged"},
		{"word with a point", "Milk", "Mild.", "", "pass"},
		{"replaced", line, "text", "/ActualText (1.)", "not_applicable"},
		{"no text", "", "text", "", "not_applicable"},
	} {
		escape := strings.NewReplacer("(", `\(`, ")", `\)`).Replace
		content := fmt.Sprintf("/Lbl << /MCID 0 >> BDC BT /F 10 Tf 20 300 Td (%s) Tj ET EMC /P << /MCID 1 >> BDC BT /F 10 Tf 20 280 Td (%s) Tj ET EMC", escape(tt.label), escape(tt.body))
		item := pdftest.Element{Role: "LI", Kids: []pdftest.Element{{Role: "Lbl", Entries: tt.entries, Content: []int{0}}}}
		if tt.body != "" {
			item.Kids = append(item.Kids, pdftest.Element{Role: "LBody", Content: []int{1}})
		}
		doc, err := facts.Open(t.Context(), pdftest.Document([]pdftest.Page{{Resources: "/Font << /F 8 0 R >>", Content: content}},
			[]pdftest.Element{{Role: "L", Kids: []pdftest.Element{item}}}, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"))
		if err != nil {
			t.Fatal(err)
		}
		res, err := LabelIsLabel(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		got := string(res.Outcome)
		for _, f := range res.Findings {
			got += " " + f.Code
		}
		if got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestLabelInADamagedTree(t *testing.T) {
	check(t, LabelIsLabel, []sample{
		{"no list", "<< /S /P >>", "not_applicable"},
		{"item that cannot be read", "<< /S /L /K << /S /LI /K 13 0 R >> >>", "not_applicable"},
	})
}

// Reading a label stops after its first characters, so long ones cost no more.
func TestLabelWithManyReferences(t *testing.T) {
	item := pdftest.Element{Role: "LI", Kids: []pdftest.Element{{Role: "Lbl", Content: make([]int, 20_000)}}}
	doc, err := facts.Open(t.Context(), pdftest.Document([]pdftest.Page{{Resources: "/Font << /F 8 0 R >>", Content: "/P << /MCID 0 >> BDC BT /F 10 Tf (Word) Tj ET EMC"}},
		[]pdftest.Element{{Role: "L", Kids: []pdftest.Element{item}}}, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := LabelIsLabel(t.Context(), doc); err != nil || time.Since(start) > 5*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
}
