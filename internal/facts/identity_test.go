package facts

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// node is an element of a small document: its type, its name in the test, and either
// what its marked content paints or its children.
type node struct {
	kind, name, content string
	kids                []node
}

func text(kind, name, s string) node { return node{kind: kind, name: name, content: show(s)} }

func group(kind, name string, kids ...node) node { return node{kind: kind, name: name, kids: kids} }

// written makes a document of the nodes, with an image of its own for each of /X and /Y.
func written(nodes []node) []byte {
	var content strings.Builder
	mcid := 0
	var element func(n node) string
	element = func(n node) string {
		s := fmt.Sprintf("<< /S /%s /ID (%s) /Pg 3 0 R /K [", n.kind, n.name)
		if n.content != "" {
			content.WriteString(mark(mcid, n.content))
			s += fmt.Sprint(mcid)
			mcid++
		}
		for _, kid := range n.kids {
			s += element(kid)
		}
		return s + "] >>"
	}
	kids := ""
	for _, n := range nodes {
		kids += element(n)
	}
	return document("/K ["+kids+"]", content.String(), grayImage("abc"), grayImage("abd"))
}

const line = "0 0 9 0 re f"

// sample has a table with equal and empty cells, equal headings, and figures without
// anything around them that is unique.
func sample() []node {
	row := func(name, head string, cells ...string) node {
		r := group("TR", name, text("TD", name+"1", head))
		for i, cell := range cells {
			c := node{kind: "TD", name: fmt.Sprint(name, i+2)}
			if cell != "" {
				c.content = show(cell)
			}
			r.kids = append(r.kids, c)
		}
		return r
	}
	return []node{
		text("P", "intro", "Welcome"), {kind: "Figure", name: "line", content: line},
		text("H2", "north", "North"), text("H3", "details", "Details"), {kind: "Figure", name: "icon", content: "/X Do"},
		text("H2", "south", "South"), text("H3", "details2", "Details"), {kind: "Figure", name: "icon2", content: "/X Do"},
		group("Table", "table", row("a", "Service", "Plan", ""), row("b", "Dentist", "Yes", ""), row("c", "Optician", "Yes", ""),
			row("d", "", "", ""), row("e", "Pharmacy", "", "Yes")),
		text("P", "end", "Goodbye"), {kind: "Figure", name: "photo", content: "/Y Do"}, {kind: "Figure", name: "line2", content: line},
	}
}

// edit returns the nodes after f changed the one with this name. An f that returns
// nothing removes it.
func edit(nodes []node, name string, f func(node) []node) []node {
	var out []node
	for _, n := range nodes {
		n.kids = edit(n.kids, name, f)
		if n.name == name {
			out = append(out, f(n)...)
		} else {
			out = append(out, n)
		}
	}
	return out
}

