package facts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func efOpen(t *testing.T, objects []string) *Document {
	t.Helper()
	doc, err := Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func efOpenDamaged(t *testing.T, objects []string) *Document {
	t.Helper()
	raw := pdftest.Serialize(objects)
	// Corrupt the xref keyword offset slightly by adding a prefix comment without
	// updating xref, forcing repair so undefined references cannot be proven null
	// under ISO 32000-1, 7.3.10.
	damaged := append([]byte("% comment\n"), raw...)
	doc, err := Open(t.Context(), damaged)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func efMinimalObjects(catalogExtra string, pageExtra string, extra ...string) []string {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R " + catalogExtra + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> " + pageExtra + " >>",
	}
	return append(objs, extra...)
}

func efStream(body string) string {
	return pdftest.Stream("/Type /EmbeddedFile", body)
}

func TestEmbeddedFilesDoesNotReadStructureTree(t *testing.T) {
	objs := efMinimalObjects(
		"/Names << /EmbeddedFiles << /Names [(doc) 4 0 R] >> >>",
		"",
		"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>",
		efStream("hello"),
	)
	doc := efOpen(t, objs)
	ef, err := doc.EmbeddedFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if doc.tree != nil {
		t.Fatal("EmbeddedFiles unexpectedly populated the structure tree")
	}
	if len(ef.Specs) != 1 || len(ef.Gaps) != 0 {
		t.Fatalf("got %d specs and %d gaps, want 1 spec and 0 gaps", len(ef.Specs), len(ef.Gaps))
	}
	if ef.Specs[0].Origin != EmbeddedFileOriginTree || !ef.Specs[0].F.NonEmpty || !ef.Specs[0].UF.NonEmpty {
		t.Fatalf("unexpected spec: %+v", ef.Specs[0])
	}
}

func TestEmbeddedFilesNameTreeStructure(t *testing.T) {
	t.Run("multi-level Kids and direct plus indirect specs", func(t *testing.T) {
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Kids [4 0 R 5 0 R] >> >>",
			"",
			"<< /Names [(a) 6 0 R] >>",
			"<< /Names [(b) << /Type /Filespec /F (b.txt) /UF (b.txt) /EF << /F 7 0 R >> >>] >>",
			"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 7 0 R >> >>",
			efStream("payload"),
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Gaps) != 0 || len(ef.Specs) != 2 {
			t.Fatalf("got %d specs, %d gaps: %+v", len(ef.Specs), len(ef.Gaps), ef.Gaps)
		}
		if ef.Specs[0].Object() != "6 0 R" || ef.Specs[1].Object() != "" {
			t.Fatalf("objects = %q, %q, want 6 0 R and direct empty", ef.Specs[0].Object(), ef.Specs[1].Object())
		}
	})

	t.Run("lost Kids, cyclic Kids, and aliased Kids", func(t *testing.T) {
		// Kid 0: lost (null / undefined 99 0 R) -> GapTreeKid
		// Kid 1: valid leaf 4 0 R
		// Kid 2: alias to 4 0 R (not re-counted)
		// Kid 3: self-cycle 5 0 R -> GapTreeCycle
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Kids [99 0 R 4 0 R 4 0 R 5 0 R] >> >>",
			"",
			"<< /Names [(a) 6 0 R] >>",
			"<< /Kids [5 0 R] >>",
			"<< /Type /Filespec /F (a.txt) /EF << /F 7 0 R >> >>",
			efStream("data"),
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 {
			t.Fatalf("got %d specs, want 1 deduplicated spec", len(ef.Specs))
		}
		if ef.Specs[0].UF.State != EmbeddedFileAbsent {
			t.Fatalf("expected missing UF on spec: %+v", ef.Specs[0])
		}
		var sawLostKid, sawCycle bool
		for _, g := range ef.Gaps {
			if g.Scope == GapTreeKid && g.State == EmbeddedFileNull {
				sawLostKid = true
			}
			if g.Scope == GapTreeCycle && g.Why == WhyEmbeddedFileTreeCycle {
				sawCycle = true
			}
		}
		if !sawLostKid || !sawCycle {
			t.Fatalf("expected lost kid and cycle gaps, got %+v", ef.Gaps)
		}
	})

	t.Run("odd Names array still inspects complete pairs", func(t *testing.T) {
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Names [(a) 4 0 R (dangling-key)] >> >>",
			"",
			"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>",
			efStream("data"),
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || ef.Specs[0].UF.State != EmbeddedFileAbsent {
			t.Fatalf("expected 1 spec with missing UF, got %+v", ef.Specs)
		}
		if len(ef.Gaps) != 1 || ef.Gaps[0].Why != WhyEmbeddedFileNamesMalformed {
			t.Fatalf("expected names-malformed gap, got %+v", ef.Gaps)
		}
	})

	t.Run("empty non-root Kid node produces gap", func(t *testing.T) {
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Kids [4 0 R] >> >>",
			"",
			"<< >>",
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Gaps) != 1 || ef.Gaps[0].Scope != GapTreeNode {
			t.Fatalf("got gaps %+v, want GapTreeNode", ef.Gaps)
		}
	})
}

