package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

const (
	titleIsPass = "pass"
	titleIsNone = "not_applicable"
	titleXMP    = "warn title-is-path xmp"
	titleInfo   = "warn title-is-path info"
)

// titleAnswer is the outcome, and for a finding also its code and source.
func titleAnswer(t *testing.T, doc *facts.Document) string {
	t.Helper()
	result, err := TitleNotPath(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	for i := range result.Findings {
		result.Findings[i].RuleID = result.RuleID
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	answer := string(result.Outcome)
	for _, f := range result.Findings {
		if f.Location.On != rule.OnDocument {
			t.Fatalf("finding is on %v", f.Location.On)
		}
		source, ok := f.Facts["source"].(string)
		if !ok || len(f.Facts) != 1 {
			t.Fatalf("facts = %v", f.Facts)
		}
		answer += " " + f.Code + " " + source
	}
	return answer
}

// dcTitle is a packet whose description holds body and has attributes.
func dcTitle(attributes, body string) string {
	return `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" ` + attributes + `>` + body +
		`</rdf:Description></rdf:RDF></x:xmpmeta>`
}

func altTitle(items string) string { return "<dc:title><rdf:Alt>" + items + "</rdf:Alt></dc:title>" }

func defaultTitle(text string) string {
	return dcTitle("", altTitle(`<rdf:li xml:lang="x-default">`+text+`</rdf:li>`))
}

// titleFile has an Info dictionary with these entries and an XMP packet; an empty
// argument leaves its source out.
func titleFile(info, xmp string) []byte {
	var body, packet *string
	if info != "" {
		info = "<< " + info + " >>"
		body = &info
	}
	if xmp != "" {
		packet = &xmp
	}
	return pdftest.TitleV2(body, packet)
}

func TestTitleNotPathSources(t *testing.T) {
	const path, words = "/Title (report.docx)", "/Title (Annual report)"
	for _, c := range []struct{ name, info, xmp, want string }{
		{"no title source", "", "", titleIsNone},
		{"info without a title", "/Producer (test)", "", titleIsNone},
		{"info title", words, "", titleIsPass},
		{"info path", path, "", titleInfo},
		{"xmp title", "", defaultTitle("Annual report"), titleIsPass},
		{"xmp path", "", defaultTitle("report.docx"), titleXMP},
		{"xmp words beside an info path", path, defaultTitle("Annual report"), titleIsPass},
		{"xmp path beside info words", words, defaultTitle("report.docx"), titleXMP},
		{"dates do not choose", words + " /ModDate (D:20270101000000Z)", defaultTitle("report.docx"), titleXMP},
		{"a damaged info title does not matter", "/Title /x /Title /y", defaultTitle("Annual report"), titleIsPass},
		{"xmp without a title", path, dcTitle("", ""), titleInfo},
		{"blank xmp title", path, defaultTitle(" \n"), titleInfo},
		{"title as an attribute", path, dcTitle(`dc:title="Words"`, ""), "undecided title-form-unsupported xmp"},
		{"no rdf", path, `<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`, titleInfo},
		{"malformed xml", path, `<x:xmpmeta`, titleInfo},
		{"blank everywhere", "/Title (   )", defaultTitle(" "), titleIsNone},

		{"the default item wins", "", dcTitle("", altTitle(`<rdf:li xml:lang="en">Words</rdf:li><rdf:li xml:lang="x-default">a.docx</rdf:li>`)), titleXMP},
		{"else the first item", "", dcTitle("", altTitle(`<rdf:li xml:lang="en">a.docx</rdf:li><rdf:li xml:lang="fr">Words</rdf:li>`)), titleXMP},
		{"a blank default item is passed over", path, dcTitle("", altTitle(`<rdf:li xml:lang="x-default"></rdf:li><rdf:li>Words</rdf:li>`)), titleIsPass},
		{"items are not joined", "", dcTitle("", altTitle("\n <rdf:li>a.docx</rdf:li>\n <rdf:li>b.docx</rdf:li>\n ")), titleXMP},
		{"a plain value", "", dcTitle("", "<dc:title>a.docx</dc:title>"), titleXMP},
		{"escaped text", "", defaultTitle("Tom &amp; Jerry &lt;report&gt;"), titleIsPass},
		{"a sequence", "", dcTitle("", "<dc:title><rdf:Seq><rdf:li>a.docx</rdf:li></rdf:Seq></dc:title>"), titleXMP},
		{"the same title twice", "", dcTitle("", altTitle("<rdf:li>a.docx</rdf:li>")+altTitle("<rdf:li>a.docx</rdf:li>")), titleXMP},
		{"a second blank title", "", dcTitle("", altTitle("<rdf:li>a.docx</rdf:li>")+altTitle("<rdf:li></rdf:li>")), titleXMP},

		{"two titles", path, dcTitle("", altTitle("<rdf:li>A</rdf:li>")+altTitle("<rdf:li>a.docx</rdf:li>")), "undecided title-repeated xmp"},
		{"item with elements", path, defaultTitle("<b>a.docx</b>"), "undecided title-form-unsupported xmp"},
		{"qualified item", path, dcTitle("", altTitle(`<rdf:li rdf:parseType="Resource"><rdf:value>a.docx</rdf:value></rdf:li>`)), "undecided title-form-unsupported xmp"},
		{"qualified value", path, dcTitle("", "<dc:title><rdf:Description><rdf:value>a.docx</rdf:value></rdf:Description></dc:title>"), "undecided title-form-unsupported xmp"},
		{"value attribute on the title", path, dcTitle("", `<dc:title rdf:value="a.docx"/>`), "undecided title-form-unsupported xmp"},
		{"resource attribute on the title", path, dcTitle("", `<dc:title rdf:resource="a.docx"/>`), "undecided title-form-unsupported xmp"},
		{"parse type on the title", path, dcTitle("", `<dc:title rdf:parseType="Resource"><rdf:value>a.docx</rdf:value></dc:title>`), "undecided title-form-unsupported xmp"},
		{"value attribute on an item", path, dcTitle("", altTitle(`<rdf:li rdf:value="a.docx"/>`)), "undecided title-form-unsupported xmp"},
		{"resource attribute on an item", path, dcTitle("", altTitle(`<rdf:li rdf:resource="a.docx"/>`)), "undecided title-form-unsupported xmp"},
		{"text in the array", path, dcTitle("", altTitle("a.docx")), "undecided title-form-unsupported xmp"},
		{"text beside an item", path, dcTitle("", altTitle("a.docx<rdf:li>Words</rdf:li>")), "undecided title-form-unsupported xmp"},
		{"text beside the array", path, dcTitle("", "<dc:title>a.docx<rdf:Alt><rdf:li>Words</rdf:li></rdf:Alt></dc:title>"), "undecided title-form-unsupported xmp"},
		{"two arrays", path, dcTitle("", "<dc:title><rdf:Alt><rdf:li>Words</rdf:li></rdf:Alt><rdf:Alt><rdf:li>a.docx</rdf:li></rdf:Alt></dc:title>"), "undecided title-form-unsupported xmp"},
		{"language and namespace attributes", path, dcTitle("", `<dc:title xml:lang="en" xmlns:q="urn:q"><rdf:Alt><rdf:li xml:lang="en" xmlns="urn:d">Words</rdf:li></rdf:Alt></dc:title>`), titleIsPass},
		// Some tools write lang without the xml prefix.
		{"unprefixed lang on an item", path, dcTitle("", altTitle(`<rdf:li lang="x-default">Words</rdf:li>`)), titleIsPass},
		{"unprefixed lang on an empty item", path, dcTitle("", altTitle(`<rdf:li lang="x-default"/>`)), titleInfo},
		{"unprefixed value", path, dcTitle("", altTitle(`<rdf:li value="a.docx"/>`)), "undecided title-form-unsupported xmp"},
		{"title as an attribute and an element", path, dcTitle(`dc:title="a.docx"`, altTitle("<rdf:li>Words</rdf:li>")), "undecided title-form-unsupported xmp"},
		{"resource attribute on the array", path, dcTitle("", `<dc:title><rdf:Alt rdf:resource="a.docx"/></dc:title>`), "undecided title-form-unsupported xmp"},
		{"value attribute on a filled array", path, dcTitle("", `<dc:title><rdf:Alt rdf:value="a.docx"><rdf:li>Words</rdf:li></rdf:Alt></dc:title>`), "undecided title-form-unsupported xmp"},
		{"language and namespace on the array", path, dcTitle("", `<dc:title><rdf:Alt xml:lang="en" lang="en" xmlns:q="urn:q"><rdf:li>Words</rdf:li></rdf:Alt></dc:title>`), titleIsPass},

		{"a bag", "", dcTitle("", "<dc:title><rdf:Bag><rdf:li>a.docx</rdf:li></rdf:Bag></dc:title>"), titleXMP},
		{"the default language in any case", "", dcTitle("", altTitle(`<rdf:li xml:lang="en">Words</rdf:li><rdf:li xml:lang="X-Default">a.docx</rdf:li>`)), titleXMP},
		{"the first of two default items", "", dcTitle("", altTitle(`<rdf:li xml:lang="x-default">a.docx</rdf:li><rdf:li xml:lang="x-default">Words</rdf:li>`)), titleXMP},
		{"a white space item is passed over", path, dcTitle("", altTitle("<rdf:li> \n </rdf:li><rdf:li>a.docx</rdf:li>")), titleXMP},
		{"a blank plain value", path, dcTitle("", "<dc:title> \n </dc:title>"), titleInfo},
		{"a blank first title", "", dcTitle("", "<dc:title> </dc:title><dc:title>a.docx</dc:title>"), titleXMP},
		{"the same plain title twice", "", dcTitle("", "<dc:title>a.docx</dc:title><dc:title>a.docx</dc:title>"), titleXMP},
		{"items, then another plain title", "", dcTitle("", altTitle("<rdf:li>a.docx</rdf:li>")+"<dc:title>Words</dc:title>"), "undecided title-repeated xmp"},
		{"two default titles", path, dcTitle("", altTitle(`<rdf:li xml:lang="x-default">Words</rdf:li>`)+altTitle(`<rdf:li xml:lang="x-default">a.docx</rdf:li>`)), "undecided title-repeated xmp"},

		{"an item outside an array", path, dcTitle("", "<dc:title><rdf:li>Words</rdf:li></dc:title>"), "undecided title-form-unsupported xmp"},
		{"an item inside an item", path, dcTitle("", altTitle("<rdf:li>a<rdf:li>b</rdf:li></rdf:li>")), "undecided title-form-unsupported xmp"},
		{"unsupported encoding", path, "\xfe\xff\x00<\x00x\x00/\x00>", "undecided metadata-xml-encoding-unsupported xmp"},
		{"a document type", path, "<!DOCTYPE x []>" + defaultTitle("A"), "undecided metadata-xml-dtd-unsupported xmp"},

		{"blank info title", "/Title (  \\t\\n)", "", titleIsNone},
		{"blank utf-16 info title", "/Title <feff00a0300000200000>", "", titleIsNone},
		{"null info title", "/Title null", "", titleIsNone},
		{"trailing zero bytes", "/Title (a.docx\\000\\000)", "", titleInfo},
		{"trailing utf-16 zero", "/Title <feff0061002e0070006400660000>", "", titleInfo},
		{"utf-16", "/Title " + pdftest.UTF16Title("résumé.docx"), "", titleInfo},
		{"utf-8", "/Title <efbbbf" + "612e706466>", "", titleInfo},
		{"language escape", "/Title <feff001b656e001b0061002e007000640066>", "", titleInfo},
		{"pdfdoc letters", "/Title (Caf\\351 du monde)", "", titleIsPass},
		{"info title name", "/Title /report", "", "undecided wrong-type info"},
		{"info title twice", words + " " + path, "", "undecided duplicate-key info"},
		{"undefined byte", "/Title (a\\177.pdf)", "", "undecided text-undecodable info"},
		{"odd utf-16", "/Title <feff00>", "", "undecided text-undecodable info"},
		{"missing title object", "/Title 90 0 R", "", titleIsNone},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := titleAnswer(t, open(t, titleFile(c.info, c.xmp))); got != c.want {
				t.Errorf("answer = %q, want %q", got, c.want)
			}
		})
	}
}

