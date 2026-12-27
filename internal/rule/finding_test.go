package rule

import (
	"math"
	"strings"
	"testing"
)

func TestFindingValidate(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Finding)
		valid  bool
	}{
		{"complete", func(*Finding) {}, true},
		{"with facts", func(f *Finding) { f.Facts = map[string]any{"Alt": nil, "size": 9.5} }, true},
		{"another rule", func(f *Finding) { f.RuleID = "other" }, false},
		{"outcome of a result", func(f *Finding) { f.Outcome = OutcomePass }, false},
		{"no outcome", func(f *Finding) { f.Outcome = "" }, false},
		{"code not kebab-case", func(f *Finding) { f.Code = "Not Read" }, false},
		{"code reserved for failures", func(f *Finding) { f.Code = "failed-items-not-listed" }, false},
		{"code reserved for warnings", func(f *Finding) { f.Code = "warned-items-not-listed" }, false},
		{"no message", func(f *Finding) { f.Message = "" }, false},
		{"message not UTF-8", func(f *Finding) { f.Message = "Font \xff" }, false},
		{"no id", func(f *Finding) { f.ID = "" }, false},
		{"id not hex", func(f *Finding) { f.ID = "0123456789xy" }, false},
		{"no location", func(f *Finding) { f.Location = Location{} }, false},
		{"facts JSON cannot hold", func(f *Finding) { f.Facts = map[string]any{"size": math.NaN()} }, false},
	}
	for _, test := range tests {
		f := finding(OutcomeFail, "sample-cause")
		test.change(&f)
		if err := f.validate("sample-rule"); (err == nil) != test.valid {
			t.Errorf("%s: valid=%v, got error %v", test.name, test.valid, err)
		}
	}
}

func TestLocationValidate(t *testing.T) {
	box := func(x0, y0, x1, y1 float64) *[4]float64 { return &[4]float64{x0, y0, x1, y1} }
	path := func(p string) Location { return Location{On: OnElement, StructPath: p} }
	tests := []struct {
		name     string
		location Location
		valid    bool
	}{
		{"element with a path", path("/Document[1]/Figure[2]"), true},
		{"element with an object", Location{On: OnElement, Object: "12 0 R"}, true},
		{"element with an id", Location{On: OnElement, ElementID: "fig-1"}, true},
		{"escaped type name", path("/Document[1]/My#2FType[10]"), true},
		{"annotation", Location{On: OnAnnotation, Page: 1, BBox: box(0, 0, 0, 5)}, true},
		{"font", Location{On: OnFont, Object: "7 65535 R"}, true},
		{"font known by name only", Location{On: OnFont, Font: "ABCDEF+Sample"}, true},
		{"font with an empty name", Location{On: OnFont, Font: EscapeName("")}, true},
		{"font with an odd name", Location{On: OnFont, Font: EscapeName("a/b\n\xff")}, true},
		{"page", Location{On: OnPage, Page: 3, MCIDs: []int{0, 4}}, true},
		{"all mcids that fit", Location{On: OnPage, Page: 1, MCIDs: make([]int, MaxMCIDs)}, true},
		{"truncated mcids", Location{On: OnPage, Page: 1, MCIDs: make([]int, MaxMCIDs), MCIDsTruncated: true}, true},
		{"document", Location{On: OnDocument}, true},
		{"document with an object", Location{On: OnDocument, Object: "1 0 R"}, true},
		{"unknown", Location{On: OnUnknown, Why: "content-limit"}, true},
		{"unknown with a clue", Location{On: OnUnknown, Why: "content-limit", Page: 2}, true},
		{"longest text", Location{On: OnPage, Page: 1, Text: strings.Repeat("é", MaxLocationText)}, true},

		{"longest path", path("/" + strings.Repeat("é", MaxStructPath-4) + "[1]"), true},
		{"longest element id", Location{On: OnElement, ElementID: strings.Repeat("é", MaxElementID)}, true},
		{"longest font name", Location{On: OnFont, Font: strings.Repeat("é", MaxFont)}, true},

		{"nothing", Location{}, false},
		{"path too long", path("/" + strings.Repeat("a", MaxStructPath-3) + "[1]"), false},
		{"element id too long", Location{On: OnElement, ElementID: strings.Repeat("a", MaxElementID+1)}, false},
		{"font name too long", Location{On: OnFont, Font: strings.Repeat("a", MaxFont+1)}, false},
		{"another place", Location{On: "table", Page: 1}, false},
		{"element without a place", Location{On: OnElement, Text: "Chart"}, false},
		{"annotation without a place", Location{On: OnAnnotation}, false},
		{"font without a place", Location{On: OnFont}, false},
		{"font with text only", Location{On: OnFont, Text: "Sample"}, false},
		{"unescaped font name", Location{On: OnFont, Font: "a/b"}, false},
		{"font name not UTF-8", Location{On: OnFont, Font: "a\xff"}, false},
		{"element with a font name", Location{On: OnElement, Page: 1, Font: "Sample"}, false},
		{"page with a font name", Location{On: OnPage, Page: 1, Font: "Sample"}, false},
		{"font with a path", Location{On: OnFont, Page: 1, StructPath: "/Document[1]"}, false},
		{"font with an element id", Location{On: OnFont, Page: 1, ElementID: "fig-1"}, false},
		{"page without a number", Location{On: OnPage}, false},
		{"document with a page", Location{On: OnDocument, Page: 1}, false},
		{"document with a path", Location{On: OnDocument, StructPath: "/Document[1]"}, false},
		{"unknown without a reason", Location{On: OnUnknown}, false},
		{"reason not kebab-case", Location{On: OnUnknown, Why: "Too long"}, false},
		{"reason on a known place", Location{On: OnPage, Page: 1, Why: "content-limit"}, false},
		{"negative page", Location{On: OnPage, Page: -1}, false},
		{"first step without index", path("/Document/Figure[2]"), false},
		{"last step without index", path("/Document[1]/Figure"), false},
		{"index zero", path("/Document[0]"), false},
		{"relative path", path("Document[1]"), false},
		{"path with an empty step", path("/Document[1]//P[1]"), false},
		{"trailing slash", path("/Document[1]/"), false},
		{"trailing line break", path("/Document[1]\n"), false},
		{"control character in a path", path("/Docu\tment[1]"), false},
		{"late control character in a path", path("/Docu\u0085ment[1]"), false},
		{"path not UTF-8", path("/Docu\xffment[1]"), false},
		{"unescaped number sign", path("/My#Type[1]"), false},
		{"object without generation", Location{On: OnElement, Object: "12 R"}, false},
		{"generation too large", Location{On: OnElement, Object: "12 65536 R"}, false},
		{"generation far too large", Location{On: OnElement, Object: "12 99999999999999999999 R"}, false},
		{"object zero", Location{On: OnElement, Object: "0 0 R"}, false},
		{"too many mcids", Location{On: OnPage, Page: 1, MCIDs: make([]int, MaxMCIDs+1)}, false},
		{"truncated mcids short of the limit", Location{On: OnPage, Page: 1, MCIDs: make([]int, MaxMCIDs-1), MCIDsTruncated: true}, false},
		{"truncated mcids without any", Location{On: OnPage, Page: 1, MCIDsTruncated: true}, false},
		{"negative mcid", Location{On: OnPage, Page: 1, MCIDs: []int{1, -1}}, false},
		{"mcid without a page", Location{On: OnElement, Object: "12 0 R", MCIDs: []int{1}}, false},
		{"bbox without a page", Location{On: OnElement, Object: "12 0 R", BBox: box(0, 0, 1, 1)}, false},
		{"bbox corners swapped", Location{On: OnPage, Page: 1, BBox: box(5, 0, 1, 1)}, false},
		{"bbox upside down", Location{On: OnPage, Page: 1, BBox: box(0, 5, 1, 1)}, false},
		{"bbox not a number", Location{On: OnPage, Page: 1, BBox: box(0, 0, math.NaN(), 1)}, false},
		{"bbox without end", Location{On: OnPage, Page: 1, BBox: box(0, 0, 1, math.Inf(1))}, false},
		{"text too long", Location{On: OnPage, Page: 1, Text: strings.Repeat("a", MaxLocationText+1)}, false},
		{"heading too long", Location{On: OnPage, Page: 1, Under: strings.Repeat("a", MaxLocationText+1)}, false},
		{"text not UTF-8", Location{On: OnPage, Page: 1, Text: "\xff"}, false},
		{"element id not UTF-8", Location{On: OnElement, ElementID: "\xff"}, false},
		{"control character in an element id", Location{On: OnElement, ElementID: "fig\n1"}, false},
	}
	for _, test := range tests {
		if err := test.location.validate(); (err == nil) != test.valid {
			t.Errorf("%s: valid=%v, got error %v", test.name, test.valid, err)
		}
	}
}

