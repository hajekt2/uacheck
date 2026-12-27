package facts

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// locate returns the location and identity of an element that can be read.
func locate(t *testing.T, target rule.Target) (rule.Location, rule.Identity) {
	t.Helper()
	l, id, err := target.Locate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return l, id
}

func mark(mcid int, content string) string {
	return fmt.Sprintf("/P << /MCID %d >> BDC %s EMC\n", mcid, content)
}

func show(text string) string { return "BT /F 9 Tf (" + text + ") Tj ET" }

func grayImage(data string) string {
	return pdftest.Stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", len(data)), data)
}

func TestLocate(t *testing.T) {
	long := strings.Repeat("word ", 20)
	content := mark(0, show("Sales  figures")) + mark(1, "/X Do") + mark(2, "/X Do") + mark(3, show(long)) + mark(4, show("99"))
	tree := readTree(t, document("/K 12 0 R /RoleMap << /Bild#2f1 /Figure >>", content,
		grayImage("abc"), "null",
		"<< /S /Document /K [13 0 R 14 0 R 15 0 R 16 0 R << /S /Table /K << /S /TR /K << /S /TD /Pg 3 0 R /K 4 >> >> >> << >>] >>",
		"<< /S /H1 /Pg 3 0 R /K 0 >>",
		"<< /S /Bild#2f1 /Pg 3 0 R /K 1 /ID (fig-1) >>",
		"<< /S /Bild#2f1 /Pg 3 0 R /K [2 << /Type /MCR /Stm 10 0 R /MCID 7 >>] /ID <FF00> >>",
		"<< /S /P /K << /Type /MCR /Pg 3 0 R /MCID 3 >> >>"))
	var got []rule.Location
	for _, e := range tree.Elements {
		l, _ := locate(t, e)
		got = append(got, l)
	}
	want := []rule.Location{
		{On: rule.OnElement, Page: 1, StructPath: "/Document[1]", Object: "12 0 R", Text: "Sales figures word word word word word word word word word w"},
		{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/H1[1]", Object: "13 0 R", Text: "Sales figures", MCIDs: []int{0}},
		{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/Bild#2F1[1]", Object: "14 0 R", Under: "Sales figures", ElementID: "fig-1", MCIDs: []int{1}},
		{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/Bild#2F1[2]", Object: "15 0 R", Under: "Sales figures", ElementID: "<FF00>", MCIDs: []int{2}},
		{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/P[1]", Object: "16 0 R", Under: "Sales figures", Text: strings.TrimSpace(long[:60]), MCIDs: []int{3}},
		{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/Table[1]", Under: "Sales figures", Text: "99"},
		{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/Table[1]/TR[1]", Under: "Sales figures", Text: "99"},
		{On: rule.OnElement, Page: 1, StructPath: "/Document[1]/Table[1]/TR[1]/TD[1]", Under: "Sales figures", Text: "99", MCIDs: []int{4}},
		{On: rule.OnElement, StructPath: "/Document[1]/#[1]", Under: "Sales figures"},
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("element %d:\n got %+v\nwant %+v", i, got[i], want[i])
		}
	}

	// Every location and identity must be one the finding record accepts.
	result := rule.Result{RuleID: "sample-rule", Outcome: rule.OutcomeFail, Counts: rule.Counts{Failed: len(tree.Elements)}}
	for _, e := range tree.Elements {
		result.Findings = append(result.Findings, rule.Finding{
			RuleID: "sample-rule", Outcome: rule.OutcomeFail, Code: "sample", Message: "Sample.", Target: e,
		})
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Error(err)
	}
}

// identities returns the identity of every figure and paragraph by element ID.
func identities(t *testing.T, data []byte) map[string]rule.Identity {
	t.Helper()
	ids := map[string]rule.Identity{}
	for _, e := range readTree(t, data).Elements {
		if e.ID.State == Present {
			_, ids[e.ID.Value] = locate(t, e)
		}
	}
	return ids
}

func TestIdentity(t *testing.T) {
	element := func(kind, id string, mcid int) string {
		return fmt.Sprintf("<< /S /%s /ID (%s) /Pg 3 0 R /K %d >>", kind, id, mcid)
	}
	x, y := grayImage("abc"), grayImage("abd")
	content := mark(0, "/X Do") + mark(1, "/Y Do") + mark(2, "/X Do") + mark(3, show("Same")) + mark(4, show("Same")) + mark(5, "0 0 9 9 re f")
	base := identities(t, document("/K [12 0 R 13 0 R 14 0 R 15 0 R 16 0 R 17 0 R]", content, x, y,
		element("Figure", "a", 0), element("Figure", "b", 1), element("Figure", "a2", 2),
		element("P", "p", 3), element("P", "p2", 4), element("Figure", "drawing", 5)))

	if base["a"].N != 1 || base["a2"].N != 2 || base["a"].Content != base["a2"].Content || base["b"].Content == base["a"].Content || base["b"].N != 1 {
		t.Errorf("figures: got %+v", base)
	}
	if base["p"].N != 1 || base["p2"].N != 2 || base["p"].Content != base["p2"].Content {
		t.Errorf("paragraphs: got %+v", base)
	}
	if got := base["drawing"]; noContent(got) || got.N != 1 {
		t.Errorf("a figure without text and images: got %+v", got)
	}

	// An identity that another element shares may move to that one.
	for id, want := range map[string]bool{"a": true, "a2": true, "b": false, "p": true, "p2": true, "drawing": false} {
		if base[id].MayMove != want {
			t.Errorf("%s: got %+v", id, base[id])
		}
	}
	alone := identities(t, document("/K [12 0 R 13 0 R 15 0 R]", content, x, y,
		element("Figure", "a", 0), element("Figure", "b", 1), "null", element("P", "p", 3)))
	for _, id := range []string{"a", "p"} {
		// It is unique now, so its identity is the content alone.
		if got, was := alone[id], base[id]; got.MayMove || !strings.HasPrefix(was.Content, got.Content+", one of 2 after ") || got.N != 1 {
			t.Errorf("%s without the other: got %+v", id, got)
		}
	}
	// The same content in an element of another type is no twin.
	nested := identities(t, document("/K << /S /Sect /ID (sect) /K 12 0 R >>", content, x, y, element("Figure", "a", 0)))
	if nested["a"].MayMove || nested["sect"].MayMove || nested["a"].Content != nested["sect"].Content {
		t.Errorf("nested: got %+v", nested)
	}

	// Other objects, a new parent, other MCIDs, other line breaks and an Alt.
	moved := mark(7, show("New")) + mark(8, "q /Y Do Q") + mark(9, "/X Do") + mark(10, "BT /F 9 Tf (Sa) Tj 0 -9 Td [( m) 3 (e)] TJ ET")
	later := identities(t, document("/K [15 0 R 14 0 R]", moved, y, x, "null", "null",
		"<< /S /Sect /K [<< /S /Figure /ID (a) /Alt (x) /Pg 3 0 R /K 8 >> << /S /Figure /ID (b) /Pg 3 0 R /K 9 >> << /S /P /ID (p) /Pg 3 0 R /K 10 >>] >>",
		element("P", "new", 7)))
	for _, id := range []string{"a", "b", "p"} {
		got, want := later[id], alone[id] // nothing has a twin any more
		if id == "b" {
			want = base[id]
		}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", id, got, want)
		}
	}
}

func TestPassages(t *testing.T) {
	const noText = "none"
	form := func(content string) string {
		return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", content)
	}
	inline := func(data string) string { return "BI /W 3 /H 1 /BPC 8 /CS /G ID " + data + " EI" }
	base := func(content string, objects ...string) *Element {
		return readTree(t, document("/K << /S /Figure /Pg 3 0 R /K 0 >>", content, objects...)).Children[0]
	}
	identity := func(e *Element) string {
		_, id := locate(t, e)
		if id.MayMove || noContent(id) {
			return noText
		}
		return id.Content
	}
	text := func(e *Element) string { l, _ := locate(t, e); return l.Text }
	abc := identity(base(mark(0, show("abc"))))

	for _, test := range []struct {
		name, content string
		objects       []string
		text          string
		identity      string
	}{
		{name: "text of a form", content: mark(0, "/X Do"), objects: []string{form(show("abc"))}, text: "abc", identity: abc},
		{name: "form in a form", content: mark(0, "/X Do"), objects: []string{form("/Y Do"), form(show("abc"))}, text: "abc", identity: abc},
		{name: "content after a form", content: "/X Do\n" + mark(0, show("abc")), objects: []string{form(show("x"))}, text: "abc", identity: abc},
		{name: "nothing painted", content: mark(0, ""), identity: noText},
		{name: "not on the page", content: mark(1, show("abc")), identity: noText},
		{name: "artifact inside", content: mark(0, show("abc")+" /Artifact BMC "+show("x")+" EMC"), text: "abc", identity: abc},
		{name: "span inside", content: mark(0, "/Span << /Lang (en) >> BDC "+show("abc")+" EMC"), text: "abc", identity: abc},
		{name: "content of another element inside", content: "/P << /MCID 1 >> BDC " + mark(0, show("abc")) + show("x") + " EMC", text: "abc", identity: abc},
		{name: "marked content of no element inside", content: mark(0, show("abc")+" /Span << /MCID 99 >> BDC "+show("x")+" EMC"), text: "abc", identity: abc},
		{name: "unknown font", content: mark(0, "BT /None 9 Tf (abc) Tj ET"), identity: noText},
		{name: "damaged later", content: mark(0, show("abc")) + " EMC", text: "abc", identity: abc},
		{name: "damaged inside", content: "/P << /MCID 0 >> BDC " + show("abc") + " wrong " + show("def") + " EMC", text: "abc", identity: noText},
		{name: "damaged before", content: "EMC " + mark(0, show("abc")), identity: noText},
		{name: "image is missing", content: mark(0, show("abc")+" /None Do"), text: "abc", identity: noText},
	} {
		e := base(test.content, test.objects...)
		if text(e) != test.text || identity(e) != test.identity {
			t.Errorf("%s: got text %q identity %q, want %q %q", test.name, text(e), identity(e), test.text, test.identity)
		}
	}

	one, two, same := identity(base(mark(0, inline("abc")))), identity(base(mark(0, inline("abd")))), identity(base(mark(0, inline("abc"))))
	if one == two || one != same || one == noText {
		t.Errorf("inline images: got %q, %q, %q", one, two, same)
	}
	jpeg := func(data string) string {
		return pdftest.Stream("/Type /XObject /Subtype /Image /Width 9 /Height 9 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode", data)
	}
	one, two, same = identity(base(mark(0, "/X Do"), jpeg("abc"))), identity(base(mark(0, "/X Do"), jpeg("abd"))), identity(base(mark(0, "/Y Do"), "null", jpeg("abc")))
	if one == two || one != same || one == noText {
		t.Errorf("images the reader does not decode: got %q, %q, %q", one, two, same)
	}
}

// The page and the form take their resources from the root of the page tree.
func TestInheritedResources(t *testing.T) {
	for _, painted := range []string{"/Img Do", "/Inner Do"} {
		tree := readTree(t, pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 9 9] /Resources << /XObject << /Frm 7 0 R /Img 8 0 R /Inner 9 0 R >> >> >>",
			"<< /Type /Pages /Parent 2 0 R /Kids [4 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 3 0 R /Contents 6 0 R >>",
			"<< /K << /S /Figure /Pg 4 0 R /K 0 >> >>",
			pdftest.Stream("", mark(0, "/Frm Do")),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", painted),
			grayImage("abc"),
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", "/Img Do"),
		}))
		if _, id := locate(t, tree.Children[0]); id.MayMove {
			t.Errorf("%s: the image is not found", painted)
		}
	}
}

// Text that the font does not map to Unicode counts against the limit too.
func TestTextLimitCountsEveryCode(t *testing.T) {
	r := passageReader{content: &pdf.ContentFacts{}}
	span := pdf.TextSpan{Strings: []pdf.TextCodes{{Complete: true, Codes: make([]pdf.TextCode, 1000)}}}
	for range maxText/1000 + 2 {
		r.show(&passage{}, span)
	}
	p := &passage{}
	if r.show(p, span); len(p.text) != 0 || !p.unread {
		t.Errorf("got %d characters after the limit", len(p.text))
	}
}

// An element can name an image or a form instead of marked content.
func TestWholeObjects(t *testing.T) {
	form := func(text string) string {
		return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /StructParent 0", show(text))
	}
	// A figure owns object 10. The paragraph around it owns the rest.
	read := func(object, content string) (figure, paragraph rule.Identity, text [2]string) {
		tree := readTree(t, document("/K << /S /P /Pg 3 0 R /K [0 << /S /Figure /Pg 3 0 R /K << /Type /OBJR /Obj 10 0 R >> >>] >>", content, object))
		p, f := tree.Elements[0], tree.Elements[1]
		pl, pi := locate(t, p)
		fl, fi := locate(t, f)
		return fi, pi, [2]string{pl.Text, fl.Text}
	}
	painted := mark(0, show("Before")+" /X Do "+show("after"))
	abc, _, _ := read(grayImage("abc"), painted)
	abd, _, _ := read(grayImage("abd"), painted)
	if noContent(abc) || noContent(abd) || abc.Content == abd.Content {
		t.Errorf("images: got %+v and %+v", abc, abd)
	}
	one, _, text := read(form("Chart"), painted)
	two, _, _ := read(form("Graph"), painted)
	if noContent(one) || one.Content == two.Content || text[1] != "Chart" {
		t.Errorf("forms: got %+v and %+v, text %q", one, two, text)
	}
	if again, _, _ := read(form("Chart"), painted+"/X Do"); again != one {
		t.Errorf("painted twice: got %+v, want %+v", again, one)
	}
	if other, _, _ := read(form("Chart"), mark(0, show("x"))); !noContent(other) {
		t.Errorf("not painted: got %+v", other)
	}
	// The text of the form is no part of the marked content it is painted in.
	mcid := func(object, content string) rule.Location {
		tree := readTree(t, document("/K [<< /S /P /Pg 3 0 R /K 0 >> << /S /Figure /Pg 3 0 R /K << /Type /OBJR /Obj 10 0 R >> >>]", content, object))
		l, _ := locate(t, tree.Elements[0])
		return l
	}
	if l := mcid(form("Chart"), painted); l.Text != "Beforeafter" {
		t.Errorf("got %q", l.Text)
	}

	// Without the first figure, the second would have its image.
	const names, holds = "<< /S /Figure /Pg 3 0 R /K << /Type /OBJR /Obj 10 0 R >> >>", "<< /S /Figure /Pg 3 0 R /K 0 >>"
	both := readTree(t, document("/K ["+names+holds+"]", mark(0, "/X Do"), grayImage("abc")))
	alone := readTree(t, document("/K ["+holds+"]", mark(0, "/X Do"), grayImage("abc")))
	_, first := locate(t, both.Children[0])
	_, second := locate(t, both.Children[1])
	_, later := locate(t, alone.Children[0])
	if first.Content != later.Content || !first.MayMove || !noContent(second) || !second.MayMove || later.MayMove {
		t.Errorf("got %+v and %+v, later %+v", first, second, later)
	}
	// Nothing else holds the place where this one is painted.
	free := readTree(t, document("/K "+names, "/X Do", grayImage("abc")))
	if _, id := locate(t, free.Children[0]); id.MayMove || id.Content != first.Content {
		t.Errorf("got %+v", id)
	}
}

// noContent reports whether only the neighbour stands for the element.
func noContent(id rule.Identity) bool { return strings.HasPrefix(id.Content, ", one of ") }

// Pages and forms use one name for different images.
func TestImageNamesAreLocal(t *testing.T) {
	page := func(content, image int) string {
		return fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Resources << /XObject << /X %d 0 R /F 11 0 R >> >> >>", content, image)
	}
	tree := readTree(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /MediaBox [0 0 9 9] >>",
		page(6, 8), page(7, 9),
		"<< /K [<< /S /Figure /Pg 3 0 R /K 0 >> << /S /Figure /Pg 3 0 R /K 1 >> << /S /Figure /Pg 4 0 R /K 0 >>] >>",
		pdftest.Stream("", mark(0, "/X Do")+mark(1, "/F Do")), pdftest.Stream("", mark(0, "/X Do")),
		grayImage("abc"), grayImage("abd"), grayImage("abe"),
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /XObject << /X 10 0 R >> >>", "/X Do"),
	}))
	seen := map[string]bool{}
	for _, e := range tree.Elements {
		_, id := locate(t, e)
		if noContent(id) || id.MayMove || seen[id.Content] {
			t.Errorf("got %+v", id)
		}
		seen[id.Content] = true
	}
}

