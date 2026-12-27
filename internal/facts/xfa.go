package facts

import (
	"bytes"
	"context"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/xmlsyntax"
)

// Why the XFA resource is not known, besides the reasons for an object.
const (
	WhyXFAPackets = "xfa-packets-malformed" // the array is not pairs of a name string and a stream
	WhyXFALimit   = "xfa-limit"             // the resource is larger than uacheck reads
)

// maxXFAPackets is far above the number of parts an XML Data Package has.
const maxXFAPackets = 256

// maxXFANameBytes is for the name strings of all packets together. Each one is decoded
// and kept, also when many pairs refer to the same string.
const maxXFANameBytes = 1 << 20

// XFAPacket is one part of an XFA resource that is written as an array.
type XFAPacket struct {
	// Name is the string that stands before the stream in the array.
	Name string
	// End is where the text of the packet ends in Data. It starts where the one before
	// it ends.
	End int
}

// XFA is the XML resource of an XFA-based form (ISO 32000-1, 12.7.8).
type XFA struct {
	// State is Absent when the form is not XFA-based: the XFA entry of the interactive
	// form dictionary is neither a stream nor an array (ISO 14289-1, 7.15).
	State State
	// Data is the decoded stream, or the decoded packets in the order of the array.
	Data []byte
	// Packets are the parts of Data when the form has an array, and nil for a stream.
	Packets []XFAPacket
	// Why is the reason when the state is Unknown.
	Why string
}

// XFA reads the XFA resource. The error is that of a stop.
func (d *Document) XFA(ctx context.Context) (XFA, error) {
	src := &source{ctx: ctx, doc: d.PDF}
	xfa := src.xfa()
	if err := src.stopped(); err != nil {
		return XFA{}, err
	}
	return xfa, nil
}

func (s *source) xfa() XFA {
	unknown := func(why string) XFA { return XFA{State: Unknown, Why: why} }
	if s.doc.CatalogRef == nil {
		return unknown(WhyUnreadable)
	}
	catalog, why := s.resolve(reference(*s.doc.CatalogRef), "dictionary")
	if why == "" && catalog.Kind == "" {
		why = WhyUnreadable
	}
	if why != "" {
		return unknown(why)
	}
	form, why := s.get(s.newDict(catalog), "AcroForm", "dictionary")
	if why != "" {
		return unknown(why)
	}
	if form.Kind == "" {
		return XFA{State: Absent}
	}
	entry, why := s.get(s.newDict(form), "XFA")
	xfa := XFA{State: Present}
	switch {
	case why != "":
	case entry.Kind == "stream":
		xfa.Data, why = s.xfaStream(entry)
	case entry.Kind == "array":
		xfa.Data, xfa.Packets, why = s.xfaPackets(entry.Array)
	default:
		return XFA{State: Absent}
	}
	if why != "" {
		return unknown(why)
	}
	return xfa
}

func (s *source) xfaPackets(array []pdf.SyntaxValue) ([]byte, []XFAPacket, string) {
	if len(array) == 0 || len(array)%2 != 0 {
		return nil, nil, WhyXFAPackets
	}
	if len(array) > 2*maxXFAPackets {
		return nil, nil, WhyXFALimit
	}
	var data []byte
	var packets []XFAPacket
	nameBytes := 0
	// Where the text of each stream stands in data. The limits count only what comes out
	// of the filters, so a stream that is named again is copied and not decoded again.
	read := map[pdf.Ref][2]int{}
	for i := 0; i < len(array); i += 2 {
		if s.stopped() != nil {
			return nil, nil, WhyUnreadable
		}
		name, why := s.resolve(array[i])
		if why != "" {
			return nil, nil, why
		}
		if name.Kind != "string" {
			return nil, nil, WhyXFAPackets
		}
		if nameBytes += len(name.Bytes); nameBytes > maxXFANameBytes {
			return nil, nil, WhyXFALimit
		}
		label, err := pdf.DecodeTextString(name.Bytes)
		if err != nil {
			return nil, nil, WhyBadText
		}
		stream, why := s.resolve(array[i+1], "stream")
		if why == "" && stream.Kind == "" {
			why = WhyXFAPackets
		}
		if why != "" {
			return nil, nil, why
		}
		var part []byte
		var at [2]int
		seen := false
		if stream.ref != nil {
			at, seen = read[*stream.ref]
		}
		if seen {
			part = data[at[0]:at[1]]
		} else {
			if part, why = s.xfaStream(stream); why != "" {
				return nil, nil, why
			}
			// A packet is XML text. A decoder that gives up may return nothing, and the
			// other packets could be well-formed without this one.
			if len(bytes.TrimSpace(part)) == 0 {
				return nil, nil, WhyUnreadable
			}
			// There is no text without a ref.
			read[*stream.ref] = [2]int{len(data), len(data) + len(part)}
		}
		if len(data)+len(part) > xmlsyntax.MaxBytes {
			return nil, nil, WhyXFALimit
		}
		data = append(data, part...)
		packets = append(packets, XFAPacket{Name: label.Text, End: len(data)})
	}
	return data, packets, ""
}

func (s *source) xfaStream(stream value) ([]byte, string) {
	if stream.ref == nil {
		return nil, WhyUnreadable
	}
	if len(s.newDict(stream).duplicates) > 0 {
		return nil, WhyDuplicateKey
	}
	data, known, err := s.doc.SyntaxStrictStreamBytes(s.ctx, *stream.ref)
	if err != nil {
		s.note(err)
		return nil, WhyUnreadable
	}
	if !known {
		return nil, WhyUnreadable
	}
	if len(data) > xmlsyntax.MaxBytes {
		return nil, WhyXFALimit
	}
	return data, ""
}