// A repair or an edit must not make other findings look new, and never give the ID of
// one element to another.
func TestIdentityAfterAnEdit(t *testing.T) {
	kind := func(kind string) func(node) []node {
		return func(n node) []node { n.kind = kind; return []node{n} }
	}
	remove := func(node) []node { return nil }
	before := func(added ...node) func(node) []node {
		return func(n node) []node { return append(slices.Clone(added), n) }
	}
	write := func(s string) func(node) []node {
		return func(n node) []node { n.content = show(s); return []node{n} }
	}
	old := identities(t, written(sample()))
	for _, test := range []struct {
		name, at string
		change   func(node) []node
		// lost has the unchanged elements that get another identity.
		lost string
	}{
		{"a data cell becomes a header", "b1", kind("TH"), ""},
		{"an empty data cell becomes a header", "d1", kind("TH"), "c3 d2 d3"},
		{"a heading goes up one level", "south", kind("H1"), ""},
		{"an equal heading goes up one level", "details", kind("H2"), "details2"},
		{"a paragraph becomes a heading", "intro", kind("H1"), ""},
		{"a new parent", "table", func(n node) []node { return []node{group("Sect", "new", n)} }, ""},
		{"a new parent of a figure", "icon", func(n node) []node { return []node{group("Div", "new", n)} }, ""},
		{"a unique figure becomes an artifact", "photo", remove, ""},
		{"an equal figure becomes an artifact", "icon", remove, "icon2"},
		{"an empty row is removed", "d", remove, "c3"},
		{"text before everything", "intro", before(text("P", "new", "News")), ""},
		{"a page number before everything", "intro", before(text("P", "new", "12")), ""},
		{"a figure before an equal one", "north", before(node{kind: "Figure", name: "new", content: "/X Do"}), ""},
		{"a drawing right after an equal one", "north", before(node{kind: "Figure", name: "new", content: line}), "line"},
		{"another drawing", "line", before(node{kind: "Figure", name: "new", content: "0 0 9 9 re f"}), ""},
		{"a row is added", "b", before(group("TR", "new", text("TD", "new1", "Doctor"), text("TD", "new2", "Yes"), node{kind: "TD", name: "new3"})), ""},
		{"other text in a neighbour", "c1", write("Glasses"), "c2 c3 d1 d2 d3"},
		{"a number in a neighbour", "c1", write("Optician 2"), ""},
		{"another element with the text of a neighbour", "intro", before(text("P", "new", "South")), "details details2 icon icon2"},
	} {
		nodes := edit(sample(), test.at, test.change)
		got := identities(t, written(nodes))
		var lost []string
		for name, id := range old {
			now, there := got[name]
			// The content of a parent changes with that of its children.
			same := there && now.Type == id.Type && name != test.at && name != "table" && len(name) > 1
			if now.MayMove, id.MayMove = false, false; same && now != id {
				lost = append(lost, name)
			}
		}
		slices.Sort(lost)
		if s := strings.Join(lost, " "); s != test.lost {
			t.Errorf("%s: %q have another identity, want %q", test.name, s, test.lost)
		}
		seen := map[rule.Identity]string{}
		for name, id := range got {
			if id.MayMove = false; seen[id] != "" {
				t.Errorf("%s: %s and %s have the same identity", test.name, name, seen[id])
			}
			seen[id] = name
		}
		// Here no identity may pass to another element.
		for name, id := range old {
			if id.MayMove = false; seen[id] != "" && seen[id] != name {
				t.Errorf("%s: %s has the identity that %s had", test.name, seen[id], name)
			}
		}
	}
}

func TestIdentityMayMove(t *testing.T) {
	nodes := append(sample(), node{kind: "P", name: "unread", content: "BT /None 9 Tf (a) Tj ET"}, node{kind: "P", name: "empty"})
	var got []string
	for name, id := range identities(t, written(nodes)) {
		if id.MayMove {
			got = append(got, name)
		}
	}
	slices.Sort(got)
	// The others are unique.
	if s := strings.Join(got, " "); s != "a3 b2 b3 c2 c3 d d1 d2 d3 details details2 e2 e3 empty icon icon2 line line2 unread" {
		t.Errorf("got %q", s)
	}
}

// The cell of a new row takes over the ID of the cell below, so both need the flag.
func TestIdentityOfAnEmptyCellAfterANewRow(t *testing.T) {
	row := func(name string) node {
		return group("TR", name, node{kind: "TH", name: name + "1"}, text("TD", name+"2", name))
	}
	old := identities(t, written([]node{group("Table", "table", row("Alpha"), row("Beta"))}))
	now := identities(t, written([]node{group("Table", "table", row("Alpha"), row("New"), row("Beta"))}))
	if below, added := old["Beta1"], now["New1"]; below != added || !added.MayMove || !now["Beta1"].MayMove {
		t.Errorf("got %+v, then %+v", old, now)
	}
}