// What stands after the place where the content reader stopped is not evidence.
// Here it stops in the second of two streams.
func TestContentEndsWhereTheReaderStops(t *testing.T) {
	for _, test := range []struct {
		second string
		unread bool
	}{{mark(0, show("abc")) + "/X Do", false}, {mark(0, show("abc")) + "wrong /X Do", true}} {
		tree := readTree(t, pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 9 9] >>",
			"<< /Type /Page /Parent 2 0 R /Contents [5 0 R 6 0 R] /Resources << /Font << /F 7 0 R >> /XObject << /X 8 0 R >> >> >>",
			"<< /K [<< /S /P /Pg 3 0 R /K 0 >> << /S /Figure /Pg 3 0 R /K << /Type /OBJR /Obj 8 0 R >> >>] >>",
			pdftest.Stream("", "0 0 9 9 re f"), pdftest.Stream("", test.second),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			grayImage("abc"),
		}))
		l, _ := locate(t, tree.Children[0])
		if _, id := locate(t, tree.Children[1]); l.Text != "abc" || noContent(id) != test.unread || id.MayMove != test.unread {
			t.Errorf("%q: got %+v, %+v", test.second, l, id)
		}
	}
}

// Whatever number of steps is left for a document, what was not read is unread and
// never empty.
func TestContentSteps(t *testing.T) {
	doc, err := pdf.Read(t.Context(), samePages(3, "/Font << /F 5 0 R >> /XObject << /X 6 0 R >>",
		pdftest.Stream("", mark(0, show("abc")+" /X Do")+strings.Repeat("q Q ", 20)+mark(1, show("def"))),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>", pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", show("x"))))
	if err != nil {
		t.Fatal(err)
	}
	read := func(steps int) (left, complete, found int) {
		r := passageReader{source: &source{ctx: t.Context(), doc: doc}, steps: pdf.ContentSteps{Left: steps}, complete: map[int]bool{}, byKey: map[passageKey]*passage{}}
		want := map[int]string{0: "abcx", 1: "def"}
		for page := 1; page <= 3; page++ {
			for id := range want {
				r.byKey[passageKey{page: page, mcid: id}] = &passage{}
			}
		}
		if err := r.read(doc.Pages); err != nil {
			t.Fatal(err)
		}
		for key, p := range r.byKey {
			if string(p.text) == want[key.mcid] && !p.unread {
				found++
			} else if r.complete[key.page] || p.found && !p.unread {
				t.Errorf("%d steps: page %d looks read: %+v", steps, key.page, p)
			}
		}
		return r.steps.Left, len(r.complete), found
	}
	left, _, found := read(1 << 20)
	if found != 6 {
		t.Fatalf("got %d texts", found)
	}
	need, partly := 1<<20-left, false
	for steps := range need {
		_, _, found := read(steps)
		partly = partly || found > 0
		if found == 6 {
			t.Errorf("all texts are read with %d of %d steps", steps, need)
		}
	}
	if _, _, found := read(need); found != 6 || !partly {
		t.Errorf("got %d texts with %d steps, some with fewer: %v", found, need, partly)
	}
}

