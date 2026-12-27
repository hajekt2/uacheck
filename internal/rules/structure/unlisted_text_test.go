package structure_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/structure"
)

// markedPDF is like pdftest.Tagged, but its pages have StructParents. Object 8 is the form Fm.
func markedPDF(root string, contents []string, objects ...string) []byte {
	var kids strings.Builder
	var pages []string
	for i, content := range contents {
		fmt.Fprintf(&kids, "%d 0 R ", 5+2*i)
		pages = append(pages,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /StructParents %d /Contents %d 0 R /Resources << /Font << /F 4 0 R >> /XObject << /Fm 8 0 R >> >> >>", 10*i, 6+2*i),
			pdftest.Stream("", content))
	}
	return pdftest.Serialize(slices.Concat([]string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", kids.String(), len(contents)),
		"<< /Type /StructTreeRoot " + root + " >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}, pages, objects))
}

func codesOf(res rule.Result) string {
	codes := []string{string(res.Outcome)}
	for _, f := range res.Findings {
		codes = append(codes, f.Code)
	}
	return strings.Join(codes, " ")
}

const (
	oneText  = "BT /F 12 Tf 20 80 Td (Two) Tj ET"
	formOf   = "/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F 4 0 R >> /XObject << /In 9 0 R >> >> "
	drawing  = "20 20 40 40 re f"
	onlyForm = "EMC /Fm Do /Artifact BMC"
)

// Text that no element lists gets the answer of the same text without marked content, whatever it
// shows: ISO 14289-1, 7.1 wants an artifact for content that is not rendered.
func TestUnlistedTextIsLikeBareText(t *testing.T) {
	const root = "/K 7 0 R /ParentTree << /Nums [0 [7 0 R 7 0 R]] >>"
	for name, text := range map[string]string{
		"visible":       oneText,
		"two":           oneText + " " + oneText,
		"mode 3":        "BT 3 Tr /F 12 Tf 20 80 Td (Two) Tj ET",
		"a clip":        "q BT 7 Tr /F 12 Tf 20 80 Td (Two) Tj ET Q",
		"clipped":       "q 0 0 1 1 re W n " + oneText + " Q",
		"off the page":  "BT /F 12 Tf 20 -80 Td (Two) Tj ET",
		"spaces":        "BT /F 12 Tf 20 80 Td (  ) Tj ET",
		"empty":         "BT /F 12 Tf 20 80 Td () Tj ET",
		"nothing":       "",
		"an artifact":   "/Artifact BMC " + oneText + " EMC",
		"a plain mark":  "/Span BMC " + oneText + " EMC",
		"white":         "q 1 g " + oneText + " Q",
		"in two arrays": "BT /F 12 Tf 20 80 Td [(T) 20 (wo)] TJ [(T)] TJ ET",
	} {
		check := func(content string) rule.Result {
			return runAndValidate(t, structure.ContentTaggedOrArtifact, markedPDF(root,
				[]string{"/P << /MCID 0 >> BDC " + oneText + " EMC " + content}, "<< /Type /StructElem /S /P /P 3 0 R /Pg 5 0 R /K 0 >>"))
		}
		bare, marked := check(text), check("/P << /MCID 1 >> BDC "+text+" EMC")
		if codesOf(bare) != codesOf(marked) || bare.Counts != marked.Counts {
			t.Errorf("%s: got %s %+v, and without marked content %s %+v", name, codesOf(marked), marked.Counts, codesOf(bare), bare.Counts)
		}
		if strings.Contains(text, "Two") && name != "an artifact" && codesOf(marked) != "fail untagged-text" {
			t.Errorf("%s: got %s", name, codesOf(marked))
		}
	}
}

// Content belongs to the structure tree when an element refers to it. The parent tree names an
// element for all of the marked content here.
func TestContentThatNoElementLists(t *testing.T) {
	const (
		// The paragraph is object 7. Objects 8 and 9 are for the tests.
		root    = "/K 7 0 R /ParentTree << /Nums [0 [7 0 R 7 0 R 7 0 R] 1 [7 0 R] 2 [7 0 R 7 0 R] 3 7 0 R] >>"
		element = "<< /Type /StructElem /S /P /P 3 0 R /Pg 5 0 R /K %s >>"
		passed  = "pass"
		failed  = "fail untagged-text"
	)
	marked := pdftest.Stream(formOf+"/StructParents 1", "/P << /MCID 0 >> BDC "+oneText+" EMC")
	whole := pdftest.Stream(formOf+"/StructParent 3", oneText)
	outer := pdftest.Stream(formOf+"/StructParents 2", "/P << /MCID 1 >> BDC /In Do EMC")
	image := pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /StructParent 3", "a")
	for _, tt := range []struct {
		name, content, kids string // the content of the sequence with MCID 1
		object              string
		want                string
	}{
		{"listed", oneText, "[0 1]", "", passed},
		{"listed as a reference", oneText, "[0 << /Type /MCR /Pg 5 0 R /MCID 1 >>]", "", passed},
		{"not listed", oneText, "0", "", failed},
		{"inside a listed sequence", "/Span << /MCID 2 >> BDC " + oneText + " EMC", "[0 1]", "", passed},

		{"a drawing", drawing, "0", "", "undecided graphics-not-in-structure-tree"},
		{"text and a drawing", drawing + " " + oneText, "0", "", "fail untagged-text graphics-not-in-structure-tree"},
		{"a listed drawing", drawing, "[0 1]", "", passed},
		{"a reference that is too damaged", oneText, "[0 << /Type /MCR /Pg 5 0 R /MCID (1) >>]", "", "undecided mcid-invalid"},

		// A page that is not known.
		{"no page", oneText, "[0 << /S /P /K 1 >>]", "", "undecided page-unknown"},
		{"a page that is none", oneText, "[0 << /Type /MCR /Pg 4 0 R /MCID 1 >>]", "", "undecided page-unknown"},

		// A number alone means the content of the page (ISO 32000-1, 14.7.4.2).
		{"form listed by its stream", onlyForm, "<< /Type /MCR /Pg 5 0 R /Stm 8 0 R /MCID 0 >>", marked, passed},
		{"form listed as a whole", onlyForm, "<< /Type /OBJR /Pg 5 0 R /Obj 8 0 R >>", marked, passed},
		{"form listed by the page", onlyForm, "0", marked, failed},
		{"form in an unlisted form", onlyForm, "<< /Type /MCR /Pg 5 0 R /Stm 8 0 R /MCID 0 >>", outer, failed},
		{"form that only the parent tree has", onlyForm, "0", whole, failed},
		{"such a form in a listed sequence", "/Fm Do", "[0 1]", whole, passed},
		{"image that only the parent tree has", onlyForm, "0", image, "undecided graphics-not-in-structure-tree"},
		{"image listed as a whole", onlyForm, "<< /Type /OBJR /Pg 5 0 R /Obj 8 0 R >>", image, passed},

		{"the stream of the page", oneText, "[0 << /Type /MCR /Pg 5 0 R /Stm 6 0 R /MCID 1 >>]", "", passed},
		{"the stream of the page without the page", oneText, "[0 << /S /P /K << /Type /MCR /Stm 6 0 R /MCID 1 >> >>]", "", "undecided content-stream-unclear"},
		{"the stream of the page with another page", oneText, "[0 << /Type /MCR /Pg 4 0 R /Stm 6 0 R /MCID 1 >>]", "", "undecided content-stream-unclear"},

		{"two texts with one number", "EMC /P << /MCID 0 >> BDC " + oneText, "0", "", "undecided mcid-repeated"},
		{"one of them clipped", "EMC /P << /MCID 0 >> BDC q 10 70 m 110 70 l 110 100 l h W n " + oneText + " Q", "0", "", "undecided mcid-repeated"},
		{"a number again for nothing", "EMC /P << /MCID 0 >> BDC", "0", "", passed},
		{"a number again for a drawing", "EMC /P << /MCID 0 >> BDC " + drawing, "0", "", passed},
	} {
		if tt.object == "" {
			tt.object = "null"
		}
		text := "/P << /MCID 0 >> BDC " + oneText + " EMC "
		if strings.HasPrefix(tt.content, onlyForm) {
			text = ""
		}
		data := markedPDF(root, []string{text + "/P << /MCID 1 >> BDC " + tt.content + " EMC"}, fmt.Sprintf(element, tt.kids), tt.object, marked)
		if got := codesOf(runAndValidate(t, structure.ContentTaggedOrArtifact, data)); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

// With several streams, the number alone means the content of all of them. Stm names one, and
// uacheck does not know in which one a sequence is.
func TestStreamsOfOnePage(t *testing.T) {
	page := pdftest.Page{Resources: "/Font << /F 8 0 R >>", Content: "/P << /MCID 0 >> BDC " + oneText + " EMC", MoreContent: []string{"/P << /MCID 1 >> BDC " + oneText + " EMC"}}
	for kid, want := range map[string]string{
		"1": "pass", "": "fail untagged-text",
		"<< /Type /MCR /Pg 9 0 R /Stm 10 0 R /MCID 1 >>": "undecided content-stream-unclear",
		"<< /Type /MCR /Pg 9 0 R /Stm 12 0 R /MCID 1 >>": "undecided content-stream-unclear",
	} {
		objects := pdftest.DocumentObjects([]pdftest.Page{page}, []pdftest.Element{{Role: "P", Content: []int{0, 1}}}, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
		objects[10] = strings.Replace(objects[10], "/K [0 1 ", "/K [0 "+kid+" ", 1)
		if got := codesOf(runAndValidate(t, structure.ContentTaggedOrArtifact, pdftest.SerializeWithInfo(objects, 5))); got != want {
			t.Errorf("%q: got %s, want %s", kid, got, want)
		}
	}
}

// The work for one text does not grow with the number of streams of its page.
func TestManyStreamsOfOnePage(t *testing.T) {
	const many, deep = 10_000, 200
	objects := pdftest.DocumentObjects([]pdftest.Page{{
		Resources:   "/Font << /F 8 0 R >>",
		Content:     strings.Repeat("/P << /MCID 1 >> BDC ", deep) + "BT /F 12 Tf " + strings.Repeat("(a) Tj ", many) + "ET " + strings.Repeat("EMC ", deep),
		MoreContent: []string{" "},
	}}, []pdftest.Element{{Role: "P", Content: []int{0, 1}}}, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	objects[10] = strings.Replace(objects[10], "/K [0 1 ", "/K [0 ", 1)
	found := false
	for i, object := range objects {
		if at := strings.Index(object, "/Contents ["); at >= 0 {
			end := at + strings.Index(object[at:], "]")
			parts := strings.Split(strings.TrimSpace(object[at+len("/Contents ["):end]), " ")
			second := strings.Join(parts[len(parts)-3:], " ") + " "
			objects[i], found = object[:end]+" "+strings.Repeat(second, many)+object[end:], true
		}
	}
	if !found {
		t.Fatal("no page with several streams")
	}
	start := time.Now()
	if got := codesOf(runAndValidate(t, structure.ContentTaggedOrArtifact, pdftest.SerializeWithInfo(objects, 5))); !strings.HasPrefix(got, "fail untagged-text") {
		t.Errorf("got %s", got)
	}
	// It takes well under a second, and more than a minute when each text looks at each stream.
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %s", took)
	}
}

// One stream is the content of the first page and a form on the second one.
func TestStreamOfAPageThatIsAForm(t *testing.T) {
	shared := pdftest.Stream(formOf+"/StructParents 1", "/P << /MCID 0 >> BDC "+oneText+" EMC")
	for _, tt := range []struct{ first, second, want string }{
		{"0", "<< /Type /MCR /Pg 7 0 R /Stm 6 0 R /MCID 0 >>", "pass"},
		{"0", "", "fail untagged-text"},
		{"", "<< /Type /MCR /Pg 7 0 R /Stm 6 0 R /MCID 0 >>", "undecided content-stream-unclear"},
	} {
		page := "<< /Type /Page /Parent 2 0 R /StructParents %d /Contents %d 0 R /Resources << /Font << /F 4 0 R >> /XObject << /Fm 6 0 R >> >> >>"
		data := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 3 0 R >>",
			"<< /Type /Pages /Kids [5 0 R 7 0 R] /Count 2 /MediaBox [0 0 200 200] >>",
			"<< /Type /StructTreeRoot /K 9 0 R /ParentTree << /Nums [0 [9 0 R] 1 [9 0 R]] >> >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			fmt.Sprintf(page, 0, 6), shared, fmt.Sprintf(page, 10, 8), pdftest.Stream("", "/Fm Do"),
			"<< /Type /StructElem /S /P /P 3 0 R /Pg 5 0 R /K [" + tt.first + " " + tt.second + "] >>",
		})
		if got := codesOf(runAndValidate(t, structure.ContentTaggedOrArtifact, data)); got != tt.want {
			t.Errorf("%q and %q: got %s, want %s", tt.first, tt.second, got, tt.want)
		}
	}
}
