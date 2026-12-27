package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"testing"
)

// flateStream returns one Flate-encoded stream of payload, plus its trailing
// Adler-32 bytes intact.
func flateStream(t *testing.T, payload string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// freshFlateDecode reads data the way a per-image reader read it: a new zlib
// reader, a bounded copy and a close. It is the reference the shared reader must
// reproduce, so a change to the shared path that alters an extent or a decoded
// count fails here.
func freshFlateDecode(data []byte, remaining int64) (n int, decoded int64, err error) {
	reader := bytes.NewReader(data)
	z, err := zlib.NewReader(reader)
	if err != nil {
		return 0, 0, err
	}
	count, err := io.Copy(io.Discard, io.LimitReader(z, remaining+1))
	closeErr := z.Close()
	if err == nil {
		err = closeErr
	}
	if count > remaining {
		err = fmt.Errorf("inline_decode_limit")
	}
	return len(data) - reader.Len(), count, err
}

func TestInlineFlateReproducesAFreshReaderForEveryStream(t *testing.T) {
	truncated := flateStream(t, "the quick brown fox jumps over the lazy dog")
	truncated = truncated[:len(truncated)-6]
	badChecksum := flateStream(t, "a stream whose trailer does not match")
	badChecksum[len(badChecksum)-1] ^= 0xff
	cases := map[string][]byte{
		"small":        flateStream(t, "EMC EI BT Tj"),
		"empty":        flateStream(t, ""),
		"repeated":     bytes.Repeat(flateStream(t, "0123456789"), 400),
		"truncated":    truncated,
		"bad-checksum": badChecksum,
		"not-flate":    []byte("not a flate stream at all"),
		"short":        []byte("x"),
	}
	limits := []int64{4, 11, 64, 4096, 1 << 20}
	var shared inlineFlate
	for name, data := range cases {
		for _, remaining := range limits {
			fresh, freshDecoded, freshErr := freshFlateDecode(data, remaining)
			got, gotDecoded, gotErr := shared.decode(data, remaining)
			if got != fresh || gotDecoded != freshDecoded || errorText(gotErr) != errorText(freshErr) {
				t.Fatalf("%s remaining=%d: shared (%d,%d,%v) fresh (%d,%d,%v)", name, remaining, got, gotDecoded, gotErr, fresh, freshDecoded, freshErr)
			}
		}
	}
	// The failed streams above must not stop a later stream from reading: one
	// reader serves a whole scan, and a refusal is the image's, not the scan's.
	payload := flateStream(t, "still readable after refusals")
	n, decoded, err := shared.decode(payload, 1<<10)
	fresh, freshDecoded, freshErr := freshFlateDecode(payload, 1<<10)
	if err != nil || errorText(err) != errorText(freshErr) || n != fresh || decoded != freshDecoded {
		t.Fatalf("read after a refusal: (%d,%d,%v), fresh (%d,%d,%v)", n, decoded, err, fresh, freshDecoded, freshErr)
	}
}

func TestInlineFlateUsesOneReaderForEveryImageOfAScan(t *testing.T) {
	var shared inlineFlate
	for i := 0; i < 3; i++ {
		data := flateStream(t, "image payload that is long enough to decode")
		if _, _, err := shared.decode(data, 1<<20); err != nil {
			t.Fatal(err)
		}
	}
	if shared.created != 1 {
		t.Fatalf("created %d Flate readers for 3 images, want 1", shared.created)
	}
	// A second scan keeps its own reader, so nothing a scan reads survives it.
	var other inlineFlate
	if _, _, err := other.decode(flateStream(t, "second scan"), 1<<20); err != nil {
		t.Fatal(err)
	}
	if other.created != 1 || shared.created != 1 {
		t.Fatalf("created %d and %d readers, want 1 each", shared.created, other.created)
	}
}

func TestInlineImageExtentChargesEveryImageOfOneScan(t *testing.T) {
	// Two images of the same scan share one decoded allowance, so the second
	// image is refused by the bytes the first one decoded. A shared reader must
	// not restart the allowance: it reads only the stream the caller handed it.
	first := flateStream(t, "first image")
	second := flateStream(t, "second image that is longer than the remaining allowance")
	var shared inlineFlate
	bounds := inlineExtentBounds{
		charge:     func(int) bool { return true },
		limit:      1 << 20,
		remaining:  20,
		components: func(SyntaxValue) int64 { return 1 },
		flate:      &shared,
	}
	dict := map[string]SyntaxValue{"Filter": {Kind: "name", Name: "FlateDecode"}}
	lexer := contentLexer{data: first, charge: func(int) bool { return true }}
	if _, _, err := inlineImageExtent(&lexer, dict, bounds); err != nil {
		t.Fatalf("first image: %v", err)
	}
	lexer = contentLexer{data: second, charge: func(int) bool { return true }}
	bounds.remaining = 4
	n, decoded, err := inlineImageExtent(&lexer, dict, bounds)
	wantN, wantDecoded, wantErr := freshFlateDecode(second, 4)
	if err == nil || errorText(err) != errorText(wantErr) || n != wantN || decoded != wantDecoded {
		t.Fatalf("second image: (%d,%d,%v), want the decode-limit refusal (%d,%d,%v)", n, decoded, err, wantN, wantDecoded, wantErr)
	}
	// Both extent reads went through the one reader the bounds carry.
	if shared.created != 1 {
		t.Fatalf("the extent read opened %d Flate readers for 2 images, want 1", shared.created)
	}
}

// errorText renders an error for comparison.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