// The content reader can reach its limit when it is about to read a form. How
// much it needs before that is not fixed, so many counts are tried.
func TestFormThatWasNotOpened(t *testing.T) {
	form := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", show("Chart"))
	read := map[bool]int{}
	for n := 99_990; n < 100_000; n++ {
		content := mark(0, show("abc")) + strings.Repeat("/P BMC EMC ", n) + "/X Do"
		tree := readTree(t, document("/K << /S /Figure /Pg 3 0 R /K [0 << /Type /OBJR /Obj 10 0 R >>] >>", content, form))
		l, id := locate(t, tree.Children[0])
		complete := l.Text == "abcChart"
		read[complete]++
		if noContent(id) == complete || id.MayMove == complete {
			t.Errorf("%d operators: got %+v %+v", n, l, id)
		}
	}
	if read[true] == 0 || read[false] == 0 {
		t.Errorf("the limit is not in the range: %v", read)
	}
}

// One operator with too many operands ends its page, not the ones after it.
func TestPageWithTooManyOperands(t *testing.T) {
	data := documentWithPages(12, func(page int) []string {
		text := fmt.Sprintf("Page %d", page+1)
		if page == 1 { // the operator follows the marked content
			text += ") Tj ET EMC " + strings.Repeat("1 ", 100_001) + "m BT ("
		}
		return []string{text}
	})
	tree := readTree(t, data)
	for i, e := range tree.Elements {
		if l, _ := locate(t, e); l.Text != fmt.Sprintf("Page %d", i+1) {
			t.Errorf("page %d: got %+v", i+1, l)
		}
	}
}

// An image in a format that the reader does not decode is told apart by its stored data.
// When the file does not prove what that is, the element still shows an image and no
// text, and only its identity is not certain.
func TestUnreadableImages(t *testing.T) {
	for entries, want := range map[string]struct {
		shown Shown
		known bool
	}{
		"":                                  {ShowsContent, true},
		"/Filter /DCTDecode":                {ShowsContent, true},
		"/Filter [/FlateDecode /JPXDecode]": {ShowsContent, true},
		"/Filter [/Crypt /DCTDecode]":       {ShowsContent, false},
		"/Filter /DCTDecode /FFilter /FlateDecode": {ShowsContent, false},
		"/F (other)":                        {ShowsUnread, false},
		"/Foo 1 /Foo 2":                     {ShowsUnread, false},
		"/Filter /DCTDecode /F (other)":     {ShowsUnread, false},
		"/Filter /DCTDecode /Foo 1 /Foo 2":  {ShowsUnread, false},
		"/Filter /Other":                    {ShowsUnread, false},
		"/Filter [/DCTDecode /FlateDecode]": {ShowsUnread, false},
	} {
		object := pdftest.Stream("/Type /XObject /Subtype /Image /Width 3 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray "+entries, "abc")
		e := readTree(t, document("/K << /S /Figure /Pg 3 0 R /K 0 >>", mark(0, "/X Do"), object)).Children[0]
		if _, id := locate(t, e); id.MayMove == want.known || noContent(id) == want.known {
			t.Errorf("%q: got %+v", entries, id)
		}
		shown, err := e.ShowsOwn(t.Context())
		if err != nil || shown != want.shown {
			t.Errorf("%q: shows %v, %v, want %v", entries, shown, err, want.shown)
		}
		text, err := e.HasText(t.Context())
		if err != nil || (text == Absent) != (want.shown == ShowsContent) {
			t.Errorf("%q: has text: %v, %v", entries, text, err)
		}
	}
}

// One unknown image is enough for the element and for its parent, whatever comes after it.
func TestUnknownImageBesideAKnownOne(t *testing.T) {
	const jpeg = "/Type /XObject /Subtype /Image /Width 3 /Height 1 /Filter "
	for _, content := range []string{"/X Do /Y Do", "/Y Do /X Do", "/Y Do"} {
		ids := identities(t, document("/K << /S /Sect /ID (parent) /K [<< /S /Figure /ID (it) /Pg 3 0 R /K 0 >> << /S /P /Pg 3 0 R /K 1 >>] >>",
			mark(0, content)+mark(1, show("North")), pdftest.Stream(jpeg+"[/Crypt /DCTDecode]", "abc"), pdftest.Stream(jpeg+"/DCTDecode", "abc")))
		known := content == "/Y Do"
		for _, name := range []string{"it", "parent"} {
			if id := ids[name]; id.MayMove == known || noContent(id) == known {
				t.Errorf("%q: %s has %+v", content, name, id)
			}
		}
	}
}

// Telling images apart has steps of its own. Without them the text and the images after
// one are read as before.
func TestImageSteps(t *testing.T) {
	doc, err := pdf.Read(t.Context(), document("", mark(0, "/X Do /Y Do "+show("Later")),
		pdftest.Stream("/Type /XObject /Subtype /Image /Width 9 /Height 9 /Filter /DCTDecode", strings.Repeat("x", 1<<16)), grayImage("abc")))
	if err != nil {
		t.Fatal(err)
	}
	read := func(imageSteps int) (*passage, *passageReader) {
		p := &passage{}
		r := &passageReader{source: &source{ctx: t.Context(), doc: doc}, steps: pdf.ContentSteps{Left: 1 << 20}, imageSteps: pdf.ContentSteps{Left: imageSteps},
			complete: map[int]bool{}, byKey: map[passageKey]*passage{{page: 1}: p}, images: map[pdf.Ref]*image{}}
		if err := r.read(doc.Pages); err != nil {
			t.Fatal(err)
		}
		return p, r
	}
	want, all := read(1 << 20)
	got, none := read(0)
	if want.unknownImage || !got.unknownImage {
		t.Errorf("unknown image: %v with steps, %v without", want.unknownImage, got.unknownImage)
	}
	if string(got.text) != "Later" || got.unread || !none.complete[1] || got.digest.length != want.digest.length || none.steps.Left != all.steps.Left {
		t.Errorf("without steps for images: got %+v and %d steps left, want %+v and %d", got, none.steps.Left, want, all.steps.Left)
	}
	if later := none.images[pdf.Ref{Object: 11}]; later == nil || !later.known {
		t.Errorf("the later image: %+v", later)
	}
}

// Decoding an image that is too large takes time and gives no data.
func TestImageLimit(t *testing.T) {
	doc, err := pdf.Read(t.Context(), document("", "", grayImage("abc"), pdftest.Stream("/Type /XObject /Subtype /Image /Width 3 /Height 1 /Filter /FlateDecode", "abc")))
	if err != nil {
		t.Fatal(err)
	}
	r := passageReader{source: &source{ctx: t.Context(), doc: doc}}
	good, bad := pdf.Ref{Object: 10}, pdf.Ref{Object: 11}
	if r.readImage(good) == nil || r.imageBytes != 3 {
		t.Errorf("counted %d bytes", r.imageBytes)
	}
	if r.readImage(bad) != nil || r.imageBytes <= 1<<20 {
		t.Errorf("a failed image counts %d bytes", r.imageBytes)
	}
	r.imageBytes = maxImageBytes
	if r.readImage(good) != nil {
		t.Error("an image is read beyond the limit")
	}
}

// deflated makes a file whose page has more operators than the content reader
// takes, below many page tree nodes that all have to be searched for resources.
func deflated(t *testing.T, content string) []byte {
	t.Helper()
	const nodes = 50
	objects := []string{
		"<< /Type /Catalog /Pages 5 0 R /StructTreeRoot 2 0 R >>",
		"<< /K << /S /P /Pg 55 0 R /K 0 >> >>",
		packed(t, "", content),
		grayImage("abc"),
		"<< /Type /Pages /Kids [6 0 R] /Count 1 /MediaBox [0 0 9 9] /Resources << /XObject << /X 4 0 R /F 56 0 R /G 57 0 R /C 58 0 R >> >> >>",
	}
	for i := 1; i < nodes; i++ {
		objects = append(objects, fmt.Sprintf("<< /Type /Pages /Parent %d 0 R /Kids [%d 0 R] /Count 1 >>", i+4, i+6))
	}
	objects = append(objects, "<< /Type /Page /Parent 54 0 R /Contents 3 0 R >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", "/X Do /X Do"), endlessForm())
	for len(objects) < 87 { // /C leads to the image through a chain of references
		objects = append(objects, fmt.Sprintf("%d 0 R", len(objects)+2))
	}
	return pdftest.Serialize(append(objects, "4 0 R"))
}

