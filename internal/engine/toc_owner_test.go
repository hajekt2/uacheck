package engine

import (
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// An element that is in the wrong place in a table of contents, or a part of one that is
// in the wrong place, is one mistake. One conformance rule fails it, and only that one.
func TestOneRuleOwnsTableOfContentsMistakes(t *testing.T) {
	catalogue, err := rule.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	category := map[string]rule.Category{}
	for _, def := range catalogue.Definitions() {
		category[def.ID] = def.Category
	}
	// failures returns the conformance rules with a failure for the path, or for some
	// place that is not known.
	failures := func(kids, path string) []string {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /Document /K ["+kids+"] >>", []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, r := range results {
			for _, f := range r.Findings {
				at := strings.ReplaceAll(f.Location.StructPath, "[1]", "")
				if f.Outcome == rule.OutcomeFail && category[r.RuleID] == rule.Conformance && strings.HasSuffix(r.RuleID, "-element-placement") && (at == path || at == "") {
					found = append(found, strings.TrimSuffix(r.RuleID, "-element-placement"))
				}
			}
		}
		return found
	}
	el := func(name string, kids ...string) string {
		return "<< /S /" + name + " /K [" + strings.Join(kids, "") + "] >> "
	}
	const none = ""
	entry := el("TOCI", el("Reference"))
	for _, tt := range []struct {
		types          string
		inTOC, inEntry string // the rule that fails it there, "own" for that of the type
	}{
		{"Document Part Art Sect Div BlockQuote Index P H H1 H7 Span Quote Note Reference BibEntry Code Link Annot Figure Formula Form Mine", "toc", none},
		{"L Lbl", "own", none},
		{"LI LBody TR TH TD THead TBody TFoot", "own", "own"},
		{"TOC", none, none},
		{"TOCI", none, "own"},
	} {
		for _, name := range strings.Fields(tt.types) {
			kid := el(name)
			for _, place := range []struct{ kids, path, owner string }{
				{el("TOC", entry, kid), "/Document/TOC/" + name, tt.inTOC},
				{el("TOC", el("TOCI", kid)), "/Document/TOC/TOCI/" + name, tt.inEntry},
			} {
				if name == "TOCI" && place.owner == none {
					place.path += "[2]"
				}
				var want []string
				switch place.owner {
				case "own":
					want = []string{strings.ToLower(name)}
				case "toc":
					want = []string{"toc"}
				}
				if got := failures(place.kids, place.path); !slices.Equal(got, want) {
					t.Errorf("%s: got %q, want %q", place.path, got, want)
				}
			}
		}
	}
	for _, tt := range []struct{ parent, inner, want string }{
		{"L", "TOC", "toc"}, {"L", "TOCI", "toci"}, {"Sect", "TOCI", "toci"}, {"Sect", "TOC", none},
		{"LI", "TOC", "li"}, {"LI", "TOCI", "li"}, {"Table", "TOC", "table"}, {"Table", "TOCI", "table"},
		{"TR", "TOC", "tr"}, {"TR", "TOCI", "tr"}, {"TBody", "TOC", "tbody"}, {"TBody", "TOCI", "tbody"},
		{"THead", "TOCI", "thead"}, {"TFoot", "TOCI", "tfoot"}, {"TD", "TOCI", "toci"}, {"TD", "TOC", none},
	} {
		var want []string
		if tt.want != none {
			want = []string{tt.want}
		}
		if got := failures(el(tt.parent, el(tt.inner, entry)), "/Document/"+tt.parent+"/"+tt.inner); !slices.Equal(got, want) {
			t.Errorf("%s in %s: got %q, want %q", tt.inner, tt.parent, got, want)
		}
	}
}

