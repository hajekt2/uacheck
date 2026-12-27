package pdftest

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// HybridDocument builds authored PDF syntax whose one cross-reference section is a
// classic table linked to a cross-reference stream through /XRefStm. Both sections
// list every number, and freeNumber is a free entry of freeGeneration in the table.
// With supplementInUse the stream lists freeNumber in use at an appended body, so
// the two sections disagree; otherwise the stream lists the same free entry and the
// two agree. ISO 32000-1, 7.5.8.4 has a reader look in the table first, then in the
// stream, and then in the section that Prev names.
func HybridDocument(bodies []string, freeNumber, freeGeneration int, supplementInUse bool) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := map[int]int{}
	for i, body := range bodies {
		offsets[i+1] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	freeBody := out.Len()
	fmt.Fprintf(&out, "%d %d obj\n%s\nendobj\n", freeNumber, freeGeneration, "<< /Type /Pages /Kids [] /Count 0 >>")
	streamID := len(bodies) + 1
	offsets[streamID] = out.Len()
	// The cross-reference stream lists every number: freeNumber in use at freeBody
	// when the sections are to disagree, and the same free entry when they agree.
	var table bytes.Buffer
	for id := 0; id <= streamID; id++ {
		kind, field, tail := byte(1), uint32(offsets[id]), uint16(0)
		switch {
		case id == 0:
			kind, field, tail = 0, 0, 65535
		case id == freeNumber && supplementInUse:
			field = uint32(freeBody)
		case id == freeNumber:
			kind, field, tail = 0, 15, uint16(freeGeneration)
		}
		table.WriteByte(kind)
		table.Write(binary.BigEndian.AppendUint32(nil, field))
		table.Write(binary.BigEndian.AppendUint16(nil, tail))
	}
	fmt.Fprintf(&out, "%d 0 obj\n<< /Type /XRef /Size %d /W [1 4 2] /Root 1 0 R /Length %d >>\nstream\n", streamID, streamID+1, table.Len())
	out.Write(table.Bytes())
	fmt.Fprintf(&out, "\nendstream\nendobj\n")
	// The classic table lists the same numbers, freeNumber as a free entry.
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", streamID+1)
	for id := 0; id <= streamID; id++ {
		switch {
		case id == 0:
			fmt.Fprintf(&out, "%010d %05d f \n", 0, 65535)
		case id == freeNumber:
			fmt.Fprintf(&out, "%010d %05d f \n", 15, freeGeneration)
		default:
			fmt.Fprintf(&out, "%010d 00000 n \n", offsets[id])
		}
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /XRefStm %d >>\nstartxref\n%d\n%%%%EOF\n", streamID+1, offsets[streamID], xref)
	return out.Bytes()
}
