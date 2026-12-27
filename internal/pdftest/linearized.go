package pdftest

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// LinearizedTitleV2Update appends a current Info replacement to a linearized
// fixture. The original L remains unchanged, as in a normal incremental save.
func LinearizedTitleV2Update(base []byte) []byte {
	marker := []byte("\nstartxref\n")
	start := bytes.LastIndex(base, marker) + len(marker)
	end := bytes.IndexByte(base[start:], '\n')
	previous, err := strconv.Atoi(string(base[start : start+end]))
	if err != nil {
		panic(err)
	}
	var b bytes.Buffer
	b.Write(base)
	object := b.Len()
	b.WriteString("1 0 obj\n<< /Title (report.pdf) >>\nendobj\n")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n1 1\n%010d 00000 n \ntrailer\n<< /Size 10 /Root 4 0 R /Info 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", object, previous, xref)
	return b.Bytes()
}

// LinearizedTitleV2 authors the two-section layout in ISO 32000-1 Annex F.
// Hint payload bytes are opaque; this fixture tests revision accounting only.
func LinearizedTitleV2(info string, xmp *string, streams bool) []byte {
	return linearizedTitleV2(info, xmp, streams, false, false, strings.Repeat("\x00", 40), false, false)
}

// LinearizedHybridTitleV2 adds a supplemental stream to the first-page table. Its
// dictionary has eleven spare spaces, so a test can add an entry and move no offset.
func LinearizedHybridTitleV2(info string) []byte {
	return linearizedTitleV2(info, nil, false, true, false, strings.Repeat("\x00", 40), false, false)
}

// LinearizedOverflowTitleV2 adds the optional second hint stream from Annex F.
func LinearizedOverflowTitleV2(info string) []byte {
	return linearizedTitleV2(info, nil, false, false, true, strings.Repeat("\x00", 40), false, false)
}

// LinearizedHintTitleV2 authors opaque hint data and an optional adjacent Length.
func LinearizedHintTitleV2(info string, streams bool, payload string, indirect bool) []byte {
	return linearizedTitleV2(info, nil, streams, false, false, payload, indirect, false)
}

// LinearizedEscapedNames authors escaped names with correct physical offsets.
func LinearizedEscapedNames(info string, streams bool) []byte {
	return linearizedTitleV2(info, nil, streams, false, false, strings.Repeat("\x00", 40), false, true)
}

func linearizedTitleV2(info string, xmp *string, streams, hybrid, overflow bool, hintPayload string, indirect, escaped bool) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offsets := map[int]int{}
	write := func(id int, body string) {
		if escaped {
			end := strings.Index(body, "\nstream\n")
			if end < 0 {
				end = len(body)
			}
			body = escapeFixtureNames(body[:end]) + body[end:]
		}
		offsets[id] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", id, body)
	}
	hints := "HHHHHHHHHH JJJJJJJJJJ"
	if overflow {
		hints += " VVVVVVVVVV WWWWWWWWWW"
	}
	write(3, "<< /Linearized 1 /L LLLLLLLLLL /H ["+hints+"] /O 5 /E EEEEEEEEEE /N 1 /T TTTTTTTTTT >>")
	first := b.Len()
	// The first-page xref is written before its objects using fixed-size slots.
	writeXRef := func(firstID, count int, trailer string, id int) {
		if streams {
			var records bytes.Buffer
			for i := firstID; i < firstID+count; i++ {
				record := [7]byte{1}
				binary.BigEndian.PutUint32(record[1:5], uint32(offsets[i]))
				if i == 0 {
					record[0] = 0
					binary.BigEndian.PutUint16(record[5:7], 65535)
				}
				records.Write(record[:])
			}
			write(id, Stream(fmt.Sprintf("/Type /XRef /W [1 4 2] /Index [%d %d] %s", firstID, count, trailer), records.String()))
			return
		}
		fmt.Fprintf(&b, "xref\n%d %d\n", firstID, count)
		for i := firstID; i < firstID+count; i++ {
			if i == 0 {
				b.WriteString("0000000000 65535 f \n")
			} else {
				fmt.Fprintf(&b, "%010d 00000 n \n", offsets[i])
			}
		}
		if escaped {
			trailer = escapeFixtureNames(trailer)
		}
		fmt.Fprintf(&b, "trailer\n<< %s >>\n", trailer)
	}
	firstSize := 8
	if streams {
		firstSize = 10 // Main and first-page xref stream objects.
	}
	offsets[8] = first
	trailer := fmt.Sprintf("/Size %d /Root 4 0 R /Info 1 0 R /Prev MMMMMMMMMM", firstSize)
	if hybrid {
		trailer += " /XRefStm ZZZZZZZZZZ"
	}
	writeXRef(3, firstSize-3, trailer, 8)
	firstEnd := b.Len()
	catalog := "<< /Type /Catalog /Pages 2 0 R"
	if xmp != nil {
		catalog += " /Metadata 6 0 R"
	}
	write(4, catalog+" >>")
	write(5, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>")
	if hybrid {
		record := [7]byte{1}
		binary.BigEndian.PutUint32(record[1:5], uint32(b.Len()))
		write(6, Stream("/Type /XRef /Size 8 /W [1 4 2] /Index [6 1]           ", string(record[:])))
	} else if xmp == nil && !overflow && !indirect {
		write(6, "null")
	} else if xmp != nil {
		write(6, Stream("/Type /Metadata /Subtype /XML", *xmp))
	}
	if indirect {
		write(7, fmt.Sprintf("<< /Length 6 0 R /S 0 >>\nstream\n%s\nendstream", hintPayload))
		write(6, fmt.Sprint(len(hintPayload)))
	} else {
		write(7, Stream("/S 0", hintPayload))
	}
	hintLength := b.Len() - offsets[7]
	pageEnd := b.Len()
	write(2, "<< /Type /Pages /Count 1 /Kids [5 0 R] >>")
	write(1, info)
	overflowLength := 0
	if overflow {
		write(6, Stream("", strings.Repeat("\x00", 40)))
		overflowLength = b.Len() - offsets[6]
	}
	main := b.Len()
	offsets[9] = main
	mainEntry := main + len("xref\n0 3")
	if streams {
		mainEntry = main
	}
	writeXRef(0, 3, "/Size 3", 9)
	fmt.Fprintf(&b, "startxref\n%d\n%%%%EOF\n", first)
	data := b.Bytes()
	// Rebuild the first section with actual object offsets and identical size.
	var saved bytes.Buffer
	saved.Write(data)
	b.Reset()
	writeXRef(3, firstSize-3, trailer, 8)
	copy(saved.Bytes()[first:firstEnd], b.Bytes())
	data = saved.Bytes()
	for token, value := range map[string]int{"LLLLLLLLLL": len(data), "HHHHHHHHHH": offsets[7], "JJJJJJJJJJ": hintLength, "EEEEEEEEEE": pageEnd, "TTTTTTTTTT": mainEntry, "MMMMMMMMMM": main, "ZZZZZZZZZZ": offsets[6], "VVVVVVVVVV": offsets[6], "WWWWWWWWWW": overflowLength} {
		data = bytes.ReplaceAll(data, []byte(token), fmt.Appendf(nil, "%010d", value))
	}
	return data
}