// Content of an entry itself is the entry's own mistake, and says nothing about its links.
func TestTableOfContentsEntryContent(t *testing.T) {
	const (
		annotation = "<< /Type /OBJR /Obj 7 0 R /Pg 5 0 R >>"
		page       = "/P << /MCID 0 >> BDC BT /F 9 Tf (Milk) Tj ET EMC"
	)
	for _, tt := range []struct{ name, entry, placement, links string }{
		{"leader and linked reference", "<< /S /Reference /K << /S /Link >> >> << /S /NonStruct /Pg 5 0 R /K 0 >>", "pass", "pass"},
		{"text beside an unlisted link", "0 << /S /Link >>", "fail content-outside-parts undecided child-not-listed", "pass"},
		{"unlisted link", "<< /S /Link >>", "undecided child-not-listed", "pass"},
		{"annotation without a Link element", annotation, "fail content-outside-parts", "warn no-link"},
		{"annotation moved into a Link in a Reference", "<< /S /Reference /K << /S /Link /K [" + annotation + "] >> >>", "pass", "pass"},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /TOC /K << /S /TOCI /Pg 5 0 R /K ["+tt.entry+"] >> >>",
			[]string{page}, "<< /Type /Annot /Subtype /Link /Rect [0 0 9 9] >>"))
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		messages := map[string]string{}
		for _, r := range results {
			answer := string(r.Outcome)
			for i, f := range r.Findings {
				if i > 0 {
					answer += " " + string(f.Outcome)
				}
				answer += " " + f.Code
				messages[f.Code] = f.Message
			}
			got[r.RuleID] = answer
		}
		if got["toci-element-placement"] != tt.placement || got["toc-entry-contains-one-link"] != tt.links {
			t.Errorf("%s: got %q and %q", tt.name, got["toci-element-placement"], got["toc-entry-contains-one-link"])
		}
		for code, part := range map[string]string{"content-outside-parts": "a link annotation into a Link inside a Reference", "no-link": "no Link element"} {
			if message, found := messages[code]; found && !strings.Contains(message, part) {
				t.Errorf("%s: %s does not say %q: %q", tt.name, code, part, message)
			}
		}
	}
}

// Ruby, warichu and their parts in a table of contents, and the other way round, are one
// mistake each. A whole ruby or warichu in an entry is not listed for it, which the
// standard does not settle, and the advice about links stays on its own.
func TestOneRuleOwnsRubyWarichuAndTableOfContents(t *testing.T) {
	entry := el("TOCI", el("Reference", el("Link")))
	// findings returns every answer of the conformance rules about ruby, warichu and
	// tables of contents that is not a pass, and the advice about links.
	findings := func(kids string) []string {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /Document /K ["+kids+"] >>", []string{""}))
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, r := range results {
			name := strings.TrimSuffix(r.RuleID, "-element-placement")
			if !slices.Contains(strings.Fields("ruby rb rt rp warichu wt wp toc toci toc-entry-contains-one-link"), name) {
				continue
			}
			for _, f := range r.Findings {
				path := strings.TrimPrefix(strings.ReplaceAll(f.Location.StructPath, "[1]", ""), "/Document")
				found = append(found, string(f.Outcome)+" "+name+":"+f.Code+"@"+path)
			}
		}
		slices.Sort(found)
		return found
	}
	check := func(kids string, want ...string) {
		t.Helper()
		slices.Sort(want)
		if got := findings(kids); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", kids, got, want)
		}
	}
	// The kids are those of a TOC or TOCI, directly or grouped.
	for _, group := range []struct{ open, close, path string }{
		{"", "", ""},
		{"<< /S /NonStruct /K [", "] >> ", "/NonStruct"},
	} {
		grouped := func(kid string) string { return group.open + kid + group.close }
		for _, part := range assemblyParts {
			name := strings.ToLower(part.name)
			at := group.path + "/" + part.name
			check(el("TOC", entry, grouped(part.element)), "fail "+name+":"+part.code+"@/TOC"+at)
			inEntry := el("TOC", el("TOCI", el("Reference", el("Link")), grouped(part.element)))
			switch part.code {
			case "parent-not-suitable":
				check(inEntry, "undecided toci:child-not-listed@/TOC/TOCI"+at)
			default:
				check(inEntry, "fail "+name+":"+part.code+"@/TOC/TOCI"+at)
			}
		}
		// The kids are those of a Ruby or Warichu that has what it needs.
		for _, tt := range []struct{ outer, own, parts string }{
			{"Ruby", "ruby", el("RB") + el("RT")},
			{"Warichu", "warichu", el("WP") + el("WT") + el("WP")},
		} {
			path := "/P/" + tt.outer + group.path
			check(el("P", el(tt.outer, tt.parts, grouped(el("TOC", entry)))),
				"fail toc:parent-not-suitable@"+path+"/TOC")
			check(el("P", el(tt.outer, tt.parts, grouped(entry))),
				"fail toci:not-in-toc@"+path+"/TOCI")
			// What is wrong inside them is another mistake.
			check(el("P", el(tt.outer, tt.parts, grouped(el("TOC", el("P"))))),
				"fail toc:parent-not-suitable@"+path+"/TOC",
				"fail toc:child-not-allowed@"+path+"/TOC/P")
			check(el("P", el(tt.outer, tt.parts, grouped(el("TOCI", el("Span"))))),
				"fail toci:not-in-toc@"+path+"/TOCI",
				"undecided toci:child-not-listed@"+path+"/TOCI/Span",
				"warn toc-entry-contains-one-link:no-link@"+path+"/TOCI")
		}
	}
	// What is missing in the ruby or warichu keeps its finding beside the misplaced one.
	check(el("P", el("Ruby", el("RB"), el("TOC", entry))),
		"fail ruby:no-annotation-text@/P/Ruby", "fail toc:parent-not-suitable@/P/Ruby/TOC")
	check(el("P", el("Warichu", el("WP"), el("TOCI", el("Reference", el("Link"))))),
		"fail warichu:no-warichu-text@/P/Warichu", "fail toci:not-in-toc@/P/Warichu/TOCI",
		"undecided wp:nothing-to-surround@/P/Warichu")
	check(el("TOC", entry, el("Ruby", el("RB"))),
		"fail ruby:parent-not-suitable@/TOC/Ruby", "fail ruby:no-annotation-text@/TOC/Ruby")
}

