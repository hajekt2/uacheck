package quality_test

import (
	"bytes"
	"fmt"
	"slices"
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
			passage + " /P[2] de English", "Correct the Lang entry of this tag."},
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

// Lang counts on a Span in the content, before that of the tag (ISO 32000-1, 14.9.2.3). Elsewhere in the
// content the standard ignores it, but some readers may not, so a text in that language is not reported.
func TestDeclaredLanguageOfMarkedContent(t *testing.T) {
	text := fmt.Sprintf(" BT /F 10 Tf 20 300 Td (%s) Tj ET ", pdfText(german))
	for _, tt := range []struct{ name, catalog, content, want string }{
		{"right one", "/Lang (en)", "/Span << /MCID 0 /Lang (de-DE) >> BDC" + text + "EMC", "pass"},
		{"wrong one", "/Lang (de)", "/Span << /MCID 0 /Lang (en-US) >> BDC" + text + "EMC", "warn"},
		{"among the resources", "/Lang (en)", "/Span /MC0 BDC" + text + "EMC", "pass"},
		{"inside", "/Lang (en)", "/P << /MCID 0 >> BDC /Span << /Lang (de) >> BDC" + text + "EMC EMC", "pass"},
		{"ignored entry fits", "/Lang (en)", "/P << /MCID 0 /Lang (de) >> BDC" + text + "EMC", "pass"},
		{"ignored entry inside fits", "/Lang (en)", "/P << /MCID 0 >> BDC /P << /Lang (de) >> BDC" + text + "EMC EMC", "pass"},
		{"ignored Span around the tag fits", "/Lang (en)", "/Span << /Lang (de) >> BDC /P << /MCID 0 >> BDC" + text + "EMC EMC", "pass"},
		{"entry that applies fits", "/Lang (de)", "/P << /MCID 0 /Lang (en) >> BDC" + text + "EMC", "pass"},
		{"neither fits", "/Lang (en)", "/P << /MCID 0 /Lang (fr) >> BDC" + text + "EMC", "warn en"},
		{"neither fits, with a Span", "/Lang (de)", "/P << /MCID 0 /Lang (fr) >> BDC /Span << /Lang (en) >> BDC" + text + "EMC EMC", "warn en"},
	} {
		page := pdftest.Page{Resources: orderFonts + "/Properties << /MC0 << /MCID 0 /Lang (de) >> >>", Content: tt.content}
		objects := pdftest.DocumentObjects([]pdftest.Page{page}, []pdftest.Element{tag("P", 0)}, plainHelvetica)
		objects[0] = strings.Replace(objects[0], "/Lang (en-US)", tt.catalog, 1)
		res := runQualityRule(t, quality.DeclaredLanguageFitsText, pdftest.SerializeWithInfo(objects, 5))
		got := string(res.Outcome)
		if len(res.Findings) == 1 {
			got = fmt.Sprintf("%s %s", got, res.Findings[0].Facts["declared"])
		}
		if !strings.HasPrefix(got, tt.want) {
			t.Errorf("%s: got %s, want %s: %+v", tt.name, got, tt.want, res.Findings)
		}
	}
}

// Texts with a Lang that the standard ignores, but that fits, do not count for the document either.
func TestDeclaredLanguageIgnoredInDocument(t *testing.T) {
	var content strings.Builder
	for i, lang := range []string{"/Lang (de)", "/Lang (de)", "", ""} {
		text := []string{german, german2, german, english}[i]
		fmt.Fprintf(&content, "/P << /MCID %d %s >> BDC BT /F 10 Tf 20 %d Td (%s) Tj ET EMC ", i, lang, 380-15*i, pdfText(text))
	}
	res := runQualityRule(t, quality.DeclaredLanguageFitsText, orderPDF([]pdftest.Page{{Resources: orderFonts, Content: content.String()}}, []pdftest.Element{tag("P", 0), tag("P", 1), tag("P", 2), tag("P", 3)}))
	if len(res.Findings) != 1 || res.Findings[0].Code != "passage-language-other" || !strings.HasSuffix(res.Findings[0].Location.StructPath, "/P[3]") {
		t.Errorf("got %+v", res.Findings)
	}
}