func TestEmbeddedFilesFileAttachmentsAndSharing(t *testing.T) {
	t.Run("single-page FileAttachment locates on annotation with page", func(t *testing.T) {
		objs := efMinimalObjects(
			"",
			"/Annots [4 0 R]",
			"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
			"<< /Type /Filespec /F (a.txt) /EF << /F 6 0 R >> >>",
			efStream("data"),
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || len(ef.Gaps) != 0 {
			t.Fatalf("got %d specs, %d gaps", len(ef.Specs), len(ef.Gaps))
		}
		spec := ef.Specs[0]
		if spec.Origin != EmbeddedFileOriginFileAttachment || spec.Repeated || len(spec.Pages) != 1 || spec.Pages[0] != 1 {
			t.Fatalf("unexpected spec metadata: %+v", spec)
		}
		loc, _, err := spec.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if loc.On != rule.OnAnnotation || loc.Page != 1 || loc.Object != "5 0 R" {
			t.Fatalf("loc = %+v, want OnAnnotation page 1 object 5 0 R", loc)
		}
		if spec.AnnotObject() != "4 0 R" {
			t.Fatalf("AnnotObject = %q, want 4 0 R", spec.AnnotObject())
		}
	})

	t.Run("direct FS inside indirect FileAttachment locates on annotation ref", func(t *testing.T) {
		objs := efMinimalObjects(
			"",
			"/Annots [4 0 R]",
			"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS << /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >> >>",
			efStream("data"),
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || len(ef.Gaps) != 0 {
			t.Fatalf("got %d specs, %d gaps", len(ef.Specs), len(ef.Gaps))
		}
		loc, _, err := ef.Specs[0].Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if loc.On != rule.OnAnnotation || loc.Page != 1 || loc.Object != "4 0 R" {
			t.Fatalf("loc = %+v, want OnAnnotation page 1 object 4 0 R", loc)
		}
	})

	t.Run("shared indirect spec across EmbeddedFiles and FileAttachment locates on document", func(t *testing.T) {
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Names [(shared) 5 0 R] >> >>",
			"/Annots [4 0 R]",
			"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
			"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 6 0 R >> >>",
			efStream("data"),
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || len(ef.Gaps) != 0 {
			t.Fatalf("got %d specs, %d gaps", len(ef.Specs), len(ef.Gaps))
		}
		spec := ef.Specs[0]
		if !spec.InTree || !spec.InFileAttachment || !spec.Repeated {
			t.Fatalf("expected shared tree+attachment flags, got %+v", spec)
		}
		loc, _, err := spec.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if loc.On != rule.OnDocument || loc.Page != 0 || loc.Object != "5 0 R" {
			t.Fatalf("loc = %+v, want OnDocument without invented page", loc)
		}
	})

	t.Run("shared indirect spec across two pages locates on document without invented page", func(t *testing.T) {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [5 0 R] >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [6 0 R] >>",
			"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 7 0 R >>",
			"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 7 0 R >>",
			"<< /Type /Filespec /F (a.txt) /EF << /F 8 0 R >> >>",
			efStream("data"),
		}
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || len(ef.Gaps) != 0 {
			t.Fatalf("got %d specs, %d gaps", len(ef.Specs), len(ef.Gaps))
		}
		spec := ef.Specs[0]
		if !spec.Repeated || len(spec.Pages) != 2 || spec.Pages[0] != 1 || spec.Pages[1] != 2 {
			t.Fatalf("expected shared pages [1 2], got %+v", spec)
		}
		loc, _, err := spec.Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if loc.On != rule.OnDocument || loc.Page != 0 || loc.Object != "7 0 R" {
			t.Fatalf("loc = %+v, want OnDocument without invented page", loc)
		}
	})

	t.Run("FileAttachment external string FS and no-EF filespec are ignored", func(t *testing.T) {
		objs := efMinimalObjects(
			"",
			"/Annots [4 0 R 5 0 R]",
			"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS (external.txt) >>",
			"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS << /Type /Filespec /F (external.txt) >> >>",
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
			t.Fatalf("got %d specs, %d gaps, want 0/0", len(ef.Specs), len(ef.Gaps))
		}
	})
}

func TestEmbeddedFilesUnrelatedEFResourcesIgnored(t *testing.T) {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Extra << /EF 42 >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /EF << /F 5 0 R >> /Resources << /Font << /EF << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> /XObject << /EF 4 0 R >> /ExtGState << /EF << /Type /ExtGState /ca 0.5 >> >> /ColorSpace << /EF [/DeviceRGB] >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", ""),
		pdftest.Stream("", "not-a-filespec-page"),
	}
	ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
		t.Fatalf("unrelated EF resources should be ignored, got specs=%+v gaps=%+v", ef.Specs, ef.Gaps)
	}
}

func TestEmbeddedFilesFStringVsUFTextString(t *testing.T) {
	cases := []struct {
		name     string
		fEntry   string
		ufEntry  string
		fState   EmbeddedFileState
		fNonEmp  bool
		fWhy     string
		ufState  EmbeddedFileState
		ufNonEmp bool
		ufWhy    string
	}{
		{
			name:    "F multi-byte platform string passes without PDFDoc decoding",
			fEntry:  "/F <895C5C>",
			ufEntry: "/UF <FEFF0061>",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFilePresent, ufNonEmp: true,
		},
		{
			name:    "F raw FEFF is two bytes not empty BOM",
			fEntry:  "/F <FEFF>",
			ufEntry: "/UF <FEFF>",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFilePresent, ufNonEmp: false,
		},
		{
			name:    "UF EFBBBF is three PDFDocEncoding characters in PDF 1.7",
			fEntry:  "/F (a.txt)",
			ufEntry: "/UF <EFBBBF>",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFilePresent, ufNonEmp: true,
		},
		{
			name:    "UF EFBBBF with undefined byte 0x00 is undecodable",
			fEntry:  "/F (a.txt)",
			ufEntry: "/UF <EFBBBF00>",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFileUnknown, ufWhy: WhyBadText,
		},
		{
			name:    "F raw 0x00 byte is non-empty string while UF 0x00 is undecodable",
			fEntry:  "/F <00>",
			ufEntry: "/UF <00>",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFileUnknown, ufWhy: WhyBadText,
		},
		{
			name:    "UF truncated UTF-16BE is undecodable",
			fEntry:  "/F (a.txt)",
			ufEntry: "/UF <FEFF00>",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFileUnknown, ufWhy: WhyBadText,
		},
		{
			name:    "UF unpaired surrogate is undecodable",
			fEntry:  "/F (a.txt)",
			ufEntry: "/UF <FEFFD800>",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFileUnknown, ufWhy: WhyBadText,
		},
		{
			name:    "UF language escape only decodes empty",
			fEntry:  "/F (a.txt)",
			ufEntry: "/UF <FEFF001B656E001B>",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFilePresent, ufNonEmp: false,
		},
		{
			name:    "duplicate relevant keys and unrelated duplicate Desc",
			fEntry:  "/F (a) /F (b) /Desc (x) /Desc (y)",
			ufEntry: "/UF (a) /UF (b)",
			fState:  EmbeddedFileUnknown, fWhy: WhyDuplicateKey,
			ufState: EmbeddedFileUnknown, ufWhy: WhyDuplicateKey,
		},
		{
			name:    "unrelated duplicate Desc does not affect F or UF",
			fEntry:  "/F (a.txt) /Desc (x) /Desc (y)",
			ufEntry: "/UF (a.txt)",
			fState:  EmbeddedFilePresent, fNonEmp: true,
			ufState: EmbeddedFilePresent, ufNonEmp: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			objs := efMinimalObjects(
				"/Names << /EmbeddedFiles << /Names [(k) 4 0 R] >> >>",
				"",
				"<< /Type /Filespec "+tc.fEntry+" "+tc.ufEntry+" /EF << /F 5 0 R >> >>",
				efStream("x"),
			)
			ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(ef.Specs) != 1 || len(ef.Gaps) != 0 {
				t.Fatalf("got %d specs, %d gaps", len(ef.Specs), len(ef.Gaps))
			}
			s := ef.Specs[0]
			if s.F.State != tc.fState || s.F.NonEmpty != tc.fNonEmp || s.F.Why != tc.fWhy {
				t.Errorf("F = %+v, want state=%v nonEmpty=%v why=%q", s.F, tc.fState, tc.fNonEmp, tc.fWhy)
			}
			if s.UF.State != tc.ufState || s.UF.NonEmpty != tc.ufNonEmp || s.UF.Why != tc.ufWhy {
				t.Errorf("UF = %+v, want state=%v nonEmpty=%v why=%q", s.UF, tc.ufState, tc.ufNonEmp, tc.ufWhy)
			}
		})
	}
}

