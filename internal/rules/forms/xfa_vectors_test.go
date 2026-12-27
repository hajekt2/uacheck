package forms_test

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

// The carriers describe PDF files with an AcroForm in many shapes. Their XML uses
// placeholder namespaces and puts the elements in a template.
const carrierFile = "testdata/xfa-dynamic-render-pdf-adapter/vectors.json"

// configPath moves the elements of a carrier to the path that decides, in the
// namespaces of XFA.
var configPath = strings.NewReplacer(
	`urn:example:xdp`, xdpNS,
	`<template xmlns="urn:example:template"><subform name="a">`, `<config xmlns="`+xci+`"><acrobat><acrobat7>`,
	`</subform></template>`, `</acrobat7></acrobat></config>`,
	`<template xmlns="urn:example:template"><!-- note --><subform name="a">`, `<config xmlns="`+xci+`"><!-- note --><acrobat><acrobat7>`,
	`<template xmlns="urn:example:template">`, `<config xmlns="`+xci+`"><acrobat><acrobat7>`,
	`<template>`, `<config xmlns="`+xci+`"><acrobat><acrobat7>`,
	`</template>`, `</acrobat7></acrobat></config>`,
)

// carrierPDF builds the file of a carrier. With moved, its elements are at the path that
// decides and the names in its arrays are strings, not PDF names.
func carrierPDF(t *testing.T, shape map[string]any, moved bool) []byte {
	t.Helper()
	objects := []string{"", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] >>"}
	add := func(body string) int {
		objects = append(objects, body)
		return len(objects)
	}
	text := func(v map[string]any) string { return "(" + fmt.Sprint(v["text"]) + ")" }
	stream := func(v map[string]any) string {
		packet, _ := v["packet"].(string)
		if moved {
			packet = configPath.Replace(packet)
		}
		if encoded, ok := v["packet_hex"].(string); ok {
			data, err := hex.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			packet = string(data)
		}
		switch filter, _ := v["filter"].(string); filter {
		case "":
			return pdftest.Stream("", packet)
		case "stored-flate":
			return pdftest.Stream("/Filter /FlateDecode", deflate(packet))
		case "corrupt-flate":
			return pdftest.Stream("/Filter /FlateDecode", packet)
		case "filter-array":
			return pdftest.Stream("/Filter [/FlateDecode /Nope]", packet)
		case "ASCIIHexDecode":
			return pdftest.Stream("/Filter /ASCIIHexDecode", hex.EncodeToString([]byte(packet))+">")
		default:
			return pdftest.Stream("/Filter /"+filter, packet)
		}
	}
	var value func(v map[string]any) string
	value = func(v map[string]any) string {
		switch v["type"] {
		case "string":
			return text(v)
		case "dictionary":
			return "<< >>"
		case "null":
			return "null"
		case "indirect-value":
			return fmt.Sprintf("%d 0 R", add(value(v["value"].(map[string]any))))
		case "array":
			var items []string
			for i, raw := range v["items"].([]any) {
				item := raw.(map[string]any)
				switch {
				case item["type"] == "name" && moved:
					items = append(items, fmt.Sprintf("(part%d)", i))
				case item["type"] == "name":
					items = append(items, "/Name")
				case item["type"] == "string":
					items = append(items, text(item))
				default:
					items = append(items, fmt.Sprintf("%d 0 R", add(stream(item))))
				}
			}
			return "[" + strings.Join(items, " ") + "]"
		}
		return fmt.Sprintf("%d 0 R", add(stream(v)))
	}
	form := func() string {
		entries := ""
		if shape["encrypt"] == true { // The writer drops a form without fields.
			entries = fmt.Sprintf("/Fields [%d 0 R] ", add("<< /FT /Tx /T (name) /DA (/Helv 0 Tf) >>"))
		}
		if xfa, present := shape["xfa"].(map[string]any); present {
			entries += "/XFA " + value(xfa)
		}
		return "<< " + entries + " >>"
	}
	entry := ""
	switch shape["acroform"] {
	case "absent":
	case "null":
		entry = " /AcroForm null"
	case "number":
		entry = " /AcroForm 7"
	case "direct":
		entry = " /AcroForm " + form()
	case "indirect":
		slot := add("")
		objects[slot-1] = form()
		entry = fmt.Sprintf(" /AcroForm %d 0 R", slot)
	case "raw":
		entry = " /AcroForm " + shape["form_raw"].(string)
		extras, _ := shape["objects"].([]any)
		for _, raw := range extras {
			pair := raw.([]any)
			for len(objects) < int(pair[0].(float64)) {
				add("null")
			}
			objects[int(pair[0].(float64))-1] = pair[1].(string)
		}
	default:
		t.Fatalf("unknown shape %v", shape["acroform"])
	}
	objects[0] = "<< /Type /Catalog /Pages 2 0 R" + entry + " >>"
	data := pdftest.Serialize(objects)
	if shape["encrypt"] == true {
		encrypted, err := pdftest.EncryptWithRC4Passwords(t.Context(), data, "", "owner")
		if err != nil {
			t.Fatal(err)
		}
		return encrypted
	}
	return data
}