// packed makes a stream that decodes to more than the file holds.
func packed(t *testing.T, entries, content string) string {
	t.Helper()
	var data bytes.Buffer
	w := zlib.NewWriter(&data)
	if _, err := w.Write([]byte(content)); err != nil || w.Close() != nil {
		t.Fatal(err)
	}
	return pdftest.Stream(entries+" /Filter /FlateDecode", data.String())
}

// endlessForm has more marked content than the content reader takes.
func endlessForm() string {
	return pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", strings.Repeat("/P BMC EMC ", 100_001))
}

// The content reader stops in a form inside the one that the figure names. What
// comes after it there was not read.
func TestReaderStopsInsideForm(t *testing.T) {
	for _, test := range []struct {
		rest   string
		unread bool
	}{
		{"", false},
		{"/Span BMC " + show("abc") + " EMC", true},
		{show("abc"), true},
		{"BI /W 3 /H 1 /BPC 8 /CS /G ID abc EI", true},
	} {
		form := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /Font << /F 5 0 R >> /XObject << /X 10 0 R /G 12 0 R >> >>", "/Artifact BMC /G Do EMC /X Do "+test.rest)
		data := document("/K << /S /Figure /Pg 3 0 R /K << /Type /OBJR /Obj 11 0 R >> >>", "/Y Do", grayImage("abc"), form, endlessForm())
		if _, id := locate(t, readTree(t, data).Children[0]); noContent(id) != test.unread || id.MayMove != test.unread {
			t.Errorf("%q: got %+v", test.rest, id)
		}
	}
}

func TestManyOperators(t *testing.T) {
	repeated := func(operator string) string { return strings.Repeat(operator, 60<<20/len(operator)) }
	var names strings.Builder // after a form in which the reader stops
	for i := range 2_000_000 {
		fmt.Fprintf(&names, "/%d Do ", i)
	}
	for _, test := range []struct{ before, after string }{{"", repeated("/X Do ")}, {mark(0, "/X Do"), repeated("/X Do ")}, {mark(0, "/X Do"), repeated("/F Do ")},
		{mark(0, "/X Do"), "/G Do " + repeated("/C Do ")}, {mark(0, "/X Do"), repeated("/P BMC EMC ")}, {mark(0, "/X Do"), "/G Do " + names.String()}} {
		before := test.before
		data := deflated(t, before+test.after)
		start := time.Now()
		_, id := locate(t, readTree(t, data).Children[0])
		took := time.Since(start)
		t.Logf("%d bytes took %v", len(data), took)
		if took > 20*time.Second { // the host may be busy; it was minutes
			t.Errorf("took %v", took)
		}
		// What comes before the place where the reader stops is still known.
		if id.MayMove != (before == "") {
			t.Errorf("got %+v", id)
		}
	}
}

// samePages makes a file whose pages share their content, which is object 4, and
// their resources. Each page has one element.
func samePages(pages int, resources string, shared ...string) []byte {
	kids, elements := make([]string, pages), make([]string, pages)
	objects := append([]string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>", "", ""}, shared...)
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", len(objects)+1)
		elements[i] = "<< /S /P /Pg " + kids[i] + " /K 0 >>"
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>")
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 9 9] /Resources << %s >> >>", strings.Join(kids, " "), pages, resources)
	objects[2] = "<< /K [" + strings.Join(elements, " ") + "] >>"
	return pdftest.Serialize(objects)
}

// The content reader does the same work again in each call, and the scan does not
// see it: it never comes to the form, because the reader accepts the ID between BX
// and EX and the scan does not.
func TestLargeFormOnManyPages(t *testing.T) {
	form := packed(t, "/Type /XObject /Subtype /Form /BBox [0 0 9 9]", strings.Repeat("q Q ", 15<<20))
	tree := readTree(t, samePages(1600, "/XObject << /X 5 0 R /F 6 0 R >>", pdftest.Stream("", mark(0, "/X Do")+"BX ID EX /F Do"), grayImage("abc"), form))
	start := time.Now()
	_, first := locate(t, tree.Children[0])
	_, last := locate(t, tree.Children[1599])
	t.Logf("took %v", time.Since(start))
	// The steps have to run out. A time would depend on the host.
	if noContent(first) || !noContent(last) || !last.MayMove {
		t.Errorf("got %+v and %+v", first, last)
	}
}

// Large font maps are read again in each call and still leave steps for the texts
// of a long document.
func TestLongDocumentWithLargeFontMaps(t *testing.T) {
	var cmap strings.Builder
	cmap.WriteString("begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange\n")
	for i := 0; i < 10_000; i += 100 {
		cmap.WriteString("100 beginbfchar\n")
		for j := range 100 {
			fmt.Fprintf(&cmap, "<%04x> <%04x>\n", i+j, i+j+0x20)
		}
		cmap.WriteString("endbfchar\n")
	}
	cmap.WriteString("endcmap")
	shared := []string{pdftest.Stream("", mark(0, strings.Repeat("BT /F0 9 Tf <0041004200430044> Tj ET ", 100))), packed(t, "", cmap.String())}
	names := ""
	for i := range 15 {
		names += fmt.Sprintf("/F%d %d 0 R ", i, len(shared)+4)
		shared = append(shared, "<< /Type /Font /Subtype /Type0 /BaseFont /A /Encoding /Identity-H /ToUnicode 5 0 R /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /A >>] >>")
	}
	tree := readTree(t, samePages(600, "/Font << "+names+">>", shared...))
	if l, _ := locate(t, tree.Children[599]); !strings.HasPrefix(l.Text, "abcd") {
		t.Errorf("got %+v", l)
	}
}

// The content reader does not count operators without operands, so there may be
// more of them than its work limit allows of others.
func TestTextAfterManyOperators(t *testing.T) {
	tree := readTree(t, document("/K << /S /P /Pg 3 0 R /K 0 >>", strings.Repeat("q Q ", 150_000)+mark(0, show("abc"))))
	if l, id := locate(t, tree.Children[0]); l.Text != "abc" || id.MayMove {
		t.Errorf("got %+v %+v", l, id)
	}
}