func TestTitleNotPathObjects(t *testing.T) {
	const path = "<< /Title (a.docx) >>"
	file := func(catalog, info string, more ...string) []byte {
		objects := []string{"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>", "<< /Type /Pages /Count 0 /Kids [] >>", info}
		return pdftest.SerializeWithInfo(append(objects, more...), 3)
	}
	trailer := func(data []byte, entry string) []byte {
		return bytes.Replace(data, []byte("/Info 3 0 R"), []byte(entry), 1)
	}
	body := path
	updated := pdftest.TitleV2Update(pdftest.TitleV2(&body, nil), 4, "<< /Title (Annual report) >>")
	for _, c := range []struct {
		name, want string
		data       []byte
	}{
		{"indirect title", titleInfo, file("", "<< /Title 4 0 R >>", "(a.docx)")},
		{"indirect null title", titleIsNone, file("", "<< /Title 4 0 R >>", "null")},
		{"title reference loop", "undecided object-unreadable info", file("", "<< /Title 4 0 R >>", "4 0 R")},
		{"info is not a dictionary", "undecided wrong-type info", file("", "[1]")},
		{"info is null", titleIsNone, file("", "null")},
		{"two info entries", "undecided duplicate-key info", trailer(file("", path), "/Info 3 0 R /Info 3 0 R")},
		{"direct info dictionary", "undecided wrong-type info", trailer(file("", path), "/Info "+path)},
		{"no info entry", titleIsNone, trailer(file("", path), "")},
		{"newest revision", titleIsPass, updated},
		{"incomplete trailer chain", "undecided object-unreadable info", needsRepair(file("", path))},
		{"metadata listed twice", "undecided duplicate-key xmp", file("/Metadata 4 0 R /Metadata 4 0 R", path, pdftest.Stream("/Type /Metadata /Subtype /XML", defaultTitle("A")))},
		{"metadata is not a stream", "undecided wrong-type xmp", file("/Metadata << >>", path)},
		{"metadata of another subtype", "undecided metadata-subtype-unsupported xmp", file("/Metadata 4 0 R", path, pdftest.Stream("/Type /Metadata /Subtype /Other", defaultTitle("A")))},
		{"null metadata", titleInfo, file("/Metadata null", path)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := titleAnswer(t, open(t, c.data)); got != c.want {
				t.Errorf("answer = %q, want %q", got, c.want)
			}
		})
	}
}

