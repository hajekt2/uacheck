package pdf

import (
	"bytes"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestContentLiteralStringExpectedBytes(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"a\rb\r\nc\nd", "a\nb\nc\nd"},
		{"\\r\\n\\015\\012", "\r\n\r\n"},
		{"a\\\rb\\\r\nc\\\nd", "abcd"},
		{"\\\\\r\\\\\r\n", "\\\n\\\n"},
		{"\\\\\\\r\n", "\\"},
		{"(a)\\(b\\)\\101", "(a)(b)A"},
		{"\\q\r\n", "q\n"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			l := contentLexer{data: []byte("(" + tc.raw + ")"), charge: func(int) bool { return true }}
			v, err := l.value(0)
			if err != nil || !bytes.Equal(v.Bytes, []byte(tc.want)) {
				t.Fatalf("got %q, want %q, error %v", v.Bytes, tc.want, err)
			}
		})
	}
	// Hex strings carry byte values; literal EOL normalization does not apply.
	l := contentLexer{data: []byte("<610D620D0A63>"), charge: func(int) bool { return true }}
	v, err := l.value(0)
	if err != nil || !bytes.Equal(v.Bytes, []byte("a\rb\r\nc")) {
		t.Fatal(v, err)
	}
}

func TestContentPropertyStringEOLSources(t *testing.T) {
	for _, named := range []bool{false, true} {
		for _, encrypted := range []bool{false, true} {
			o := contentObjects("/Span << /ActualText (a\rb\r\nc\\r) >> BDC EMC")
			if named {
				o[3] = pdftest.Stream("", "/Span /P0 BDC EMC")
				o[1] = strings.Replace(o[1], "/P0 << /MCID 0 >>", "/P0 9 0 R", 1)
				o = append(o, "<< /ActualText (a\rb\r\nc\\r) >>")
			}
			data := pdftest.Serialize(o)
			if encrypted {
				if named {
					// Author decoded bytes explicitly. The fixture writer's literal
					// decoder does not normalize raw EOLs before encryption.
					o[8] = "<< /ActualText <610A620A630D> >>"
					data = pdftest.Serialize(o)
				}
				var out bytes.Buffer
				if err := api.Encrypt(t.Context(), bytes.NewReader(data), &out, model.NewAESConfiguration("", "owned", 128)); err != nil {
					t.Fatal(err)
				}
				data = out.Bytes()
			}
			d, err := ReadStructure(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			if !d.Content.Parsed || len(d.Content.Contexts[0].Marked) != 1 {
				t.Fatal(d.Content.Diagnostics)
			}
			got := d.Content.Contexts[0].Marked[0].Properties.Value.Entries[0].Value.Bytes
			if !bytes.Equal(got, []byte("a\nb\nc\r")) {
				t.Fatalf("named=%v encrypted=%v: got %q", named, encrypted, got)
			}
		}
	}
}
