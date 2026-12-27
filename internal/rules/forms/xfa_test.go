package forms_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules/forms"
)

// xfaPDF builds a file of one blank page with the given entries of the catalog. The
// objects start at 3, and the page comes after them.
func xfaPDF(catalog string, objects ...string) []byte {
	all := append([]string{
		"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", len(objects)+3),
	}, objects...)
	return pdftest.Serialize(append(all, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>"))
}

func singleStream(xml string) []byte {
	return xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>", pdftest.Stream("", xml))
}

// packets builds the array form from pairs of a name and its part.
func packets(pairs ...string) []byte {
	var array strings.Builder
	var objects []string
	for i := 0; i < len(pairs); i += 2 {
		fmt.Fprintf(&array, "(%s) %d 0 R ", pairs[i], len(objects)+3)
		objects = append(objects, pdftest.Stream("", pairs[i+1]))
	}
	return xfaPDF("/AcroForm << /Fields [] /XFA ["+array.String()+"] >>", objects...)
}

const (
	xdpNS    = "http://ns.adobe.com/xdp/"
	xci      = "http://www.xfa.org/schema/xci/1.0/"
	xdpStart = `<?xml version="1.0" encoding="UTF-8"?><xdp:xdp xmlns:xdp="` + xdpNS + `">`
	xdpEnd   = `</xdp:xdp>`
)

func configIn(namespace, inner string) string {
	return `<config xmlns="` + namespace + `"><acrobat><acrobat7>` + inner + `</acrobat7></acrobat></config>`
}

func config(inner string) string { return configIn(xci, inner) }

func render(value string) string { return config("<dynamicRender>" + value + "</dynamicRender>") }

func xdp(body string) string { return xdpStart + body + xdpEnd }

func deflate(s string) string {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.String()
}

func unfinishedDeflate(s string) string {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	w.Write([]byte(s))
	w.Flush()
	return b.String()
}

func rawStream(dict, length, body string) string {
	return fmt.Sprintf("<< %s /Length %s >>\nstream\n%s\nendstream", dict, length, body)
}

func encodeASCIIHex(s string) string {
	return strings.ToUpper(hex.EncodeToString([]byte(s))) + ">"
}

func encodeASCII85(s string) string {
	var b bytes.Buffer
	w := ascii85.NewEncoder(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	b.WriteString("~>")
	return b.String()
}

// ascii85WithOverflow encodes data as ASCII85 and replaces the first 4-byte
// aligned block with value <= 0x08776104 (so value+2^32 fits in 5 base-85
// digits '!'..'u') with its overflowing 5-character representation. A decoder
// that wraps uint32 silently recovers data; ISO 32000-1 7.4.3 requires an error.
func ascii85WithOverflow(data []byte) string {
	const maxOverflow = 84*85*85*85*85 + 84*85*85*85 + 84*85*85 + 84*85 + 84 // 0x108776104
	var out bytes.Buffer
	replaced := false
	for i := 0; i < len(data); i += 4 {
		rem := len(data) - i
		if rem >= 4 {
			v := uint64(data[i])<<24 | uint64(data[i+1])<<16 | uint64(data[i+2])<<8 | uint64(data[i+3])
			if !replaced && v+1<<32 <= maxOverflow {
				ov := v + 1<<32
				var g [5]byte
				for j := 4; j >= 0; j-- {
					g[j] = byte(ov%85) + '!'
					ov /= 85
				}
				out.Write(g[:])
				replaced = true
				continue
			}
			if v == 0 {
				out.WriteByte('z')
				continue
			}
			var g [5]byte
			for j := 4; j >= 0; j-- {
				g[j] = byte(v%85) + '!'
				v /= 85
			}
			out.Write(g[:])
		} else {
			var chunk [4]byte
			copy(chunk[:], data[i:])
			v := uint64(chunk[0])<<24 | uint64(chunk[1])<<16 | uint64(chunk[2])<<8 | uint64(chunk[3])
			var g [5]byte
			for j := 4; j >= 0; j-- {
				g[j] = byte(v%85) + '!'
				v /= 85
			}
			out.Write(g[:rem+1])
		}
	}
	if !replaced {
		panic("no 4-byte block suitable for ASCII85 overflow")
	}
	out.WriteString("~>")
	return out.String()
}

func encodeRunLength(s string) string {
	var b bytes.Buffer
	for i := 0; i < len(s); i += 128 {
		end := min(i+128, len(s))
		chunk := s[i:end]
		b.WriteByte(byte(len(chunk) - 1))
		b.WriteString(chunk)
	}
	b.WriteByte(0x80)
	return b.String()
}

func encodeLZW(s string) string {
	return encodeLZWEarly(s, 1)
}

func encodeLZWEarly(s string, earlyChange int) string {
	f, err := filter.NewFilter(filter.LZW, map[string]int{"EarlyChange": earlyChange})
	if err != nil {
		panic(err)
	}
	r, err := f.Encode(strings.NewReader(s))
	if err != nil {
		panic(err)
	}
	var b bytes.Buffer
	_, _ = b.ReadFrom(r)
	return b.String()
}

// wrapped puts the parts, each with its name, between the packets that open and close
// the root.
func wrapped(pairs ...string) []byte {
	return packets(append(append([]string{"preamble", xdpStart}, pairs...), "postamble", xdpEnd)...)
}

// threePackets builds an array of an opening packet, the middle entries, a closing
// packet and the rest. Object 4 has the configuration and object 6 is a dictionary.
func threePackets(middle, rest string) []byte {
	return xfaPDF("/AcroForm << /XFA [(a) 3 0 R "+middle+" (b) 5 0 R "+rest+"] >>",
		pdftest.Stream("", xdpStart), pdftest.Stream("", render("required")), pdftest.Stream("", xdpEnd), "<< >>")
}

// packetControls are about the boundaries and names of packets.
func packetControls() []control {
	const (
		pass   = rule.OutcomePass
		fail   = rule.OutcomeFail
		unsure = rule.OutcomeUndecided
		split  = "xfa-packets-malformed"
		named  = "xfa-packet-name-conflict"
	)
	required, static := render("required"), render("forbidden")
	const template = `<template xmlns="http://www.xfa.org/schema/xfa-template/2.8/"/>`
	const datasets = `<xfa:datasets xmlns:xfa="http://www.xfa.org/schema/xfa-data/1.0/"/>`
	open := `<config xmlns="` + xci + `"><acrobat>`
	closing := func(value string) string {
		return "<acrobat7><dynamicRender>" + value + "</dynamicRender></acrobat7></acrobat></config>"
	}
	inherited := `<?xml version="1.0"?><x:xdp xmlns:x="` + xdpNS + `" xmlns:c="` + xci + `">`
	prefixed := `<c:config><c:acrobat><c:acrobat7><c:dynamicRender>required</c:dynamicRender></c:acrobat7></c:acrobat></c:config>`
	half := strings.Index(required, "quired")
	return []control{
		{"ordinary required", wrapped("config", required, "template", template, "datasets", datasets), fail, "xfa-dynamic"},
		{"ordinary static", wrapped("config", static, "template", template, "xfa:datasets", datasets), pass, ""},
		{"full datasets name", wrapped("xfa:datasets", datasets, "cfg:config", required), fail, "xfa-dynamic"},
		{"space and comments between", wrapped("config", "\r\n <!-- a --><?b c?> "+required+" <!-- d -->\n", "template", "\n"+template+"\n"), fail, "xfa-dynamic"},
		{"empty element ends packet", wrapped("template", "<template/>", "config", static), pass, ""},
		{"inherited prefix", packets("preamble", inherited, "config", prefixed, "postamble", "</x:xdp>"), fail, "xfa-dynamic"},
		{"inherited default namespace", packets("preamble", `<xdp xmlns="`+xdpNS+`">`, "config", "<config><acrobat><acrobat7><dynamicRender>required</dynamicRender></acrobat7></acrobat></config>", "postamble", "</xdp>"), unsure, "xfa-namespace-unsupported"},
		{"only wrappers", wrapped(), pass, ""},
		{"one pair required", packets("all", xdp(required)), unsure, split},
		{"one pair static", packets("all", xdp(static)), unsure, split},
		{"one pair not XML", packets("all", "no XML"), unsure, "xfa-xml-malformed"},

		{"split path required", wrapped("config", open, "other", closing("required")), unsure, split},
		{"split path static", wrapped("config", open, "other", closing("forbidden")), unsure, split},
		{"split value", wrapped("config", required[:half], "other", required[half:]), unsure, split},
		{"split tag", wrapped("config", "<config ", "other", `xmlns="`+xci+`"/>`), unsure, split},
		{"comment over packets", wrapped("config", static+"<!--", "other", "-->"+template), unsure, split},
		{"two elements in a packet", wrapped("config", required+template), unsure, split},
		{"two elements beside a whole one", wrapped("config", required, "template", template+datasets), unsure, split},
		{"packet without element", wrapped("config", required, "template", "<!-- none -->"), unsure, split},
		{"text between elements", wrapped("config", static+"text"), unsure, split},
		{"signature inside", wrapped("config", "\ufeff"+static), unsure, split},
		{"element in first packet", packets("preamble", xdpStart+required, "postamble", xdpEnd), unsure, split},
		{"element in last packet", packets("preamble", xdpStart, "postamble", required+xdpEnd), unsure, split},
		{"root closed early", packets("preamble", xdpStart, "config", required, "x", xdpEnd, "y", "<!-- after -->"), unsure, split},
		{"root opened late", packets("x", "<!-- before -->", "preamble", `<xdp:xdp xmlns:xdp="`+xdpNS+`">`, "config", required, "postamble", xdpEnd), unsure, split},

		{"config named template", wrapped("template", required), unsure, named},
		{"template named config", wrapped("config", template), unsure, named},
		{"static config named template", wrapped("template", static), unsure, named},
		{"template named config beside static", wrapped("config", static, "config", template), unsure, named},
		{"misnamed required beside static", wrapped("config", static, "template", required), unsure, named},
		{"misnamed static beside required", wrapped("template", static, "config", required), fail, "xfa-dynamic"},
		{"template named config before required", wrapped("config", template, "config", required), fail, "xfa-dynamic"},
		{"static config before required", wrapped("config", static, "config", required), fail, "xfa-dynamic"},
		{"UTF-16 name", wrapped("\\376\\377\\000c\\000o\\000n\\000f\\000i\\000g", required), fail, "xfa-dynamic"},
		{"undecodable name", wrapped("\\376\\377\\000", required), unsure, "text-undecodable"},

		{"byte order mark in opening packet, required", packets("preamble", "\ufeff"+xdpStart, "config", required, "postamble", xdpEnd), fail, "xfa-dynamic"},
		{"byte order mark in opening packet, static", packets("preamble", "\ufeff"+xdpStart, "config", static, "postamble", xdpEnd), pass, ""},
		{"markup inside dynamicRender", wrapped("config", render("re<![CDATA[quir]]>&#101;d")), fail, "xfa-dynamic"},
		{"markup between elements of one stream, required", singleStream(xdp("&#32;<![CDATA[ ]]><![CDATA[]]>" + required)), fail, "xfa-dynamic"},
		{"markup between elements of one stream, static", singleStream(xdp("&#32;<![CDATA[ ]]><![CDATA[]]>" + static)), pass, ""},
	}
}

// betweenControls are about what stands between the children of the root in an array.
// White space written as such, comments and processing instructions may stand there.
// A reference or a CDATA section belongs inside an element of a middle packet.
func betweenControls() []control {
	const template = `<template xmlns="http://www.xfa.org/schema/xfa-template/2.8/"/>`
	// added is what an array of four packets has besides the root and the two elements.
	type added struct {
		openingEnd, configStart, configEnd, templateStart, templateEnd, closingStart string
	}
	malformed := map[string]added{
		"reference split after opening":        {openingEnd: "&#", configStart: "32;"},
		"reference split between elements":     {configEnd: "&#", templateStart: "32;"},
		"reference split before closing":       {templateEnd: "&#", closingStart: "32;"},
		"section split after opening":          {openingEnd: "<![CDATA[ ", configStart: "]]>"},
		"section split between elements":       {configEnd: "<![CDATA[ ", templateStart: "]]>"},
		"section split before closing":         {templateEnd: "<![CDATA[ ", closingStart: "]]>"},
		"empty section split between elements": {configEnd: "<![CDATA[", templateStart: "]]>"},
		"reference ends opening":               {openingEnd: "&#x20;"},
		"reference starts a middle packet":     {configStart: "&#10;"},
		"reference ends a middle packet":       {configEnd: "&#9;"},
		"reference starts closing":             {closingStart: "&#13;"},
		"section ends opening":                 {openingEnd: "<![CDATA[]]>"},
		"section starts a middle packet":       {configStart: "<![CDATA[ ]]>"},
		"section ends a middle packet":         {configEnd: "<![CDATA[ ]]>"},
		"empty section ends a middle packet":   {configEnd: "<![CDATA[]]>"},
		"section starts closing":               {closingStart: "<![CDATA[\n]]>"},
	}
	fine := map[string]added{
		"white space over packets":  {" \r", "\n\t\r", "\n ", "\r\n", " ", "\t\n"},
		"comments and instructions": {"<!-- a --><?b?>", "<!-- c -->", "<?d e?>", "<!-- f -->", "<?g?>", "<!-- h --><?i?>"},
	}
	var list []control
	add := func(name string, a added, outcome func(value string) (rule.Outcome, string)) {
		for _, value := range []string{"required", "forbidden"} {
			c := control{name: name + ", " + value, data: packets(
				"preamble", xdpStart+a.openingEnd,
				"config", a.configStart+render(value)+a.configEnd,
				"template", a.templateStart+template+a.templateEnd,
				"postamble", a.closingStart+xdpEnd)}
			c.outcome, c.code = outcome(value)
			list = append(list, c)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(malformed)) {
		add(name, malformed[name], func(string) (rule.Outcome, string) {
			return rule.OutcomeUndecided, "xfa-packets-malformed"
		})
	}
	for _, name := range slices.Sorted(maps.Keys(fine)) {
		add(name, fine[name], func(value string) (rule.Outcome, string) {
			if value == "required" {
				return rule.OutcomeFail, "xfa-dynamic"
			}
			return rule.OutcomePass, ""
		})
	}
	return list
}

type control struct {
	name    string
	data    []byte
	outcome rule.Outcome
	code    string
}

func controls() []control {
	const (
		na     = rule.OutcomeNotApplicable
		pass   = rule.OutcomePass
		fail   = rule.OutcomeFail
		unsure = rule.OutcomeUndecided
	)
	dynamic := xdp(render("required"))
	return []control{
		{"no form", xfaPDF(""), na, ""},
		{"null form", xfaPDF("/AcroForm null"), na, ""},
		{"form without XFA", xfaPDF("/AcroForm << /Fields [] >>"), na, ""},
		{"null XFA", xfaPDF("/AcroForm << /XFA null >>"), na, ""},
		{"XFA name", xfaPDF("/AcroForm << /XFA /required >>"), na, ""},
		{"XFA string", xfaPDF("/AcroForm << /XFA (required) >>"), na, ""},
		{"XFA dictionary", xfaPDF("/AcroForm << /XFA << >> >>"), na, ""},
		{"unrelated repeated key", xfaPDF("/PageMode /UseNone /PageMode /UseNone"), na, ""},
		{"NeedsRendering without XFA", xfaPDF("/NeedsRendering true /AcroForm << /Fields [] >>"), na, ""},

		{"static", singleStream(xdp(render("forbidden"))), pass, ""},
		{"static despite NeedsRendering", xfaPDF("/NeedsRendering true /AcroForm << /XFA 3 0 R >>", pdftest.Stream("", xdp(config("")))), pass, ""},
		{"no config", singleStream(xdp("<template/>")), pass, ""},
		{"empty value", singleStream(xdp(config("<dynamicRender/>"))), pass, ""},
		{"cased value", singleStream(xdp(render("Required"))), pass, ""},
		{"padded value", singleStream(xdp(render(" required "))), pass, ""},
		{"longer value", singleStream(xdp(render("notrequired"))), pass, ""},
		{"cased element", singleStream(xdp(config("<DynamicRender>required</DynamicRender>"))), pass, ""},
		{"attribute", singleStream(xdp(`<config xmlns="` + xci + `"><acrobat><acrobat7 dynamicRender="required"/></acrobat></config>`)), pass, ""},
		{"outside acrobat7", singleStream(xdp(`<config xmlns="` + xci + `"><acrobat><dynamicRender>required</dynamicRender></acrobat></config>`)), pass, ""},
		{"below another element", singleStream(xdp(config("<x><dynamicRender>required</dynamicRender></x>"))), pass, ""},
		{"in template", singleStream(xdp("<template>" + render("required") + "</template>")), pass, ""},
		{"split path", singleStream(xdp(`<config xmlns="` + xci + `"><acrobat/><acrobat7><dynamicRender>required</dynamicRender></acrobat7></config>`)), pass, ""},
		{"foreign config without dynamicRender", singleStream(xdp(configIn("urn:other", ""))), pass, ""},
		{"in comment", singleStream(xdp("<!--" + render("required") + "-->")), pass, ""},
		{"static packets", packets("xdp:xdp", xdpStart, "config", render("forbidden"), "/xdp:xdp", xdpEnd), pass, ""},

		{"required", singleStream(dynamic), fail, "xfa-dynamic"},
		{"required after a signature", singleStream("\ufeff" + dynamic), fail, "xfa-dynamic"},
		{"required with prefixes", singleStream(`<a:xdp xmlns:a="` + xdpNS + `"><c:config xmlns:c="` + xci + `"><c:acrobat><c:acrobat7><c:dynamicRender>required</c:dynamicRender></c:acrobat7></c:acrobat></c:config></a:xdp>`), fail, "xfa-dynamic"},
		{"required with default XDP namespace", singleStream(`<xdp xmlns="` + xdpNS + `">` + render("required") + "</xdp>"), fail, "xfa-dynamic"},
		{"required in version 2.8", singleStream(xdp(configIn("http://www.xfa.org/schema/xci/2.8/", "<dynamicRender>required</dynamicRender>"))), fail, "xfa-dynamic"},
		{"required in version 3.0", singleStream(xdp(configIn("http://www.xfa.org/schema/xci/3.0/", "<dynamicRender>required</dynamicRender>"))), fail, "xfa-dynamic"},
		{"required beside foreign", singleStream(xdp(configIn("urn:other", "<dynamicRender>required</dynamicRender>") + render("required"))), fail, "xfa-dynamic"},
		{"required before foreign", singleStream(xdp(render("required") + configIn("urn:other", "<dynamicRender>x</dynamicRender>"))), fail, "xfa-dynamic"},
		{"required in parts of text", singleStream(xdp(render("re<!-- -->qu<![CDATA[ir]]>&#101;d"))), fail, "xfa-dynamic"},
		{"two required", singleStream(xdp(config("<dynamicRender>required</dynamicRender><dynamicRender>required</dynamicRender>"))), fail, "xfa-dynamic"},
		{"two required packets", packets("xdp:xdp", xdpStart, "config", render("required"), "config", render("required"), "/xdp:xdp", xdpEnd), fail, "xfa-dynamic"},
		{"required after forbidden", singleStream(xdp(render("forbidden") + render("required"))), fail, "xfa-dynamic"},
		{"required beside element value", singleStream(xdp(render("<x/>") + render("required"))), fail, "xfa-dynamic"},
		{"required packets", packets("xdp:xdp", xdpStart, "template", "<template/>", "config", render("required"), "/xdp:xdp", xdpEnd), fail, "xfa-dynamic"},
		{"required compressed", xfaPDF("/AcroForm << /XFA 3 0 R >>", pdftest.Stream("/Filter /FlateDecode", deflate(dynamic))), fail, "xfa-dynamic"},
		{"required indirect form", xfaPDF("/AcroForm 3 0 R", "<< /XFA 4 0 R >>", pdftest.Stream("", dynamic)), fail, "xfa-dynamic"},
		{"required indirect array", xfaPDF("/AcroForm << /XFA 3 0 R >>", "[(a) 4 0 R (config) 5 0 R (b) 6 0 R]", pdftest.Stream("", xdpStart), pdftest.Stream("", render("required")), pdftest.Stream("", xdpEnd)), fail, "xfa-dynamic"},
		{"required escaped key", xfaPDF("/AcroForm << /#58FA 3 0 R >>", pdftest.Stream("", dynamic)), fail, "xfa-dynamic"},

		{"foreign config", singleStream(xdp(configIn("urn:other", "<dynamicRender>required</dynamicRender>"))), unsure, "xfa-namespace-unsupported"},
		{"foreign config not required", singleStream(xdp(configIn("urn:other", "<dynamicRender>forbidden</dynamicRender>"))), unsure, "xfa-namespace-unsupported"},
		{"foreign beside static", singleStream(xdp(render("forbidden") + configIn("urn:other", "<dynamicRender>required</dynamicRender>"))), unsure, "xfa-namespace-unsupported"},
		{"other version", singleStream(xdp(configIn("http://www.xfa.org/schema/xci/3.1/", "<dynamicRender>required</dynamicRender>"))), unsure, "xfa-namespace-unsupported"},
		{"version without slash", singleStream(xdp(configIn("http://www.xfa.org/schema/xci/1.0", "<dynamicRender>required</dynamicRender>"))), unsure, "xfa-namespace-unsupported"},
		{"no namespace", singleStream(xdp(`<config><acrobat><acrobat7><dynamicRender>required</dynamicRender></acrobat7></acrobat></config>`)), unsure, "xfa-namespace-unsupported"},
		{"inherited XDP namespace", singleStream(`<xdp xmlns="` + xdpNS + `"><config><acrobat><acrobat7><dynamicRender>required</dynamicRender></acrobat7></acrobat></config></xdp>`), unsure, "xfa-namespace-unsupported"},
		{"intermediate reassigned", singleStream(xdp(`<config xmlns="` + xci + `"><acrobat xmlns="urn:other"><acrobat7><dynamicRender>required</dynamicRender></acrobat7></acrobat></config>`)), unsure, "xfa-namespace-unsupported"},
		{"leaf reassigned", singleStream(xdp(config(`<dynamicRender xmlns="urn:other">required</dynamicRender>`))), unsure, "xfa-namespace-unsupported"},
		{"leaf undeclared", singleStream(xdp(config(`<dynamicRender xmlns="">required</dynamicRender>`))), unsure, "xfa-namespace-unsupported"},
		{"prefix rebound", singleStream(xdp(`<c:config xmlns:c="` + xci + `"><c:acrobat><c:acrobat7 xmlns:c="urn:other"><c:dynamicRender>required</c:dynamicRender></c:acrobat7></c:acrobat></c:config>`)), unsure, "xfa-namespace-unsupported"},
		{"mixed versions", singleStream(xdp(config(`<dynamicRender xmlns="http://www.xfa.org/schema/xci/3.0/">required</dynamicRender>`))), unsure, "xfa-namespace-unsupported"},
		{"foreign element value", singleStream(xdp(configIn("urn:other", "<dynamicRender><x/></dynamicRender>"))), unsure, "xfa-namespace-unsupported"},
		{"root without namespace", singleStream("<xdp>" + render("required") + "</xdp>"), unsure, "xfa-namespace-unsupported"},
		{"foreign root", singleStream(`<xdp:xdp xmlns:xdp="urn:other">` + render("required") + `</xdp:xdp>`), unsure, "xfa-namespace-unsupported"},
		{"foreign root without config", singleStream(`<xdp xmlns="urn:other"/>`), unsure, "xfa-namespace-unsupported"},

		{"element value", singleStream(xdp(render("<x>required</x>"))), unsure, "xfa-dynamic-render-not-text"},
		{"other root", singleStream(render("required")), unsure, "xfa-not-xdp"},
		{"not XML", singleStream("dynamicRender required"), unsure, "xfa-xml-malformed"},
		{"empty stream", singleStream(""), unsure, "xfa-xml-malformed"},
		{"cut short", singleStream(xdpStart + render("forbidden")), unsure, "xfa-xml-malformed"},
		{"cut short after required", singleStream(xdpStart + render("required")), unsure, "xfa-xml-malformed"},
		{"two roots", singleStream(xdp("") + xdp(render("required"))), unsure, "xfa-xml-malformed"},
		{"unbound prefix", singleStream(xdp("<a:b/>")), unsure, "xfa-xml-malformed"},
		{"doctype", singleStream(`<!DOCTYPE xdp [<!ENTITY r "required">]><xdp>` + render("&r;") + "</xdp>"), unsure, "xfa-xml-doctype"},
		{"Latin-1", singleStream(`<?xml version="1.0" encoding="ISO-8859-1"?><xdp/>`), unsure, "xfa-xml-encoding"},
		{"UTF-16", singleStream("\xff\xfe<\x00x\x00d\x00p\x00/\x00>\x00"), unsure, "xfa-xml-encoding"},
		{"too deep", singleStream(xdp(strings.Repeat("<a>", 70) + strings.Repeat("</a>", 70))), unsure, "xfa-xml-too-deep"},
		{"too large", singleStream(xdp(strings.Repeat(" ", 1<<20))), unsure, "object-unreadable"},
		{"too large packets", packets("xdp:xdp", xdpStart, "template", strings.Repeat(" ", 600_000)+"<a/>", "datasets", strings.Repeat(" ", 600_000)+"<a/>", "/xdp:xdp", xdpEnd), unsure, "xfa-limit"},
		{"too many packets", xfaPDF("/AcroForm << /XFA ["+strings.Repeat("(a) 3 0 R ", 257)+"] >>", pdftest.Stream("", "<a/>")), unsure, "xfa-limit"},

		{"empty array", xfaPDF("/AcroForm << /XFA [] >>"), unsure, "xfa-packets-malformed"},
		// Without the named fault, each of these arrays is a dynamic form.
		{"odd array", threePackets("(config) 4 0 R", "(c)"), unsure, "xfa-packets-malformed"},
		{"name is no string", threePackets("/config 4 0 R", ""), unsure, "xfa-packets-malformed"},
		{"null packet", threePackets("(config) 4 0 R (x) null", ""), unsure, "xfa-packets-malformed"},
		{"packet is no stream", threePackets("(config) 4 0 R (x) 6 0 R", ""), unsure, "wrong-type"},
		{"one pair unreadable", xfaPDF("/AcroForm << /XFA [(all) 3 0 R] >>", pdftest.Stream("/Filter /DCTDecode", dynamic)), unsure, "object-unreadable"},
		{"empty config packet", packets("xdp:xdp", xdpStart, "config", "", "/xdp:xdp", xdpEnd), unsure, "object-unreadable"},
		{"damaged config packet", xfaPDF("/AcroForm << /XFA [(a) 3 0 R (b) 4 0 R (c) 5 0 R] >>", pdftest.Stream("", xdpStart), pdftest.Stream("/Filter /FlateDecode", "not compressed"), pdftest.Stream("", xdpEnd)), unsure, "object-unreadable"},
		{"unknown filter", xfaPDF("/AcroForm << /XFA 3 0 R >>", pdftest.Stream("/Filter /DCTDecode", dynamic)), unsure, "object-unreadable"},
		{"external stream", xfaPDF("/AcroForm << /XFA 3 0 R >>", pdftest.Stream("/F (xfa.xml)", dynamic)), unsure, "object-unreadable"},
		{"repeated filter", xfaPDF("/AcroForm << /XFA 3 0 R >>", pdftest.Stream("/Filter /FlateDecode /Filter /FlateDecode", deflate(dynamic))), unsure, "duplicate-key"},
		{"repeated XFA", xfaPDF("/AcroForm << /XFA 3 0 R /XFA null >>", pdftest.Stream("", dynamic)), unsure, "duplicate-key"},
		{"repeated AcroForm", xfaPDF("/AcroForm << >> /AcroForm << >>"), unsure, "duplicate-key"},
		{"form is no dictionary", xfaPDF("/AcroForm [3 0 R]", pdftest.Stream("", dynamic)), unsure, "wrong-type"},
		{"self reference", xfaPDF("/AcroForm << /XFA 3 0 R >>", "3 0 R"), unsure, "object-unreadable"},
	}
}

func run(t *testing.T, ctx context.Context, data []byte) (rule.Result, error) {
	t.Helper()
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	return forms.DynamicXFA(ctx, doc)
}

func check(t *testing.T, data []byte, outcome rule.Outcome, code string) {
	t.Helper()
	got, err := run(t, t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	codes := ""
	for _, f := range got.Findings {
		codes += f.Code
	}
	want := rule.Counts{}
	switch outcome {
	case rule.OutcomePass:
		want.Passed = 1
	case rule.OutcomeFail:
		want.Failed = 1
	}
	if got.RuleID != "form-not-dynamic-xfa" || got.Outcome != outcome || codes != code || got.Counts != want {
		t.Errorf("got %s %q %+v, want %s %q", got.Outcome, codes, got.Counts, outcome, code)
	}
	for _, f := range got.Findings {
		at, _, err := f.Target.Locate(t.Context())
		if err != nil || at.On != rule.OnDocument || f.Outcome != outcome || f.Message == "" {
			t.Errorf("finding %+v at %+v: %v", f, at, err)
		}
	}
}

// streamIntegrityControls verify that an XFA stream must prove its exact
// physical extent and decode completely without repair (ISO 32000-1 7.3.8.1,
// 7.3.8.2, 7.4.4.1, 12.7.8), with intact counterparts for each case.
func streamIntegrityControls() []control {
	const (
		pass   = rule.OutcomePass
		fail   = rule.OutcomeFail
		unsure = rule.OutcomeUndecided
		unread = "object-unreadable"
	)
	const open = `<xdp:xdp xmlns:xdp="` + xdpNS + `">`
	var list []control
	for _, tc := range []struct {
		label   string
		value   string
		outcome rule.Outcome
		code    string
	}{
		{"static", "forbidden", pass, ""},
		{"required", "required", fail, "xfa-dynamic"},
	} {
		cfg := render(tc.value)
		whole := xdp(cfg)
		flateWhole := deflate(whole)
		flateCfg := deflate(cfg)
		unfinWhole := unfinishedDeflate(whole)
		unfinCfg := unfinishedDeflate(cfg)
		truncWhole := flateWhole[:len(flateWhole)-2]
		truncCfg := flateCfg[:len(flateCfg)-2]

		singleRaw := func(dict, length, body string) []byte {
			return xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>", rawStream(dict, length, body))
		}
		packetMid := func(mid string) []byte {
			return xfaPDF("/AcroForm << /Fields [] /XFA [(preamble) 3 0 R (config) 4 0 R (postamble) 5 0 R] >>",
				pdftest.Stream("", xdpStart), mid, pdftest.Stream("", xdpEnd))
		}

		list = append(list,
			// Direct length: intact vs shortened (hiding a trailing suffix) vs extra separator.
			control{"single intact " + tc.label, singleRaw("", fmt.Sprint(len(whole)), whole), tc.outcome, tc.code},
			control{"single shortened hides trailing xml " + tc.label, singleRaw("", fmt.Sprint(len(whole)), whole+render("required")), unsure, unread},
			control{"single extra line break before endstream " + tc.label, singleRaw("", fmt.Sprint(len(whole)), whole+"\n"), unsure, unread},
			control{"single indirect length intact " + tc.label, xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>", rawStream("", "4 0 R", whole), fmt.Sprint(len(whole))), tc.outcome, tc.code},
			control{"single indirect length shortened " + tc.label, xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>", rawStream("", "4 0 R", whole+"&#32;"), fmt.Sprint(len(whole))), unsure, unread},

			control{"packet intact " + tc.label, packetMid(rawStream("", fmt.Sprint(len(cfg)), cfg)), tc.outcome, tc.code},
			control{"packet shortened hides reference " + tc.label, packetMid(rawStream("", fmt.Sprint(len(cfg)), cfg+"&#32;")), unsure, unread},
			control{"packet full length with reference " + tc.label, packetMid(rawStream("", fmt.Sprint(len(cfg)+5), cfg+"&#32;")), unsure, "xfa-packets-malformed"},
			control{"packet shortened hides dynamic config " + tc.label, packetMid(rawStream("", fmt.Sprint(len(cfg)), cfg+render("required"))), unsure, unread},
			control{"packet indirect length intact " + tc.label, xfaPDF("/AcroForm << /Fields [] /XFA [(preamble) 3 0 R (config) 4 0 R (postamble) 5 0 R] >>", pdftest.Stream("", xdpStart), rawStream("", "6 0 R", cfg), pdftest.Stream("", xdpEnd), fmt.Sprint(len(cfg))), tc.outcome, tc.code},
			control{"packet indirect length shortened " + tc.label, xfaPDF("/AcroForm << /Fields [] /XFA [(preamble) 3 0 R (config) 4 0 R (postamble) 5 0 R] >>", pdftest.Stream("", xdpStart), rawStream("", "6 0 R", cfg+"&#32;"), pdftest.Stream("", xdpEnd), fmt.Sprint(len(cfg))), unsure, unread},

			// Flate: intact vs unfinished (Z_SYNC_FLUSH without finish) vs truncated checksum.
			control{"single flate intact " + tc.label, singleRaw("/Filter /FlateDecode", fmt.Sprint(len(flateWhole)), flateWhole), tc.outcome, tc.code},
			control{"single flate unfinished " + tc.label, singleRaw("/Filter /FlateDecode", fmt.Sprint(len(unfinWhole)), unfinWhole), unsure, unread},
			control{"single flate truncated checksum " + tc.label, singleRaw("/Filter /FlateDecode", fmt.Sprint(len(truncWhole)), truncWhole), unsure, unread},

			control{"packet flate intact " + tc.label, packetMid(rawStream("/Filter /FlateDecode", fmt.Sprint(len(flateCfg)), flateCfg)), tc.outcome, tc.code},
			control{"packet flate unfinished " + tc.label, packetMid(rawStream("/Filter /FlateDecode", fmt.Sprint(len(unfinCfg)), unfinCfg)), unsure, unread},
			control{"packet flate truncated checksum " + tc.label, packetMid(rawStream("/Filter /FlateDecode", fmt.Sprint(len(truncCfg)), truncCfg)), unsure, unread},

			// Other supported standard filters: intact vs missing EOD.
			control{"packet asciihex intact " + tc.label, packetMid(rawStream("/Filter /ASCIIHexDecode", fmt.Sprint(len(encodeASCIIHex(cfg))), encodeASCIIHex(cfg))), tc.outcome, tc.code},
			control{"packet asciihex missing eod " + tc.label, packetMid(rawStream("/Filter /ASCIIHexDecode", fmt.Sprint(len(encodeASCIIHex(cfg))-1), encodeASCIIHex(cfg)[:len(encodeASCIIHex(cfg))-1])), unsure, unread},
			control{"packet ascii85 intact " + tc.label, packetMid(rawStream("/Filter /ASCII85Decode", fmt.Sprint(len(encodeASCII85(cfg))), encodeASCII85(cfg))), tc.outcome, tc.code},
			control{"packet ascii85 missing eod " + tc.label, packetMid(rawStream("/Filter /ASCII85Decode", fmt.Sprint(len(encodeASCII85(cfg))-2), encodeASCII85(cfg)[:len(encodeASCII85(cfg))-2])), unsure, unread},
			control{"packet runlength intact " + tc.label, packetMid(rawStream("/Filter /RunLengthDecode", fmt.Sprint(len(encodeRunLength(cfg))), encodeRunLength(cfg))), tc.outcome, tc.code},
			control{"packet runlength missing eod " + tc.label, packetMid(rawStream("/Filter /RunLengthDecode", fmt.Sprint(len(encodeRunLength(cfg))-1), encodeRunLength(cfg)[:len(encodeRunLength(cfg))-1])), unsure, unread},
			control{"packet lzw intact " + tc.label, packetMid(rawStream("/Filter /LZWDecode", fmt.Sprint(len(encodeLZW(cfg))), encodeLZW(cfg))), tc.outcome, tc.code},
			control{"packet lzw missing eod " + tc.label, packetMid(rawStream("/Filter /LZWDecode", fmt.Sprint(len(encodeLZW(cfg+"  "))-2), encodeLZW(cfg + "  ")[:len(encodeLZW(cfg+"  "))-2])), unsure, unread},
		)
	}
	// Opening packet hides a complete required configuration behind its declared length.
	list = append(list,
		control{
			"opening packet shortened hides required config",
			xfaPDF("/AcroForm << /Fields [] /XFA [(preamble) 3 0 R (postamble) 4 0 R] >>",
				rawStream("", fmt.Sprint(len(open)), open+render("required")),
				pdftest.Stream("", xdpEnd)),
			unsure, unread,
		},
		control{
			"opening packet full length with required config",
			xfaPDF("/AcroForm << /Fields [] /XFA [(preamble) 3 0 R (postamble) 4 0 R] >>",
				rawStream("", fmt.Sprint(len(open)+len(render("required"))), open+render("required")),
				pdftest.Stream("", xdpEnd)),
			unsure, "xfa-packets-malformed",
		},
	)
	return list
}

// decodeParmsControls verify that SyntaxStrictStreamBytes proves filter order and
// effective DecodeParms from original syntax (ISO 32000-1 Table 5, 7.4.4.3-4),
// resolving valid indirect parameters and refusing unprovable or malformed ones
// rather than silently falling back to defaults.
func decodeParmsControls() []control {
	const (
		pass   = rule.OutcomePass
		fail   = rule.OutcomeFail
		unsure = rule.OutcomeUndecided
		unread = "object-unreadable"
	)
	var list []control
	for _, tc := range []struct {
		label   string
		value   string
		outcome rule.Outcome
		code    string
	}{
		{"static", "forbidden", pass, ""},
		{"required", "required", fail, "xfa-dynamic"},
	} {
		cfg := render(tc.value)
		whole := xdp(cfg)
		pngValid := encodeASCIIHex(deflate("\x00" + whole))
		pngMissing := encodeASCIIHex(deflate(whole))
		pngCfgValid := encodeASCIIHex(deflate("\x00" + cfg))
		pngCfgMissing := encodeASCIIHex(deflate(cfg))

		// Single stream: [/ASCIIHexDecode /FlateDecode] with inline, indirect array, and indirect predictor.
		for _, mode := range []string{"inline", "indirect array", "indirect predictor"} {
			for _, valid := range []bool{true, false} {
				body, outcome, code := pngValid, tc.outcome, tc.code
				state := "valid"
				if !valid {
					body, outcome, code, state = pngMissing, unsure, unread, "missing row byte"
				}
				pred := "10"
				if mode == "indirect predictor" {
					pred = "4 0 R"
				}
				parms := fmt.Sprintf("[null << /Predictor %s /Columns %d >>]", pred, len(whole))
				hdr := "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms " + parms
				extra := []string{"10"}
				if mode == "indirect array" {
					hdr = "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 4 0 R"
					extra = []string{parms}
				}
				objs := append([]string{rawStream(hdr, fmt.Sprint(len(body)), body)}, extra...)
				list = append(list, control{
					name:    fmt.Sprintf("single %s %s %s", mode, state, tc.label),
					data:    xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>", objs...),
					outcome: outcome,
					code:    code,
				})
			}
		}

		// Packet middle stream: indirect DecodeParms array and indirect Predictor.
		for _, mode := range []string{"indirect array", "indirect predictor"} {
			for _, valid := range []bool{true, false} {
				body, outcome, code := pngCfgValid, tc.outcome, tc.code
				state := "valid"
				if !valid {
					body, outcome, code, state = pngCfgMissing, unsure, unread, "missing row byte"
				}
				pred := "10"
				if mode == "indirect predictor" {
					pred = "6 0 R"
				}
				parms := fmt.Sprintf("[null << /Predictor %s /Columns %d >>]", pred, len(cfg))
				hdr := "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms " + parms
				extra := "10"
				if mode == "indirect array" {
					hdr = "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 6 0 R"
					extra = parms
				}
				list = append(list, control{
					name: fmt.Sprintf("packet %s %s %s", mode, state, tc.label),
					data: xfaPDF("/AcroForm << /Fields [] /XFA [(preamble) 3 0 R (config) 4 0 R (postamble) 5 0 R] >>",
						pdftest.Stream("", xdpStart), rawStream(hdr, fmt.Sprint(len(body)), body), pdftest.Stream("", xdpEnd), extra),
					outcome: outcome,
					code:    code,
				})
			}
		}

		// Indirect EarlyChange=0 on LZWDecode (must not silently fall back to default 1).
		// Use a payload long enough (>512 bytes) to cross the 9->10 bit width boundary.
		longWhole := xdp(strings.Repeat("<!--pad-->", 80) + cfg)
		lzwEC0 := encodeLZWEarly(longWhole, 0)
		list = append(list,
			control{
				name: "single lzw indirect EarlyChange 0 valid " + tc.label,
				data: xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>",
					rawStream("/Filter /LZWDecode /DecodeParms << /EarlyChange 4 0 R >>", fmt.Sprint(len(lzwEC0)), lzwEC0), "0"),
				outcome: tc.outcome,
				code:    tc.code,
			},
			control{
				name: "single lzw invalid EarlyChange 2 " + tc.label,
				data: xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>",
					rawStream("/Filter /LZWDecode /DecodeParms << /EarlyChange 2 >>", fmt.Sprint(len(lzwEC0)), lzwEC0)),
				outcome: unsure,
				code:    unread,
			},
			control{
				name: "single non-null DecodeParms without Filter " + tc.label,
				data: xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>",
					rawStream("/DecodeParms << /Predictor 10 >>", fmt.Sprint(len(whole)), whole)),
				outcome: unsure,
				code:    unread,
			},
			control{
				name: "single duplicate key in indirect DecodeParms " + tc.label,
				data: xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>",
					rawStream("/Filter /FlateDecode /DecodeParms 4 0 R", fmt.Sprint(len(deflate(whole))), deflate(whole)),
					"<< /Predictor 10 /Predictor 1 >>"),
				outcome: unsure,
				code:    unread,
			},
			control{
				name: "single cycle in indirect Predictor " + tc.label,
				data: xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>",
					rawStream("/Filter /FlateDecode /DecodeParms << /Predictor 4 0 R >>", fmt.Sprint(len(deflate(whole))), deflate(whole)),
					"4 0 R"),
				outcome: unsure,
				code:    unread,
			},
			control{
				name: "single abbreviated filter alias " + tc.label,
				data: xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>",
					rawStream("/Filter /Fl", fmt.Sprint(len(deflate(whole))), deflate(whole))),
				outcome: unsure,
				code:    unread,
			},
		)
	}
	return list
}