// Readers differ in which value of a repeated cross-reference key they take, so
// they can find different Info dictionaries. No trailer may repeat one.
func TestTitleNotPathRepeatedCrossReferenceKeys(t *testing.T) {
	const entries = "/Root 1 0 R /Info 4 0 R"
	// revisions writes one table for each title, then a table with these links
	// to them, written with the offsets of the tables.
	revisions := func(links string, more bool, titles ...string) []byte {
		f, offsets := newFile()
		var tables []any
		for _, title := range titles {
			offsets[4] = f.object(4, "<< /Title ("+title+") >>")
			tables = append(tables, f.table(offsets, "/Size 5 "+entries))
		}
		last := f.table(map[int]int{5: f.object(5, "null")}, "/Size 6 "+entries+" "+fmt.Sprintf(links, tables...))
		if more {
			f.table(map[int]int{6: f.object(6, "null")}, fmt.Sprintf("/Size 7 %s /Prev %d", entries, last))
		}
		return f.Bytes()
	}
	// hybrid has one table that a cross-reference stream supplements.
	hybrid := func(links string) []byte {
		f, offsets := newFile()
		offsets[4] = f.object(4, "<< /Title (a.docx) >>")
		offsets[5] = f.stream(5, "/Size 6 /Root 1 0 R /Index [5 1]", -1)
		f.table(offsets, "/Size 6 "+entries+" "+fmt.Sprintf(links, offsets[5]))
		return f.Bytes()
	}
	const repeated = "undecided duplicate-key info"
	for _, c := range []struct {
		name, want string
		data       []byte
	}{
		{"one Prev", titleInfo, revisions("/Prev %d", false, "a.docx")},
		{"one XRefStm", titleInfo, hybrid("/XRefStm %d")},
		{"Prev null then set", repeated, revisions("/Prev null /Prev %d", false, "a.docx")},
		{"two Prev", repeated, revisions("/Prev %d /Prev %d", false, "Words", "a.docx")},
		{"two Prev below a sound trailer", repeated, revisions("/Prev %d /Prev %d", true, "Words", "a.docx")},
		{"XRefStm null then set", repeated, hybrid("/XRefStm null /XRefStm %d")},
	} {
		if got := titleAnswer(t, open(t, c.data)); got != c.want {
			t.Errorf("%s: answer = %q, want %q", c.name, got, c.want)
		}
	}
}

