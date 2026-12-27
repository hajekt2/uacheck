package pdftest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
)

// ObjectStream builds authored PDF syntax, not an accessibility fixture.
// It preserves the existing compressed-object/xref-stream test writer.
func ObjectStream(flate bool) ([]byte, error) {
	return objectStream(flate, "", false)
}

// ObjectStreamTitle places an authored Info title in a compressed object.
func ObjectStreamTitle(flate bool, titleToken string) ([]byte, error) {
	return objectStream(flate, titleToken, false)
}

// ObjectStreamEscapedNames encodes dictionary keys and name values before layout.
func ObjectStreamEscapedNames(flate bool, titleToken string) ([]byte, error) {
	return objectStream(flate, titleToken, true)
}

func objectStream(flate bool, titleToken string, escaped bool) ([]byte, error) {
	values := []string{"<< /Type /Catalog /Pages 2 0 R /Test 5 0 R >>", "<< /Key 6 0 R >>", "[7 0 R]", "(source bytes)"}
	info := ""
	if titleToken != "" {
		values[1] = "<< /Key 6 0 R /Title " + titleToken + " >>"
		info = " /Info 5 0 R"
	}
	if escaped {
		for i := range values {
			values[i] = escapeFixtureNames(values[i])
		}
	}
	ids := []int{1, 5, 6, 7}
	var prolog, body bytes.Buffer
	for i, v := range values {
		prolog.WriteString(fmt.Sprintf("%d %d ", ids[i], body.Len()))
		body.WriteString(v)
		body.WriteByte('\n')
	}
	content := append(prolog.Bytes(), body.Bytes()...)
	filter := ""
	if flate {
		var encoded bytes.Buffer
		zw := zlib.NewWriter(&encoded)
		if _, err := zw.Write(content); err != nil {
			return nil, fmt.Errorf("encode authored object stream: %w", err)
		}
		if err := zw.Close(); err != nil {
			return nil, fmt.Errorf("close authored object stream: %w", err)
		}
		content = encoded.Bytes()
		filter = " /Filter /FlateDecode"
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := map[int]int{}
	write := func(id int, v []byte) {
		offsets[id] = out.Len()
		out.WriteString(fmt.Sprintf("%d 0 obj\n", id))
		if escaped {
			// Only dictionaries precede stream payloads. Leave payload bytes intact.
			end := bytes.Index(v, []byte("\nstream\n"))
			if end < 0 {
				end = len(v)
			}
			v = append([]byte(escapeFixtureNames(string(v[:end]))), v[end:]...)
		}
		out.Write(v)
		out.WriteString("\nendobj\n")
	}
	write(2, []byte("<< /Type /Pages /Count 1 /Kids [3 0 R] >>"))
	write(3, []byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>"))
	stream := []byte(fmt.Sprintf("<< /Type /ObjStm /N 4 /First %d /Length %d%s >>\nstream\n", prolog.Len(), len(content), filter))
	stream = append(stream, content...)
	stream = append(stream, []byte("\nendstream")...)
	write(4, stream)
	offsets[8] = out.Len()
	var xref bytes.Buffer
	for id := 0; id < 9; id++ {
		kind, field, tail := byte(1), uint32(offsets[id]), uint16(0)
		if id == 0 {
			kind, field, tail = 0, 0, 65535
		}
		for index, member := range ids {
			if id == member {
				kind, field, tail = 2, 4, uint16(index)
			}
		}
		record := [7]byte{kind}
		binary.BigEndian.PutUint32(record[1:5], field)
		binary.BigEndian.PutUint16(record[5:7], tail)
		xref.Write(record[:])
	}
	stream = []byte(fmt.Sprintf("<< /Type /XRef /Size 9 /Root 1 0 R%s /W [1 4 2] /Length %d >>\nstream\n", info, xref.Len()))
	stream = append(stream, xref.Bytes()...)
	stream = append(stream, []byte("\nendstream")...)
	write(8, stream)
	out.WriteString(fmt.Sprintf("startxref\n%d\n%%%%EOF\n", offsets[8]))
	return out.Bytes(), nil
}
