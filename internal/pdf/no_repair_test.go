package pdf

import (
	"bytes"
	"context"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestNoRepairCertificateNormalizations(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		change                 func([]byte) []byte
		head, generation, size bool
	}{
		{"control", func(b []byte) []byte { return b }, false, false, false},
		{"head", func(b []byte) []byte {
			return bytes.Replace(b, []byte("xref\n0 5\n0000000000 65535 f \n"), []byte("xref\n1 4\n"), 1)
		}, true, false, false},
		{"generation", func(b []byte) []byte {
			return bytes.Replace(b, []byte("0000000000 65535 f"), []byte("0000000000 00000 f"), 1)
		}, false, true, false},
		{"size", func(b []byte) []byte { return bytes.Replace(b, []byte("/Size 5"), []byte("/Size 9"), 1) }, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Read(t.Context(), tc.change(recoveryProofFixture(pdftest.Stream("", "q Q\n"), false)))
			if err != nil {
				t.Fatal(err)
			}
			if doc.Facts.Recovery.NoRepairReadAttempted {
				t.Fatal("ordinary read ran twice")
			}
			if err := doc.VerifyNoRepair(t.Context()); err != nil {
				t.Fatal(err)
			}
			r := doc.Facts.Recovery
			if !r.NoRepairReadVerified || !doc.Provenance.RevisionLineageKnown || !doc.reader.cpu.RepairsForbidden() {
				t.Fatalf("certificate %+v", r)
			}
			n := r.Normalizations
			if n.FreeListHeadSynthesized != tc.head || n.FreeListHeadGenerationFixed != tc.generation || n.XRefSizeLowered != tc.size {
				t.Fatalf("normalizations %+v", n)
			}
			if tc.size && (n.XRefSizeDeclared != 9 || n.XRefSizeEffective != 5) {
				t.Fatal(n)
			}
			cpu := doc.reader.cpu
			if err := doc.VerifyNoRepair(t.Context()); err != nil || cpu != doc.reader.cpu {
				t.Fatal("certificate reran")
			}
		})
	}
}

func TestNoRepairCertificateRefusals(t *testing.T) {
	base := recoveryProofFixture(pdftest.Stream("", "q Q\n"), false)
	for _, tc := range []struct {
		name   string
		data   []byte
		reason string
		site   uint8
	}{
		{"free link", bytes.Replace(base, []byte("0000000000 65535 f"), []byte("0000000001 65535 f"), 1), "no_repair_refused", 29},
		{"physical", bytes.Replace(base, []byte("1 0 obj"), []byte("9 0 obj"), 1), "physical_proof_required", 0},
		{"stream length", recoveryProofFixture("<< /Length 0 >>\nstream\nq Q\nendstream", false), "physical_proof_required", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Read(t.Context(), tc.data)
			if err != nil {
				t.Fatal(err)
			}
			if err := doc.VerifyNoRepair(t.Context()); err != nil {
				t.Fatal(err)
			}
			r := doc.Facts.Recovery
			if r.NoRepairReadVerified || doc.Provenance.RevisionLineageKnown || r.Reason != tc.reason {
				t.Fatalf("refusal %+v", r)
			}
			if tc.site != 0 && (r.Refusal == nil || r.Refusal.Site != tc.site) {
				t.Fatal(r)
			}
		})
	}
	for _, saturation := range []string{"discard", "source", "trailer"} {
		doc, err := Read(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		switch saturation {
		case "discard":
			doc.Provenance.Replacements = []Replacement{{}}
		case "source":
			doc.Provenance.Saturated = []SaturatedSource{{}}
		case "trailer":
			doc.Provenance.SaturatedTrailerKeys = []string{"Info"}
		}
		if err := doc.VerifyNoRepair(t.Context()); err != nil || doc.Facts.Recovery.NoRepairReadVerified || doc.Facts.Recovery.NoRepairReadAttempted {
			t.Fatal("discard/saturation certified")
		}
	}
}

// The proof has its own time budget inside the caller's context. Only the caller's
// stop is an error; running out of the budget is a refusal with a reason.
func TestNoRepairCertificateTimeBudget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caller time.Duration // time the caller still allows when it asks, 0 for no limit
		cancel bool
		budget time.Duration
		want   error
		reason string
	}{
		{"long after the read", 0, false, DefaultLimits().Timeout, nil, "no_repair_read_verified"},
		{"caller has time left", time.Second, false, DefaultLimits().Timeout, nil, "no_repair_read_verified"},
		{"own budget used up", 0, false, 0, nil, "no_repair_time_limit"},
		{"caller out of time", -time.Second, false, DefaultLimits().Timeout, context.DeadlineExceeded, "no_repair_not_requested"},
		{"caller cancelled", 0, true, DefaultLimits().Timeout, context.Canceled, "no_repair_not_requested"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				doc, err := Read(t.Context(), pdftest.Form(false))
				if err != nil {
					t.Fatal(err)
				}
				wait := 10 * DefaultLimits().Timeout
				ctx, cancel := context.WithCancel(t.Context())
				if tc.caller != 0 {
					ctx, cancel = context.WithTimeout(t.Context(), wait+tc.caller)
				}
				defer cancel()
				time.Sleep(wait)
				if tc.cancel {
					cancel()
				}
				doc.reader.limits.Timeout = tc.budget
				err = doc.VerifyNoRepair(ctx)
				r := doc.Facts.Recovery
				if err != tc.want || r.Reason != tc.reason || r.NoRepairReadVerified != (tc.reason == "no_repair_read_verified") {
					t.Fatalf("err=%v recovery=%+v, want %v and %s", err, r, tc.want, tc.reason)
				}
				if tc.reason == "no_repair_time_limit" {
					if doc.Provenance.RevisionLineageKnown || doc.Provenance.RevisionLineageReason != tc.reason || !r.NoRepairReadAttempted {
						t.Fatalf("refusal not recorded: %+v", doc.Provenance)
					}
					doc.reader.limits.Timeout = DefaultLimits().Timeout
					if v, err := doc.SyntaxObject(t.Context(), *doc.CatalogRef); err != nil || v.Kind != "dictionary" {
						t.Fatal("the document is no longer readable", err)
					}
				}
			})
		})
	}
}

