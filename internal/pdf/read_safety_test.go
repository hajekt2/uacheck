package pdf

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/pdftest"
)

// Syntax-only safety regressions for the bounded page-tree walk and encrypted
// input. These fixtures carry no roles, languages or accessibility expectations:
// every assertion is about refusal, bounds and the absence of a partial
// document.
func TestHostilePageTreeSafety(t *testing.T) {
	t.Run("oversized declared page count", func(t *testing.T) {
		objects := pdftest.FormObjects(false)
		objects[1] = strings.Replace(objects[1], "/Count 2", fmt.Sprintf("/Count %d", DefaultLimits().Pages+1), 1)
		if doc, err := Read(context.Background(), pdftest.Serialize(objects)); err == nil || doc != nil ||
			!strings.Contains(err.Error(), "page limit") {
			t.Fatalf("declared page count limit lost: doc=%v err=%v", doc, err)
		}
	})
	flat := func(pages, count int) []byte {
		objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
		kids := strings.Builder{}
		for i := range pages {
			fmt.Fprintf(&kids, "%d 0 R ", i+3)
			objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>")
		}
		objects[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", count, kids.String())
		return pdftest.Serialize(objects)
	}
	for _, pages := range []int{1001, DefaultLimits().Pages} {
		t.Run(fmt.Sprintf("%d pages are read", pages), func(t *testing.T) {
			doc, err := Read(context.Background(), flat(pages, pages))
			if err != nil || len(doc.Pages) != pages {
				t.Fatalf("ordinary page tree refused: doc=%v err=%v", doc != nil, err)
			}
		})
	}
	// A lying /Count must not buy a pass: the walk still stops at the ceiling.
	t.Run("oversized actual page tree despite lying count", func(t *testing.T) {
		if doc, err := Read(context.Background(), flat(DefaultLimits().Pages+1, 1)); err == nil || doc != nil ||
			!strings.Contains(err.Error(), "page limit") {
			t.Fatalf("actual page limit lost: doc=%v err=%v", doc, err)
		}
	})
	t.Run("page tree cycle", func(t *testing.T) {
		objects := pdftest.FormObjects(false)
		objects[1] = "<< /Type /Pages /Count 2 /Kids [2 0 R] >>"
		if doc, err := Read(context.Background(), pdftest.Serialize(objects)); err == nil || doc != nil ||
			!strings.Contains(err.Error(), "page tree cycle") {
			t.Fatalf("page tree cycle accepted: doc=%v err=%v", doc, err)
		}
	})
	t.Run("duplicate page reference", func(t *testing.T) {
		objects := pdftest.FormObjects(false)
		objects[1] = "<< /Type /Pages /Count 2 /Kids [3 0 R 3 0 R] >>"
		if doc, err := Read(context.Background(), pdftest.Serialize(objects)); err == nil || doc != nil ||
			!strings.Contains(err.Error(), "duplicate page reference") {
			t.Fatalf("duplicate page reference accepted: doc=%v err=%v", doc, err)
		}
	})
	t.Run("direct page tree child", func(t *testing.T) {
		objects := pdftest.FormObjects(false)
		objects[1] = "<< /Type /Pages /Count 1 /Kids [<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>] >>"
		if doc, err := Read(context.Background(), pdftest.Serialize(objects)); err == nil || doc != nil ||
			!strings.Contains(err.Error(), "page tree requires indirect references") {
			t.Fatalf("direct page tree child accepted: doc=%v err=%v", doc, err)
		}
	})
	// A real user password must refuse, without any permission or accessibility
	// warning being invented.
	t.Run("required user password", func(t *testing.T) {
		encrypted, err := pdftest.EncryptWithRC4Passwords(context.Background(), pdftest.Form(false),
			"required-user-password", "synthetic-owner-password")
		if err != nil {
			t.Fatal(err)
		}
		if doc, err := Read(context.Background(), encrypted); err == nil || doc != nil {
			t.Fatalf("password-protected document opened without a password: doc=%v err=%v", doc, err)
		}
	})
}

// FuzzRead is the fuzz target of the reader (SECURITY.md). The oracle is bounded parsing only:
// arbitrary bytes have no single correct syntax snapshot and no expectation here
// is an accessibility verdict.
func FuzzRead(f *testing.F) {
	// Syntax-only seeds; the full repeated Form fixtures stay in permanent tests.
	f.Add(pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	}))
	f.Add([]byte("%PDF-1.7\n"))
	// The minimized xref-stream crasher from the end-to-end fuzz target stays a seed, so a
	// returning parser panic fails this seed run inside make check.
	regression, err := os.ReadFile("testdata/xref-stream-panic.pdf")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(regression)
	f.Fuzz(func(t *testing.T, data []byte) {
		limits := Limits{Timeout: 100 * time.Millisecond, Bytes: 1 << 20, Pages: 100, Nodes: 10000, Depth: 32}
		doc, err := ReadWithLimits(context.Background(), data, limits)
		if err != nil {
			if doc != nil {
				t.Fatal("partial snapshot returned on error")
			}
			return
		}
		if len(doc.Pages) > limits.Pages {
			t.Fatal("page limit lost")
		}
		if _, err := json.Marshal(doc); err != nil {
			t.Fatal(err)
		}
	})
}
