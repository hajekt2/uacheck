package facts

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func openWith(t *testing.T, xmp, catalog string) *Document {
	t.Helper()
	objects := pdftest.CatalogObjects(xmp)
	objects[0] = strings.Replace(objects[0], "/Type /Catalog", "/Type /Catalog "+catalog, 1)
	doc, err := Open(t.Context(), pdftest.SerializeWithInfo(objects, 14))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestVersion(t *testing.T) {
	for catalog, want := range map[string]string{
		"": "1.7", "/Version /1.4": "1.7", "/Version /2.0": "2.0", "/Version /new": "1.7",
	} {
		if got := openWith(t, pdftest.CatalogXMP, catalog).Version(t.Context()); got != want {
			t.Errorf("%q: version %q, want %q", catalog, got, want)
		}
	}
}

func TestClaimedPDFUAPart(t *testing.T) {
	const element = "<pdfuaid:part>1</pdfuaid:part>"
	if !strings.Contains(pdftest.CatalogXMP, element) {
		t.Fatal("the fixture has no claim")
	}
	replace := func(old, new string) string { return strings.Replace(pdftest.CatalogXMP, old, new, 1) }
	for name, tt := range map[string]struct {
		xmp  string
		want int // Zero for no claim.
	}{
		"element":           {pdftest.CatalogXMP, 1},
		"part 2, spaces":    {replace(element, "<pdfuaid:part> 2\n</pdfuaid:part>"), 2},
		"attribute":         {replace(element, `<rdf:x pdfuaid:part="1"/>`), 1},
		"none":              {replace(element, ""), 0},
		"not a number":      {replace(element, "<pdfuaid:part>one</pdfuaid:part>"), 0},
		"not a part":        {replace(element, "<pdfuaid:part>-1</pdfuaid:part>"), 0},
		"other namespace":   {replace("http://www.aiim.org/pdfua/ns/id/", "urn:other"), 0},
		"twice the same":    {replace(element, element+`<rdf:x pdfuaid:part=" 1"/>`), 1},
		"two parts":         {replace(element, element+"<pdfuaid:part>2</pdfuaid:part>"), 0},
		"attribute differs": {replace(element, `<rdf:x pdfuaid:part="2"/>`+element), 0},
		"one is no part":    {replace(element, element+"<pdfuaid:part>x</pdfuaid:part>"), 0},
		"damaged after it":  {replace(element, element+"<rdf:x <"), 0},
		"damaged before it": {replace("<rdf:Description", "<rdf:Description <"), 0},
	} {
		part, ok := openWith(t, tt.xmp, "").ClaimedPDFUAPart(t.Context())
		if part != tt.want || ok != (tt.want > 0) {
			t.Errorf("%s: part %d, %t", name, part, ok)
		}
	}
}
