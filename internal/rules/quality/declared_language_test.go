package quality_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rules/quality"
)

const (
	english  = "You can cancel the agreement at any time if you no longer need it, and we will send you a letter."
	english2 = "This is what you have to pay for each month, unless there is something else in the agreement."
	german   = "Sie finden hier alles, was wir mit Ihnen vereinbart haben, wenn Sie noch eine Frage haben."
	german2  = "Wir schicken Ihnen einen Brief, sobald wir wissen, ob das auch nach dem Umzug noch gilt."
	swedish  = "Du kan inte ta med dig avtalet till en annan bostad, men vi hjälper dig om du har en fråga."
)

func inLang(e pdftest.Element, lang string) pdftest.Element {
	e.Entries += " /Lang (" + lang + ")"
	return e
}

// langPDF has a document language, texts on pages and tags for them.
func langPDF(lang string, tags []pdftest.Element, pages ...[]string) []byte {
	var list []pdftest.Page
	for _, texts := range pages {
		var content strings.Builder
		for i, text := range texts {
			content.WriteString(put(i, 20, 380-15*i, pdfText(text)))
		}
		list = append(list, pdftest.Page{Resources: orderFonts, Content: content.String()})
	}
	objects := pdftest.DocumentObjects(list, tags, plainHelvetica)
	objects[0] = strings.Replace(objects[0], "/Lang (en-US)", lang, 1)
	return pdftest.SerializeWithInfo(objects, 5)
}

// pdfText writes a text in WinAnsiEncoding, which has the letters of Latin 1 where Unicode has them.
func pdfText(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r < 0x80 {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, `\%03o`, r)
		}
	}
	return b.String()
}

func TestDeclaredLanguageFitsText(t *testing.T) {
	const whole, passage = "document-language-other", "passage-language-other"
	page2 := func(e pdftest.Element) pdftest.Element { e.Page = 1; return e }
	list := pdftest.Element{Role: "L", Kids: []pdftest.Element{tag("LI", 1), tag("LI", 2), tag("LI", 3)}}
	for _, tt := range []struct {
		name, lang string
		tags       []pdftest.Element
		pages      [][]string
		want       string // code, place and languages
		says       string // in the message
	}{
		{"document", "/Lang (en-US)", []pdftest.Element{tag("P", 0), tag("P", 1)}, [][]string{{german, german2}},
			whole + " document en German", "Lang entry of the catalog"},
		{"document tag", "/Lang (sv)", []pdftest.Element{inLang(pdftest.Element{Role: "Document", Kids: []pdftest.Element{tag("P", 0), tag("P", 1)}}, "en")}, [][]string{{german, german2}},
			whole + " /Document[1] en German", "Lang entry of this tag"},
		{"passage without Lang", "/Lang (en)", []pdftest.Element{tag("P", 0), tag("H1", 1), tag("P", 2)}, [][]string{{english, german, english2}},
			passage + " /H1[1] en German", "This passage"},
		{"passage with a wrong Lang", "/Lang (en)", []pdftest.Element{tag("P", 0), inLang(tag("P", 1), "de-DE"), tag("P", 2)}, [][]string{{english, english2, english}},
			passage + " /P[2] de English", "This passage"},
		{"English in a Swedish document", "/Lang (sv-SE)", []pdftest.Element{tag("P", 0), tag("P", 1), tag("P", 2)}, [][]string{{swedish, english, swedish}},
			passage + " /P[2] sv English", "This passage"},
		{"part of a paragraph", "/Lang (en)", []pdftest.Element{{Role: "P", Content: []int{0}, Kids: []pdftest.Element{inLang(tag("Span", 1), "fr")}}, tag("P", 2)}, [][]string{{english, german, english2}},
			passage + " /P[1]/Span[1] fr German", "This passage"},
		{"several passages", "/Lang (en)", []pdftest.Element{tag("P", 0), tag("P", 1), page2(tag("P", 0)), page2(tag("P", 1)), page2(tag("P", 2))}, [][]string{{english, german}, {german2, english2, english}},
			passage + " /P[2] en German", "2 passages on pages 1 and 2"},
		{"items of a list", "/Lang (en)", []pdftest.Element{tag("P", 0), list, tag("P", 4)}, [][]string{{english, "Fragen und Antworten", "Was wir nicht zahlen", "Wenn Sie umziehen", english2}},
			passage + " /L[1]/LI[1] en German", "This passage"},

		// Silent on purpose.
		{"right language", "/Lang (en-GB)", []pdftest.Element{tag("P", 0), tag("P", 1)}, [][]string{{english, english2}}, "pass", ""},
		{"passage with its Lang", "/Lang (en)", []pdftest.Element{tag("P", 0), inLang(tag("P", 1), "de")}, [][]string{{english, german}}, "pass", ""},
		{"a few words", "/Lang (en)", []pdftest.Element{tag("P", 0), tag("P", 1)}, [][]string{{english, "Das ist nicht alles"}}, "pass", ""},
		{"two languages in one paragraph", "/Lang (en)", []pdftest.Element{tag("P", 0)}, [][]string{{english + " " + german}}, "pass", ""},
		{"cited work", "/Lang (en)", []pdftest.Element{tag("P", 0), tag("P", 1)}, [][]string{{english, "Meier, K.: Wenn das Recht nicht mehr gilt und was wir wissen. Berlin 1998."}}, "pass", ""},
		{"code and bibliography", "/Lang (en)", []pdftest.Element{tag("P", 0), {Role: "P", Kids: []pdftest.Element{tag("Code", 1)}}, {Role: "P", Kids: []pdftest.Element{tag("BibEntry", 2)}}}, [][]string{{english, german, german2}}, "pass", ""},
		{"alternative text", "/Lang (en)", []pdftest.Element{tag("P", 0), {Role: "P", Entries: "/Alt (Contact)", Content: []int{1}}}, [][]string{{english, german}}, "pass", ""},
		{"replacement in the declared language", "/Lang (en)", []pdftest.Element{{Role: "P", Entries: "/ActualText (" + english + ")", Content: []int{0}}}, [][]string{{german}}, "pass", ""},

		// Not applicable.
		{"unknown language", "/Lang (tlh)", []pdftest.Element{tag("P", 0)}, [][]string{{german}}, "not_applicable", ""},
		{"no language", "", []pdftest.Element{tag("P", 0)}, [][]string{{german}}, "not_applicable", ""},
		{"no words", "/Lang (en)", []pdftest.Element{tag("P", 0)}, [][]string{{"12 500,00"}}, "not_applicable", ""},
	} {
		res := runQualityRule(t, quality.DeclaredLanguageFitsText, langPDF(tt.lang, tt.tags, tt.pages...))
		got, message := string(res.Outcome), ""
		if len(res.Findings) == 1 {
			f := res.Findings[0]
			place := f.Location.StructPath
			if place == "" {
				place = string(f.Location.On)
			}
			got, message = fmt.Sprintf("%s %s %s %s", f.Code, strings.TrimPrefix(place, "/StructTreeRoot"), f.Facts["declared"], f.Facts["seems_to_be"]), f.Message
		}
		if got != tt.want || len(res.Findings) > 1 || !strings.Contains(message, tt.says) {
			t.Errorf("%s: got %s, want %s: %+v", tt.name, got, tt.want, res.Findings)
		}
		if strings.Contains(message, "Sie") || strings.Contains(message, "agreement") {
			t.Errorf("%s: the message quotes the text: %s", tt.name, message)
		}
	}
}