// The newest trailer with an Info entry names the dictionary.
func TestTitleNotPathNewestInfo(t *testing.T) {
	file := func(older, newer string) []byte {
		f, offsets := newFile()
		offsets[4] = f.object(4, "<< /Title ("+older+") >>")
		first := f.table(offsets, "/Size 5 /Root 1 0 R /Info 4 0 R")
		added := map[int]int{5: f.object(5, "<< /Title ("+newer+") >>")}
		f.table(added, fmt.Sprintf("/Size 6 /Root 1 0 R /Info 5 0 R /Prev %d", first))
		return f.Bytes()
	}
	for _, c := range []struct{ older, newer, want string }{
		{"a.docx", "Words", titleIsPass},
		{"Words", "a.docx", titleInfo},
	} {
		if got := titleAnswer(t, open(t, file(c.older, c.newer))); got != c.want {
			t.Errorf("%s then %s: answer = %q, want %q", c.older, c.newer, got, c.want)
		}
	}
}

// The strings of an Info dictionary are ciphertext in an encrypted file.
func TestTitleNotPathEncrypted(t *testing.T) {
	plain := titleFile("/Title (a.docx)", "")
	for name, encrypt := range map[string]func(context.Context, []byte, string, string) ([]byte, error){
		"RC4": pdftest.EncryptWithRC4Passwords,
		"AES": pdftest.EncryptWithAESPasswords,
	} {
		data, err := encrypt(t.Context(), plain, "", "owner")
		if err != nil {
			t.Fatal(err)
		}
		if got := titleAnswer(t, open(t, data)); got != titleInfo {
			t.Errorf("%s: answer = %q, want %q", name, got, titleInfo)
		}
	}
}