// Every Lang entry in the content needs its own correction.
func TestDeclaredLanguageOfSeveralMarks(t *testing.T) {
	content := fmt.Sprintf("/Span << /MCID 0 /Lang (en) >> BDC BT /F 10 Tf 20 380 Td (%s) Tj ET EMC /Span << /MCID 1 /Lang (en) >> BDC BT /F 10 Tf 20 360 Td (%s) Tj ET EMC", pdfText(german), pdfText(german2))
	res := runQualityRule(t, quality.DeclaredLanguageFitsText, orderPDF([]pdftest.Page{{Resources: orderFonts, Content: content}}, []pdftest.Element{tag("P", 0), tag("P", 1)}))
	if len(res.Findings) != 1 || res.Findings[0].Code != "document-language-other" || !strings.Contains(res.Findings[0].Message, "Correct the Lang entry of this marked content, which is the first of 2") {
		t.Errorf("got %+v", res.Findings)
	}
}

// Every finding stands on passages that are clear on their own, and says what they have in common.
func TestDeclaredLanguageOfSeveralPassages(t *testing.T) {
	const (
		french     = "Vous pouvez modifier votre demande si vous ne souhaitez plus recevoir de courrier de notre part."
		indonesian = "Anda dapat membatalkan perjanjian kapan saja jika tidak lagi membutuhkan layanan ini, dan kami akan mengirim surat."
		danish     = "Vi har ikke modtaget dit brev, og hvis du ikke har andet at sige, bliver sagen behandlet af os efter reglerne."
		norwegian  = "Vi har ikke mottatt brevet ditt, og hvis du ikke har noe annet å si, blir saken behandlet av oss etter reglene."
		sixteen    = "Please send us your letter if you no longer need it and we will cancel it."
	)
	p := func(n int) (tags []pdftest.Element) {
		for i := range n {
			tags = append(tags, tag("P", i))
		}
		return tags
	}
	page2 := inLang(tag("Span", 0), "fr")
	page2.Page = 1
	next := tag("Span", 0)
	next.Page = 1
	en := func(n int) pdftest.Element { return inLang(tag("P", n), "en") }
	section := func(kids ...pdftest.Element) pdftest.Element {
		return inLang(pdftest.Element{Role: "Sect", Kids: kids}, "en")
	}
	const all, this, set, each = "Correct the document language", "Correct the Lang entry of this tag.", "Set Lang for ", "Each of them needs the change."
	for _, tt := range []struct {
		name  string
		tags  []pdftest.Element
		pages [][]string
		want  []string // code, place, page, languages and advice
		pass  int
	}{
		{"spans on two pages", []pdftest.Element{tag("P", 0), {Role: "P", Kids: []pdftest.Element{inLang(tag("Span", 1), "fr"), page2}}}, [][]string{{english, "Paris"}, {german}},
			[]string{"passage /P[2]/Span[2] 2 fr German: " + this}, 1},
		{"mostly short texts", p(5), [][]string{{"Customer reference number and invoice date", "Billing address and shipping address", "Payment details and delivery information", "Customer service and complaints department", german}},
			[]string{"passage /P[5] 1 en German: " + set}, 0},
		{"two halves", []pdftest.Element{tag("P", 0), inLang(tag("P", 1), "de")}, [][]string{{german, sixteen}},
			[]string{"passage /P[1] 1 en German: " + set, "passage /P[2] 1 de English: " + this}, 0},
		{"beside the document", p(5), [][]string{{german, german2, french, german, english}},
			[]string{"document  0 en German: " + all, "passage /P[3] 1 en French: " + set}, 1},
		{"beside an unknown language", []pdftest.Element{inLang(tag("P", 0), "id"), inLang(tag("P", 1), "id"), inLang(tag("P", 2), "fr")}, [][]string{{indonesian, indonesian, english}},
			[]string{"passage /P[3] 1 fr English: " + this}, 0},
		{"Danish and Norwegian", p(5), [][]string{{danish, danish, norwegian, english, english2}},
			[]string{"passage /P[1] 1 en Danish: " + set, "passage /P[3] 1 en Norwegian: " + set}, 2},
		{"entries of their own", []pdftest.Element{tag("P", 0), en(1), en(2), en(3), tag("P", 4)}, [][]string{{english, german, german2, german, german2}},
			[]string{"document /P[2] 1 en German: " + each, "passage /P[5] 1 en German: " + set}, 1},
		{"two entries and the document", []pdftest.Element{tag("P", 0), tag("P", 1), en(2), en(3)}, [][]string{{german, german2, german, english}},
			[]string{"passage /P[3] 1 en German: " + this, "passage /P[1] 1 en German: " + set}, 1},
		{"section with a wrong entry", []pdftest.Element{section(tag("P", 0), tag("P", 1), tag("P", 2)), tag("P", 3), tag("P", 4)}, [][]string{{german, german2, english, english, english2}},
			[]string{"passage /Sect[1] 1 en German: " + this}, 3},
		{"section with a right entry", []pdftest.Element{section(tag("P", 0), tag("P", 1), tag("P", 2)), tag("P", 3)}, [][]string{{english, german, english2, german}},
			[]string{"passage /Sect[1]/P[2] 1 en German: " + set}, 2},
		{"paragraph on two pages", []pdftest.Element{tag("P", 1), inLang(pdftest.Element{Role: "P", Kids: []pdftest.Element{tag("Span", 0), next}}, "fr")}, [][]string{{"Paris", english}, {german}},
			[]string{"passage /P[2] 2 fr German: " + this}, 1},
	} {
		res := runQualityRule(t, quality.DeclaredLanguageFitsText, langPDF("/Lang (en)", tt.tags, tt.pages...))
		var got []string
		for _, f := range res.Findings {
			advice := "?"
			for _, a := range []string{all, this, set, each} {
				if strings.Contains(f.Message, a) {
					advice = a
				}
			}
			got = append(got, fmt.Sprintf("%s %s %d %s %s: %s", strings.TrimSuffix(f.Code, "-language-other"), strings.TrimPrefix(f.Location.StructPath, "/StructTreeRoot"), f.Location.Page, f.Facts["declared"], f.Facts["seems_to_be"], advice))
		}
		if !slices.Equal(got, tt.want) || res.Counts.Passed != tt.pass {
			t.Errorf("%s: got %q and %d passed, want %q and %d", tt.name, got, res.Counts.Passed, tt.want, tt.pass)
		}
	}
}

