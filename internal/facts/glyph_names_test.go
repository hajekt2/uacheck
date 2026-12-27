package facts

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestGlyphList(t *testing.T) {
	digest := sha256.Sum256([]byte(strings.Join(glyphNames, "\n")))
	if len(glyphNames) != 4482 || fmt.Sprintf("%x", digest) != "b7c35423a524276c0cdd5d87f05e1c4727b05c88d6542d59cdcf5cff7e902b05" || !slices.IsSorted(glyphNames) {
		t.Fatalf("%d names, %x", len(glyphNames), digest)
	}
	listed := 0
	for _, name := range glyphNames {
		if inGlyphList(name) {
			listed++
		}
	}
	if listed != 4281 { // the number of names in the Adobe Glyph List 2.0
		t.Errorf("%d names are listed", listed)
	}
	for name, want := range map[string]bool{
		"A": true, "a": true, "Aacute": true, "zukatakana": true, "space": true,
		"": false, "a1": false, "a206": false, "aacut": false, "aacute ": false, "AACUTE": false, "A.alt": false, "f_i": false, "uni0041": false, "u0041": false, ".notdef": false, "g12": false,
	} {
		if inGlyphList(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}

// The names of the Symbol font in ISO 32000-1, Annex D.5, are all in the Adobe Glyph List. So
// that list alone answers where ISO 14289-1, 7.21.7, accepts a name of either.
func TestSymbolNamesAreInTheGlyphList(t *testing.T) {
	// The digest is that of the names in Annex D.5; docs/licenses.md has the comparison.
	digest := sha256.Sum256([]byte(strings.Join(symbolNames, "\n")))
	if len(symbolNames) != 189 || fmt.Sprintf("%x", digest) != "62aa861e5312f25429630541a39d7fd7acbf601a964dfc3d111e510f9b427412" || !slices.IsSorted(symbolNames) {
		t.Errorf("%d names, %x", len(symbolNames), digest)
	}
	for _, name := range symbolNames {
		if !inGlyphList(name) || !inSymbolFont(name) {
			t.Errorf("%s is not in the list", name)
		}
	}
}

// namesOf reads the Encoding of a font with this array for Differences, with a number of
// steps. Other objects follow from 5 on. It returns the steps that are left.
func namesOf(t *testing.T, steps int, array string, others ...string) (Encoding, int) {
	t.Helper()
	font := "<< /Type /Font /Subtype /TrueType /BaseFont /A /Encoding << /Differences [" + array + "] >> >>"
	doc, err := Open(t.Context(), samePages(1, "/Font << /F "+font+" >>", append([]string{pdftest.Stream("", "")}, others...)...))
	if err != nil {
		t.Fatal(err)
	}
	pages, err := doc.PDF.SyntaxObject(t.Context(), pdf.Ref{Object: 2})
	if err != nil {
		t.Fatal(err)
	}
	r := fontReader{source: &source{ctx: t.Context(), doc: doc.PDF}, names: steps}
	r.steps.Left = 7
	e := r.encoding(value{SyntaxValue: pages.Dict["Resources"].Dict["Font"].Dict["F"]})
	if r.steps.Left != 7 {
		t.Errorf("%d of 7 steps for content are left", r.steps.Left)
	}
	return e, r.names
}

// Many fonts can share a long array. Reading it for each of them ends with the steps, and
// what is found before that counts.
func TestStepsForGlyphNames(t *testing.T) {
	var array []string
	for i := range 40 {
		array = append(array, fmt.Sprintf("/g%d /A", i))
	}
	for steps, want := range map[int]Encoding{
		0:    {UnlistedCount: 0, Unread: true, NamesWhy: WhyNamesLimit},
		61:   {UnlistedCount: 15, Unread: true, NamesWhy: WhyNamesLimit},
		161:  {UnlistedCount: 40, Unread: true, NamesWhy: WhyNamesLimit},
		162:  {UnlistedCount: 40},
		1000: {UnlistedCount: 40},
	} {
		e, left := namesOf(t, steps, "65 "+strings.Join(array, " "))
		if e.UnlistedCount != want.UnlistedCount || e.Unread != want.Unread || e.NamesWhy != want.NamesWhy || e.Why != "" || len(e.Unlisted) != min(want.UnlistedCount, maxUnlisted) || left != max(0, steps-162) {
			t.Errorf("%d steps: %+v, %d left", steps, e, left)
		}
	}
}

// Each reference that is followed for a value costs a step, each time, and so does the
// length of a name. What the references lead to does not change.
func TestStepsForGlyphNamesByReference(t *testing.T) {
	// Object 5 leads to the name in as many references as given, itself included.
	chain := func(length int, end string) []string {
		var objects []string
		for i := range length - 1 {
			objects = append(objects, fmt.Sprintf("%d 0 R", 6+i))
		}
		return append(objects, end)
	}
	for _, tt := range []struct {
		name, array string
		others      []string
		cost        int
		unlisted    int
		why         string
	}{
		{"name", "/g1", nil, 2, 1, ""},
		{"one reference", "5 0 R", chain(1, "/g1"), 3, 1, ""},
		{"chain", "5 0 R", chain(30, "/g1"), 32, 1, ""},
		{"chain, twice", "5 0 R 5 0 R", chain(30, "/g1"), 64, 1, ""},
		{"chain and names", "65 5 0 R /g2 /A", chain(30, "/g1"), 38, 2, ""},
		{"longest chain", "5 0 R", chain(32, "/g1"), 34, 1, ""},
		{"longer chain", "5 0 R", chain(33, "/g1"), 34, 0, WhyUnreadable},
		{"circle, then a name", "5 0 R /g2", []string{"5 0 R"}, 36, 1, WhyUnreadable},
		{"undefined object", "99 0 R", nil, 3, 0, ""},
		{"long name", "/" + strings.Repeat("g", 1024), nil, 6, 1, ""},
	} {
		e, left := namesOf(t, 1000, tt.array, tt.others...)
		if left != 1000-tt.cost || e.UnlistedCount != tt.unlisted || e.NamesWhy != tt.why || e.Unread != (tt.why != "") {
			t.Errorf("%s: cost %d, want %d: %+v", tt.name, 1000-left, tt.cost, e)
		}
		if e, left := namesOf(t, tt.cost, tt.array, tt.others...); left != 0 || e.UnlistedCount != tt.unlisted || e.NamesWhy != tt.why {
			t.Errorf("%s: just enough steps: %+v, %d left", tt.name, e, left)
		}
		if e, left := namesOf(t, tt.cost-1, tt.array, tt.others...); left != 0 || !e.Unread || e.NamesWhy != cmp.Or(tt.why, WhyNamesLimit) && e.NamesWhy != WhyNamesLimit {
			t.Errorf("%s: one step too few: %+v, %d left", tt.name, e, left)
		}
	}
	// A limit of the names says nothing about the encoding, which has reasons of its own.
	doc, err := Open(t.Context(), samePages(1, "/Font << /F << /Type /Font /Subtype /TrueType /BaseFont /A /Encoding << /BaseEncoding 5 0 R /Differences [65 /g1] >> >> >>", pdftest.Stream("", show("abc")), "5 0 R"))
	if err != nil {
		t.Fatal(err)
	}
	fonts, err := doc.readFonts(t.Context(), nil, maxFontSteps, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if e := fonts.List[0].Encoding; e.Base != Unknown || e.Why != WhyUnreadable || !e.Unread || e.NamesWhy != WhyNamesLimit {
		t.Errorf("%+v", e)
	}
}
