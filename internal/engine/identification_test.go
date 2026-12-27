package engine

import (
	"reflect"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// A failure of the identification rule says that the document identifies itself as
// PDF/UA-2 only when the metadata is clear about it. The outcome and the counts are
// the same with and without that explanation (ISO 14289-1, clause 5).
func TestIdentifiedAsPDFUA2(t *testing.T) {
	const (
		part      = "<pdfuaid:part>1</pdfuaid:part>"
		two       = "<pdfuaid:part>2</pdfuaid:part>"
		about     = `rdf:about=""`
		end       = "</rdf:RDF>"
		namespace = "http://www.aiim.org/pdfua/ns/id/"
		secondRDF = `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:pdfuaid="` + namespace + `" pdfuaid:part="1"/></rdf:RDF>`
		qualifier = "<pdfuaid:q>1</pdfuaid:q>"
		value     = "<rdf:value>2</rdf:value>"
		resource  = `<pdfuaid:part rdf:parseType="Resource">`
		start     = `<x:xmpmeta xmlns:x="adobe:ns:meta/">`
		close     = "</x:xmpmeta>"
		other     = `<rdf:Description rdf:nodeID="other" xmlns:pdfuaid="` + namespace + `" pdfuaid:part="2"/>`
		base      = ` xml:base="https://example.org/other.pdf"`
		otherRDF  = `<other:RDF xmlns:other="https://example.org/metadata/">1</other:RDF>`
		untitled  = `<rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/" rdf:about=""/>`
		nested    = `<pdfuaid:other rdf:parseType="Resource"><pdfuaid:part>2</pdfuaid:part></pdfuaid:other>`
	)
	explained := rule.Finding{
		RuleID: "pdf-ua-version-identifier-present", Outcome: rule.OutcomeFail, Code: "identified-as-pdf-ua-2",
		Message: "The document identifies itself as PDF/UA-2, but this check tests PDF/UA-1. " +
			"Use a checker for PDF/UA-2 to find out whether the document follows that part.",
		Location: rule.Location{On: rule.OnDocument}, Facts: map[string]any{"items": 1, "part": 2},
	}
	for _, tt := range []struct {
		name      string
		explained bool
		change    []string
	}{
		{"element", true, []string{part, two}},
		{"attribute", true, []string{about, about + ` pdfuaid:part="2"`, part, ""}},
		{"leading zero", true, []string{part, "<pdfuaid:part>02</pdfuaid:part>"}},
		{"qualified", true, []string{part, `<pdfuaid:part rdf:parseType="Resource"><rdf:value>2</rdf:value><pdfuaid:q>1</pdfuaid:q></pdfuaid:part>`}},
		{"sign", true, []string{part, "<pdfuaid:part>+2</pdfuaid:part>"}},
		{"language", true, []string{part, `<pdfuaid:part xml:lang="en">2</pdfuaid:part>`}},
		{"qualified, lines", true, []string{part, resource + "\n " + qualifier + "\n " + value + "\n</pdfuaid:part>\n<pdfuaid:note>text</pdfuaid:note>"}},
		{"qualified in a Description", true, []string{part, "<pdfuaid:part>\n<rdf:Description> " + value + " " + qualifier + " </rdf:Description>\n</pdfuaid:part>\n<pdfuaid:note>text</pdfuaid:note>"}},
		{"structured qualifier", true, []string{part, resource + value + `<pdfuaid:q rdf:parseType="Resource">text<rdf:value>1</rdf:value></pdfuaid:q></pdfuaid:part>`}},
		{"packet", true, []string{part, two, start, "\ufeff<?xpacket begin=\"\ufeff\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n" + start + "\n", close, "\n" + close + "\n   \n<?xpacket end=\"w\"?>\n"}},
		{"without the wrapper", true, []string{part, two, start, "", close, ""}},
		{"two Descriptions", true, []string{part, two, end, "\n" + untitled + "\n" + end}},
		{"both about a named resource", true, []string{part, two, about, `rdf:about="uuid:a"`, end, strings.Replace(untitled, `""`, `"uuid:a"`, 1) + end}},
		{"property with the name RDF", true, []string{part, two + otherRDF}},
		{"qualifier with the name RDF", true, []string{part, resource + value + otherRDF + "</pdfuaid:part>"}},
		{"qualifier with the name RDF in a Description", true, []string{part, "<pdfuaid:part><rdf:Description>" + otherRDF + value + "</rdf:Description></pdfuaid:part>"}},
		{"another element with the name RDF beside the RDF", true, []string{part, two, close, otherRDF + close}},
		{"base of another property", true, []string{part, two + "<pdfuaid:note" + base + ">text</pdfuaid:note>"}},
		{"part 1 of something else", true, []string{part, two + strings.Replace(nested, "2", "1", 1)}},

		{"missing", false, []string{part, ""}},
		{"part 3", false, []string{part, "<pdfuaid:part>3</pdfuaid:part>"}},
		{"part 20", false, []string{part, "<pdfuaid:part>20</pdfuaid:part>"}},
		{"part -2", false, []string{part, "<pdfuaid:part>-2</pdfuaid:part>"}},
		{"not an integer", false, []string{part, "<pdfuaid:part>2.0</pdfuaid:part>"}},
		{"text with the name", false, []string{part, "<pdfuaid:part>PDF/UA-2</pdfuaid:part>"}},
		{"white space", false, []string{part, "<pdfuaid:part> 2 </pdfuaid:part>"}},
		{"array", false, []string{part, "<pdfuaid:part><rdf:Bag><rdf:li>2</rdf:li></rdf:Bag></pdfuaid:part>"}},
		{"reference", false, []string{part, `<pdfuaid:part rdf:resource="urn:a">2</pdfuaid:part>`}},
		{"1 and 2", false, []string{part, part + two}},
		{"2 and 1", false, []string{part, two + part}},
		{"twice", false, []string{part, two + two}},
		{"attribute and element", false, []string{about, about + ` pdfuaid:part="1"`, part, two}},
		{"about two resources", false, []string{part, two, about, `rdf:about="urn:a"`, end, `<rdf:Description rdf:about="urn:b"/>` + end}},
		{"1 in a second RDF element", false, []string{part, two, end, end + secondRDF}},
		{"2 in a second RDF element", false, []string{part, "", end, end + strings.Replace(secondRDF, `"1"`, `"2"`, 1)}},
		{"text beside the value", false, []string{part, resource + "1" + value + qualifier + "</pdfuaid:part>"}},
		{"text after the value", false, []string{part, resource + value + "1</pdfuaid:part>"}},
		{"text before the Description", false, []string{part, "<pdfuaid:part>1<rdf:Description>" + value + "</rdf:Description></pdfuaid:part>"}},
		{"text after the Description", false, []string{part, "<pdfuaid:part><rdf:Description>" + value + "</rdf:Description>1</pdfuaid:part>"}},
		{"text in the Description", false, []string{part, "<pdfuaid:part><rdf:Description>1" + value + "</rdf:Description></pdfuaid:part>"}},
		{"values 0 and 2", false, []string{part, resource + "<rdf:value>0</rdf:value>" + value + "</pdfuaid:part>"}},
		{"values 2 and nothing", false, []string{part, resource + value + "<rdf:value/></pdfuaid:part>"}},
		{"two Descriptions in the part", false, []string{part, "<pdfuaid:part><rdf:Description>" + value + "</rdf:Description><rdf:Description><rdf:value>1</rdf:value></rdf:Description></pdfuaid:part>"}},
		{"literal", false, []string{part, `<pdfuaid:part rdf:parseType="Literal">2</pdfuaid:part>`}},
		{"value as an attribute too", false, []string{part, `<pdfuaid:part rdf:value="1">2</pdfuaid:part>`}},
		{"value of another resource", false, []string{part, `<pdfuaid:part><rdf:Description rdf:nodeID="a">` + value + "</rdf:Description></pdfuaid:part>"}},
		{"value with a reference", false, []string{part, resource + `<rdf:value rdf:resource="urn:a">2</rdf:value></pdfuaid:part>`}},

		{"of another node", false, []string{part, "", end, other + end}},
		{"of another ID", false, []string{part, "", end, strings.Replace(other, "nodeID", "ID", 1) + end}},
		{"about nothing", false, []string{part, "", end, strings.Replace(other, ` rdf:nodeID="other"`, "", 1) + end}},
		{"about the document and another ID", false, []string{part, two, about, about + ` rdf:ID="other"`}},
		{"about a named resource beside the document", false, []string{part, "", end, strings.Replace(other, "nodeID", "about", 1) + end}},
		{"about the document beside a named resource", false, []string{part, two, end, `<rdf:Description rdf:about="urn:a"/>` + end}},
		{"part with another base", false, []string{part, "", end, strings.Replace(other, `rdf:nodeID="other"`, about+base, 1) + end}},
		{"document with another base", false, []string{part, two, about, about + base, end, untitled + end}},
		{"base of the RDF element", false, []string{part, two, "<rdf:RDF", "<rdf:RDF" + base}},
		{"base of the wrapper", false, []string{part, two, "<x:xmpmeta", "<x:xmpmeta" + base}},
		{"another kind of node", false, []string{part, two, end, `<pdfuaid:File xmlns:pdfuaid="` + namespace + `" rdf:about="" pdfuaid:part="1"/>` + end}},

		{"element after the root", false, []string{part, two, close, close + "<extra/>"}},
		{"element before the root", false, []string{part, two, start, "<extra/>" + start}},
		{"text after the root", false, []string{part, two, close, close + "extra"}},
		{"RDF in something else", false, []string{part, two, start, start + "<extra>", close, "</extra>" + close}},
		{"another root", false, []string{part, two, start, "<extra>", close, "</extra>"}},
		{"second RDF element with an undeclared prefix", false, []string{part, two, close, `<rdf:RDF><rdf:Description pdfuaid:part="1"/></rdf:RDF>` + close}},
		{"RDF element with an undeclared prefix first", false, []string{part, two, start, start + `<rdf:RDF><rdf:Description pdfuaid:part="1"/></rdf:RDF>`}},
		{"RDF element in a property", false, []string{part, two + "<pdfuaid:note>" + secondRDF + "</pdfuaid:note>"}},
		{"namespace declared twice", false, []string{part, two, "xmlns:pdfuaid=", `xmlns:pdfuaid="urn:other" xmlns:pdfuaid=`}},
		{"about twice", false, []string{part, two, about, about + " " + about}},

		{"another namespace", false, []string{part, two, namespace, "http://example.com/"}},
		{"another prefix", false, []string{"xmlns:pdfuaid=", "xmlns:ua=", part, "<ua:part>2</ua:part>"}},
		{"part of something else", false, []string{part, nested}},
		{"in a comment", false, []string{part, "<!--" + two + "-->"}},
		{"in the title", false, []string{part, "", "Original test document", "PDF/UA-2 &lt;pdfuaid:part>2&lt;/pdfuaid:part>"}},
		{"cut short", false, []string{part, two, end, ""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			xmp := pdftest.CatalogXMP
			for i := 0; i < len(tt.change); i += 2 {
				if !strings.Contains(xmp, tt.change[i]) {
					t.Fatalf("no %q in the sample", tt.change[i])
				}
				xmp = strings.Replace(xmp, tt.change[i], tt.change[i+1], 1)
			}
			checkIdentification(t, pdftest.Catalog(xmp), tt.explained, explained)
		})
	}

	objects := pdftest.CatalogObjects(strings.Replace(pdftest.CatalogXMP, part, two, 1))
	all := strings.Join(objects, "\x00")
	without := func(old, new string) []byte {
		if !strings.Contains(all, old) {
			t.Fatalf("no %q in the sample", old)
		}
		return pdftest.SerializeWithInfo(strings.Split(strings.Replace(all, old, new, 1), "\x00"), 14)
	}
	t.Run("no metadata in the catalog", func(t *testing.T) {
		checkIdentification(t, without("/Metadata ", "/Other "), false, explained)
	})
	t.Run("metadata that cannot be read", func(t *testing.T) {
		got := outcomeOf(t, without("/Type /Metadata /Subtype /XML", "/Type /Metadata /Subtype /XML /Filter /DCTDecode"), explained.RuleID)
		if got.Outcome != rule.OutcomeUndecided || got.Counts != (rule.Counts{}) || len(got.Findings) != 1 || got.Findings[0].Code != facts.WhyMetadataFilter || got.Findings[0].Location.On != rule.OnDocument {
			t.Errorf("got %+v", got)
		}
	})
}

func checkIdentification(t *testing.T, data []byte, wantExplained bool, explained rule.Finding) {
	t.Helper()
	got := outcomeOf(t, data, explained.RuleID)
	if got.Outcome != rule.OutcomeFail || got.Counts != (rule.Counts{Failed: 1}) || len(got.Findings) != 1 {
		t.Fatalf("got %+v", got)
	}
	f := got.Findings[0]
	f.ID, f.IDMayMove, f.Target = "", false, nil
	if wantExplained {
		if !reflect.DeepEqual(f, explained) {
			t.Errorf("got  %+v\nwant %+v", f, explained)
		}
		return
	}
	if !reflect.DeepEqual(f.Location, rule.Location{On: rule.OnDocument}) || f.Code == explained.Code || strings.Contains(f.Message, "PDF/UA-2") {
		t.Errorf("unexpected general failure finding: %+v", f)
	}
}
