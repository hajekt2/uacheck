package pdf

import (
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

func utf16Text(s string) []byte {
	b := []byte{0xfe, 0xff}
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.BigEndian.AppendUint16(b, u)
	}
	return b
}

func TestPDFDocEncodingEveryByte(t *testing.T) {
	// Expected values are written as Unicode text independently of the numeric
	// table. Identity ranges and every undefined position are exercised too.
	accents := []rune("˘ˇˆ˙˝˛˚˜")
	punctuation := []rune("•†‡…—–ƒ⁄‹›−‰„“”‘’‚™ﬁﬂŁŒŠŸŽıłœšž")
	for i := 0; i < 256; i++ {
		want := rune(-1)
		switch {
		case i == 9 || i == 10 || i == 13:
			want = rune(i)
		case i >= 0x18 && i <= 0x1f:
			want = accents[i-0x18]
		case i >= 0x20 && i <= 0x7e:
			want = rune(i)
		case i >= 0x80 && i <= 0x9e:
			want = punctuation[i-0x80]
		case i == 0xa0:
			want = '€'
		case i >= 0xa1 && i != 0xad:
			want = rune(i)
		}
		got, err := DecodeTextString([]byte{byte(i)})
		if want < 0 {
			var invalid *TextStringError
			if !errors.As(err, &invalid) || invalid.Code != "pdfdoc_undefined_byte" || invalid.Offset != 0 || got.Text != "" {
				t.Fatalf("%02x: %+v %v", i, got, err)
			}
		} else if err != nil || got.Encoding != TextPDFDoc || got.Text != string(want) {
			t.Fatalf("%02x: %+v %v, want %U", i, got, err, want)
		}
	}
}

func TestTextStringBOMAndUnicodeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		data     []byte
		encoding TextEncoding
		text     string
	}{
		{"empty", nil, TextPDFDoc, ""},
		{"BE BOM only", []byte{0xfe, 0xff}, TextUTF16BE, ""},
		{"UTF8 BOM only", []byte{0xef, 0xbb, 0xbf}, TextUTF8, ""},
		{"LE is PDFDoc", []byte{0xff, 0xfe}, TextPDFDoc, "ÿþ"},
		{"partial BE BOM", []byte{0xfe}, TextPDFDoc, "þ"},
		{"partial UTF8 BOM", []byte{0xef, 0xbb}, TextPDFDoc, "ï»"},
		{"no BOM means PDFDoc", []byte{0xc3, 0xa5}, TextPDFDoc, "Ã¥"},
		{"BE boundaries", utf16Text("\x00\t\r\n\u007f\u0080\ud7ff\ue000\ufffd\uffff\U00010000\U0010ffff"), TextUTF16BE, "\x00\t\r\n\u007f\u0080\ud7ff\ue000\ufffd\uffff\U00010000\U0010ffff"},
		{"internal BOM retained", utf16Text("A\ufeffB"), TextUTF16BE, "A\ufeffB"},
		{"UTF8 boundaries", append([]byte{0xef, 0xbb, 0xbf}, []byte("\x00\u007f\u0080\u07ff\u0800\ud7ff\ue000\ufffd\uffff\U00010000\U0010ffff")...), TextUTF8, "\x00\u007f\u0080\u07ff\u0800\ud7ff\ue000\ufffd\uffff\U00010000\U0010ffff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeTextString(tc.data)
			if err != nil || got.Encoding != tc.encoding || got.Text != tc.text {
				t.Fatalf("got %+v %v, want %s %q", got, err, tc.encoding, tc.text)
			}
		})
	}
}

