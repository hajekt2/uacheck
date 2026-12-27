package pdftest

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
)

// CompressedDocument builds authored PDF syntax: the bodies are objects 1 to n in
// order, object 1 is the catalog, and every number in compressed is stored in one
// uncompressed object stream that a cross-reference stream indexes. The other
// bodies are written in the file body, so a stream body cannot be compressed.
func CompressedDocument(bodies []string, compressed ...int) []byte {
	return CompressedDocumentWithContainerGeneration(bodies, 0, compressed...)
}

// CompressedDocumentWithContainerGeneration is CompressedDocument with the object
// stream written as generation containerGeneration, in its header and in its
// cross-reference stream entry.
func CompressedDocumentWithContainerGeneration(bodies []string, containerGeneration int, compressed ...int) []byte {
	inObjStm := map[int]bool{}
	for _, number := range compressed {
		inObjStm[number] = true
	}
	container, xrefID := len(bodies)+1, len(bodies)+2
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := map[int]int{}
	for i, body := range bodies {
		if !inObjStm[i+1] {
			offsets[i+1] = out.Len()
			fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
		}
	}
	var header, members bytes.Buffer
	indices := map[int]int{}
	for i, body := range bodies {
		if inObjStm[i+1] {
			indices[i+1] = len(indices)
			fmt.Fprintf(&header, "%d %d ", i+1, members.Len())
			members.WriteString(body)
			members.WriteByte('\n')
		}
	}
	payload := append(header.Bytes(), members.Bytes()...)
	offsets[container] = out.Len()
	fmt.Fprintf(&out, "%d %d obj\n<< /Type /ObjStm /N %d /First %d /Length %d >>\nstream\n", container, containerGeneration, len(indices), header.Len(), len(payload))
	out.Write(payload)
	out.WriteString("\nendstream\nendobj\n")
	offsets[xrefID] = out.Len()
	var table bytes.Buffer
	for id := 0; id <= xrefID; id++ {
		kind, field, tail := byte(1), uint32(offsets[id]), uint16(0)
		switch index, stored := indices[id]; {
		case id == 0:
			kind, field, tail = 0, 0, 65535
		case stored:
			kind, field, tail = 2, uint32(container), uint16(index)
		case id == container:
			tail = uint16(containerGeneration)
		}
		table.WriteByte(kind)
		table.Write(binary.BigEndian.AppendUint32(nil, field))
		table.Write(binary.BigEndian.AppendUint16(nil, tail))
	}
	fmt.Fprintf(&out, "%d 0 obj\n<< /Type /XRef /Size %d /W [1 4 2] /Root 1 0 R /Length %d >>\nstream\n", xrefID, xrefID+1, table.Len())
	out.Write(table.Bytes())
	fmt.Fprintf(&out, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", offsets[xrefID])
	return out.Bytes()
}

// UpdateObject is one entry of an incremental section: an in-use object with its
// body, or a free entry carrying the generation the section stores for it.
type UpdateObject struct {
	Number     int
	Generation int
	Body       string
	Free       bool
}

// IncrementalUpdate appends one classic cross-reference section that links to the
// section the base ends with. Size is the trailer /Size of the new section.
func IncrementalUpdate(base []byte, size int, objects ...UpdateObject) []byte {
	marker := []byte("\nstartxref\n")
	start := bytes.LastIndex(base, marker) + len(marker)
	end := bytes.IndexByte(base[start:], '\n')
	var previous int
	if _, err := fmt.Sscanf(string(base[start:start+end]), "%d", &previous); err != nil {
		panic(err)
	}
	sort.Slice(objects, func(i, j int) bool { return objects[i].Number < objects[j].Number })
	var out bytes.Buffer
	out.Write(base)
	offsets := map[int]int{}
	for _, object := range objects {
		if !object.Free {
			offsets[object.Number] = out.Len()
			fmt.Fprintf(&out, "%d %d obj\n%s\nendobj\n", object.Number, object.Generation, object.Body)
		}
	}
	xref := out.Len()
	out.WriteString("xref\n")
	for _, object := range objects {
		if object.Free {
			fmt.Fprintf(&out, "%d 1\n%010d %05d f \n", object.Number, 0, object.Generation)
		} else {
			fmt.Fprintf(&out, "%d 1\n%010d %05d n \n", object.Number, offsets[object.Number], object.Generation)
		}
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", size, previous, xref)
	return out.Bytes()
}