// filterIntegrityControls verify ASCII85 lexical/overflow checks (ISO 32000-1
// 7.4.3) and rejection of excess trailing data after filter EOD markers inside
// declared /Length while retaining at most one optional EOL (ISO 32000-1 7.3.8.2).
func filterIntegrityControls() []control {
	const (
		pass   = rule.OutcomePass
		fail   = rule.OutcomeFail
		unsure = rule.OutcomeUndecided
		unread = "object-unreadable"
	)
	var list []control
	for _, tc := range []struct {
		label    string
		value    string
		opposite string
		outcome  rule.Outcome
		code     string
	}{
		{"static", "forbidden", "required", pass, ""},
		{"required", "required", "forbidden", fail, "xfa-dynamic"},
	} {
		whole := xdp(render(tc.value))
		other := xdp(render(tc.opposite))
		a85 := encodeASCII85(whole)
		flateWhole := deflate(whole)
		flateOther := deflate(other)
		ahexWhole := encodeASCIIHex(whole)
		ahexOther := encodeASCIIHex(other)
		rleWhole := encodeRunLength(whole)
		rleOther := encodeRunLength(other)
		lzwWhole := encodeLZW(whole)
		lzwOther := encodeLZW(other)

		// Flate payload with sync-flush empty blocks so a 4-byte aligned block has
		// top byte 0x00 (allowing an overflowing 5-char ASCII85 group that wraps mod 2^32).
		var flateOvBuf bytes.Buffer
		fw := zlib.NewWriter(&flateOvBuf)
		_, _ = fw.Write([]byte(whole))
		for range 4 {
			_ = fw.Flush()
		}
		_ = fw.Close()
		flateForOverflow := flateOvBuf.String()
		a85OverflowFlate := ascii85WithOverflow([]byte(flateForOverflow))
		a85ControlFlate := encodeASCII85(flateForOverflow)
		a85ControlFlate = a85ControlFlate[:2] + "\x01" + a85ControlFlate[2:]
		// Intermediate ASCII85 in a chain: [/FlateDecode /ASCII85Decode].
		flateWrappedA85Valid := deflate(a85)
		flateWrappedA85Control := deflate(a85[:2] + "\x01" + a85[2:])
		flateWrappedA85Double := deflate(a85 + encodeASCII85(other))

		single := func(dict, body string) []byte {
			return xfaPDF("/AcroForm << /Fields [] /XFA 3 0 R >>", rawStream(dict, fmt.Sprint(len(body)), body))
		}

		list = append(list,
			// ASCII85 valid (including PDF whitespace + optional EOL) vs invalid control/overflow/z.
			control{"ascii85 intact with pdf whitespace " + tc.label, single("/Filter /ASCII85Decode", a85[:4]+"\x00\t\n\x0c\r "+a85[4:]+"\r\n"), tc.outcome, tc.code},
			control{"ascii85 control byte 0x01 " + tc.label, single("/Filter /ASCII85Decode", a85[:2]+"\x01"+a85[2:]), unsure, unread},
			control{"ascii85 overflow before flate " + tc.label, single("/Filter [/ASCII85Decode /FlateDecode]", a85OverflowFlate), unsure, unread},
			control{"ascii85 control byte before flate " + tc.label, single("/Filter [/ASCII85Decode /FlateDecode]", a85ControlFlate), unsure, unread},
			control{"intermediate ascii85 intact " + tc.label, single("/Filter [/FlateDecode /ASCII85Decode]", flateWrappedA85Valid), tc.outcome, tc.code},
			control{"intermediate ascii85 control byte " + tc.label, single("/Filter [/FlateDecode /ASCII85Decode]", flateWrappedA85Control), unsure, unread},
			control{"intermediate ascii85 double payload " + tc.label, single("/Filter [/FlateDecode /ASCII85Decode]", flateWrappedA85Double), unsure, unread},

			// Permitted single EOL after EOD inside declared Length (LF, CR, CRLF).
			control{"flate trailing LF inside length " + tc.label, single("/Filter /FlateDecode", flateWhole+"\n"), tc.outcome, tc.code},
			control{"flate trailing CR inside length " + tc.label, single("/Filter /FlateDecode", flateWhole+"\r"), tc.outcome, tc.code},
			control{"flate trailing CRLF inside length " + tc.label, single("/Filter /FlateDecode", flateWhole+"\r\n"), tc.outcome, tc.code},
			control{"asciihex trailing CRLF inside length " + tc.label, single("/Filter /ASCIIHexDecode", ahexWhole+"\r\n"), tc.outcome, tc.code},

			// Contradictory second payloads after EOD inside declared Length (both orderings via loop).
			control{"flate double payload " + tc.label, single("/Filter /FlateDecode", flateWhole+flateOther), unsure, unread},
			control{"asciihex double payload " + tc.label, single("/Filter /ASCIIHexDecode", ahexWhole+ahexOther), unsure, unread},
			control{"ascii85 double payload " + tc.label, single("/Filter /ASCII85Decode", a85+encodeASCII85(other)), unsure, unread},
			control{"runlength double payload " + tc.label, single("/Filter /RunLengthDecode", rleWhole+rleOther), unsure, unread},
			control{"lzw double payload " + tc.label, single("/Filter /LZWDecode", lzwWhole+lzwOther), unsure, unread},
			control{"chained asciihex flate double inner flate " + tc.label, single("/Filter [/ASCIIHexDecode /FlateDecode]", encodeASCIIHex(flateWhole+flateOther)), unsure, unread},
			control{"flate two trailing LFs inside length " + tc.label, single("/Filter /FlateDecode", flateWhole+"\n\n"), unsure, unread},
		)
	}
	return list
}

