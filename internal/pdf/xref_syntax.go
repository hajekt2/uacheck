package pdf

import (
	"context"
	"fmt"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"strconv"
)

type classicXRefEntry struct {
	offset     int64
	generation int
	free       bool
}

func classicStartXRef(data []byte) (int64, int, error) {
	end := len(data)
	for end > 0 && rawPDFSpace(data[end-1]) {
		end--
	}
	if end < len("%%EOF") || string(data[end-5:end]) != "%%EOF" {
		return 0, 0, fmt.Errorf("missing terminal EOF marker")
	}
	eofStart := end
	end -= len("%%EOF")
	for end > 0 && rawPDFSpace(data[end-1]) {
		end--
	}
	digitEnd := end
	for end > 0 && data[end-1] >= '0' && data[end-1] <= '9' {
		end--
	}
	if end == digitEnd {
		return 0, 0, fmt.Errorf("missing startxref offset")
	}
	if digitEnd == eofStart {
		return 0, 0, fmt.Errorf("missing separator before EOF marker")
	}
	offset, err := strconv.ParseInt(string(data[end:digitEnd]), 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid startxref offset")
	}
	wordEnd := end
	for end > 0 && rawPDFSpace(data[end-1]) {
		end--
	}
	wordStart := end
	for wordStart > 0 && !rawPDFSpace(data[wordStart-1]) {
		wordStart--
	}
	if wordEnd == end || string(data[wordStart:end]) != "startxref" || (wordStart > 0 && !rawPDFSpace(data[wordStart-1])) {
		return 0, 0, fmt.Errorf("missing startxref keyword")
	}
	return offset, wordStart, nil
}

func nextPDFLine(data []byte, pos int) (line []byte, next int, ok bool) {
	if pos > len(data) {
		return nil, pos, false
	}
	start := pos
	for pos < len(data) && data[pos] != '\n' && data[pos] != '\r' {
		pos++
	}
	line = data[start:pos]
	if pos < len(data) && data[pos] == '\r' {
		pos++
		if pos < len(data) && data[pos] == '\n' {
			pos++
		}
	} else if pos < len(data) {
		pos++
	}
	return line, pos, true
}

func parseClassicXRef(ctx context.Context, data []byte, offset int64) (map[int]classicXRefEntry, types.Dict, int, error) {
	if offset < 0 || offset >= int64(len(data)) {
		return nil, nil, 0, fmt.Errorf("xref offset outside input")
	}
	line, pos, ok := nextPDFLine(data, int(offset))
	if !ok || string(line) != "xref" {
		return nil, nil, 0, fmt.Errorf("xref offset is not a classic xref")
	}
	records := map[int]classicXRefEntry{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, 0, err
		}
		line, next, ok := nextPDFLine(data, pos)
		if !ok {
			return nil, nil, 0, fmt.Errorf("truncated xref")
		}
		pos = next
		trimmed := string(trimPDFSpace(line))
		if trimmed == "trailer" {
			remaining := string(data[pos:])
			parsed, err := model.ParseObjectWithPolicy(ctx, &remaining, 0, model.ValidationStrict, 64)
			if err != nil || parsed.StrictFailure != nil {
				return nil, nil, 0, fmt.Errorf("invalid xref trailer")
			}
			dict, ok := parsed.Object.(types.Dict)
			if !ok || dict == nil {
				return nil, nil, 0, fmt.Errorf("xref trailer is not a dictionary")
			}
			consumed := len(data[pos:]) - len(remaining)
			return records, dict, pos + consumed, nil
		}
		fields := splitPDFFields(trimmed)
		if len(fields) != 2 {
			return nil, nil, 0, fmt.Errorf("invalid xref subsection")
		}
		first, err1 := strconv.Atoi(fields[0])
		count, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil || first < 0 || count < 0 || count > len(data) {
			return nil, nil, 0, fmt.Errorf("invalid xref subsection range")
		}
		for i := 0; i < count; i++ {
			line, next, ok = nextPDFLine(data, pos)
			if !ok {
				return nil, nil, 0, fmt.Errorf("truncated xref entry")
			}
			pos = next
			fields = splitPDFFields(string(line))
			if len(fields) != 3 || len(fields[0]) != 10 || len(fields[1]) != 5 || (fields[2] != "n" && fields[2] != "f") || !allDigits(fields[0]) || !allDigits(fields[1]) {
				return nil, nil, 0, fmt.Errorf("invalid xref entry")
			}
			off, _ := strconv.ParseInt(fields[0], 10, 64)
			gen, _ := strconv.Atoi(fields[1])
			number := first + i
			if _, exists := records[number]; exists {
				return nil, nil, 0, fmt.Errorf("duplicate xref entry")
			}
			records[number] = classicXRefEntry{offset: off, generation: gen, free: fields[2] == "f"}
		}
	}
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range s {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func trimPDFSpace(data []byte) []byte {
	start, end := 0, len(data)
	for start < end && rawPDFSpace(data[start]) {
		start++
	}
	for end > start && rawPDFSpace(data[end-1]) {
		end--
	}
	return data[start:end]
}

func splitPDFFields(line string) []string {
	data := []byte(line)
	fields := []string{}
	for pos := 0; pos < len(data); {
		for pos < len(data) && rawPDFSpace(data[pos]) {
			pos++
		}
		if pos == len(data) {
			break
		}
		start := pos
		for pos < len(data) && !rawPDFSpace(data[pos]) {
			pos++
		}
		fields = append(fields, string(data[start:pos]))
	}
	return fields
}