func TestTextStringInvalidUnicode(t *testing.T) {
	for _, tc := range []struct {
		data   []byte
		code   string
		offset int
	}{
		{[]byte{0xfe, 0xff, 0}, "utf16_truncated_unit", 2},
		{[]byte{0xfe, 0xff, 0xd8, 0}, "utf16_unpaired_surrogate", 2},
		{[]byte{0xfe, 0xff, 0xdb, 0xff, 0}, "utf16_unpaired_surrogate", 2},
		{[]byte{0xfe, 0xff, 0xdc, 0}, "utf16_unpaired_surrogate", 2},
		{[]byte{0xfe, 0xff, 0xdf, 0xff}, "utf16_unpaired_surrogate", 2},
		{[]byte{0xfe, 0xff, 0xd8, 0, 0, 65}, "utf16_unpaired_surrogate", 2},
		{[]byte{0xfe, 0xff, 0, 65, 0xff}, "utf16_truncated_unit", 4},
		{[]byte{'a', 0xad}, "pdfdoc_undefined_byte", 1},
	} {
		got, err := DecodeTextString(tc.data)
		var e *TextStringError
		if !errors.As(err, &e) || e.Code != tc.code || e.Offset != tc.offset || got.Text != "" {
			t.Fatalf("%x: %+v %v", tc.data, got, err)
		}
	}
	for _, bad := range [][]byte{{0x80}, {0xc0, 0x80}, {0xc2}, {0xe0, 0x80, 0x80}, {0xed, 0xa0, 0x80}, {0xf0, 0x80, 0x80, 0x80}, {0xf4, 0x90, 0x80, 0x80}, {0xff}, {0xf0, 0x9f, 0x92}} {
		data := append([]byte{0xef, 0xbb, 0xbf, 'A'}, bad...)
		got, err := DecodeTextString(data)
		var e *TextStringError
		if !errors.As(err, &e) || e.Code != "utf8_invalid" || e.Offset != 4 || got.Text != "" {
			t.Fatalf("%x: %+v %v", data, got, err)
		}
	}
}

func TestTextLanguageEscapes(t *testing.T) {
	for _, be := range []bool{false, true} {
		marker := []byte{0x1b}
		bom := []byte{0xef, 0xbb, 0xbf}
		encode := func(s string) []byte { return []byte(s) }
		if be {
			marker = []byte{0, 0x1b}
			bom = []byte{0xfe, 0xff}
			encode = func(s string) []byte { return utf16Text(s)[2:] }
		}
		data := append([]byte{}, bom...)
		data = append(data, encode("😀 ")...)
		data = append(data, marker...)
		data = append(data, "enUS"...)
		data = append(data, marker...)
		data = append(data, encode("Hello ")...)
		data = append(data, marker...)
		data = append(data, "ja"...)
		data = append(data, marker...)
		data = append(data, encode("世界")...)
		data = append(data, marker...)
		data = append(data, "frCA"...)
		data = append(data, marker...)
		got, err := DecodeTextString(data)
		want := []LanguageEscape{{Offset: 2, Language: "en", Country: "US"}, {Offset: 8, Language: "ja"}, {Offset: 10, Language: "fr", Country: "CA"}}
		if err != nil || got.Text != "😀 Hello 世界" || !reflect.DeepEqual(got.Languages, want) {
			t.Fatalf("BE=%v: %+v %v", be, got, err)
		}
		for _, bad := range [][]byte{nil, []byte("e"), []byte("eng"), []byte("enUSA"), []byte("e1"), []byte("en-GB"), []byte("en")} {
			input := append([]byte{}, bom...)
			input = append(input, marker...)
			input = append(input, bad...)
			if string(bad) != "en" {
				input = append(input, marker...)
			}
			got, err := DecodeTextString(input)
			var e *TextStringError
			if !errors.As(err, &e) || got.Text != "" || e.Offset != len(bom) {
				t.Fatalf("BE=%v invalid tag %x: %+v %v", be, bad, got, err)
			}
		}
	}
}

func FuzzDecodeTextString(f *testing.F) {
	f.Add([]byte{0xfe, 0xff, 0xd8, 0, 0xdc, 0})
	f.Add([]byte{0xef, 0xbb, 0xbf, 0x1b, 'e', 'n', 0x1b, 'A'})
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := DecodeTextString(b)
		if err == nil && !utf8.ValidString(got.Text) {
			t.Fatal("invalid UTF8 result")
		}
		if err != nil && (got.Text != "" || len(got.Languages) > 0) {
			t.Fatal("partial result on error")
		}
	})
}