// The content is read within the limits the document was read with.
func TestLocateWithOtherLimits(t *testing.T) {
	data := document("/K << /S /P /Pg 3 0 R /K 0 >>", mark(0, show("abc")))
	_, want := locate(t, readTree(t, data).Children[0])
	limits := pdf.DefaultLimits()
	limits.Bytes = 1 << 20
	doc, err := pdf.ReadWithLimits(t.Context(), data, limits)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := buildTree(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if l, id := locate(t, tree.Children[0]); l.Text != "abc" || id != want {
		t.Errorf("got %+v %+v, want %+v", l, id, want)
	}
	// Arguments the reader refuses are a mistake, not missing text.
	r := passageReader{source: &source{ctx: t.Context(), doc: &pdf.Document{}}, steps: pdf.ContentSteps{Left: 1}}
	if err := r.read(make([]pdf.Page, 1)); err == nil {
		t.Error("a refused call is not an error")
	}
}

func TestWinAnsiText(t *testing.T) {
	tree := readTree(t, document("/K << /S /P /Pg 3 0 R /K 0 >>", mark(0, show(`a\177b\201c\225d\200e`))))
	if l, id := locate(t, tree.Children[0]); l.Text != "a\u2022b\u2022c\u2022d\u20ace" || id.MayMove {
		t.Errorf("got %q %+v", l.Text, id)
	}
}

func TestContentHasOneOwner(t *testing.T) {
	tree := readTree(t, document("/K [<< /S /P /Pg 3 0 R /K 0 >> << /S /Note /Pg 3 0 R /K 0 >>]", mark(0, show("abc"))))
	first, firstID := locate(t, tree.Children[0])
	second, id := locate(t, tree.Children[1])
	// Without the first element, the second would have its content.
	if first.Text != "abc" || second.Text != "" || !id.MayMove || !firstID.MayMove {
		t.Errorf("got %+v %+v and %+v %+v", first, firstID, second, id)
	}
	tree = readTree(t, document("/K [<< /S /Sect /K << /S /P /Pg 3 0 R /K 0 >> >> << /S /P /Pg 3 0 R /K 1 >> << /S /P /Pg 3 0 R /K 0 >>]", mark(0, show("abc"))+mark(1, show("x"))))
	for i, want := range []bool{true, true, false, true} {
		if _, id := locate(t, tree.Elements[i]); id.MayMove != want {
			t.Errorf("element %d: got %+v", i, id)
		}
	}
}

func TestBlocksDoNotRunTogether(t *testing.T) {
	tree := readTree(t, document("/K << /S /TR /Pg 3 0 R /K [10 0 R 11 0 R] >>", mark(0, show("Re"))+mark(1, show("gion"))+mark(2, show("Sales")),
		"<< /S /TH /Pg 3 0 R /K [0 << /S /Span /Pg 3 0 R /K 1 >>] >>", "<< /S /TH /Pg 3 0 R /K 2 >>"))
	if l, _ := locate(t, tree.Children[0]); l.Text != "Region Sales" {
		t.Errorf("got %q", l.Text)
	}
}

// Nothing is said to be under a heading in a Private element.
func TestLocateUnderVisibleHeading(t *testing.T) {
	tree := readTree(t, document("/K [10 0 R << /S /Private /K 11 0 R >> 12 0 R]", mark(0, show("Sales"))+mark(1, show("Draft"))+mark(2, show("Costs")),
		"<< /S /H1 /Pg 3 0 R /K 0 >>", "<< /S /H2 /Pg 3 0 R /K 1 >>", "<< /S /P /Pg 3 0 R /K 2 >>"))
	if l, _ := locate(t, tree.Children[2]); l.Text != "Costs" || l.Under != "Sales" {
		t.Errorf("got %+v", l)
	}
}

// Text of a Private element and its descendants is withheld from Location.Text
// and Location.Under (ISO 32000-1, Table 333), without changing HasText,
// ShowsOwn, Identity, Page, StructPath or MCIDs.
func TestLocateWithholdsPrivateText(t *testing.T) {
	content := mark(0, show("Public")) +
		mark(1, show("OwnSecret")) +
		mark(2, show("ChildSecret")) +
		mark(3, show("Heading")) +
		mark(4, show("Before")) +
		mark(5, show("SpaceSecret ")) +
		mark(6, show("After")) +
		mark(7, show("OnlySecret")) +
		mark(8, show("AliasOwn")) +
		mark(9, show("AliasNested")) +
		mark(10, show("VisibleTail")) +
		mark(11, show("BeforeEmpty")) +
		mark(12, "") +
		mark(13, show("AfterEmpty")) +
		mark(14, show("Re")) +
		mark(15, show("gion")) +
		mark(16, show("   ")) +
		mark(17, show("Word")) +
		mark(18, show("DeepSecret")) +
		mark(19, show("StartVisible")) +
		mark(20, show("EndSecret"))

	tree := readTree(t, document(
		"/RoleMap << /Secret /Private /InnerSecret /Secret /MappedDiv /Private >> "+
			"/K << /S /Document /K ["+
			// 1: H1 with visible before, Private (own + child P), visible after.
			"<< /S /H1 /Pg 3 0 R /K [0 << /S /Private /Pg 3 0 R /K [1 << /S /P /Pg 3 0 R /K 2 >>] >> 3] >> "+
			// 4: P with visible before, Private ending with space, visible after.
			"<< /S /P /Pg 3 0 R /K [4 << /S /Private /Pg 3 0 R /K 5 >> 6] >> "+
			// 6: P containing only Private (private-only).
			"<< /S /P /Pg 3 0 R /K << /S /Private /Pg 3 0 R /K 7 >> >> "+
			// 8: P containing multi-hop role-aliased Private + nested Private + visible tail.
			"<< /S /P /Pg 3 0 R /K [<< /S /InnerSecret /Pg 3 0 R /K [8 << /S /MappedDiv /Pg 3 0 R /K [<< /S /P /Pg 3 0 R /K 9 >> << /S /Private /Pg 3 0 R /K 18 >>] >>] >> 10] >> "+
			// 13: P with visible before, empty Private item, visible after.
			"<< /S /P /Pg 3 0 R /K [11 << /S /Private /Pg 3 0 R /K 12 >> 13] >> "+
			// 15: Ordinary P with inline Span + whitespace-only MCID + visible word (control).
			"<< /S /P /Pg 3 0 R /K [14 << /S /Span /Pg 3 0 R /K 15 >> 16 17] >> "+
			// 17: P with Private at end after visible text.
			"<< /S /P /Pg 3 0 R /K [19 << /S /Secret /Pg 3 0 R /K 20 >>] >>"+
			"] >>",
		content))

	byPath := map[string]*Element{}
	for _, e := range tree.Elements {
		l, _ := locate(t, e)
		byPath[l.StructPath] = e
	}

	wantText := map[string]struct{ text, under string }{
		"/Document[1]/H1[1]":                                       {"Public Heading", ""},
		"/Document[1]/H1[1]/Private[1]":                            {"", "Public Heading"},
		"/Document[1]/H1[1]/Private[1]/P[1]":                       {"", "Public Heading"},
		"/Document[1]/P[1]":                                        {"Before After", "Public Heading"},
		"/Document[1]/P[1]/Private[1]":                             {"", "Public Heading"},
		"/Document[1]/P[2]":                                        {"", "Public Heading"},
		"/Document[1]/P[2]/Private[1]":                             {"", "Public Heading"},
		"/Document[1]/P[3]":                                        {"VisibleTail", "Public Heading"},
		"/Document[1]/P[3]/InnerSecret[1]":                         {"", "Public Heading"},
		"/Document[1]/P[3]/InnerSecret[1]/MappedDiv[1]":            {"", "Public Heading"},
		"/Document[1]/P[3]/InnerSecret[1]/MappedDiv[1]/P[1]":       {"", "Public Heading"},
		"/Document[1]/P[3]/InnerSecret[1]/MappedDiv[1]/Private[1]": {"", "Public Heading"},
		"/Document[1]/P[4]":                                        {"BeforeEmpty AfterEmpty", "Public Heading"},
		"/Document[1]/P[5]":                                        {"Region Word", "Public Heading"},
		"/Document[1]/P[6]":                                        {"StartVisible", "Public Heading"},
		"/Document[1]/P[6]/Secret[1]":                              {"", "Public Heading"},
	}
	for path, want := range wantText {
		e := byPath[path]
		if e == nil {
			t.Fatalf("missing element %s", path)
		}
		l, _ := locate(t, e)
		if l.Text != want.text || l.Under != want.under {
			t.Errorf("%s: got Text=%q Under=%q, want Text=%q Under=%q", path, l.Text, l.Under, want.text, want.under)
		}
	}

	// Content.Locate withholds text for content inside Private or role-aliased Private,
	// and still omits Private text from Location.Under for visible content items.
	for _, path := range []string{
		"/Document[1]/H1[1]/Private[1]",
		"/Document[1]/H1[1]/Private[1]/P[1]",
		"/Document[1]/P[3]/InnerSecret[1]",
		"/Document[1]/P[3]/InnerSecret[1]/MappedDiv[1]/P[1]",
	} {
		e := byPath[path]
		if len(e.Content) == 0 {
			t.Fatalf("%s has no content", path)
		}
		l, _ := locate(t, e.Content[0])
		if l.Text != "" || l.Under != "Public Heading" || l.Page != 1 {
			t.Errorf("Content.Locate(%s): got %+v", path, l)
		}
	}
	if l, _ := locate(t, byPath["/Document[1]/P[1]"].Content[0]); l.Text != "Before" || l.Under != "Public Heading" {
		t.Errorf("visible Content.Locate: got %+v", l)
	}

	// HasText, ShowsOwn, Page, StructPath, MCIDs, and Identity remain unchanged for Private
	// and private-only ancestors.
	priv := byPath["/Document[1]/H1[1]/Private[1]"]
	if got, err := priv.HasText(t.Context()); err != nil || got != Present {
		t.Errorf("Private.HasText: got %v, %v, want Present", got, err)
	}
	if got, err := priv.ShowsOwn(t.Context()); err != nil || got != ShowsContent {
		t.Errorf("Private.ShowsOwn: got %v, %v, want ShowsContent", got, err)
	}
	if l, id := locate(t, priv); l.Page != 1 || !slices.Equal(l.MCIDs, []int{1}) || noContent(id) || id.MayMove {
		t.Errorf("Private location/identity changed: %+v %+v", l, id)
	}
	privOnly := byPath["/Document[1]/P[2]"]
	if got, err := privOnly.HasText(t.Context()); err != nil || got != Present {
		t.Errorf("private-only P.HasText: got %v, %v, want Present", got, err)
	}
	if l, id := locate(t, privOnly); l.Page != 1 || noContent(id) || id.MayMove {
		t.Errorf("private-only P location/identity changed: %+v %+v", l, id)
	}
}

// A heading whose only content is in Private quotes empty Location.Text and Location.Under.
func TestLocatePrivateOnlyHeading(t *testing.T) {
	content := mark(0, show("Intro")) + mark(1, show("SecretHeading")) + mark(2, show("Body"))
	tree := readTree(t, document(
		"/K [<< /S /H1 /Pg 3 0 R /K 0 >> << /S /H2 /Pg 3 0 R /K << /S /Private /Pg 3 0 R /K 1 >> >> << /S /P /Pg 3 0 R /K [2 -1] >>]",
		content))
	h2, p := tree.Children[1], tree.Children[2]
	if l, _ := locate(t, h2); l.Text != "" || l.Under != "Intro" {
		t.Errorf("private-only H2: got %+v", l)
	}
	if l, _ := locate(t, p); l.Text != "Body" || l.Under != "" {
		t.Errorf("P under private-only H2: got %+v", l)
	}
	// DroppedContent under a private-only heading quotes empty Text and Under.
	if l, _ := locate(t, p.DroppedContent()); l.Text != "" || l.Under != "" {
		t.Errorf("DroppedContent under private-only H2: got %+v", l)
	}

	// Annot.Locate delegates to its enclosing element, so it also omits Private text
	// from Location.Text and Location.Under.
	annotData := pdftest.Annotated(
		"/K << /S /Document /K ["+
			"<< /S /H1 /Pg 4 0 R /K [0 << /S /Private /Pg 4 0 R /K 1 >> 2] >> "+
			"<< /S /Link /Pg 4 0 R /K [3 << /S /Private /Pg 4 0 R /K 4 >> 5 << /Type /OBJR /Pg 4 0 R /Obj 6 0 R >>] >>"+
			"] >>",
		[]string{"/Contents 5 0 R /Resources << /Font << /F 7 0 R >> >> /Annots [6 0 R]"},
		pdftest.Stream("", mark(0, show("Docs"))+mark(1, show("HeadSecret"))+mark(2, show("Index"))+
			mark(3, show("Open"))+mark(4, show("LinkSecret"))+mark(5, show("now"))),
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 0 >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	)
	annotDoc, err := Open(t.Context(), annotData)
	if err != nil {
		t.Fatal(err)
	}
	annots, err := annotDoc.Annotations(t.Context())
	if err != nil || len(annots) != 1 {
		t.Fatalf("annotations: %v %+v", err, annots)
	}
	if l, _ := locate(t, annots[0]); l.Text != "Open now" || l.Under != "Docs Index" {
		t.Errorf("Annot.Locate: got Text=%q Under=%q, want %q / %q", l.Text, l.Under, "Open now", "Docs Index")
	}
}

// Elements of unknown type, unmapped roles, and role-map loops are not mislabeled as
// definitely Private; only a definite Private ancestor withholds text below an unknown element.
func TestLocateDoesNotMislabelUnknownAsPrivate(t *testing.T) {
	content := mark(0, show("UnknownOwn")) + mark(1, show("UnderUnknown")) +
		mark(2, show("PrivateInUnknown")) + mark(3, show("UnknownInPrivate")) +
		mark(4, show("UnmappedText")) + mark(5, show("LoopText"))
	tree := readTree(t, document(
		"/RoleMap << /A /B /B /A >> "+
			"/K ["+
			"<< /Pg 3 0 R /K [0 << /S /P /Pg 3 0 R /K 1 >> << /S /Private /Pg 3 0 R /K 2 >>] >> "+
			"<< /S /Private /Pg 3 0 R /K << /Pg 3 0 R /K << /S /P /Pg 3 0 R /K 3 >> >> >> "+
			"<< /S /Mystery /Pg 3 0 R /K 4 >> "+
			"<< /S /A /Pg 3 0 R /K 5 >>"+
			"]",
		content))
	unk := tree.Children[0]
	underUnk := unk.Children[0]
	privInUnk := unk.Children[1]
	unkInPriv := tree.Children[1].Children[0]
	underUnkInPriv := unkInPriv.Children[0]
	unmapped := tree.Children[2]
	looped := tree.Children[3]

	if !unk.TypeUnknown() || !underUnk.Hidden() {
		t.Fatalf("unexpected setup: TypeUnknown=%v Hidden=%v", unk.TypeUnknown(), underUnk.Hidden())
	}
	if l, _ := locate(t, unk); l.Text != "UnknownOwn UnderUnknown" {
		t.Errorf("unknown element: got %q, want %q", l.Text, "UnknownOwn UnderUnknown")
	}
	if l, _ := locate(t, underUnk); l.Text != "UnderUnknown" {
		t.Errorf("child of unknown element: got %q, want %q", l.Text, "UnderUnknown")
	}
	if l, _ := locate(t, privInUnk); l.Text != "" {
		t.Errorf("Private inside unknown element: got %q, want empty", l.Text)
	}
	if l, _ := locate(t, unkInPriv); l.Text != "" {
		t.Errorf("unknown element inside Private: got %q, want empty", l.Text)
	}
	if l, _ := locate(t, underUnkInPriv); l.Text != "" {
		t.Errorf("child of unknown element inside Private: got %q, want empty", l.Text)
	}
	if l, _ := locate(t, unmapped); l.Text != "UnmappedText" {
		t.Errorf("unmapped role: got %q, want %q", l.Text, "UnmappedText")
	}
	if l, _ := locate(t, looped); l.Text != "LoopText" {
		t.Errorf("role-map loop: got %q, want %q", l.Text, "LoopText")
	}

	// Wrong-type RoleMap makes types unknown, not definitely Private.
	badMapTree := readTree(t, document("/RoleMap 123 /K << /S /P /Pg 3 0 R /K 0 >>", mark(0, show("StillVisible"))))
	if p := badMapTree.Children[0]; !p.TypeUnknown() {
		t.Fatalf("expected TypeUnknown with wrong-type RoleMap")
	} else if l, _ := locate(t, p); l.Text != "StillVisible" {
		t.Errorf("element with unknown RoleMap: got %q, want %q", l.Text, "StillVisible")
	}
}

// MaxLocationText, undecodable text, cancellation/retry, and bounded work with many Private items.
func TestLocatePrivateLimitsAndCancellation(t *testing.T) {
	// 59 runes + Private + visible text: separator space lands at rune 60 and trims back to 59.
	// Undecodable glyphs (U+FFFD) beside Private preserve all-U+FFFD -> "" and mixed -> "\ufffd ok".
	fiftyNine := strings.Repeat("a", 59)
	tree := readTree(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Resources << /Font << /F 5 0 R /U 7 0 R >> >> >>",
		"<< /Type /StructTreeRoot /K [" +
			"<< /S /P /Pg 3 0 R /K [0 << /S /Private /Pg 3 0 R /K 1 >> 2] >> " +
			"<< /S /P /Pg 3 0 R /K [3 << /S /Private /Pg 3 0 R /K 4 >>] >> " +
			"<< /S /P /Pg 3 0 R /K [5 << /S /Private /Pg 3 0 R /K 6 >> 7] >>" +
			"] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		pdftest.Stream("", mark(0, show(fiftyNine))+mark(1, show("Secret1"))+mark(2, show("tail"))+
			mark(3, "BT /U 9 Tf (x) Tj ET")+mark(4, show("Secret2"))+
			mark(5, "BT /U 9 Tf (y) Tj ET")+mark(6, show("Secret3"))+mark(7, show("ok"))),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Custom /Encoding << /Type /Encoding /Differences [120 /UnmappedX 121 /UnmappedY] >> >>",
	}))
	if l, _ := locate(t, tree.Children[0]); l.Text != fiftyNine {
		t.Errorf("limit boundary: got %q (%d), want %q", l.Text, len(l.Text), fiftyNine)
	}
	if l, _ := locate(t, tree.Children[1]); l.Text != "" {
		t.Errorf("undecodable + Private: got %q, want empty", l.Text)
	}
	if l, _ := locate(t, tree.Children[2]); l.Text != "\ufffd ok" {
		t.Errorf("undecodable + Private + ok: got %q, want %q", l.Text, "\ufffd ok")
	}

	// Cancellation on first Locate leaves tree.places nil; retry succeeds with Private withheld.
	data := document("/K << /S /P /Pg 3 0 R /K [0 << /S /Private /Pg 3 0 R /K 1 >> 2] >>",
		mark(0, show("Alpha"))+mark(1, show("Secret"))+mark(2, show("Beta")))
	retryTree := readTree(t, data)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if l, id, err := retryTree.Children[0].Locate(cancelled); !errors.Is(err, context.Canceled) || l.On != "" || id.N != 0 || retryTree.places != nil {
		t.Fatalf("cancelled: got %+v %+v %v places=%v", l, id, err, retryTree.places)
	}
	if l, _ := locate(t, retryTree.Children[0]); l.Text != "Alpha Beta" {
		t.Errorf("retry after cancel: got %q, want %q", l.Text, "Alpha Beta")
	}

	// Bounded rendering: many Private items inside nested ancestors must not become quadratic.
	const (
		privCount = 5_000
		ancestors = 100
	)
	var privKids strings.Builder
	for i := range privCount {
		fmt.Fprintf(&privKids, "<< /S /Private /Pg 3 0 R /K %d >> ", i)
	}
	// Wrap in 100 indirect nested Div ancestors (objects 10..109), each covering all
	// 5,000 Private items plus one visible item at the end.
	objects := make([]string, 0, ancestors)
	for i := range ancestors - 1 {
		objects = append(objects, fmt.Sprintf("<< /S /Div /K %d 0 R >>", 11+i))
	}
	objects = append(objects, fmt.Sprintf("<< /S /Div /K [%s<< /S /P /Pg 3 0 R /K %d >>] >>", privKids.String(), privCount))
	var manyContent strings.Builder
	manyContent.WriteString(mark(0, show("Secret")))
	manyContent.WriteString(mark(privCount, show("VisibleEnd")))
	bigTree := readTree(t, document("/K 10 0 R", manyContent.String(), objects...))
	start := time.Now()
	for _, e := range bigTree.Elements {
		l, _ := locate(t, e)
		if e.Type == "Div" && l.Text != "VisibleEnd" {
			t.Fatalf("ancestor Div: got %q, want %q", l.Text, "VisibleEnd")
		}
		if e.Type == "Private" && l.Text != "" {
			t.Fatalf("Private: got %q, want empty", l.Text)
		}
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("locating %d elements took %v", len(bigTree.Elements), took)
	}
}