func TestEmbeddedFilesProvenUndefinedVsDamagedMissing(t *testing.T) {
	objs := efMinimalObjects(
		"/AF [4 0 R]",
		"",
		"<< /Type /Filespec /F 99 0 R /UF (a.txt) /EF << /F 5 0 R >> >>",
		efStream("x"),
	)
	t.Run("clean PDF treats undefined ref as null per ISO 32000-1 7.3.10", func(t *testing.T) {
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || ef.Specs[0].F.State != EmbeddedFileNull {
			t.Fatalf("got %+v, want F null", ef.Specs)
		}
	})
	t.Run("damaged PDF treats unresolved ref as object-missing", func(t *testing.T) {
		ef, err := efOpenDamaged(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || ef.Specs[0].F.State != EmbeddedFileUnknown || ef.Specs[0].F.Why != WhyMissing {
			t.Fatalf("got %+v, want F Unknown WhyMissing", ef.Specs)
		}
	})
}

func TestEmbeddedFilesWorkLimitsAndNoRawFilenames(t *testing.T) {
	t.Run("walk limit bounds graph expansion and keeps earlier specs", func(t *testing.T) {
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Names [(secret-report.pdf) 4 0 R] >> >> /Extra [6 0 R 7 0 R 8 0 R 9 0 R]",
			"",
			"<< /Type /Filespec /F (secret-report.pdf) /EF << /F 5 0 R >> >>",
			efStream("x"),
			"<< /A 1 >>", "<< /B 2 >>", "<< /C 3 >>", "<< /D 4 >>",
		)
		doc := efOpen(t, objs)
		ef, err := readEmbeddedFiles(t.Context(), doc, 6, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 {
			t.Fatalf("expected tree spec preserved before walk limit, got %d", len(ef.Specs))
		}
		var sawLimit bool
		for _, g := range ef.Gaps {
			if g.Scope == GapWalkLimit && g.Why == WhyEmbeddedFileWalkLimit {
				sawLimit = true
			}
		}
		if !sawLimit {
			t.Fatalf("expected walk-limit gap, got %+v", ef.Gaps)
		}
		loc, id, err := ef.Specs[0].Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(id.Content, "secret") || strings.Contains(loc.Object, "secret") {
			t.Fatalf("private filename leaked into identity/location: %+v %+v", loc, id)
		}
	})

	t.Run("UF byte budget caps cumulative decoding", func(t *testing.T) {
		longName := strings.Repeat("a", 32)
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Names [(first) 4 0 R (second) 5 0 R] >> >>",
			"",
			"<< /Type /Filespec /F (a) /UF ("+longName+") /EF << /F 6 0 R >> >>",
			"<< /Type /Filespec /F (b) /UF ("+longName+") /EF << /F 6 0 R >> >>",
			efStream("x"),
		)
		doc := efOpen(t, objs)
		ef, err := readEmbeddedFiles(t.Context(), doc, maxEmbeddedFileWalkNodes, 40, maxEmbeddedFileHashBytes)
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 2 {
			t.Fatalf("got %d specs, want 2", len(ef.Specs))
		}
		if ef.Specs[0].UF.State != EmbeddedFilePresent || !ef.Specs[0].UF.NonEmpty {
			t.Fatalf("first UF should decode within budget: %+v", ef.Specs[0].UF)
		}
		if ef.Specs[1].UF.State != EmbeddedFileUnknown || ef.Specs[1].UF.Why != WhyEmbeddedFileNameLimit {
			t.Fatalf("second UF should hit byte limit: %+v", ef.Specs[1].UF)
		}
	})

	t.Run("reference chain exceeding 32 hops is unreadable", func(t *testing.T) {
		objs := efMinimalObjects("/AF [4 0 R]", "", "<< /Type /Filespec /F 5 0 R /UF (a) /EF << /F 40 0 R >> >>")
		for n := 5; n < 39; n++ {
			objs = append(objs, fmt.Sprintf("%d 0 R", n+1))
		}
		objs = append(objs, "(reached)", efStream("x"))
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || ef.Specs[0].F.State != EmbeddedFileUnknown || ef.Specs[0].F.Why != WhyUnreadable {
			t.Fatalf("expected 34-hop F ref to be unreadable, got %+v", ef.Specs)
		}
	})
}

func TestEmbeddedFilesCancellationRetryAndStorageIsolation(t *testing.T) {
	objs := efMinimalObjects(
		"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
		"",
		"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>",
		efStream("payload"),
	)
	doc := efOpen(t, objs)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := doc.EmbeddedFiles(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call err = %v, want context.Canceled", err)
	}

	first, err := doc.EmbeddedFiles(t.Context())
	if err != nil {
		t.Fatalf("retry after cancel failed: %v", err)
	}
	if len(first.Specs) != 1 || !first.Specs[0].F.NonEmpty || !first.Specs[0].UF.NonEmpty {
		t.Fatalf("unexpected retry result: %+v", first)
	}

	// Mutating the first returned result must not leak into a second call.
	first.Specs[0].F.NonEmpty = false
	first.Specs = nil

	second, err := doc.EmbeddedFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Specs) != 1 || !second.Specs[0].F.NonEmpty || !second.Specs[0].UF.NonEmpty {
		t.Fatalf("second call saw mutated state from first call: %+v", second)
	}
}

func TestEmbeddedFilesDoesNotDecodeStreamPayloads(t *testing.T) {
	// An embedded file stream with an unsupported/broken filter and corrupt
	// payload must still be recognized as a stream without decoding its bytes.
	brokenStream := pdftest.Stream("/Type /EmbeddedFile /Filter /FlateDecode", string(bytes.Repeat([]byte{0xff}, 64)))
	objs := efMinimalObjects(
		"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>",
		"",
		"<< /Type /Filespec /F (a.bin) /UF (a.bin) /EF << /F 5 0 R >> >>",
		brokenStream,
	)
	ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(ef.Specs) != 1 || len(ef.Gaps) != 0 || !ef.Specs[0].F.NonEmpty || !ef.Specs[0].UF.NonEmpty {
		t.Fatalf("stream payload should not be decoded; got specs=%+v gaps=%+v", ef.Specs, ef.Gaps)
	}
}