func TestTitleNotPathNetworkPaths(t *testing.T) {
	for title, want := range map[string]string{
		`\\server\share\my report`:  titleInfo,
		`server\\my share`:          titleInfo,
		` server\\my share `:        titleInfo,
		`files.example.com\\report`: titleInfo,
		`a_b\\x`:                    titleInfo,
		`a b\\x`:                    titleIsPass,
		`-ab\\x`:                    titleInfo,
		`server\share`:              titleIsPass,
	} {
		info := "/Title (" + strings.ReplaceAll(title, `\`, `\\`) + ")"
		if got := titleAnswer(t, open(t, titleFile(info, ""))); got != want {
			t.Errorf("%q: answer = %q, want %q", title, got, want)
		}
	}
}

// A path can name people and folders, so no finding repeats the title.
func TestTitleNotPathFindingHasNoTitle(t *testing.T) {
	const secret = "/home/kari.nordmann/secret.docx"
	for _, data := range [][]byte{titleFile("/Title ("+secret+")", ""), titleFile("", defaultTitle(secret))} {
		result, err := TitleNotPath(t.Context(), open(t, data))
		if err != nil {
			t.Fatal(err)
		}
		result.Findings[0].RuleID = result.RuleID
		if err := result.Complete(t.Context()); err != nil {
			t.Fatal(err)
		}
		written, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		if result.Outcome != rule.OutcomeWarn || result.Counts != (rule.Counts{Warned: 1}) {
			t.Fatalf("result = %s %+v", result.Outcome, result.Counts)
		}
		if strings.Contains(string(written), "kari") {
			t.Errorf("result repeats the title: %s", written)
		}
	}
}

func TestTitleNotPathLongTitle(t *testing.T) {
	for title, want := range map[string]string{
		strings.Repeat("a.", 1<<18) + "pdf": titleInfo,
		strings.Repeat("a.", 1<<18):         titleIsPass,
		strings.Repeat("word ", 1<<17):      titleIsPass,
		strings.Repeat("a", 1<<19):          titleIsPass,
	} {
		if got := titleAnswer(t, open(t, titleFile("/Title ("+title+")", ""))); got != want {
			t.Errorf("%.10q...: answer = %q, want %q", title, got, want)
		}
	}
}

// A stopped run returns the stop and leaves nothing behind for the next one.
func TestTitleNotPathStopped(t *testing.T) {
	doc := open(t, titleFile("/Title (a.docx)", ""))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := TitleNotPath(ctx, doc); !errors.Is(err, context.Canceled) {
		t.Fatalf("TitleNotPath: err = %v", err)
	}
	if _, err := doc.InfoTitle(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("InfoTitle: err = %v", err)
	}
	// With the metadata already read, only the Info read is left to stop.
	if _, err := doc.Metadata(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := TitleNotPath(ctx, doc); !errors.Is(err, context.Canceled) {
		t.Fatalf("TitleNotPath after Metadata: err = %v", err)
	}
	if got := titleAnswer(t, doc); got != titleInfo {
		t.Errorf("answer after a stop = %q, want %q", got, titleInfo)
	}
}
