package main

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// formPDF is a blank tagged file of one page with nothing to report but what the entries
// of its form dictionary say. Object 7 is the first of the further objects.
func formPDF(form string, objects ...string) []byte {
	return pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Lang (en-US) /Metadata 5 0 R " +
			"/ViewerPreferences << /DisplayDocTitle true >> /AcroForm << /Fields [] " + form + " >> >>",
		"<< /Type /Pages /Kids [4 0 R] /Count 1 >>",
		"<< /Type /StructTreeRoot /K [] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 6 0 R >>",
		pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP),
		pdftest.Stream("", ""),
	}, objects...))
}

// A dynamic form fails, a form that was made static passes, and a form that uacheck
// cannot read is incomplete.
func TestDynamicXFAForm(t *testing.T) {
	needsSafeInput(t)
	dir := t.TempDir()
	const (
		open  = `<xdp:xdp xmlns:xdp="http://ns.adobe.com/xdp/">`
		close = `</xdp:xdp>`
	)
	config := func(value string) string {
		return `<config xmlns="http://www.xfa.org/schema/xci/3.0/"><acrobat><acrobat7><dynamicRender>` + value +
			`</dynamicRender></acrobat7></acrobat></config>`
	}
	single := func(value string) []byte {
		return formPDF("/XFA 7 0 R", pdftest.Stream("", open+config(value)+close))
	}
	packets := func(value string) []byte {
		return formPDF("/XFA [(preamble) 7 0 R (config) 8 0 R (postamble) 9 0 R]",
			pdftest.Stream("", open), pdftest.Stream("", config(value)), pdftest.Stream("", close))
	}
	// split ends the configuration packet with end and starts the closing one with start.
	split := func(value, end, start string) []byte {
		return formPDF("/XFA [(preamble) 7 0 R (config) 8 0 R (postamble) 9 0 R]",
			pdftest.Stream("", open), pdftest.Stream("", config(value)+end), pdftest.Stream("", start+close))
	}
	rawStream := func(dict string, length int, body string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, length, body)
	}
	deflate := func(s string, finish bool) string {
		var b bytes.Buffer
		w := zlib.NewWriter(&b)
		w.Write([]byte(s))
		if finish {
			w.Close()
		} else {
			w.Flush()
		}
		return b.String()
	}
	shortPacket := func(value string) []byte {
		cfg := config(value)
		return formPDF("/XFA [(preamble) 7 0 R (config) 8 0 R (postamble) 9 0 R]",
			pdftest.Stream("", open), rawStream("", len(cfg), cfg+"&#32;"), pdftest.Stream("", close))
	}
	flatePacket := func(value string, finish bool) []byte {
		encoded := deflate(config(value), finish)
		return formPDF("/XFA [(preamble) 7 0 R (config) 8 0 R (postamble) 9 0 R]",
			pdftest.Stream("", open), rawStream("/Filter /FlateDecode", len(encoded), encoded), pdftest.Stream("", close))
	}
	pngSingle := func(value, mode string, valid bool) []byte {
		xml := open + config(value) + close
		raw := xml
		if valid {
			raw = "\x00" + xml
		}
		body := strings.ToUpper(hex.EncodeToString([]byte(deflate(raw, true)))) + ">"
		pred := "10"
		if mode == "predictor" {
			pred = "8 0 R"
		}
		parms := fmt.Sprintf("[null << /Predictor %s /Columns %d >>]", pred, len(xml))
		hdr := "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms " + parms
		extra := "10"
		if mode == "array" {
			hdr = "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 8 0 R"
			extra = parms
		}
		return formPDF("/XFA 7 0 R", rawStream(hdr, len(body), body), extra)
	}
	a85 := func(s string) string {
		var b bytes.Buffer
		w := ascii85.NewEncoder(&b)
		_, _ = w.Write([]byte(s))
		_ = w.Close()
		b.WriteString("~>")
		return b.String()
	}
	ahex := func(s string) string {
		return strings.ToUpper(hex.EncodeToString([]byte(s))) + ">"
	}
	a85Single := func(value string, inject string) []byte {
		body := a85(open + config(value) + close)
		if inject != "" {
			body = body[:2] + inject + body[2:]
		}
		return formPDF("/XFA 7 0 R", rawStream("/Filter /ASCII85Decode", len(body), body))
	}
	doubleFlate := func(first, second string) []byte {
		body := deflate(open+config(first)+close, true) + deflate(open+config(second)+close, true)
		return formPDF("/XFA 7 0 R", rawStream("/Filter /FlateDecode", len(body), body))
	}
	doubleHex := func(first, second string) []byte {
		body := ahex(open+config(first)+close) + ahex(open+config(second)+close)
		return formPDF("/XFA 7 0 R", rawStream("/Filter /ASCIIHexDecode", len(body), body))
	}
	const id = "form-not-dynamic-xfa"
	for _, tt := range []struct {
		name            string
		data            []byte
		status, allowed int // without and with -allow-incomplete
		verdict         rule.Verdict
		code            string
	}{
		{"dynamic stream", single("required"), ExitFindings, ExitFindings, rule.VerdictFail, "xfa-dynamic"},
		{"dynamic packets", packets("required"), ExitFindings, ExitFindings, rule.VerdictFail, "xfa-dynamic"},
		{"static stream", single("forbidden"), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"static packets", packets("forbidden"), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"without XFA", formPDF(""), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"reference over packets, static", split("forbidden", "&#", "32;"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "xfa-packets-malformed"},
		{"reference over packets, dynamic", split("required", "&#", "32;"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "xfa-packets-malformed"},
		{"section over packets, static", split("forbidden", "<![CDATA[ ", "]]>"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "xfa-packets-malformed"},
		{"line break over packets, static", split("forbidden", "\r", "\n"), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"line break over packets, dynamic", split("required", "\r", "\n"), ExitFindings, ExitFindings, rule.VerdictFail, "xfa-dynamic"},
		{"one pair", formPDF("/XFA [(all) 7 0 R]", pdftest.Stream("", open+config("required")+close)),
			ExitIncomplete, ExitOK, rule.VerdictIncomplete, "xfa-packets-malformed"},
		{"shortened packet length, static", shortPacket("forbidden"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"shortened packet length, dynamic", shortPacket("required"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"intact flate packet, static", flatePacket("forbidden", true), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"intact flate packet, dynamic", flatePacket("required", true), ExitFindings, ExitFindings, rule.VerdictFail, "xfa-dynamic"},
		{"unfinished flate packet, static", flatePacket("forbidden", false), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"unfinished flate packet, dynamic", flatePacket("required", false), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"inline decode parms valid, static", pngSingle("forbidden", "inline", true), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"inline decode parms valid, dynamic", pngSingle("required", "inline", true), ExitFindings, ExitFindings, rule.VerdictFail, "xfa-dynamic"},
		{"inline decode parms missing row byte, static", pngSingle("forbidden", "inline", false), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"inline decode parms missing row byte, dynamic", pngSingle("required", "inline", false), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"indirect decode parms array valid, static", pngSingle("forbidden", "array", true), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"indirect decode parms array valid, dynamic", pngSingle("required", "array", true), ExitFindings, ExitFindings, rule.VerdictFail, "xfa-dynamic"},
		{"indirect decode parms array missing row byte, static", pngSingle("forbidden", "array", false), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"indirect decode parms array missing row byte, dynamic", pngSingle("required", "array", false), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"indirect predictor valid, static", pngSingle("forbidden", "predictor", true), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"indirect predictor valid, dynamic", pngSingle("required", "predictor", true), ExitFindings, ExitFindings, rule.VerdictFail, "xfa-dynamic"},
		{"indirect predictor missing row byte, static", pngSingle("forbidden", "predictor", false), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"indirect predictor missing row byte, dynamic", pngSingle("required", "predictor", false), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"ascii85 intact, static", a85Single("forbidden", ""), ExitOK, ExitOK, rule.VerdictNoFailuresFound, ""},
		{"ascii85 intact, dynamic", a85Single("required", ""), ExitFindings, ExitFindings, rule.VerdictFail, "xfa-dynamic"},
		{"ascii85 control byte, static", a85Single("forbidden", "\x01"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"ascii85 control byte, dynamic", a85Single("required", "\x01"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"double flate payload, static then dynamic", doubleFlate("forbidden", "required"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"double flate payload, dynamic then static", doubleFlate("required", "forbidden"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"double asciihex payload, static then dynamic", doubleHex("forbidden", "required"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
		{"double asciihex payload, dynamic then static", doubleHex("required", "forbidden"), ExitIncomplete, ExitOK, rule.VerdictIncomplete, "object-unreadable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writePDF(t, dir, strings.ReplaceAll(tt.name, " ", "-")+".pdf", tt.data)
			if status, out, _ := check("-allow-incomplete", path); status != tt.allowed {
				t.Errorf("with -allow-incomplete: exit %d, %s", status, out)
			}
			status, out, _ := check("-format", "json", path)
			report := decodeReport(t, out)
			// Nothing else in these files is a conformance finding.
			var found []rule.Finding
			for _, f := range report.Findings {
				if f.RuleID == id {
					found = append(found, f)
					// A wrong stream Length also keeps the cross-reference data from being
					// compared, which pdf-syntax reports as undecided.
				} else if f.RuleID != "headings-present" &&
					!(strings.HasPrefix(tt.name, "shortened packet length") && f.RuleID == "pdf-syntax" && f.Code == "xref-unverified") {
					t.Errorf("another finding: %+v", f)
				}
			}
			if status != tt.status || report.Verdict != tt.verdict || (tt.code == "") != (len(found) == 0) {
				t.Fatalf("exit %d, %s, %+v", status, report.Verdict, found)
			}
			if tt.code == "" {
				return
			}
			f := found[0]
			if len(found) != 1 || f.Code != tt.code || f.Location.On != rule.OnDocument {
				t.Fatalf("%+v", found)
			}
			const wrappers = "The first packet opens the XML root and the last closes it."
			if f.Code == "xfa-packets-malformed" && !strings.Contains(f.Message, wrappers) {
				t.Errorf("no %q in %q", wrappers, f.Message)
			}
			_, text, _ := check(path)
			if !strings.Contains(text, "7.15") || !strings.Contains(text, "["+id+"]") || !strings.Contains(text, f.Message) {
				t.Errorf("check: %s", text)
			}
			_, out, _ = show(path, f.ID, "-format", "json")
			shown := decodeShown(t, out)
			if shown.Finding == nil || shown.Guidance == nil || shown.Finding.Message != f.Message {
				t.Fatalf("show: %s", out)
			}
			var explained, log bytes.Buffer
			if code := runExplain([]string{id}, &explained, &log); code != ExitOK {
				t.Fatalf("explain: %d %s", code, log.String())
			}
			for _, part := range []string{"7.15", "25-001"} {
				if !strings.Contains(explained.String(), part) {
					t.Errorf("explain: no %q in %q", part, explained.String())
				}
			}
			for where, said := range map[string]string{
				"show":    fmt.Sprint(shown.Guidance.Description, " ", shown.Guidance.Remediation),
				"explain": strings.Join(strings.Fields(explained.String()), " "),
			} {
				for _, part := range []string{"xdp/config/acrobat/acrobat7", "1 MiB", "static XFA or a PDF form without XFA", "does not make the form static"} {
					if !strings.Contains(said, part) {
						t.Errorf("%s: no %q in %q", where, part, said)
					}
				}
			}
		})
	}
}
