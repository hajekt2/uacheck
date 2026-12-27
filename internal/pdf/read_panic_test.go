package pdf

import (
	"os"
	"testing"
)

// testdata/xref-stream-panic.pdf is a 239-byte minimized hostile input found by
// the end-to-end fuzz target: an xref stream whose object-0 entry is typed compressed (2). The
// pinned pdfcpu fork refuses it as a free-list head, where the old fork
// dereferenced a nil generation and panicked.
func TestReadRefusesCompressedFreeHeadXRefStream(t *testing.T) {
	data, err := os.ReadFile("testdata/xref-stream-panic.pdf")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Read(t.Context(), data)
	if doc != nil || err == nil {
		t.Fatalf("hostile xref stream: doc=%v err=%v", doc, err)
	}
	const want = "xref table: EnsureValidFreeList: free list head obj#0 is compressed"
	if err.Error() != want {
		t.Fatalf("reader error = %q, want %q", err.Error(), want)
	}
}
