package facts

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"regexp"
	"strconv"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
)

var (
	headerVersion = regexp.MustCompile(`%PDF-([0-9]\.[0-9])`)
	nameVersion   = regexp.MustCompile(`^[0-9]\.[0-9]$`)
)

// Version is the PDF version that the file says it uses, such as "1.7": the one in
// the header or a later one in the catalog (ISO 32000-1, 7.2.2). It is empty when
// it cannot be read.
func (d *Document) Version(ctx context.Context) string {
	match := headerVersion.FindSubmatch(d.Data[:min(len(d.Data), 1024)])
	if match == nil || d.PDF.CatalogRef == nil {
		return ""
	}
	catalog, err := d.PDF.SyntaxObject(ctx, *d.PDF.CatalogRef)
	if err != nil {
		return ""
	}
	version := string(match[1])
	if later := catalog.Dict["Version"].Name; nameVersion.MatchString(later) && later > version {
		version = later
	}
	return version
}

const pdfuaNamespace = "http://www.aiim.org/pdfua/ns/id/"

// ClaimedPDFUAPart is the part of ISO 14289 that the XMP metadata says the file
// follows (ISO 14289-1:2014, clause 5). It is false when there is no claim, when
// the metadata names different parts, or when it cannot be read to its end. It
// says nothing about whether the claim is true.
func (d *Document) ClaimedPDFUAPart(ctx context.Context) (int, bool) {
	metadata, err := d.PDF.EffectiveCatalogMetadata(ctx)
	if err != nil || metadata.State != pdf.StatePresent {
		return 0, false
	}
	values, err := pdfuaParts(xml.NewDecoder(bytes.NewReader(metadata.Bytes)))
	if err != nil {
		return 0, false
	}
	claim := 0
	for _, value := range values {
		part, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || part < 1 || claim != 0 && part != claim {
			return 0, false
		}
		claim = part
	}
	return claim, claim != 0
}

// pdfuaParts returns the value of every pdfuaid:part, written as an element or
// attribute.
func pdfuaParts(decoder *xml.Decoder) ([]string, error) {
	isPart := func(name xml.Name) bool { return name.Space == pdfuaNamespace && name.Local == "part" }
	var values []string
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		for _, attribute := range start.Attr {
			if isPart(attribute.Name) {
				values = append(values, attribute.Value)
			}
		}
		if isPart(start.Name) {
			var value string
			if err := decoder.DecodeElement(&value, &start); err != nil {
				return nil, err
			}
			values = append(values, value)
		}
	}
}

// AllPagesRead reports whether every node of the page tree counts as many pages as
// were read below it (ISO 32000-1, 7.7.3.2). A node whose kids are lost gives no
// error, only fewer pages. The counts are read again, because only that shows a
// second Count entry. The error is that of a stop.
func (d *Document) AllPagesRead(ctx context.Context) (bool, error) {
	src := &source{ctx: ctx, doc: d.PDF}
	v, reason := src.resolve(pdf.SyntaxValue{Kind: "reference", Ref: d.PDF.CatalogRef}, "dictionary")
	if reason == "" {
		v, reason = src.get(src.newDict(v), "Pages", "dictionary")
	}
	if reason == "" {
		v, reason = src.get(src.newDict(v), "Count", "integer")
	}
	all := !d.PDF.PageCountMismatch && reason == "" && v.Integer != nil && *v.Integer == int64(len(d.PDF.Pages))
	for _, ref := range d.PDF.PageNodes {
		if !all || src.stopped() != nil {
			break
		}
		node, reason := src.resolve(reference(ref), "dictionary")
		if reason == "" {
			_, reason = src.get(src.newDict(node), "Count", "integer")
		}
		all = reason == ""
	}
	return all, src.stopped()
}

// Bookmarks reports whether the document has an outline with an item in it (ISO
// 32000-1, 12.3.3). Whether the items lead somewhere is not looked at. The error is
// that of a stop.
func (d *Document) Bookmarks(ctx context.Context) (State, error) {
	src := &source{ctx: ctx, doc: d.PDF}
	v, reason := src.resolve(pdf.SyntaxValue{Kind: "reference", Ref: d.PDF.CatalogRef}, "dictionary")
	for _, key := range []string{"Outlines", "First"} {
		if reason == "" {
			parent := v.ref
			v, reason = src.get(src.newDict(v), key, "dictionary")
			if v.ref != nil && parent != nil && *v.ref == *parent {
				reason = WhyKidLoop
			}
		}
	}
	state := Present
	switch {
	case reason != "":
		state = Unknown
	case v.Kind == "":
		state = Absent
	}
	return state, src.stopped()
}