func TestEmbeddedFilesNilCatalog(t *testing.T) {
	doc := &Document{PDF: &pdf.Document{}}
	ef, err := doc.EmbeddedFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(ef.Gaps) != 1 || ef.Gaps[0].Scope != GapCatalog || ef.Gaps[0].Why != WhyMissing {
		t.Fatalf("got %+v, want GapCatalog WhyMissing", ef.Gaps)
	}
}

func TestEmbeddedFilesResourceMapsAndTypedStreams(t *testing.T) {
	formXObj := pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", "")
	untypedStream := pdftest.Stream("", "raw")

	t.Run("reproduced property list EF vs XY with Form XObject", func(t *testing.T) {
		for _, resName := range []string{"EF", "XY"} {
			t.Run(resName, func(t *testing.T) {
				objs := []string{
					"<< /Type /Catalog /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties << /" + resName + " << /F 4 0 R >> >> >> >>",
					formXObj,
				}
				ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
					t.Fatalf("%s: expected 0 specs and 0 gaps, got specs=%+v gaps=%+v", resName, ef.Specs, ef.Gaps)
				}
			})
		}
	})

	t.Run("direct and indirect property maps with untyped stream are ignored", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			objs []string
		}{
			{
				name: "direct Properties map",
				objs: []string{
					"<< /Type /Catalog /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties << /EF << /F 4 0 R >> >> >> >>",
					untypedStream,
				},
			},
			{
				name: "indirect Properties map",
				objs: []string{
					"<< /Type /Catalog /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 5 0 R >> >>",
					untypedStream,
					"<< /EF << /F 4 0 R >> >>",
				},
			},
			{
				name: "indirect Resources and indirect Properties map",
				objs: []string{
					"<< /Type /Catalog /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources 5 0 R >>",
					untypedStream,
					"<< /Properties 6 0 R >>",
					"<< /EF << /F 4 0 R >> >>",
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ef, err := efOpen(t, tc.objs).EmbeddedFiles(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
					t.Fatalf("got specs=%+v gaps=%+v, want none", ef.Specs, ef.Gaps)
				}
			})
		}
	})

	t.Run("nested actual filespecs inside Resources are still found", func(t *testing.T) {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties << /EF << /F 4 0 R /AF [5 0 R] >> >> /XObject << /Fm0 6 0 R >> >> >>",
			formXObj,
			"<< /Type /Filespec /F (prop.txt) /EF << /F 8 0 R >> >>",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /AF [7 0 R]", ""),
			"<< /Type /Filespec /F (xobj.txt) /UF (xobj.txt) /EF << /F 8 0 R >> >>",
			efStream("payload"),
		}
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Gaps) != 0 || len(ef.Specs) != 2 {
			t.Fatalf("got %d specs, %d gaps, want 2 specs and 0 gaps: specs=%+v gaps=%+v", len(ef.Specs), len(ef.Gaps), ef.Specs, ef.Gaps)
		}
		if ef.Specs[0].UF.State != EmbeddedFileAbsent || !ef.Specs[1].UF.NonEmpty {
			t.Fatalf("unexpected specs: [0]=%+v [1]=%+v", ef.Specs[0], ef.Specs[1])
		}
	})

	t.Run("non-resource untyped dictionary with XObject stream is ignored", func(t *testing.T) {
		objs := efMinimalObjects("/Custom << /EF << /F 4 0 R >> >>", "", formXObj)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
			t.Fatalf("expected non-EmbeddedFile stream to be ignored, got specs=%+v gaps=%+v", ef.Specs, ef.Gaps)
		}
	})

	t.Run("ambiguous untyped dictionary with untyped stream yields named undecided", func(t *testing.T) {
		objs := efMinimalObjects("/Custom << /EF << /F 4 0 R >> >>", "", untypedStream)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || !ef.Specs[0].EFUnknown || ef.Specs[0].EFWhy != WhyEmbeddedFileUntypedAmbiguous {
			t.Fatalf("got specs=%+v, want 1 spec with %s", ef.Specs, WhyEmbeddedFileUntypedAmbiguous)
		}
	})

	t.Run("untyped dictionary with explicit EmbeddedFile stream is checked", func(t *testing.T) {
		objs := efMinimalObjects("/Custom << /EF << /F 4 0 R >> >>", "", efStream("payload"))
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || ef.Specs[0].EFUnknown || ef.Specs[0].F.State != EmbeddedFileAbsent || ef.Specs[0].UF.State != EmbeddedFileAbsent {
			t.Fatalf("got specs=%+v, want 1 checked spec missing F and UF", ef.Specs)
		}
	})

	t.Run("typed Filespec pointing EF to XObject stream yields ef-stream-wrong-type", func(t *testing.T) {
		objs := efMinimalObjects("/AF [4 0 R]", "", "<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>", formXObj)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || !ef.Specs[0].EFUnknown || ef.Specs[0].EFWhy != WhyEmbeddedFileStreamWrongType {
			t.Fatalf("got specs=%+v, want %s", ef.Specs, WhyEmbeddedFileStreamWrongType)
		}
	})
}

