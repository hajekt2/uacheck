package document

import (
	"encoding/hex"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

type titleSpelling struct {
	Text     *string        `json:"$string"`
	UTF16    *string        `json:"$utf16be"`
	UTF8     *string        `json:"$utf8bom"`
	Name     *string        `json:"$name"`
	Indirect *titleSpelling `json:"$indirect"`
}

// write adds an object for an indirect value, after those of titleInputFile.
func (s *titleSpelling) write(t *testing.T, objects *[]string) string {
	t.Helper()
	bytes := func(b []byte) string { return "<" + hex.EncodeToString(b) + ">" }
	switch {
	case s == nil:
		return "null"
	case s.Text != nil:
		var latin []byte
		for _, r := range *s.Text {
			if r > 0xff {
				t.Fatalf("%q is no single-byte string", *s.Text)
			}
			latin = append(latin, byte(r))
		}
		return bytes(latin)
	case s.UTF16 != nil:
		return pdftest.UTF16Title(*s.UTF16)
	case s.UTF8 != nil:
		return bytes([]byte("\xef\xbb\xbf" + *s.UTF8))
	case s.Name != nil:
		return "/" + *s.Name
	}
	*objects = append(*objects, s.Indirect.write(t, objects))
	return "6 0 R"
}

type titleInput struct {
	Info map[string]*titleSpelling `json:"info"`
	XMP  *struct {
		Title *struct {
			Default      *string     `json:"x_default"`
			Alternatives [][2]string `json:"alternatives"`
		} `json:"title"`
		Date *struct {
			Form, Text string
		} `json:"modify_date"`
	} `json:"xmp"`
}

func titleInputFile(t *testing.T, c titleInput) []byte {
	t.Helper()
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Count 1 /Kids [3 0 R] >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>", "null", "null"}
	info := 0
	if c.Info != nil {
		info = 4
		var entries strings.Builder
		for key, name := range map[string]string{"title": "/Title", "mod_date": "/ModDate"} {
			if value, ok := c.Info[key]; ok {
				entries.WriteString(name + " " + value.write(t, &objects) + " ")
			}
		}
		objects[3] = "<< " + entries.String() + ">>"
	}
	if c.XMP != nil {
		var attributes, body, items string
		if date := c.XMP.Date; date != nil && date.Form == "attribute" {
			attributes = `xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmp:ModifyDate="` + date.Text + `"`
		} else if date != nil {
			body = `<xmp:ModifyDate xmlns:xmp="http://ns.adobe.com/xap/1.0/">` + date.Text + `</xmp:ModifyDate>`
		}
		if title := c.XMP.Title; title != nil {
			escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace
			item := func(language, text string) {
				items += `<rdf:li xml:lang="` + language + `">` + escape(text) + `</rdf:li>`
			}
			if title.Default != nil {
				item("x-default", *title.Default)
			}
			for _, pair := range title.Alternatives {
				item(pair[0], pair[1])
			}
			body += altTitle(items)
		}
		objects[0] = "<< /Type /Catalog /Pages 2 0 R /Metadata 5 0 R >>"
		objects[4] = pdftest.Stream("/Type /Metadata /Subtype /XML", dcTitle(attributes, body))
	}
	return pdftest.SerializeWithInfo(objects, info)
}

func TestTitleNotPathMetadata(t *testing.T) {
	for _, c := range documentCases[struct {
		ID       string
		Syntax   titleInput
		Expected string
	}](t, "structure-misc-b-pdf-adapter", 34) {
		t.Run(c.ID, func(t *testing.T) {
			if got := titleAnswer(t, open(t, titleInputFile(t, c.Syntax))); got != c.Expected {
				t.Errorf("answer = %q, want %q", got, c.Expected)
			}
		})
	}
}

func TestTitleNotPathStrings(t *testing.T) {
	for _, c := range documentCases[struct {
		ID       string
		Title    *string
		Expected string
	}](t, "generated-text", 17) {
		t.Run(c.ID, func(t *testing.T) {
			info := ""
			if c.Title != nil {
				info = "/Title " + pdftest.UTF16Title(*c.Title)
			}
			if got := titleAnswer(t, open(t, titleFile(info, ""))); got != c.Expected {
				t.Errorf("answer = %q, want %q", got, c.Expected)
			}
		})
	}
}

// A whole document has a title in one language that is not the default, among other
// properties. Its information dictionary has entries but no Title, so nothing else could give
// the answer.
func TestTitleNotPathOfADocument(t *testing.T) {
	document := func(items, info string) []byte {
		objects := pdftest.DocumentObjects([]pdftest.Page{{}}, []pdftest.Element{{Role: "Document"}})
		objects[3] = pdftest.Stream("/Type /Metadata /Subtype /XML", dcTitle(`xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmp:CreatorTool="a.docx"`,
			"<dc:format>application/pdf</dc:format>"+altTitle(items)+"<dc:creator><rdf:Seq><rdf:li>C:\\report.pdf</rdf:li></rdf:Seq></dc:creator>"))
		objects[4] = "<< /Creator (a.docx) /Producer (b.pdf) " + info + " >>"
		return pdftest.SerializeWithInfo(objects, 5)
	}
	for _, tt := range []struct{ name, items, info, want string }{
		{"a title", `<rdf:li xml:lang="en-US">Timetable</rdf:li>`, "", titleIsPass},
		{"a file name", `<rdf:li xml:lang="en-US">timetable.docx</rdf:li>`, "", titleXMP},
		{"no title", "", "", titleIsNone},
		{"a file name in Info only", "", "/Title (timetable.docx)", titleInfo},
		{"a title that cannot be read", `<rdf:li rdf:value="Timetable"/>`, "", "undecided title-form-unsupported xmp"},
	} {
		if got := titleAnswer(t, open(t, document(tt.items, tt.info))); got != tt.want {
			t.Errorf("%s: answer = %q, want %q", tt.name, got, tt.want)
		}
	}
}