// A caller that stops during the proof gets that stop, also when its deadline is the
// same moment as the end of the proof's own budget. The document is then as if the
// proof had never been asked for, and a later call tries again.
func TestNoRepairCertificateStoppedDuringTheProof(t *testing.T) {
	for name, tc := range map[string]struct {
		limited bool // the caller has a deadline at the end of the proof's own budget
		calls   int
		want    error
	}{
		"cancelled":                     {false, 1, context.Canceled},
		"at the same moment, mid-read":  {true, 20, context.DeadlineExceeded},
		"at the same moment, not later": {true, 1 << 30, nil},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				doc, err := Read(t.Context(), pdftest.Form(false))
				if err != nil {
					t.Fatal(err)
				}
				facts, provenance, cpu := doc.Facts, doc.Provenance, doc.reader.cpu
				doc.reader.limits.Timeout = 0
				caller := &stoppingContext{Context: t.Context(), calls: tc.calls, stop: tc.want}
				if tc.limited {
					caller.deadline = time.Now()
				} else {
					doc.reader.limits.Timeout = DefaultLimits().Timeout
				}
				if err := doc.VerifyNoRepair(caller); err != tc.want {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
				if tc.want != nil {
					if !reflect.DeepEqual(doc.Facts, facts) || !reflect.DeepEqual(doc.Provenance, provenance) || doc.reader.cpu != cpu {
						t.Fatalf("a stopped proof left a trace: %+v", doc.Facts.Recovery)
					}
					doc.reader.limits.Timeout = DefaultLimits().Timeout
					if err := doc.VerifyNoRepair(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if !doc.Facts.Recovery.NoRepairReadVerified || !doc.Provenance.RevisionLineageKnown {
					t.Fatalf("no proof: %+v", doc.Facts.Recovery)
				}
			})
		})
	}
}

// The last question of a proof about the caller's state decides. A stop that it sees
// is the caller's, and a stop right after it comes too late for a finished proof.
func TestNoRepairCertificateStoppedAtTheLastStatusRead(t *testing.T) {
	const many = 1 << 30
	for name, limited := range map[string]bool{"caller stops first": true, "own budget is shorter": false} {
		t.Run(name, func(t *testing.T) {
			read := func() (*Document, *stoppingContext) {
				doc, err := Read(t.Context(), pdftest.Form(false))
				if err != nil {
					t.Fatal(err)
				}
				caller := &stoppingContext{Context: t.Context(), calls: many, stop: context.Canceled}
				if limited {
					// The proof then asks the caller directly.
					caller.deadline = time.Now().Add(DefaultLimits().Timeout / 2)
				}
				return doc, caller
			}
			doc, caller := read()
			if err := doc.VerifyNoRepair(caller); err != nil || !doc.Facts.Recovery.NoRepairReadVerified {
				t.Fatalf("err=%v recovery=%+v", err, doc.Facts.Recovery)
			}
			questions := many - caller.calls

			doc, caller = read()
			caller.calls = questions - 1
			if err := doc.VerifyNoRepair(caller); err != context.Canceled || doc.Facts.Recovery.Reason != "no_repair_not_requested" {
				t.Fatalf("err=%v recovery=%+v, want the stop of the caller", err, doc.Facts.Recovery)
			}
			if err := doc.VerifyNoRepair(t.Context()); err != nil || !doc.Facts.Recovery.NoRepairReadVerified {
				t.Fatalf("err=%v recovery=%+v, want a proof from the later call", err, doc.Facts.Recovery)
			}

			doc, caller = read()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			caller.Context, caller.calls, caller.after = ctx, questions, cancel
			if err := doc.VerifyNoRepair(caller); err != nil || !doc.Facts.Recovery.NoRepairReadVerified {
				t.Fatalf("err=%v recovery=%+v, want the finished proof", err, doc.Facts.Recovery)
			}
		})
	}
}

// stoppingContext stops after a number of questions about its state. after runs
// once the last answered question is over.
type stoppingContext struct {
	context.Context
	deadline time.Time
	calls    int
	stop     error
	after    func()
}

func (c *stoppingContext) Deadline() (time.Time, bool) { return c.deadline, !c.deadline.IsZero() }

func (c *stoppingContext) Err() error {
	if c.calls--; c.calls < 0 {
		return c.stop
	}
	if c.calls == 0 && c.after != nil {
		c.after()
	}
	return nil
}

func TestNoRepairCertificateReaderClasses(t *testing.T) {
	classic := pdftest.Catalog(pdftest.CatalogXMP)
	stream, err := pdftest.ObjectStream(true)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := pdftest.EncryptPermissions(t.Context(), classic, 4, false, 0xfffffffc)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{classic, stream, proofIncrement(t, classic, "/Info 14 0 R", ""), encrypted} {
		doc, err := Read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.VerifyNoRepair(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !doc.Facts.Recovery.NoRepairReadVerified || !doc.Provenance.RevisionLineageKnown {
			t.Fatal(doc.Facts.Recovery)
		}
		for _, entry := range doc.reader.cpu.Table {
			if _, lazy := entry.Object.(types.LazyObjectStreamObject); lazy {
				t.Fatal("certificate retained a lazy object")
			}
		}
	}
}