func TestEmbeddedFilesIdentityHashBudgetAndQueueBounds(t *testing.T) {
	t.Run("hash budget exhaustion falls back conservatively without blocking F or UF", func(t *testing.T) {
		longName := strings.Repeat("n", 32)
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Names [("+longName+") 4 0 R ("+longName+"2) 5 0 R] >> >>",
			"",
			"<< /Type /Filespec /F ("+longName+") /UF ("+longName+") /EF << /F 6 0 R >> >>",
			"<< /Type /Filespec /F ("+longName+") /EF << /F 6 0 R >> >>",
			efStream("x"),
		)
		doc := efOpen(t, objs)
		// Tiny hash budget (8 bytes), ample UF decoding budget (4 KiB): F and UF
		// must still be decided accurately while identities mark MayMove=true.
		ef, err := readEmbeddedFiles(t.Context(), doc, maxEmbeddedFileWalkNodes, 4096, 8)
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Gaps) != 0 || len(ef.Specs) != 2 {
			t.Fatalf("got %d specs, %d gaps", len(ef.Specs), len(ef.Gaps))
		}
		if !ef.Specs[0].F.NonEmpty || !ef.Specs[0].UF.NonEmpty {
			t.Fatalf("spec 0 should pass F and UF despite tiny hash budget: %+v", ef.Specs[0])
		}
		if !ef.Specs[1].F.NonEmpty || ef.Specs[1].UF.State != EmbeddedFileAbsent {
			t.Fatalf("spec 1 should still decide F non-empty and UF absent: %+v", ef.Specs[1])
		}
		_, id0, err := ef.Specs[0].Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, id1, err := ef.Specs[1].Locate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !id0.MayMove || !id1.MayMove || id0.N == id1.N {
			t.Fatalf("expected conservative unstable fallback IDs with distinct N: id0=%+v id1=%+v", id0, id1)
		}
	})

	t.Run("shared indirect F string reuses per-call hash cache", func(t *testing.T) {
		sharedStr := "(" + strings.Repeat("s", 20) + ")"
		objs := efMinimalObjects(
			"/AF [4 0 R 5 0 R 6 0 R]",
			"",
			"<< /Type /Filespec /F 7 0 R /EF << /F 8 0 R >> >>",
			"<< /Type /Filespec /F 7 0 R /EF << /F 8 0 R >> >>",
			"<< /Type /Filespec /F 7 0 R /EF << /F 8 0 R >> >>",
			sharedStr,
			efStream("x"),
		)
		doc := efOpen(t, objs)
		// Budget 25 fits the 20-byte shared string ONCE; reuse by final ref lets
		// all 3 specs share the hash without exhausting the budget.
		ef, err := readEmbeddedFiles(t.Context(), doc, maxEmbeddedFileWalkNodes, 4096, 25)
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 3 {
			t.Fatalf("got %d specs, want 3", len(ef.Specs))
		}
		for i, s := range ef.Specs {
			if s.F.digest == "" {
				t.Fatalf("spec %d missed cached F digest", i)
			}
		}
		if ef.Specs[0].F.digest != ef.Specs[1].F.digest || ef.Specs[1].F.digest != ef.Specs[2].F.digest {
			t.Fatalf("shared F string produced differing digests")
		}
	})

	t.Run("wide array caps pending queue before appending and preserves earlier failure", func(t *testing.T) {
		var wide strings.Builder
		wide.WriteString("[")
		for i := range 200 {
			if i > 0 {
				wide.WriteByte(' ')
			}
			wide.WriteString("<< /K 1 >>")
		}
		wide.WriteString("]")
		objs := efMinimalObjects(
			"/Names << /EmbeddedFiles << /Names [(bad) 4 0 R] >> >> /Wide "+wide.String(),
			"",
			"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>",
			efStream("x"),
		)
		doc := efOpen(t, objs)
		ef, err := readEmbeddedFiles(t.Context(), doc, 8, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || ef.Specs[0].UF.State != EmbeddedFileAbsent {
			t.Fatalf("expected earlier missing-UF failure preserved, got %+v", ef.Specs)
		}
		var sawLimit bool
		for _, g := range ef.Gaps {
			if g.Scope == GapWalkLimit && g.Why == WhyEmbeddedFileWalkLimit {
				sawLimit = true
			}
		}
		if !sawLimit {
			t.Fatalf("expected walk-limit gap, got %+v", ef.Gaps)
		}
	})

	t.Run("small-limit cancellation and retry leaves document clean", func(t *testing.T) {
		objs := efMinimalObjects(
			"/AF [4 0 R]",
			"",
			"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R >> >>",
			efStream("x"),
		)
		doc := efOpen(t, objs)
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := readEmbeddedFiles(cancelled, doc, 10, 10, 10); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled err = %v, want context.Canceled", err)
		}
		ef, err := readEmbeddedFiles(t.Context(), doc, 20, 100, 2)
		if err != nil {
			t.Fatalf("retry failed: %v", err)
		}
		if len(ef.Specs) != 1 || !ef.Specs[0].F.NonEmpty || !ef.Specs[0].UF.NonEmpty {
			t.Fatalf("unexpected retry specs: %+v", ef.Specs)
		}
	})

	t.Run("phase 3 failing candidate discovered before walk limit is preserved", func(t *testing.T) {
		var wide strings.Builder
		wide.WriteString("[")
		for i := range 50 {
			if i > 0 {
				wide.WriteByte(' ')
			}
			wide.WriteString("<< /K 1 >>")
		}
		wide.WriteString("]")
		objs := efMinimalObjects(
			"/AF [4 0 R] /Wide "+wide.String(),
			"",
			"<< /Type /Filespec /F (a.txt) /EF << /F 5 0 R >> >>",
			efStream("x"),
		)
		ef, err := readEmbeddedFiles(t.Context(), efOpen(t, objs), 8, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || ef.Specs[0].UF.State != EmbeddedFileAbsent {
			t.Fatalf("expected phase 3 failing spec preserved before walk limit, got %+v", ef.Specs)
		}
		var sawLimit bool
		for _, g := range ef.Gaps {
			if g.Scope == GapWalkLimit {
				sawLimit = true
			}
		}
		if !sawLimit {
			t.Fatalf("expected walk-limit gap, got %+v", ef.Gaps)
		}
	})
}