func TestStructPathStep(t *testing.T) {
	tests := []struct{ name, want string }{
		{"Figure", "/Figure[2]"},
		{"Überschrift 1", "/Überschrift 1[2]"},
		{"a/b[1]", "/a#2Fb#5B1#5D[2]"},
		{"a#2Fb", "/a#232Fb[2]"},
		{"a\tb\x7f", "/a#09b#7F[2]"},
		{"a\u0085", "/a#C2#85[2]"},
		{"a\xe9\xff", "/a#E9#FF[2]"},
		{"\uFFFD", "/\uFFFD[2]"},
		{"", "/#[2]"},
		{"#", "/#23[2]"},
	}
	for _, test := range tests {
		got := StructPathStep(test.name, 2)
		if got != test.want {
			t.Errorf("%q: got %q, want %q", test.name, got, test.want)
		}
		if err := (Location{On: OnElement, StructPath: "/Document[1]" + got}).validate(); err != nil {
			t.Errorf("%q: %v", test.name, err)
		}
	}
	if (Location{On: OnElement, StructPath: StructPathStep("Figure", 0)}).validate() == nil {
		t.Error("accepted index zero")
	}
}

func TestElementIDText(t *testing.T) {
	tests := []struct{ id, want string }{
		{"fig-1", "fig-1"},
		{"é", "é"},
		{"", "<>"},
		{"<>", "<3C3E>"},
		{"<fig>", "<fig>"},
		{"\xe9\x00A", "<E90041>"},
		{"a\nb", "<610A62>"},
		{"<E90041>", "<3C4539303034313E>"},
	}
	for _, test := range tests {
		got := ElementIDText(test.id)
		if got != test.want {
			t.Errorf("%q: got %q, want %q", test.id, got, test.want)
		}
		if err := (Location{On: OnElement, Page: 1, ElementID: got}).validate(); err != nil {
			t.Errorf("%q: %v", test.id, err)
		}
	}
}