func TestIdentityOfEncryptedFile(t *testing.T) {
	plain := document("/K [<< /S /Figure /ID (a) /Pg 3 0 R /K 0 >> << /S /P /ID (p) /Pg 3 0 R /K 1 >>]", mark(0, "/X Do")+mark(1, show("abc")), grayImage("abc"))
	encrypted, err := pdftest.EncryptWithAESPasswords(t.Context(), plain, "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := identities(t, encrypted), identities(t, plain); !reflect.DeepEqual(got, want) || len(got) != 2 {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestLongPaths(t *testing.T) {
	name := strings.Repeat("Long", 30)
	var deep strings.Builder
	for i := range 200 {
		fmt.Fprintf(&deep, "<< /S /%s /K [ %d 0 R ] >>\n", name, i+11)
	}
	objects := strings.Split(strings.TrimSpace(deep.String()), "\n")
	figures := strings.Repeat("<< /S /Figure >> ", 7_500)
	objects = append(objects, "[ 211 0 R 212 0 R ]", "[ "+figures+"]", "[ "+figures+"]")
	tree := readTree(t, document("/K 10 0 R", "", objects...))
	result := rule.Result{RuleID: "sample-rule", Outcome: rule.OutcomeFail}
	for _, e := range tree.Elements {
		result.Counts.Failed++
		result.Findings = append(result.Findings, rule.Finding{
			RuleID: "sample-rule", Outcome: rule.OutcomeFail, Code: "sample", Message: "Sample.", Target: e,
		})
	}
	start := time.Now()
	if err := result.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	t.Logf("took %v", took)
	if took > 10*time.Second { // the host may be busy
		t.Errorf("took %v", took)
	}
	if len(result.Findings) != 15_200 {
		t.Fatalf("got %d findings", len(result.Findings))
	}
	// 8 steps have at most 1,000 characters, 9 have more.
	if l := result.Findings[7].Location; len(l.StructPath) != 8*(len(name)+4) {
		t.Errorf("got %+v", l)
	}
	if l := result.Findings[8].Location; l.StructPath != "" || l.Object != "18 0 R" {
		t.Errorf("got %+v", l)
	}
	if f := result.Findings[15_199]; f.Location.On != rule.OnUnknown || f.Location.Why != "path-too-long" || !f.IDMayMove {
		t.Errorf("got %+v", f)
	}
}

func TestElementIDLength(t *testing.T) {
	for _, test := range []struct{ id, want string }{
		{"()", "<>"},
		{"(" + strings.Repeat("a", 256) + ")", strings.Repeat("a", 256)},
		{"(" + strings.Repeat("a", 257) + ")", ""},
		{"<" + strings.Repeat("FF", 127) + ">", "<" + strings.Repeat("FF", 127) + ">"},
		{"<" + strings.Repeat("FF", 128) + ">", ""},
	} {
		tree := readTree(t, document("/K << /S /P /ID "+test.id+" >>", ""))
		if l, _ := locate(t, tree.Children[0]); l.ElementID != test.want {
			t.Errorf("%s: got %q", test.id, l.ElementID)
		}
	}
}

// A stopped read must not leave half an answer behind.
func TestLocateStopped(t *testing.T) {
	data := document("/K << /S /P /Pg 3 0 R /K 0 >>", mark(0, show("abc")))
	want, wantID := locate(t, readTree(t, data).Children[0])
	e := readTree(t, data).Children[0]
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	late, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for _, test := range []struct {
		ctx  context.Context
		want error
	}{{cancelled, context.Canceled}, {late, context.DeadlineExceeded}} {
		if l, id, err := e.Locate(test.ctx); !errors.Is(err, test.want) || l.On != "" || id.N != 0 || e.tree.places != nil {
			t.Errorf("got %+v, %+v, %v", l, id, err)
		}
	}
	if l, id := locate(t, e); !reflect.DeepEqual(l, want) || id != wantID {
		t.Errorf("got %+v, %+v after a stop", l, id)
	}
	// A time limit inside the reader ends without ctx being done.
	src := source{ctx: t.Context()}
	src.note(fmt.Errorf("read page 2: %w", context.DeadlineExceeded))
	if err := src.stopped(); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

// longDocument has more text than the content reader takes in one call, and
// more elements than its structure walk.
func longDocument(pages, paragraphs int) []byte {
	return documentWithPages(pages, func(page int) (texts []string) {
		for i := range paragraphs {
			texts = append(texts, fmt.Sprintf("Paragraph %d on page %d", i, page))
		}
		return texts
	})
}

// documentWithPages makes a paragraph of each text of a page.
func documentWithPages(pages int, texts func(page int) []string) []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R >>", "", "", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"}
	var kids, elements []string
	first := len(objects) + 1 + 2*pages
	for p := range pages {
		var content strings.Builder
		for i, text := range texts(p) {
			content.WriteString(mark(i, show(text)))
			elements = append(elements, fmt.Sprintf("<< /S /P /P 3 0 R /Pg %d 0 R /K %d >>", len(objects)+1, i))
		}
		kids = append(kids, fmt.Sprintf("%d 0 R", len(objects)+1))
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R /Resources << /Font << /F 4 0 R >> >> >>", len(objects)+2), pdftest.Stream("", content.String()))
	}
	refs := make([]string, len(elements))
	for i := range elements {
		refs[i] = fmt.Sprintf("%d 0 R", first+i)
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 200 200] >>", strings.Join(kids, " "), pages)
	objects[2] = fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] >>", strings.Join(refs, " "))
	return pdftest.Serialize(append(objects, elements...))
}

