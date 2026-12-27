package facts_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
)

// xfaArray opens a file whose XFA entry is the array. The objects start at 3.
func xfaArray(t *testing.T, array string, objects ...string) *facts.Document {
	t.Helper()
	all := append([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /XFA [" + array + "] >> >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	}, objects...)
	doc, err := facts.Open(t.Context(), pdftest.Serialize(all))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func deflate(s string, emptyBlocks int) string {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	w.Write([]byte(s))
	for range emptyBlocks {
		w.Flush()
	}
	w.Close()
	return b.String()
}

// costly is a stream of a short text whose filters take much memory to run: the first
// one gives half a megabyte, nearly all of it empty blocks of the second.
func costly(text string) string {
	return pdftest.Stream("/Filter [/FlateDecode /FlateDecode]", deflate(deflate(text, 100_000), 0))
}

// The limits count only what comes out of the filters, so a stream that the array names
// again must not be decoded again.
func TestXFARepeatedStreamIsDecodedOnce(t *testing.T) {
	const pairs = 254
	doc := xfaArray(t, strings.Repeat("(t) 3 0 R ", pairs), costly("<a/>"))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	xfa, err := doc.XFA(t.Context())
	runtime.ReadMemStats(&after)
	if err != nil || xfa.State != facts.Present || string(xfa.Data) != strings.Repeat("<a/>", pairs) || len(xfa.Packets) != pairs {
		t.Fatalf("%v %v %q: %d bytes, %d packets", err, xfa.State, xfa.Why, len(xfa.Data), len(xfa.Packets))
	}
	// One run of the filters takes more than half a megabyte.
	if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
		t.Errorf("XFA allocated %d bytes", got)
	}
}

// However a stream is named, each use gives its text, its own name and its end.
func TestXFARepeatedAndAliasedStreams(t *testing.T) {
	doc := xfaArray(t, "(a) 3 0 R (b) 4 0 R (c) 5 0 R (d) 3 0 R (e) 4 0 R (f) 6 0 R",
		pdftest.Stream("", "<one/>"), pdftest.Stream("/Filter /FlateDecode", deflate("<second/>", 0)),
		"3 0 R", pdftest.Stream("", "<one/>"))
	xfa, err := doc.XFA(t.Context())
	want := "<one/><second/><one/><one/><second/><one/>"
	packets := []facts.XFAPacket{{Name: "a", End: 6}, {Name: "b", End: 15}, {Name: "c", End: 21}, {Name: "d", End: 27}, {Name: "e", End: 36}, {Name: "f", End: 42}}
	if err != nil || xfa.State != facts.Present || string(xfa.Data) != want || !slices.Equal(xfa.Packets, packets) {
		t.Errorf("%v %v %q: %q %v", err, xfa.State, xfa.Why, xfa.Data, xfa.Packets)
	}
}

func TestXFARepeatedStreamCountsAgainstTheLimit(t *testing.T) {
	for _, tt := range []struct {
		size, uses int
		why        string
	}{
		{1 << 19, 2, ""},
		{1<<19 + 1, 2, facts.WhyXFALimit},
		{1 << 14, 65, facts.WhyXFALimit},
	} {
		doc := xfaArray(t, strings.Repeat("(t) 3 0 R ", tt.uses), pdftest.Stream("/Filter /FlateDecode", deflate(strings.Repeat("x", tt.size), 0)))
		xfa, err := doc.XFA(t.Context())
		if err != nil || xfa.Why != tt.why || tt.why == "" && len(xfa.Data) != tt.size*tt.uses {
			t.Errorf("%d times %d bytes: %v %q, %d bytes", tt.uses, tt.size, err, xfa.Why, len(xfa.Data))
		}
	}
}

// A stop at any place is no property of the file, and the next question gets the full answer.
func TestStopWhileReadingXFA(t *testing.T) {
	var objects []string
	for i := range 3 {
		objects = append(objects, costly(fmt.Sprintf("<p%d/>", i)))
	}
	const array = "(a) 3 0 R (b) 4 0 R (c) 3 0 R (d) 5 0 R (e) 4 0 R"
	const want = "<p0/><p1/><p0/><p2/><p1/>"
	stops := 0
	for left := 0; ; left++ {
		doc := xfaArray(t, array, objects...)
		xfa, err := doc.XFA(&stopping{t.Context(), left})
		if err != nil {
			if !errors.Is(err, context.Canceled) || xfa.State != facts.Unknown || xfa.Data != nil || xfa.Packets != nil {
				t.Fatalf("stop %d: %v %+v", left, err, xfa)
			}
			stops++
			xfa, err = doc.XFA(t.Context())
		}
		if err != nil || string(xfa.Data) != want || len(xfa.Packets) != 5 {
			t.Fatalf("stop %d: %v %q %q", left, err, xfa.Why, xfa.Data)
		}
		if stops <= left {
			break
		}
	}
	if stops < 5 {
		t.Errorf("only %d places to stop", stops)
	}
}

// A prior permissive SyntaxStreamBytes read on the same document must not mask
// an incomplete XFA stream (wrong physical length or unfinished Flate).
func TestXFADoesNotReusePermissiveStreamRead(t *testing.T) {
	const xml = "<config/>"
	var unfin bytes.Buffer
	w := zlib.NewWriter(&unfin)
	_, _ = w.Write([]byte(xml))
	_ = w.Flush()

	for name, streamObj := range map[string]string{
		"shortened length": fmt.Sprintf("<< /Length %d >>\nstream\n%s&#32;\nendstream", len(xml), xml),
		"unfinished flate": fmt.Sprintf("<< /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream", unfin.Len(), unfin.Bytes()),
	} {
		t.Run(name, func(t *testing.T) {
			doc := xfaArray(t, "(a) 3 0 R (config) 4 0 R (b) 5 0 R",
				pdftest.Stream("", "<xdp>"), streamObj, pdftest.Stream("", "</xdp>"))
			perm, known, err := doc.PDF.SyntaxStreamBytes(t.Context(), pdf.Ref{Object: 4})
			if err != nil || !known || string(perm) != xml {
				t.Fatalf("permissive read = %q known=%v err=%v", perm, known, err)
			}
			xfa, err := doc.XFA(t.Context())
			if err != nil || xfa.State != facts.Unknown || xfa.Why != facts.WhyUnreadable {
				t.Fatalf("XFA after permissive read = %+v, %v", xfa, err)
			}
		})
	}
}
