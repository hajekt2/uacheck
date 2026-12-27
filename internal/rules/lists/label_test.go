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
	const line = "Section 1.2 Payment terms for goods and services provided outside Norway"
	const holds, exchanged = "warn label-holds-text", "warn label-and-body-exchanged"
	type item struct{ label, body string }
	for _, tt := range []struct {
		name  string
		items []item // "" has no element, and "_" is an element without text
		want  string
	}{
		{"numbers", []item{{"1.", line}, {"2.", "Milk"}}, "pass"},
		{"bullet", []item{{"-", "Milk"}}, "pass"},
		{"text and an empty body", []item{{"Milk and eggs", "_"}}, holds},
				{"exchanged with a bullet", []item{{"Milk", "\225"}}, exchanged},
		{"exchanged beside the item before", []item{{"1.", "Milk"}, {"Eggs", "2."}}, exchanged},
		{"exchanged beside the item after", []item{{"Milk", "1."}, {"2.", "Eggs"}}, exchanged},
		{"exchanged Roman number", []item{{"(iii)", "Milk"}, {"Eggs", "(iv)"}}, exchanged},
		{"exchanged letter", []item{{"b)", "Milk"}, {"Eggs", "c)"}}, exchanged},
		{"exchanged dash", []item{{"-", "Milk"}, {"Eggs", "-"}}, exchanged},

		// Silent on purpose.
		{"long term", []item{{line, "Invoices are payable in thirty days."}, {"International Convention on the Rights of Persons with Disabilities", "A treaty."}}, "pass"},
		{"price", []item{{"Price", "$10."}}, "pass"},
		{"answers", []item{{"Correct answer", "A."}, {"Wrong answer", "B."}}, "pass"},
		{"numbers as values", []item{{"Clause", "12."}, {"Result", "1.5."}}, "pass"},
		{"places in a contest", []item{{"Norway", "1."}, {"Sweden", "2."}}, "pass"},
		{"value beside a number", []item{{"1.", "Milk"}, {"Eggs", "12."}}, "pass"},
		{"value in another form", []item{{"1.", "Milk"}, {"Eggs", "(2)"}, {"iii.", "Bread"}}, "pass"},
		{"nothing", []item{{"Discount", "-"}, {"Refund", "\267"}}, "pass"},
		{"announcement", []item{{"Signature:", "_"}}, "pass"},
		{"text and no body", []item{{line, ""}}, "pass"},
		{"nothing in the label", []item{{"_", "text"}}, "not_applicable"},
		{"no label", []item{{"", "text"}}, "not_applicable"},
	} {
		escape := strings.NewReplacer("(", `\(`, ")", `\)`).Replace
		var content strings.Builder
		list := pdftest.Element{Role: "L"}
		for i, it := range tt.items {
			li := pdftest.Element{Role: "LI"}
			for j, text := range []string{it.label, it.body} {
				if text == "" {
					continue
				}
				fmt.Fprintf(&content, "/P << /MCID %d >> BDC BT /F 10 Tf %d %d Td (%s) Tj ET EMC ", 2*i+j, 20+100*j, 300-20*i, escape(strings.Trim(text, "_")))
				li.Kids = append(li.Kids, pdftest.Element{Role: []string{"Lbl", "LBody"}[j], Content: []int{2*i + j}})
			}
			list.Kids = append(list.Kids, li)
		}
		if got := labelSays(t, content.String(), list); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

// Something else in the item, or text that is read as another text, leaves nothing to compare.
func TestLabelBesideOtherContent(t *testing.T) {
	const text = "/Lbl << /MCID 0 >> BDC BT /F 10 Tf 20 300 Td (Milk) Tj ET EMC "
	label := pdftest.Element{Role: "Lbl", Content: []int{0}}
	with := func(kids ...pdftest.Element) pdftest.Element {
		return pdftest.Element{Role: "L", Kids: []pdftest.Element{{Role: "LI", Kids: kids}}}
	}
	body := pdftest.Element{Role: "LBody", Content: []int{1}}
	for _, tt := range []struct {
		name, content string
		list          pdftest.Element
		want          string
	}{
		{"drawing in the body", text + "/LBody << /MCID 1 >> BDC 100 300 50 10 re f EMC", with(label, body), "pass"},
		{"body that is not on the page", text, with(label, body), "pass"},
		{"image in the body", text + "/LBody << /MCID 1 >> BDC BI /W 1 /H 1 /CS /G /BPC 8 ID 0 EI EMC", with(label, body), "pass"},
		{"figure beside the label", text, with(label, pdftest.Element{Role: "Figure"}), "not_applicable"},
		{"replaced label", text, with(pdftest.Element{Role: "Lbl", Entries: "/ActualText (1.)", Content: []int{0}}), "not_applicable"},
		{"replaced body", text, with(label, pdftest.Element{Role: "LBody", Entries: "/ActualText (White)"}), "not_applicable"},
	} {
		if got := labelSays(t, tt.content, tt.list); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

func labelSays(t *testing.T, content string, list pdftest.Element) string {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Document([]pdftest.Page{{Resources: "/Font << /F 8 0 R >>", Content: content}},
		[]pdftest.Element{list}, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"))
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
	return got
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