// An answer is "pass", "fail", "none" for a form without XFA, or else the code of an
// undecided result. The first is for the carrier as written, the second when moved.
var carrierAnswers = map[string][2]string{
	"acroform-absent":               {"none", "none"},
	"entry-absent":                  {"none", "none"},
	"value-text-string":             {"none", "none"},
	"value-dictionary":              {"none", "none"},
	"static-packet-no-declaration":  {"xfa-namespace-unsupported", "pass"},
	"declaration-optional":          {"xfa-namespace-unsupported", "pass"},
	"attribute-form-not-element":    {"xfa-namespace-unsupported", "pass"},
	"prefixed-declaration":          {"xfa-namespace-unsupported", "xfa-namespace-unsupported"},
	"element-name-case-variant":     {"xfa-namespace-unsupported", "pass"},
	"text-padded":                   {"xfa-namespace-unsupported", "pass"},
	"text-case-variant":             {"xfa-namespace-unsupported", "pass"},
	"text-empty":                    {"xfa-namespace-unsupported", "pass"},
	"array-single-packet-stream":    {"xfa-packets-malformed", "xfa-packets-malformed"},
	"declaration-required":          {"xfa-namespace-unsupported", "fail"},
	"text-from-child-element":       {"xfa-namespace-unsupported", "xfa-dynamic-render-not-text"},
	"nested-descendant":             {"xfa-namespace-unsupported", "pass"},
	"two-declarations-one-required": {"xfa-namespace-unsupported", "fail"},
	"array-split-document":          {"xfa-packets-malformed", "xfa-packets-malformed"},
	"array-skipped-text-part":       {"xfa-packets-malformed", "wrong-type"},
	"packet-malformed":              {"xfa-xml-malformed", "xfa-xml-malformed"},
	"array-two-whole-documents":     {"xfa-packets-malformed", "xfa-xml-malformed"},
	"array-only-non-stream-values":  {"xfa-packets-malformed", "wrong-type"},
	"array-name-only":               {"xfa-packets-malformed", "xfa-packets-malformed"},
	"invalid-xml-encoding":          {"xfa-xml-encoding", "xfa-xml-encoding"},
	"xml-doctype":                   {"xfa-xml-doctype", "xfa-xml-doctype"},
	"acroform-null":                 {"none", "none"},
	"xfa-null":                      {"none", "none"},
	"acroform-direct":               {"xfa-namespace-unsupported", "fail"},
	"xfa-indirect-string":           {"none", "none"},
	"stream-stored-flate":           {"xfa-namespace-unsupported", "fail"},
	"stream-empty":                  {"xfa-xml-malformed", "xfa-xml-malformed"},
	"unsupported-filter":            {"object-unreadable", "object-unreadable"},
	"unsupported-filter-array-part": {"xfa-packets-malformed", "object-unreadable"},
	"unsupported-filter-array-tail": {"object-unreadable", "object-unreadable"},
	"corrupt-flate":                 {"object-unreadable", "object-unreadable"},
	"ascii-hex-filter":              {"xfa-namespace-unsupported", "fail"},
	"acroform-number":               {"wrong-type", "wrong-type"},
	"encrypted":                     {"xfa-namespace-unsupported", "fail"},
	"xml-tag-mismatch":              {"xfa-xml-malformed", "xfa-xml-malformed"},
	"xml-unclosed-token":            {"xfa-xml-malformed", "xfa-xml-malformed"},
	"duplicate-key":                 {"duplicate-key", "duplicate-key"},
	"name-escape":                   {"none", "none"},
	"reference-missing":             {"none", "none"},
	"reference-chain":               {"none", "none"},
	"pdf-syntax":                    {"object-unreadable", "object-unreadable"},
	"xml-comment":                   {"xfa-namespace-unsupported", "fail"},
	"xml-entity":                    {"xfa-namespace-unsupported", "pass"},
	"xml-whitespace-leaf":           {"xfa-namespace-unsupported", "pass"},
	"xml-undeclared-prefix":         {"xfa-xml-malformed", "xfa-xml-malformed"},
}

func checkAnswer(t *testing.T, data []byte, answer string) {
	t.Helper()
	switch answer {
	case "pass":
		check(t, data, rule.OutcomePass, "")
	case "fail":
		check(t, data, rule.OutcomeFail, "xfa-dynamic")
	case "none":
		check(t, data, rule.OutcomeNotApplicable, "")
	default:
		check(t, data, rule.OutcomeUndecided, answer)
	}
}

func TestDynamicXFACarriers(t *testing.T) {
	data, err := os.ReadFile(carrierFile)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			ID      string
			Carrier struct{ Shape map[string]any }
		}
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) != len(carrierAnswers) {
		t.Fatalf("%d carriers and %d answers", len(file.Cases), len(carrierAnswers))
	}
	for _, c := range file.Cases {
		answers, known := carrierAnswers[c.ID]
		if !known {
			t.Fatalf("no answer for %s", c.ID)
		}
		for i, name := range []string{"as written", "moved"} {
			t.Run(c.ID+"/"+name, func(t *testing.T) {
				checkAnswer(t, carrierPDF(t, c.Carrier.Shape, i == 1), answers[i])
			})
		}
	}
}

// Of the values that are no stream or array, none makes the form XFA-based. A stored null
// object is the null value. A reference to a generation that the file does not define is
// one to an undefined object, so it is null too (ISO 32000-1, 7.3.10).
func TestDynamicXFAOtherValues(t *testing.T) {
	for name, value := range map[string]string{"boolean": "true", "integer": "7", "real": "1.5", "name": "/Template"} {
		t.Run(name, func(t *testing.T) {
			checkAnswer(t, xfaPDF("/AcroForm << /XFA "+value+" >>"), "none")
		})
	}
	checkAnswer(t, xfaPDF("/AcroForm << /XFA 3 0 R >>", "null"), "none")
	checkAnswer(t, xfaPDF("/AcroForm << /XFA 3 1 R >>", "(required)"), "none")
	checkAnswer(t, xfaPDF("/AcroForm 3 1 R", "<< /XFA (required) >>"), "none")
}
