// Package forms checks interactive forms.
package forms

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/xmlsyntax"
)

// DynamicXFA implements ISO 14289-1, 7.15: a form is dynamic XFA, which is not
// allowed, when the dynamicRender element of its XFA resource is "required".
func DynamicXFA(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	xfa, err := doc.XFA(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	required, why := false, xfa.Why
	if xfa.State == facts.Present {
		required, why, err = dynamicRender(ctx, xfa.Data, xfa.Packets)
		if err != nil {
			return rule.Result{}, err
		}
	}
	result := rule.Result{RuleID: "form-not-dynamic-xfa", Outcome: rule.OutcomeNotApplicable}
	finding := func(outcome rule.Outcome, code, message string) {
		result.Outcome = outcome
		result.Findings = []rule.Finding{{Outcome: outcome, Code: code, Message: message, Target: rule.DocumentTarget()}}
	}
	switch {
	case why != "":
		finding(rule.OutcomeUndecided, why, xfaGap(why))
	case required:
		result.Counts.Failed = 1
		finding(rule.OutcomeFail, "xfa-dynamic", "The form is dynamic XFA: its dynamicRender element is \"required\".")
	case xfa.State == facts.Present:
		result.Counts.Passed, result.Outcome = 1, rule.OutcomePass
	}
	return result, nil
}

// The codes for XML that does not say whether the form is dynamic.
const (
	whyXMLMalformed = "xfa-xml-malformed"
	whyXMLEncoding  = "xfa-xml-encoding"
	whyXMLDoctype   = "xfa-xml-doctype"
	whyXMLDepth     = "xfa-xml-too-deep"
	whyNotXDP       = "xfa-not-xdp"
	whyNamespace    = "xfa-namespace-unsupported"
	whyNotText      = "xfa-dynamic-render-not-text"
	whyPacketName   = "xfa-packet-name-conflict"
)

func xfaGap(why string) string {
	cause := "A part of the file that leads to the XFA form could not be read, or is larger than uacheck reads."
	switch why {
	case facts.WhyXFAPackets:
		cause = "The XFA array must pair each name with a stream. The first packet opens the XML root and the last closes it. Each packet between them must contain one complete element."
	case whyPacketName:
		cause = "An XFA packet is named config and holds another element, or holds a config element and has another name."
	case facts.WhyXFALimit, whyXMLDepth:
		cause = "The XFA resource is larger or more deeply nested than uacheck reads."
	case whyXMLMalformed:
		cause = "The XFA resource is not well-formed XML."
	case whyXMLEncoding:
		cause = "The XFA resource is not in UTF-8, the only encoding uacheck reads."
	case whyXMLDoctype:
		cause = "The XFA resource has a document type declaration, which uacheck does not read."
	case whyNotXDP:
		cause = "The XFA resource does not have xdp as its root element."
	case whyNamespace:
		cause = "The root of the XFA resource, or a dynamicRender element or one above it, is not in an XML namespace that uacheck knows as XFA."
	case whyNotText:
		cause = "The dynamicRender element of the XFA resource does not hold plain text."
	}
	return cause + " uacheck does not know whether this is a dynamic XFA form."
}

// renderPath leads to the element that decides (ISO 14289-1, 7.15, note).
var renderPath = [...]string{"xdp", "config", "acrobat", "acrobat7", "dynamicRender"}

const xdpNamespace = "http://ns.adobe.com/xdp/"

// configNamespaces are those of the configuration schema that are known. The config
// element and everything on the path below it are in the same one. Version 1.0 is the
// one in ISO 32000-1, 12.7.8. Another version is not assumed to mean the same.
// The Adobe XFA Specifications 2.8 and 3.0 define the corresponding XCI configuration namespaces.
var configNamespaces = []string{
	"http://www.xfa.org/schema/xci/1.0/",
	"http://www.xfa.org/schema/xci/2.8/",
	"http://www.xfa.org/schema/xci/3.0/",
}

// assembly follows the packets of an array while their joined text is read. Each
// packet between the first and the last holds one whole element, a child of the root,
// and those two hold the start and end tag of the root (ISO 32000-1, 12.7.8). There
// are no packets for a single stream.
type assembly struct {
	data     []byte // the joined text
	packets  []facts.XFAPacket
	at       int // the packet of the last token that had to be in one
	child    int // the packet of the last child of the root
	children int
	// mislabelled says that the last child of the root is a config element or is in a
	// packet named config, but not both. conflict says that this happened.
	mislabelled, conflict bool
}

// take reports whether a token, read at depth and from start to end, fits the packets.
func (a *assembly) take(token xml.Token, depth int, start, end int) bool {
	if len(a.packets) == 0 {
		return true
	}
	// The end of an empty element takes no bytes.
	if start < end {
		// White space between the elements may run on into the next packet, but only
		// as it is written: a reference or a CDATA section belongs inside an element.
		// Outside the root the XML check has already allowed only what may stand there.
		if _, ok := token.(xml.CharData); ok && depth < 2 {
			return depth == 0 || len(bytes.Trim(a.data[start:end], " \t\r\n")) == 0
		}
		for start >= a.packets[a.at].End {
			a.at++
		}
		if end > a.packets[a.at].End {
			return false
		}
	}
	last := len(a.packets) - 1
	switch token := token.(type) {
	case xml.StartElement:
		switch depth {
		case 0:
			return a.at == 0
		case 1:
			if a.at == 0 || a.at == last || a.children > 0 && a.at == a.child {
				return false
			}
			a.child = a.at
			a.children++
			name := a.packets[a.at].Name
			named := name[strings.LastIndexByte(name, ':')+1:] == renderPath[1]
			a.mislabelled = named != (token.Name.Local == renderPath[1])
			a.conflict = a.conflict || a.mislabelled
		}
	case xml.EndElement:
		switch depth {
		case 1:
			return a.at == last
		case 2:
			return a.at == a.child
		}
	}
	return true
}

// complete reports, after the last token, whether every middle packet had its element.
func (a *assembly) complete() bool {
	return len(a.packets) == 0 || a.children == len(a.packets)-2
}

// dynamicRender reports whether an element at renderPath is "required". why is set
// when the resource does not say. The error is that of a stop.
func dynamicRender(ctx context.Context, data []byte, packets []facts.XFAPacket) (required bool, why string, err error) {
	if !utf8.Valid(data) {
		return false, whyXMLEncoding, nil
	}
	if err := xmlsyntax.Check(ctx, data); err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return false, "", err
		case errors.Is(err, xmlsyntax.ErrSize):
			return false, facts.WhyXFALimit, nil
		case errors.Is(err, xmlsyntax.ErrDepth):
			return false, whyXMLDepth, nil
		case errors.Is(err, xmlsyntax.ErrDoctype):
			return false, whyXMLDoctype, nil
		case errors.Is(err, xmlsyntax.ErrEncoding):
			return false, whyXMLEncoding, nil
		}
		return false, whyXMLMalformed, nil
	}
	// An array has one packet that opens the root and another that closes it.
	if len(packets) == 1 {
		return false, facts.WhyXFAPackets, nil
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	// depth is that of the open elements, matched how many of the outer ones follow
	// renderPath by their local names, and spaces holds the namespaces of those.
	depth, matched := 0, 0
	var spaces [len(renderPath)]string
	var text []byte
	notText := false
	parts := assembly{data: data, packets: packets}
	for tokens := 0; ; tokens++ {
		if tokens%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return false, "", err
			}
		}
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false, whyXMLMalformed, nil
		}
		if !parts.take(token, depth, start, int(decoder.InputOffset())) {
			return false, facts.WhyXFAPackets, nil
		}
		switch token := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				switch {
				case token.Name.Local != renderPath[0]:
					return false, whyNotXDP, nil
				case token.Name.Space != xdpNamespace:
					return false, whyNamespace, nil
				}
			}
			if matched == len(renderPath) {
				notText = true
			} else if depth == matched && token.Name.Local == renderPath[depth] {
				spaces[matched] = token.Name.Space
				matched++
				text = text[:0]
			}
			depth++
		case xml.EndElement:
			if matched == len(renderPath) && depth == matched {
				config := spaces[1]
				switch {
				case parts.mislabelled: // proves nothing either way
				case !slices.Contains(configNamespaces, config) || spaces[2] != config || spaces[3] != config || spaces[4] != config:
					why = whyNamespace
				case notText:
					why = whyNotText
				default:
					required = required || string(text) == "required"
				}
				notText = false
			}
			depth--
			matched = min(matched, depth)
		case xml.CharData:
			if matched == len(renderPath) && depth == matched {
				text = append(text, token...)
			}
		}
	}
	switch {
	case !parts.complete():
		return false, facts.WhyXFAPackets, nil
	case required:
		return true, "", nil
	case why == "" && parts.conflict:
		return false, whyPacketName, nil
	}
	return false, why, nil
}
