package facts

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
)

// InfoTitle is the Title entry of the document information dictionary (ISO
// 32000-1, 14.3.3, Table 317).
type InfoTitle struct {
	// State is Absent when there is no dictionary or no Title, and Unknown when
	// either cannot be read.
	State State
	// Why is the kebab-case reason when State is Unknown.
	Why string
	// Text is set when State is Present. It may be empty.
	Text string
}

// InfoTitle reads the title of the document information dictionary that the
// newest trailer with an Info entry names. The error is that of a stop.
func (d *Document) InfoTitle(ctx context.Context) (InfoTitle, error) {
	if err := ctx.Err(); err != nil {
		return InfoTitle{}, err
	}
	if d == nil || d.PDF == nil {
		return InfoTitle{Why: WhyMissing}, nil
	}
	src := &source{ctx: ctx, doc: d.PDF}
	// Without every trailer a missing Info entry proves nothing.
	if !d.PDF.Facts.XRefChainComplete {
		return InfoTitle{Why: WhyUnreadable}, nil
	}
	trailers, err := d.PDF.SyntaxTrailers(ctx)
	if err != nil {
		src.note(err)
		if stop := src.stopped(); stop != nil {
			return InfoTitle{}, stop
		}
		return InfoTitle{Why: WhyUnreadable}, nil
	}
	// Every trailer can lead a reader to older ones, and so to another Info entry.
	// A repeated Encrypt entry leaves open whether its strings are ciphertext.
	if slices.ContainsFunc(trailers, func(trailer pdf.SyntaxValue) bool {
		return pdf.RepeatsXRefChainKey(trailer) || src.newDict(value{SyntaxValue: trailer}).duplicates["Encrypt"]
	}) {
		return InfoTitle{Why: WhyDuplicateKey}, nil
	}
	var info value
	var why string
	for _, trailer := range trailers {
		if _, found := trailer.Dict["Info"]; found {
			info, why = src.get(src.newDict(value{SyntaxValue: trailer}), "Info", "dictionary")
			break
		}
	}
	// The entry has to be an indirect reference (ISO 32000-1, Table 15).
	if why == "" && info.Kind != "" && info.ref == nil {
		why = WhyWrongType
	}
	var title value
	if why == "" && info.Kind != "" {
		title, why = src.get(src.newDict(info), "Title", "string")
	}
	if err := src.stopped(); err != nil {
		return InfoTitle{}, err
	}
	switch {
	case why != "":
		return InfoTitle{Why: why}, nil
	case title.Kind == "":
		return InfoTitle{State: Absent}, nil
	}
	text, ok := titleText(title.Bytes)
	if !ok {
		return InfoTitle{Why: WhyBadText}, nil
	}
	return InfoTitle{State: Present, Text: text}, nil
}

// titleText decodes a text string. Some tools end it with zero bytes, which are
// no characters of it.
func titleText(data []byte) (string, bool) {
	unicode := bytes.HasPrefix(data, []byte{0xfe, 0xff}) || bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !unicode {
		data = bytes.TrimRight(data, "\x00")
	}
	decoded, err := pdf.DecodeTextString(data)
	return strings.TrimRight(decoded.Text, "\x00"), err == nil
}