func TestDynamicXFA(t *testing.T) {
	for _, c := range slices.Concat(controls(), packetControls(), betweenControls(), streamIntegrityControls(), decodeParmsControls(), filterIntegrityControls()) {
		t.Run(c.name, func(t *testing.T) { check(t, c.data, c.outcome, c.code) })
	}
}

func TestDynamicXFAEncrypted(t *testing.T) {
	// The writer drops a form without fields.
	file := func(name, configStream string) []byte {
		return pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [6 0 R] /XFA [(preamble) 3 0 R (" + name + ") 4 0 R (postamble) 5 0 R] >> >>",
			"<< /Type /Pages /Kids [] /Count 0 >>",
			pdftest.Stream("", xdpStart),
			configStream,
			pdftest.Stream("", xdpEnd),
			"<< /FT /Tx /T (name) /DA (/Helv 0 Tf) >>",
		})
	}
	for _, encrypt := range []func(context.Context, []byte, string, string) ([]byte, error){pdftest.EncryptWithRC4Passwords, pdftest.EncryptWithAESPasswords} {
		for _, tc := range []struct {
			name    string
			packet  string
			stream  string
			outcome rule.Outcome
			code    string
		}{
			{"plain required", "config", pdftest.Stream("", render("required")), rule.OutcomeFail, "xfa-dynamic"},
			{"misnamed required", "template", pdftest.Stream("", render("required")), rule.OutcomeUndecided, "xfa-packet-name-conflict"},
			{"flate intact static", "config", pdftest.Stream("/Filter /FlateDecode", deflate(render("forbidden"))), rule.OutcomePass, ""},
			{"flate intact required", "config", pdftest.Stream("/Filter /FlateDecode", deflate(render("required"))), rule.OutcomeFail, "xfa-dynamic"},
			{"flate unfinished static", "config", pdftest.Stream("/Filter /FlateDecode", unfinishedDeflate(render("forbidden"))), rule.OutcomeUndecided, "object-unreadable"},
			{"flate unfinished required", "config", pdftest.Stream("/Filter /FlateDecode", unfinishedDeflate(render("required"))), rule.OutcomeUndecided, "object-unreadable"},
		} {
			data, err := encrypt(t.Context(), file(tc.packet, tc.stream), "", "owner")
			if err != nil {
				t.Fatal(err)
			}
			check(t, data, tc.outcome, tc.code)
		}
	}
}