// Programs write the language of a text into the marked content too, which is nearer than the tag.
func TestDeclaredLanguageOfMarkedContent(t *testing.T) {
	for _, tt := range []struct{ name, catalog, properties, resources, want string }{
		{"right one", "/Lang (en)", "/Lang (de-DE)", "", "pass"},
		{"wrong one", "/Lang (de)", "/Lang (en-US)", "", "warn"},
		{"right one among the resources", "/Lang (en)", "", "/Properties << /MC0 << /MCID 0 /Lang (de) >> >>", "pass"},
	} {
		properties := "<< /MCID 0 " + tt.properties + " >>"
		if tt.resources != "" {
			properties = "/MC0"
		}
		page := pdftest.Page{Resources: orderFonts + tt.resources, Content: fmt.Sprintf("/P %s BDC BT /F 10 Tf 20 300 Td (%s) Tj ET EMC", properties, pdfText(german))}
		objects := pdftest.DocumentObjects([]pdftest.Page{page}, []pdftest.Element{tag("P", 0)}, plainHelvetica)
		objects[0] = strings.Replace(objects[0], "/Lang (en-US)", tt.catalog, 1)
		if res := runQualityRule(t, quality.DeclaredLanguageFitsText, pdftest.SerializeWithInfo(objects, 5)); string(res.Outcome) != tt.want {
			t.Errorf("%s: got %s, want %s: %+v", tt.name, res.Outcome, tt.want, res.Findings)
		}
	}
}

func TestDeclaredLanguageUndecided(t *testing.T) {
	page := func(content string) []byte {
		return orderPDF([]pdftest.Page{{Resources: orderFonts, Content: content}}, []pdftest.Element{tag("P", 0)})
	}
	for name, data := range map[string][]byte{
		"content that ends too early": page(put(0, 20, 300, pdfText(english)) + " BT (never closed"),
		"a font without characters": pdftest.Document([]pdftest.Page{{Resources: orderFonts, Content: put(0, 20, 300, "abc")}}, []pdftest.Element{tag("P", 0)},
			"<< /Type /Font /Subtype /Type1 /BaseFont /Unknown /FirstChar 97 /LastChar 99 /Widths [500 500 500] /Encoding << /Differences [97 /g1 /g2 /g3] >> >>"),
	} {
		if res := runQualityRule(t, quality.DeclaredLanguageFitsText, data); res.Outcome != "undecided" {
			t.Errorf("%s: got %s: %+v", name, res.Outcome, res.Findings)
		}
	}
}

// Many elements share a long text, or have one short text each.
func TestDeclaredLanguageLimits(t *testing.T) {
	var marks strings.Builder
	var shared, short []pdftest.Element
	for i := range 5_000 {
		marks.WriteString(put(i, 20, 300, "ist nicht"))
		shared = append(shared, pdftest.Element{Role: "P", Entries: "/ActualText 9 0 R", Content: []int{i}})
		short = append(short, tag("P", i))
	}
	for name, tags := range map[string][]pdftest.Element{"shared": shared, "short": short} {
		doc, err := facts.Open(t.Context(), orderObjects(marks.String(), tags, "("+strings.Repeat(english+" ", 100)+")"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.ContentGeometry(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := quality.DeclaredLanguageFitsText(t.Context(), doc); err != nil || time.Since(start) > 10*time.Second {
			t.Errorf("%s: %v after %s", name, err, time.Since(start))
		}
		t.Log(name, time.Since(start))
	}
}