// A long document whose pages the content reader can only take a few at a time,
// and one with a page in front that needs a call of its own.
func TestLongDocumentWithMuchText(t *testing.T) {
	text := strings.Repeat("ordinary words of text ", 12)
	for _, first := range []int{0, 250} {
		data := documentWithPages(500, func(page int) []string {
			n := 30
			if page == 0 {
				n += first
			}
			return slices.Repeat([]string{text}, n)
		})
		tree := readTree(t, data)
		empty := 0
		for _, e := range tree.Elements {
			if l, _ := locate(t, e); l.Text == "" {
				empty++
			}
		}
		if len(tree.Elements) != 500*30+first || empty > 0 {
			t.Errorf("%d of %d elements have no text", empty, len(tree.Elements))
		}
	}
}

func TestLongDocument(t *testing.T) {
	tree := readTree(t, longDocument(240, 50))
	if len(tree.Elements) != 12_000 || tree.Gap() != nil {
		t.Fatalf("got %d elements, gap %+v", len(tree.Elements), tree.Gap())
	}
	for i, e := range tree.Elements {
		l, id := locate(t, e)
		if l.Text != fmt.Sprintf("Paragraph %d on page %d", i%50, i/50) || l.Page != i/50+1 || id.N != 1 || id.MayMove {
			t.Fatalf("element %d: got %+v %+v", i, l, id)
		}
	}
}

func TestDigest(t *testing.T) {
	of := func(units ...uint32) (d digest) {
		for _, unit := range units {
			d.add(unit)
		}
		return d
	}
	units := []uint32{0, 0, 1 << 31, 1<<32 - 1, 65, 0, 7}
	all := of(units...)
	for i := range units {
		for j := i; j <= len(units); j++ {
			if got := of(units[:j]...).after(of(units[:i]...)); got != of(units[i:j]...) {
				t.Errorf("[%d:%d]: got %+v", i, j, got)
			}
		}
		if got := of(units[:i]...).join(of(units[i:]...)); got != all {
			t.Errorf("joined at %d: got %+v", i, got)
		}
	}
	seen := []digest{of(), of(0), of(0, 0), of(1), of(0, 1), of(1, 0)}
	for i, d := range seen {
		if slices.Index(seen, d) != i {
			t.Errorf("sequence %d has the digest of another one", i)
		}
	}
}

func TestHasText(t *testing.T) {
	content := mark(0, show("Sales")) + mark(6, show("b")) + mark(1, show("  ")) + mark(2, "/X Do") + mark(3, show("a")+" /Lost Do") + mark(4, "/Lost Do")
	tree := readTree(t, document("/K [<< /S /Div /K << /S /P /Pg 3 0 R /K 0 >> >> "+
		"<< /S /P /Pg 3 0 R /K 1 >> << /S /P /Pg 3 0 R /K 2 >> << /S /P >> << /S /P /Pg 3 0 R /K 3 >> << /S /P /Pg 3 0 R /K 4 >> << /S /P /K 5 >> "+
		"<< /S /P /Pg 3 0 R /K [2 -1] >> << /S /P /K << /S /Span /K << /Type /MCR /MCID (x) >> >> >> << /S /P /Pg 3 0 R /K [6 -1] >>]",
		content, grayImage("abc")))
	want := []State{Present, Absent, Absent, Absent, Present, Unknown, Unknown, Unknown, Unknown, Present}
	for i, e := range tree.Children {
		if got, err := e.HasText(t.Context()); got != want[i] || err != nil {
			t.Errorf("element %d: got %v, %v, want %v", i, got, err, want[i])
		}
	}
}

func TestShowsOwn(t *testing.T) {
	const lines = "0 0 9 9 re f"
	content := mark(0, show("Sales")) + mark(1, show("  ")) + mark(2, "/X Do") + mark(3, lines) + mark(5, lines) + mark(6, "BT /G 9 Tf ( ) Tj ET") + mark(7, show("a")+" BT /G 9 Tf (b) Tj ET") +
		mark(8, "f") + mark(9, "/S sh")
	tree := readTree(t, document("/K [<< /S /TR /Pg 3 0 R /K [<< /S /TD /Pg 3 0 R /K 0 >> 1] >> << /S /TR /Pg 3 0 R /K [<< /S /TD >> 3 2] >> "+
		"<< /S /P /Pg 3 0 R /K 5 >> << /S /P /K 4 >> << /S /P /Pg 3 0 R /K 0 >> << /S /P >> << /S /P /Pg 3 0 R /K 6 >> << /S /P /Pg 3 0 R /K 7 >> "+
		"<< /S /P /Pg 3 0 R /K 8 >> << /S /P /Pg 3 0 R /K 9 >>]",
		content, grayImage("abc")))
	want := []Shown{ShowsNothing, ShowsContent, ShowsDrawing, ShowsUnread, ShowsUnread, ShowsNothing, ShowsUnread, ShowsContent, ShowsDrawing, ShowsDrawing} // the row before has the text
	for i, e := range tree.Children {
		if got, err := e.ShowsOwn(t.Context()); got != want[i] || err != nil {
			t.Errorf("element %d: got %v, %v, want %v", i, got, err, want[i])
		}
	}
}