func TestEmbeddedFilesOrderIndependentRoleCombination(t *testing.T) {
	untyped1Byte := pdftest.Stream("", "x")
	efPayload := efStream("payload")

	t.Run("page key order swap with shared resource map produces N/A in both orders", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			pageExtra string
		}{
			{"Resources before Other", "/Resources << /Properties 4 0 R >> /Other << /Child 4 0 R >>"},
			{"Other before Resources", "/Other << /Child 4 0 R >> /Resources << /Properties 4 0 R >>"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				objs := []string{
					"<< /Type /Catalog /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] " + tc.pageExtra + " >>",
					"<< /EF << /F 5 0 R >> >>",
					untyped1Byte,
				}
				ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
					t.Fatalf("got specs=%+v gaps=%+v, want none", ef.Specs, ef.Gaps)
				}
			})
		}
	})

	t.Run("shorter catalog alias path to page resource map produces N/A", func(t *testing.T) {
		objs := []string{
			"<< /Type /Catalog /Custom 4 0 R /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 4 0 R >> >>",
			"<< /EF << /F 5 0 R >> >>",
			untyped1Byte,
		}
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
			t.Fatalf("got specs=%+v gaps=%+v, want none", ef.Specs, ef.Gaps)
		}
	})

	t.Run("catalog AF and Custom key order swap produces single failing spec in both orders", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			catBody string
		}{
			{"AF before Custom", "/AF [4 0 R] /Custom [4 0 R]"},
			{"Custom before AF", "/Custom [4 0 R] /AF [4 0 R]"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				objs := efMinimalObjects(tc.catBody, "", "<< /EF << /F 5 0 R >> >>", untyped1Byte)
				ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(ef.Gaps) != 0 || len(ef.Specs) != 1 {
					t.Fatalf("got %d specs, %d gaps, want 1 spec and 0 gaps", len(ef.Specs), len(ef.Gaps))
				}
				s := ef.Specs[0]
				if s.EFUnknown || s.F.State != EmbeddedFileAbsent || s.UF.State != EmbeddedFileAbsent || !s.Repeated {
					t.Fatalf("unexpected spec: %+v", s)
				}
			})
		}
	})

	t.Run("aliased enclosing Resources propagates resource-map role to direct and indirect descendants", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			objs []string
		}{
			{
				name: "aliased Resources with indirect Properties map",
				objs: []string{
					"<< /Type /Catalog /Custom 6 0 R /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources 6 0 R >>",
					"<< /EF << /F 5 0 R >> >>",
					untyped1Byte,
					"<< /Properties 4 0 R >>",
				},
			},
			{
				name: "aliased Resources with direct Properties map",
				objs: []string{
					"<< /Type /Catalog /Custom 5 0 R /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources 5 0 R >>",
					untyped1Byte,
					"<< /Properties << /EF << /F 4 0 R >> >> >>",
				},
			},
			{
				name: "aliased Resources preserves nested actual filespec without double counting",
				objs: []string{
					"<< /Type /Catalog /Custom 6 0 R /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources 6 0 R >>",
					"<< /EF << /F 5 0 R /AF [7 0 R] >> >>",
					untyped1Byte,
					"<< /Properties 4 0 R >>",
					"<< /Type /Filespec /F (nested.txt) /EF << /F 8 0 R >> >>",
					efPayload,
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ef, err := efOpen(t, tc.objs).EmbeddedFiles(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(tc.name, "nested actual filespec") {
					if len(ef.Gaps) != 0 || len(ef.Specs) != 1 || ef.Specs[0].UF.State != EmbeddedFileAbsent {
						t.Fatalf("got specs=%+v gaps=%+v, want 1 nested spec missing UF", ef.Specs, ef.Gaps)
					}
					return
				}
				if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
					t.Fatalf("got specs=%+v gaps=%+v, want none", ef.Specs, ef.Gaps)
				}
			})
		}
	})

	t.Run("aliased enclosing AF array propagates AF role to direct and indirect descendants", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			objs []string
		}{
			{
				name: "Custom before AF with indirect entry",
				objs: efMinimalObjects("/Custom 6 0 R /AF 6 0 R", "", "<< /EF << /F 5 0 R >> >>", untyped1Byte, "[4 0 R]"),
			},
			{
				name: "AF before Custom with indirect entry",
				objs: efMinimalObjects("/AF 6 0 R /Custom 6 0 R", "", "<< /EF << /F 5 0 R >> >>", untyped1Byte, "[4 0 R]"),
			},
			{
				name: "Custom before AF with direct entry inside indirect array",
				objs: efMinimalObjects("/Custom 5 0 R /AF 5 0 R", "", untyped1Byte, "[<< /EF << /F 4 0 R >> >>]"),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ef, err := efOpen(t, tc.objs).EmbeddedFiles(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(ef.Gaps) != 0 || len(ef.Specs) != 1 || ef.Specs[0].EFUnknown || ef.Specs[0].F.State != EmbeddedFileAbsent || ef.Specs[0].UF.State != EmbeddedFileAbsent {
					t.Fatalf("got specs=%+v gaps=%+v, want 1 checked spec missing F and UF", ef.Specs, ef.Gaps)
				}
			})
		}
	})

	t.Run("contradictory AF and resource-map roles yield ef-context-conflict in both orders", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			catBody string
		}{
			{"AF before Pages", "/AF [4 0 R] /Pages 2 0 R"},
			{"Pages before AF", "/Pages 2 0 R /AF [4 0 R]"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				objs := []string{
					"<< /Type /Catalog " + tc.catBody + " >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 4 0 R >> >>",
					"<< /EF << /F 5 0 R >> >>",
					untyped1Byte,
				}
				ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(ef.Gaps) != 0 || len(ef.Specs) != 1 || !ef.Specs[0].EFUnknown || ef.Specs[0].EFWhy != WhyEmbeddedFileContextConflict {
					t.Fatalf("got specs=%+v gaps=%+v, want %s", ef.Specs, ef.Gaps, WhyEmbeddedFileContextConflict)
				}
			})
		}
	})

	t.Run("truncated walk does not promote untyped AF/resource-map conflict to failure", func(t *testing.T) {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R /AF [4 0 R] >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 4 0 R >> >>",
			"<< /EF << /F 5 0 R >> >>",
			untyped1Byte,
		}
		doc := efOpen(t, objs)

		// Complete walk sees both /AF and /Resources /Properties -> ef-context-conflict.
		full, err := readEmbeddedFiles(t.Context(), doc, maxEmbeddedFileWalkNodes, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
		if err != nil {
			t.Fatal(err)
		}
		if len(full.Gaps) != 0 || len(full.Specs) != 1 || !full.Specs[0].EFUnknown || full.Specs[0].EFWhy != WhyEmbeddedFileContextConflict {
			t.Fatalf("complete walk got specs=%+v gaps=%+v, want %s", full.Specs, full.Gaps, WhyEmbeddedFileContextConflict)
		}

		// Reduced walk limit (8 nodes) truncates before page /Resources: must not
		// produce an unproven fail/pass spec; reports GapWalkLimit only.
		trunc, err := readEmbeddedFiles(t.Context(), doc, 8, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
		if err != nil {
			t.Fatal(err)
		}
		if len(trunc.Specs) != 0 {
			t.Fatalf("truncated walk should not emit unproven untyped Phase 3 spec, got %+v", trunc.Specs)
		}
		var sawLimit bool
		for _, g := range trunc.Gaps {
			if g.Scope == GapWalkLimit && g.Why == WhyEmbeddedFileWalkLimit {
				sawLimit = true
			}
		}
		if !sawLimit {
			t.Fatalf("truncated walk missing GapWalkLimit, got %+v", trunc.Gaps)
		}
	})

	t.Run("truncated walk preserves typed Filespec, name tree, and FileAttachment failures", func(t *testing.T) {
		var wide strings.Builder
		wide.WriteString("[")
		for i := range 40 {
			if i > 0 {
				wide.WriteByte(' ')
			}
			wide.WriteString("<< /K 1 >>")
		}
		wide.WriteString("]")

		t.Run("typed Filespec in AF under limit 8", func(t *testing.T) {
			objs := []string{
				"<< /Type /Catalog /AF [4 0 R] /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 4 0 R >> /Wide " + wide.String() + " >>",
				"<< /Type /Filespec /EF << /F 5 0 R >> >>",
				untyped1Byte,
			}
			ef, err := readEmbeddedFiles(t.Context(), efOpen(t, objs), 8, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
			if err != nil {
				t.Fatal(err)
			}
			if len(ef.Specs) != 1 || ef.Specs[0].EFUnknown || ef.Specs[0].F.State != EmbeddedFileAbsent || ef.Specs[0].UF.State != EmbeddedFileAbsent {
				t.Fatalf("typed Filespec failure lost under walk limit: %+v", ef.Specs)
			}
		})

		t.Run("untyped spec in EmbeddedFiles tree preserved under walk limit", func(t *testing.T) {
			objs := efMinimalObjects(
				"/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >> /Wide "+wide.String(),
				"",
				"<< /F (a.txt) /EF << /F 5 0 R >> >>",
				untyped1Byte,
			)
			ef, err := readEmbeddedFiles(t.Context(), efOpen(t, objs), 8, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
			if err != nil {
				t.Fatal(err)
			}
			if len(ef.Specs) != 1 || ef.Specs[0].EFUnknown || ef.Specs[0].UF.State != EmbeddedFileAbsent {
				t.Fatalf("EmbeddedFiles tree failure lost under walk limit: %+v", ef.Specs)
			}
		})

		t.Run("untyped spec in FileAttachment FS preserved under walk limit", func(t *testing.T) {
			objs := efMinimalObjects(
				"/Wide "+wide.String(),
				"/Annots [4 0 R]",
				"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 5 0 R >>",
				"<< /F (a.txt) /EF << /F 6 0 R >> >>",
				untyped1Byte,
			)
			ef, err := readEmbeddedFiles(t.Context(), efOpen(t, objs), 8, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
			if err != nil {
				t.Fatal(err)
			}
			if len(ef.Specs) != 1 || ef.Specs[0].EFUnknown || ef.Specs[0].UF.State != EmbeddedFileAbsent {
				t.Fatalf("FileAttachment failure lost under walk limit: %+v", ef.Specs)
			}
		})
	})

	t.Run("cyclic Resources and cyclic AF arrays terminate without double counting", func(t *testing.T) {
		objs := []string{
			"<< /Type /Catalog /Custom 6 0 R /AF 7 0 R /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources 6 0 R >>",
			"<< /EF << /F 5 0 R >> >>",
			untyped1Byte,
			"<< /Properties 6 0 R /Resources 6 0 R >>",
			"[7 0 R 4 0 R]",
		}
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Gaps) != 0 || len(ef.Specs) != 1 || ef.Specs[0].EFUnknown || ef.Specs[0].F.State != EmbeddedFileAbsent {
			t.Fatalf("got specs=%+v gaps=%+v, want 1 checked spec from cyclic AF", ef.Specs, ef.Gaps)
		}
	})

	t.Run("tree EF stream nested AF alias with Resources Properties yields ef-context-conflict and respects truncation", func(t *testing.T) {
		objs := []string{
			"<< /Type /Catalog /Names << /EmbeddedFiles << /Names [(outer) 4 0 R] >> >> /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Properties 6 0 R >> >>",
			"<< /Type /Filespec /F (outer.txt) /UF (outer.txt) /EF << /F 5 0 R >> >>",
			pdftest.Stream("/Type /EmbeddedFile /Filter /FlateDecode /AF [6 0 R]", "corrupt-not-zlib"),
			"<< /EF << /F 7 0 R >> >>",
			untyped1Byte,
		}
		doc := efOpen(t, objs)

		full, err := readEmbeddedFiles(t.Context(), doc, maxEmbeddedFileWalkNodes, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
		if err != nil {
			t.Fatal(err)
		}
		if len(full.Gaps) != 0 || len(full.Specs) != 2 {
			t.Fatalf("full walk got specs=%+v gaps=%+v, want 2 specs (outer pass + inner context conflict)", full.Specs, full.Gaps)
		}
		if !full.Specs[1].EFUnknown || full.Specs[1].EFWhy != WhyEmbeddedFileContextConflict {
			t.Fatalf("inner spec = %+v, want %s", full.Specs[1], WhyEmbeddedFileContextConflict)
		}

		// Under reduced walk limit, outer tree spec is preserved, inner untyped
		// Phase 3 candidate is withheld, and GapWalkLimit is reported.
		trunc, err := readEmbeddedFiles(t.Context(), doc, 6, maxEmbeddedFileNameBytes, maxEmbeddedFileHashBytes)
		if err != nil {
			t.Fatal(err)
		}
		if len(trunc.Specs) != 1 || trunc.Specs[0].Origin != EmbeddedFileOriginTree {
			t.Fatalf("truncated walk specs = %+v, want only outer tree spec", trunc.Specs)
		}
		var sawLimit bool
		for _, g := range trunc.Gaps {
			if g.Scope == GapWalkLimit && g.Why == WhyEmbeddedFileWalkLimit {
				sawLimit = true
			}
		}
		if !sawLimit {
			t.Fatalf("truncated walk missing GapWalkLimit, got %+v", trunc.Gaps)
		}
	})

	t.Run("distinct bad refs in same EF dict suppress only the reported ref", func(t *testing.T) {
		objs := efMinimalObjects(
			"/AF [4 0 R]",
			"",
			"<< /Type /Filespec /F (a.txt) /UF (a.txt) /EF << /F 5 0 R /UF 6 0 R >> >>",
			"5 0 R",
			"6 0 R",
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 1 || !ef.Specs[0].EFUnknown || ef.Specs[0].EFWhy != WhyUnreadable {
			t.Fatalf("specs = %+v, want 1 EFUnknown unreadable spec for 5 0 R", ef.Specs)
		}
		if len(ef.Gaps) != 1 || ef.Gaps[0].Scope != GapGraph || ef.Gaps[0].Why != WhyUnreadable || ef.Gaps[0].ref == nil || ef.Gaps[0].ref.Object != 6 {
			t.Fatalf("gaps = %+v, want GapGraph unreadable for unreported ref 6 0 R", ef.Gaps)
		}
	})

	t.Run("FileAttachment wrong-type FS array still traverses nested Filespec", func(t *testing.T) {
		objs := efMinimalObjects(
			"",
			"/Annots [4 0 R]",
			"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS [5 0 R] >>",
			"<< /Type /Filespec /F (nested.txt) /EF << /F 6 0 R >> >>",
			pdftest.Stream("/Type /EmbeddedFile", "x"),
		)
		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Gaps) != 1 || ef.Gaps[0].Scope != GapFileAttachmentFS || ef.Gaps[0].Why != WhyWrongType {
			t.Fatalf("gaps = %+v, want GapFileAttachmentFS wrong-type", ef.Gaps)
		}
		if len(ef.Specs) != 1 || ef.Specs[0].EFUnknown || ef.Specs[0].UF.State != EmbeddedFileAbsent {
			t.Fatalf("specs = %+v, want nested Filespec missing UF", ef.Specs)
		}
	})

	t.Run("shared non-EF FileAttachment FS dict expands once without quadratic blowup or false walk limit", func(t *testing.T) {
		// 3,000 annotations sharing one 100-empty-array FS dict without EF:
		// must expand the shared dict once (not 300,000 extraRoots -> false walk-limit).
		var fsBody strings.Builder
		fsBody.WriteString("<< /Type /Filespec /F (ext.txt)")
		for i := range 100 {
			fmt.Fprintf(&fsBody, " /K%d []", i)
		}
		fsBody.WriteString(" >>")

		const numAnnots = 3000
		objs := make([]string, 0, 4+numAnnots)
		var annotsArr strings.Builder
		annotsArr.WriteString("[")
		for i := range numAnnots {
			if i > 0 {
				annotsArr.WriteByte(' ')
			}
			fmt.Fprintf(&annotsArr, "%d 0 R", 5+i)
		}
		annotsArr.WriteString("]")
		objs = append(objs,
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Annots "+annotsArr.String()+" >>",
			fsBody.String(),
		)
		for range numAnnots {
			objs = append(objs, "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 4 0 R >>")
		}

		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
			t.Fatalf("got specs=%d gaps=%+v, want 0 specs and 0 gaps (no false walk-limit)", len(ef.Specs), ef.Gaps)
		}
	})

	t.Run("shared 40k-key non-EF FileAttachment FS dict stays linear across many annotations", func(t *testing.T) {
		var fsBody strings.Builder
		fsBody.WriteString("<< /Type /Filespec /F (ext.txt)")
		for i := range 40_000 {
			fmt.Fprintf(&fsBody, " /K%d %d", i, i)
		}
		fsBody.WriteString(" >>")

		const numAnnots = 2000
		objs := make([]string, 0, 4+numAnnots)
		var annotsArr strings.Builder
		annotsArr.WriteString("[")
		for i := range numAnnots {
			if i > 0 {
				annotsArr.WriteByte(' ')
			}
			fmt.Fprintf(&annotsArr, "%d 0 R", 5+i)
		}
		annotsArr.WriteString("]")
		objs = append(objs,
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Annots "+annotsArr.String()+" >>",
			fsBody.String(),
		)
		for range numAnnots {
			objs = append(objs, "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 10 10] /FS 4 0 R >>")
		}

		ef, err := efOpen(t, objs).EmbeddedFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(ef.Specs) != 0 || len(ef.Gaps) != 0 {
			t.Fatalf("got specs=%d gaps=%+v, want 0 specs and 0 gaps", len(ef.Specs), ef.Gaps)
		}
	})
}

// A reference that the file specification already reports as unread is not reported once
// more as a gap of the whole object graph, whatever led to the specification.
func TestEmbeddedFilesReportsUnreadReferenceOnce(t *testing.T) {
	const names = "/F (a.txt) /UF (a.txt) "
	badEntry := []string{"/EF << /F 5 0 R >>", "5 0 R"}
	badType := []string{"/EF << /F 5 0 R >>", pdftest.Stream("/Type 6 0 R", "x"), "6 0 R"}
	good := "/EF << /F 6 0 R >>"
	for _, tc := range []struct {
		name, catalog, entries string
		objects                []string
		why                    string
	}{
		{"AF, stream", "/AF [4 0 R]", names, badEntry, WhyUnreadable},
		{"AF, type of the stream", "/AF [4 0 R]", names, badType, WhyEmbeddedFileStreamTypeUnreadable},
		{"typed, stream", "/Extra 4 0 R", "/Type /Filespec " + names, badEntry, WhyUnreadable},
		{"typed, type of the stream", "/Extra 4 0 R", "/Type /Filespec " + names, badType, WhyEmbeddedFileStreamTypeUnreadable},
		{"untyped, stream", "/Extra 4 0 R", names, badEntry, WhyUnreadable},
		{"untyped, type of the stream", "/Extra 4 0 R", names, badType, WhyEmbeddedFileStreamTypeUnreadable},
		{"name tree, stream", "/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", names, badEntry, WhyUnreadable},
		{"name tree, type of the stream", "/Names << /EmbeddedFiles << /Names [(a) 4 0 R] >> >>", names, badType, WhyEmbeddedFileStreamTypeUnreadable},
		{"type of the specification", "/Extra 4 0 R", "/Type 5 0 R " + names, []string{good, "5 0 R", efStream("x")}, WhyUnreadable},
		{"type of the EF dictionary", "/Extra 4 0 R", names, []string{"/EF << /Type 5 0 R /F 6 0 R >>", "5 0 R", efStream("x")}, WhyEmbeddedFileDictTypeUnreadable},
		{"F", "/AF [4 0 R]", "/F 5 0 R /UF (a.txt) ", []string{good, "5 0 R", efStream("x")}, WhyUnreadable},
		{"UF", "/AF [4 0 R]", "/F (a.txt) /UF 5 0 R ", []string{good, "5 0 R", efStream("x")}, WhyUnreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := append([]string{"<< " + tc.entries + tc.objects[0] + " >>"}, tc.objects[1:]...)
			ef, err := efOpen(t, efMinimalObjects(tc.catalog, "", objects...)).EmbeddedFiles(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(ef.Specs) != 1 {
				t.Fatalf("specs = %+v, want one", ef.Specs)
			}
			spec := ef.Specs[0]
			if why := spec.EFWhy + spec.TypeWhy + spec.F.Why + spec.UF.Why; why != tc.why {
				t.Errorf("spec = %+v, want only the reason %q", spec, tc.why)
			}
			if len(ef.Gaps) != 0 {
				t.Errorf("gaps = %+v, want none", ef.Gaps)
			}
		})
	}
}