// A reference to an object that the file certainly lacks is null. One whose object is
// not where the file says it is stays unknown.
func TestDynamicXFAMissingObject(t *testing.T) {
	check(t, xfaPDF("/AcroForm << /XFA 9 0 R >>"), rule.OutcomeNotApplicable, "")
	data := xfaPDF("/AcroForm << /XFA 3 0 R >>", pdftest.Stream("", xdp(render("required"))))
	check(t, bytes.Replace(data, []byte("3 0 obj"), []byte("8 0 obj"), 1), rule.OutcomeUndecided, "object-unreadable")
}

// longNames builds a form of pairs whose names are all one string of 8 KiB.
func longNames(pairs int) []byte {
	array := "3 0 R 4 0 R " + strings.Repeat("3 0 R 5 0 R ", pairs-2) + "3 0 R 6 0 R"
	return xfaPDF("/AcroForm << /XFA ["+array+"] >>",
		"("+strings.Repeat("n", 8<<10)+")", pdftest.Stream("", xdpStart), pdftest.Stream("", "<a/>"), pdftest.Stream("", xdpEnd))
}

func TestDynamicXFANameLimit(t *testing.T) {
	check(t, longNames(128), rule.OutcomePass, "") // 1 MiB of names
	check(t, longNames(129), rule.OutcomeUndecided, "xfa-limit")
}

type stopAfter struct {
	context.Context
	calls *int
}

func (s stopAfter) Err() error {
	if *s.calls--; *s.calls < 0 {
		return context.Canceled
	}
	return nil
}

func TestDynamicXFAStops(t *testing.T) {
	data := packets("xdp:xdp", xdpStart, "config", render(strings.Repeat("<!-- -->", 3000)+"required"), "/xdp:xdp", xdpEnd)
	doc, err := facts.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	for calls := 0; ; calls += 1 + calls/8 {
		if calls > 20000 {
			t.Fatal("never finished")
		}
		left := calls
		got, err := forms.DynamicXFA(stopAfter{t.Context(), &left}, doc)
		if err == nil {
			if got.Outcome != rule.OutcomeFail {
				t.Fatalf("after %d calls: %+v", calls, got)
			}
			break
		}
		if !errors.Is(err, context.Canceled) || got.Outcome != "" {
			t.Fatalf("after %d calls: %+v, %v", calls, got, err)
		}
	}
	got, err := forms.DynamicXFA(t.Context(), doc)
	if err != nil || got.Outcome != rule.OutcomeFail {
		t.Fatalf("after the stops: %+v, %v", got, err)
	}
}