// A content item is located by itself, but in the element that has it.
func TestLocateContent(t *testing.T) {
	const unread = "BT /G 9 Tf (b) Tj ET"
	long := strings.Repeat("word ", 20)
	content := mark(0, show("Item")) + mark(1, show(" ")) + mark(2, show("Loose")) + mark(3, unread) + mark(4, "0 0 9 9 re f") + mark(5, show(long)) + mark(6, "/X Do")
	form := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /Font << /F 5 0 R >> >>", mark(7, show("Inside")))
	deep := strings.Repeat("<< /S /"+strings.Repeat("x", 100)+" /K ", 11)
	for _, test := range []struct {
		name, kids string
		shown      Shown
		want       rule.Location
	}{
		{"text after a blank", "1 2 2", ShowsContent, rule.Location{Page: 1, Text: "Loose", MCIDs: []int{2}}},
		{"text after a drawing and an unread item", "4 3 2", ShowsContent, rule.Location{Page: 1, Text: "Loose", MCIDs: []int{2}}},
		{"unread after a blank and a drawing", "1 4 3", ShowsUnread, rule.Location{Page: 1, MCIDs: []int{3}}},
		{"drawing after a blank", "1 4", ShowsDrawing, rule.Location{Page: 1, MCIDs: []int{4}}},
		{"long text", "1 5", ShowsContent, rule.Location{Page: 1, Text: strings.TrimSpace(long[:60]), MCIDs: []int{5}}},
		{"text in a form", "1 << /Type /MCR /Pg 3 0 R /Stm 10 0 R /MCID 7 >>", ShowsContent, rule.Location{Page: 1, Text: "Inside"}},
		{"annotation", "1 << /Type /OBJR /Pg 3 0 R /Obj 11 0 R >>", ShowsContent, rule.Location{Page: 1}},
		{"only a blank", "1", ShowsNothing, rule.Location{}},
	} {
		tree := readTree(t, document("/K << /S /L /Pg 3 0 R /K [<< /S /LI /Pg 3 0 R /K 0 >> "+test.kids+"] >>", content, form, "<< /Type /Annot /Subtype /Link /Rect [0 0 9 9] >>"))
		e := tree.Children[0]
		shown, item, err := e.ShowsOwnIn(t.Context())
		if err != nil || shown != test.shown || (item == nil) != (shown == ShowsNothing) {
			t.Errorf("%s: got %v, %v, %v", test.name, shown, item, err)
			continue
		}
		if item == nil {
			continue
		}
		test.want.On, test.want.StructPath = rule.OnElement, "/L[1]"
		_, elementID := locate(t, e)
		if l, id := locate(t, item); !reflect.DeepEqual(l, test.want) || id != elementID {
			t.Errorf("%s:\n got %+v, %+v\nwant %+v, %+v", test.name, l, id, test.want, elementID)
		}
	}

	// The page of the element, or of another item, is not that of an item without one.
	for _, test := range []struct {
		name, root string
		want       rule.Location
	}{
		{"no page", "/K << /S /L /K [<< /S /LI /Pg 3 0 R /K 0 >> << /Type /MCR /Pg 3 0 R /MCID 1 >> 2] >>", rule.Location{On: rule.OnElement, StructPath: "/L[1]"}},
		{"no page and a long path", "/K " + deep + "[<< /Type /MCR /Pg 3 0 R /MCID 1 >> 2]" + strings.Repeat(" >>", 11), rule.Location{On: rule.OnUnknown, Why: "path-too-long"}},
	} {
		e := readTree(t, document(test.root, content)).Children[0]
		for len(e.Content) == 0 {
			e = e.Children[0]
		}
		shown, item, err := e.ShowsOwnIn(t.Context())
		if err != nil || shown != ShowsUnread {
			t.Fatalf("%s: got %v, %v", test.name, shown, err)
		}
		if l, _ := locate(t, item); !reflect.DeepEqual(l, test.want) {
			t.Errorf("%s: got %+v, want %+v", test.name, l, test.want)
		}
	}

	e := readTree(t, document("/K << /S /L /Pg 3 0 R /K 2 >>", content)).Children[0]
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if l, id, err := e.Content[0].Locate(cancelled); !errors.Is(err, context.Canceled) || l.On != "" || id.N != 0 {
		t.Errorf("got %+v, %+v, %v after a stop", l, id, err)
	}
}

// A damaged reference to content is not in Content, but it is not forgotten.
func TestDroppedContent(t *testing.T) {
	content := mark(0, show("Item")) + mark(1, show(" ")) + mark(2, show("Loose"))
	for kids, want := range map[string]bool{
		"(x)": true, "/x": true, "true": true, "1.5": true, "-1": true, "1 -1 (x)": true, "[1 [-1]]": true,
		"<< /Type /MCR /Pg 3 0 R >>": true, "<< /Type /MCR /MCID -1 >>": true, "<< /Type /MCR /MCID (x) >>": true,
		"<< /Type /MCR /MCID 1 /MCID 2 >>": true, "<< /Type /MCR /MCID 2 /Stm 3 0 R >>": true,
		// These are content, although it cannot be read, or no content.
		"": false, "1": false, "null": false, "7": false, "<< /Type /OBJR >>": false, "<< /Type /MCR /Pg 7 /MCID 2 >>": false,
		"<< /S /P /Pg 3 0 R /K -1 >>": false, "<< /Type /Other >>": false, "13 0 R 13 0 R": false,
	} {
		e := readTree(t, document("/K << /S /L /Pg 3 0 R /K [<< /S /LI /Pg 3 0 R /K 0 >> "+kids+"] >>", content, "null", "null", "null", "<< /S /LI >>")).Children[0]
		dropped := e.DroppedContent()
		if (dropped != nil) != want {
			t.Errorf("%s: got %v, want %v", kids, dropped, want)
		}
		if !want || dropped == nil {
			continue
		}
		if shown, err := e.ShowsOwn(t.Context()); shown != ShowsNothing || err != nil {
			t.Errorf("%s: shows %v, %v", kids, shown, err)
		}
		_, elementID := locate(t, e)
		if l, id := locate(t, dropped); !reflect.DeepEqual(l, rule.Location{On: rule.OnElement, StructPath: "/L[1]"}) || id != elementID {
			t.Errorf("%s: got %+v, %+v", kids, l, id)
		}
	}
	// The root has no content, damaged or not.
	for _, kid := range []string{"-1", "(x)", "<< /Type /MCR >>", "<< /Type /MCR /MCID 1 /Stm 3 0 R >>"} {
		if tree := readTree(t, document("/K ["+kid+" << /S /L >>]", content)); len(tree.Elements) != 1 || tree.Elements[0].DroppedContent() != nil || tree.Gap() == nil {
			t.Errorf("%s in the root: got %+v", kid, tree.Elements)
		}
	}
}

func TestMCIDsOnKeepsTheFirst(t *testing.T) {
	// Content in a form, on another page and of another kind does not count.
	other := []*Content{{Kind: MarkedContent, Page: 1, MCID: 7000, Stream: &pdf.Ref{Object: 10}},
		{Kind: MarkedContent, Page: 2, MCID: 8000}, {Kind: Annotation, Page: 1}}
	own := func(n int) []*Content {
		var content []*Content
		for i := range n {
			content = append(content, &Content{Kind: MarkedContent, Page: 1, MCID: i})
		}
		return content
	}
	tests := []struct {
		name      string
		content   []*Content
		want      int
		truncated bool
	}{
		{"none", other, 0, false},
		{"one short", own(99), 99, false},
		{"full", own(100), 100, false},
		{"full, more elsewhere", slices.Concat(other, own(100), other), 100, false},
		{"one more", own(101), 100, true},
		{"one more after other content", slices.Concat(own(100), other, own(1)), 100, true},
		{"many", slices.Concat(other, own(1000)), 100, true},
	}
	for _, test := range tests {
		ids, truncated := mcidsOn(1, test.content)
		var want []int
		for id := range test.want {
			want = append(want, id)
		}
		if !slices.Equal(ids, want) || truncated != test.truncated {
			t.Errorf("%s: got %d mcids %v, truncated %v", test.name, len(ids), ids, truncated)
		}
	}
}

// The content reader remarks on an MCID that a page uses twice, but reads on. What
// follows on the page, here also in its next stream, belongs to its element.
func TestContentAfterRepeatedMCID(t *testing.T) {
	content := func(mcid int, text string) string {
		return fmt.Sprintf("/P << /MCID %d >> BDC BT /F1 12 Tf (%s) Tj ET EMC ", mcid, text)
	}
	tree := readTree(t, pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << /Font << /F1 7 0 R >> >> /Contents [4 0 R 5 0 R] >>",
		pdftest.Stream("", content(0, "One")+content(0, "Two")+content(1, "Same stream")),
		pdftest.Stream("", content(2, "Next stream")),
		"<< /Type /StructTreeRoot /K [<< /S /P /Pg 3 0 R /K 1 >> << /S /P /Pg 3 0 R /K 2 >>] >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	}))
	for i, want := range []string{"Same stream", "Next stream"} {
		if l, id := locate(t, tree.Children[i]); l.Text != want || id.MayMove {
			t.Errorf("element %d: got %+v %+v, want the text %q", i+1, l, id, want)
		}
	}
}

func (r *passageReader) read(pages []pdf.Page) error {
	return readTogether(r.ctx, r.doc, r.batches(pages))
}