// A repair that a message names does not lead to another failure. Content of a table of
// contents goes into its caption, or into an element in an entry, not into the entry.
func TestTableOfContentsContentRepairs(t *testing.T) {
	caption := "<< /S /Caption /Pg 5 0 R /K 0 >> "
	entry := "<< /S /TOCI /K << /S /Reference /Pg 5 0 R /K 1 >> >> "
	bare := func(mcid string) string { return "<< /S /TOCI /Pg 5 0 R /K " + mcid + " >> " }
	for _, tt := range []struct {
		name, kids string
		want       []string
	}{
		{"title in the caption", caption + entry, nil},
		{"title directly in the TOC", "0 " + entry, []string{"toc:content-outside-entries"}},
		{"title in an entry itself", bare("0") + entry, []string{"toci:content-outside-parts"}},
		{"entry text directly in the TOC", caption + "1", []string{"toc:content-outside-entries"}},
		{"entry text in an entry itself", caption + bare("1"), []string{"toci:content-outside-parts"}},
		{"entry text in a reference in an entry", caption + entry, nil},
	} {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /TOC /Pg 5 0 R /K ["+tt.kids+"] >>",
			[]string{"/P << /MCID 0 >> BDC BT /F 9 Tf (Contents) Tj ET EMC /P << /MCID 1 >> BDC BT /F 9 Tf (Milk) Tj ET EMC"}))
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range results {
			name := strings.TrimSuffix(r.RuleID, "-element-placement")
			for _, f := range r.Findings {
				if f.Outcome != rule.OutcomeFail || !slices.Contains([]string{"toc", "toci", "caption"}, name) {
					continue
				}
				got = append(got, name+":"+f.Code)
				if name == "toc" && !strings.Contains(f.Message, "not into the TOCI itself") {
					t.Errorf("%s: %q", tt.name, f.Message)
				}
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Advice about where a figure or formula is does not take the place of the conformance
// rule for ruby or warichu. In a table of contents only the rule for that has a finding.
func TestFigureAndFormulaBesideParts(t *testing.T) {
	for _, name := range []string{"Figure", "Formula"} {
		advice := strings.ToLower(name)
		for _, tt := range []struct {
			parent, parts string
			want          []string
		}{
			{"Ruby", el("RB") + el("RT"), []string{"fail " + advice + ":parent-not-suitable", "fail ruby:child-not-allowed"}},
			{"Warichu", el("WP") + el("WT") + el("WP"), []string{"fail " + advice + ":parent-not-suitable", "undecided warichu:child-may-not-suit"}},
			{"TOC", el("TOCI", el("Reference")), []string{"fail toc:child-not-allowed"}},
		} {
			doc, err := facts.Open(t.Context(), pdftest.Tagged("/K << /S /P /K << /S /"+tt.parent+" /K ["+tt.parts+el(name)+"] >> >>", []string{""}))
			if err != nil {
				t.Fatal(err)
			}
			results, err := Run(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range results {
				for _, f := range r.Findings {
					id := strings.TrimSuffix(r.RuleID, "-element-placement")
					if !slices.Contains([]string{advice, "ruby", "warichu", "toc"}, id) || !strings.HasSuffix(f.Location.StructPath, "/"+name+"[1]") {
						continue
					}
					got = append(got, string(f.Outcome)+" "+id+":"+f.Code)
					if id == advice && (!strings.Contains(f.Message, "directly in a "+tt.parent) || strings.Contains(f.Message, "only contain")) {
						t.Errorf("%s in %s: %q", name, tt.parent, f.Message)
					}
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("%s in %s: got %q, want %q", name, tt.parent, got, tt.want)
			}
		}
	}
}