// Which text an element without content of its own is recognised by.
func TestNeighbour(t *testing.T) {
	letters := func(s string) string {
		var d digest
		for _, r := range s {
			d.add(uint32(r))
		}
		return ", one of 1 after " + d.String()
	}
	empty := node{kind: "TD", name: "it"}
	for name, test := range map[string]struct {
		data []byte
		want string
	}{
		"only letters count":   {written([]node{text("P", "p", "Page 12"), empty}), letters("Page")},
		"no letters":           {written([]node{text("P", "p", "12"), empty}), letters("")},
		"not unique":           {written([]node{text("P", "p", "North"), text("H1", "h", "North 2"), empty}), letters("")},
		"not the text after":   {written([]node{empty, text("P", "p", "North")}), letters("")},
		"not one with others":  {written([]node{group("Sect", "s", empty, text("P", "p", "North"), text("P", "p2", "South"))}), letters("")},
		"not one read in part": {document("/K [<< /S /P /Pg 3 0 R /K [0 << /Type /MCR /Pg 3 0 R /MCID (1) >>] >> << /S /TD /ID (it) >>]", mark(0, show("North"))), letters("")},
		"not a shared one": {document("/K [<< /S /Figure /Pg 3 0 R /K << /Type /OBJR /Obj 10 0 R >> >> << /S /P /Pg 3 0 R /K 0 >> << /S /TD /ID (it) >>]",
			mark(0, "/X Do"), pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", show("North"))), letters("")},
	} {
		if got := identities(t, test.data)["it"].Content; got != test.want {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
	}
	// Its own text counts too, when only its parent has the same.
	ids := identities(t, written([]node{group("P", "outer", text("P", "inner", "North"))}))
	if in, out := ids["inner"], ids["outer"]; !strings.HasSuffix(in.Content, letters("North")) || !strings.HasSuffix(out.Content, letters("")) {
		t.Errorf("a parent and its only child: got %+v and %+v", out, in)
	}
}

// What could not be read may be all that tells the element from another one.
func TestIdentityOfAnElementReadInPart(t *testing.T) {
	for _, content := range []string{show("North"), "/X Do", line} {
		for damaged, want := range map[string]bool{
			"":                              false,
			"<< /Type /MCR /MCID (1) >>":    true,
			"<< /S /Span /K (x) >>":         true,
			"<< /S /Span /Pg 3 0 R /K 1 >>": false,
		} {
			data := document("/K << /S /Figure /ID (it) /Pg 3 0 R /K [0 "+damaged+"] >>", mark(0, content), grayImage("abc"))
			if id := identities(t, data)["it"]; id.MayMove != want || noContent(id) {
				t.Errorf("%q with %q: got %+v", content, damaged, id)
			}
		}
	}
}

func TestDrawing(t *testing.T) {
	of := func(content string) string {
		return identities(t, written([]node{{kind: "Figure", name: "a", content: content}}))["a"].Content
	}
	const shape = "10 10 m 20 10 l 20.5 30 15 30 10 20 c h S 30 30 5 6 re f"
	base := of(shape)
	if !strings.HasPrefix(base, "drawing ") {
		t.Fatalf("got %q", base)
	}
	for name, content := range map[string]string{
		"on another place":    "110 60 m 120 60 l 120.5 80 115 80 110 70 c h S 130 80 5 6 re f",
		"moved by the page":   "q 1 0 0 1 50 50 cm " + shape + " Q",
		"rounded differently": "10.004 10 m 20 10.001 l 20.502 30 15 30 10 20 c h S 30 30 5 6.004 re f",
		"clipped":             "0 0 99 99 re W n " + shape,
		"another colour":      "1 0 0 rg " + shape,
	} {
		if got := of(content); got != base {
			t.Errorf("%s: got %q, want %q", name, got, base)
		}
	}
	if a, b := of("5 5 9 9 re W n /S sh 5 7 m 9 7 l S"), of("25 15 9 9 re W n /S sh 25 17 m 29 17 l S"); a != b {
		t.Errorf("moved with a shading: got %q and %q", a, b)
	}
	if a, b := of("/S sh "+shape), of("/S sh q 0 0 90 90 re W n Q "+shape); a != b {
		t.Errorf("clipped after a shading: got %q and %q", b, a)
	}
	// The difference is on the border between two rounded values, and floating-point
	// numbers do not have it exactly.
	for _, same := range [][]string{
		{"10 9 m 11.005 9 l S", "100 9 m 101.005 9 l S", "0 9 m 1.005 9 l S", "10000000 9 m 10000001.005 9 l S"},
		{"11.005 9 m 10 9 l S", "101.005 9 m 100 9 l S", "0 9 m -1.005 9 l S", "10000001.005 9 m 10000000 9 l S"},
	} {
		for _, content := range same {
			if got, want := of(content), of(same[0]); got != want {
				t.Errorf("%q: got %q, want %q", content, got, want)
			}
		}
	}
	if of("10 9 m 11.004 9 l S") == of("10 9 m 11.006 9 l S") {
		t.Error("two decimals do not count")
	}
	seen := map[string]string{base: "base"}
	for _, content := range []string{
		"10 10 m 20 10 l 20.5 30 15 30 10 20 c h S 30 30 5 7 re f", "10 10 m 20 10 l 20.5 30 15 30 10 20 c h S 31 30 5 6 re f",
		"10 10 m 20 10 l 20.5 30 15 30 10 20 c h f 30 30 5 6 re f", "10 10 m 20 10 l 20.5 30 15 30 10 20 c h S", "/S sh", "f",
		"10 10 m S", "10 10 m 20 20 30 10 v S", "10 10 m 20 20 30 10 y S",
		// The place of what comes after a clip still counts.
		"0 0 5 5 re f 0 0 90 90 re W n 10 10 5 5 re f", "0 0 5 5 re f 0 0 90 90 re W n 30 10 5 5 re f",
	} {
		if got := of(content); seen[got] != "" {
			t.Errorf("%q is the same as %q", content, seen[got])
		} else {
			seen[got] = content
		}
	}
	for _, operator := range []string{"f", "F", "f*", "S", "s", "B", "B*", "b", "b*"} {
		got, moved := of("5 5 m 9 5 l 9 9 l "+operator), of("25 15 m 29 15 l 29 19 l "+operator)
		if !strings.HasPrefix(got, "drawing ") || got != moved {
			t.Errorf("%s: got %q, moved %q", operator, got, moved)
		}
	}
	for _, content := range []string{show("Chart"), "/X Do"} { // text and images are enough
		if with, without := of(content+" "+shape), of(content); with != without {
			t.Errorf("a drawing beside %q: got %q, want %q", content, with, without)
		}
	}
}

// Coordinates that no page has are all the same, on every processor.
func TestDrawingWithHugeCoordinates(t *testing.T) {
	of := func(numbers ...float64) digest {
		var d drawing
		for _, n := range numbers {
			d.construct("m", []pdf.ContentValue{pdf.ContentReal(0), pdf.ContentReal(n)})
		}
		d.paint("S")
		return d.digest
	}
	want := of(1, 1e9)
	for _, n := range []float64{1e10, -1e10, 1e300, math.MaxFloat64, math.Inf(1), math.Inf(-1), math.NaN()} {
		if got := of(1, n); got != want {
			t.Errorf("%g: got %v, want %v", n, got, want)
		}
	}
	for _, n := range []float64{1e7, 0, -1} {
		if of(1, n) == want {
			t.Errorf("%g is taken for a huge number", n)
		}
	}
	var d drawing // the first point itself
	d.construct("m", []pdf.ContentValue{pdf.ContentReal(math.Inf(1)), pdf.ContentReal(0)})
	d.construct("l", []pdf.ContentValue{pdf.ContentReal(1), pdf.ContentReal(0)})
	if d.path.length != 6 {
		t.Errorf("got %+v", d)
	}
}