// wordsInLetters says that the letters of "Notice" stand for the words of a German sentence.
var wordsInLetters = strings.Replace(pdftest.ASCIIToUnicode, "1 beginbfrange\n<20> <7E> <0020>\nendbfrange", "6 beginbfchar\n"+
	"<4E> <005300690065002000660069006E00640065006E0020>\n<6F> <006800690065007200200061006C006C00650073002C0020>\n"+
	"<74> <00770061007300200077006900720020006D006900740020>\n<69> <00490068006E0065006E002000760065007200650069006E00620061007200740020>\n"+
	"<63> <0068006100620065006E002C002000770065006E006E00200053006900650020>\n<65> <006E006F00630068002000650069006E006500200046007200610067006500200068006100620065006E002E>\nendbfchar", 1)

func TestDeclaredLanguageUndecided(t *testing.T) {
	page := func(content string) []byte {
		return orderPDF([]pdftest.Page{{Resources: orderFonts, Content: content}}, []pdftest.Element{tag("P", 0)})
	}
	unreadable := pdftest.Document([]pdftest.Page{{Resources: orderFonts, Content: put(0, 20, 300, pdfText(german)) + " BT (never closed"}}, []pdftest.Element{tag("P", 0)}, plainHelvetica)
	none := bytes.Replace(unreadable, []byte("/Lang (en-US)"), []byte("             "), 1)
	if res := runQualityRule(t, quality.DeclaredLanguageFitsText, none); res.Outcome != "not_applicable" {
		t.Errorf("no declared language: got %s: %+v", res.Outcome, res.Findings)
	}
	for name, data := range map[string][]byte{
		"content that ends too early": page(put(0, 20, 300, pdfText(english)) + " BT (never closed"),
		"a font without characters": pdftest.Document([]pdftest.Page{{Resources: orderFonts, Content: put(0, 20, 300, "abc")}}, []pdftest.Element{tag("P", 0)},
			"<< /Type /Font /Subtype /Type1 /BaseFont /Unknown /FirstChar 97 /LastChar 99 /Widths [500 500 500] /Encoding << /Differences [97 /g1 /g2 /g3] >> >>"),
		"a font whose code for one letter stands for words": pdftest.Document([]pdftest.Page{{Resources: orderFonts, Content: put(0, 20, 300, "Notice")}}, []pdftest.Element{tag("P", 0)},
			strings.Replace(plainHelvetica, ">>", "/ToUnicode 9 0 R >>", 1), pdftest.Stream("", wordsInLetters)),
		"some text that cannot be read": pdftest.Document([]pdftest.Page{{Resources: "/Font << /F 8 0 R /G 9 0 R >>", Content: put(0, 20, 300, pdfText(english)) + " " + strings.Replace(put(1, 20, 200, "abcabcabc"), "/F", "/G", 1)}}, []pdftest.Element{tag("P", 0), tag("P", 1)},
			plainHelvetica, "<< /Type /Font /Subtype /Type1 /BaseFont /Unknown /FirstChar 97 /LastChar 99 /Widths [500 500 500] /Encoding << /Differences [97 /g1 /g2 /g3] >> >>"),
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
