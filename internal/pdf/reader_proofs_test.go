package pdf

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestPhysicalRevisionProof(t *testing.T) {
	classic := pdftest.Catalog(pdftest.CatalogXMP)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"classic", classic},
		{"incremental", proofIncrement(t, classic, "/Info 14 0 R", "")},
	} {
		t.Run(tc.name, func(t *testing.T) { assertPhysicalProof(t, tc.data) })
	}
	for _, flate := range []bool{false, true} {
		data, err := pdftest.ObjectStream(flate)
		if err != nil {
			t.Fatal(err)
		}
		assertPhysicalProof(t, data)
	}
	escaped, err := pdftest.ObjectStreamEscapedNames(true, "(title)")
	if err != nil {
		t.Fatal(err)
	}
	assertPhysicalProof(t, escaped)
}

func assertPhysicalProof(t *testing.T, data []byte) *Document {
	t.Helper()
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Facts.RevisionChainPhysicallyVerified {
		t.Fatalf("physical proof refused: %s", doc.Facts.RevisionChainReason)
	}
	if doc.Facts.Recovery.NoRepairReadVerified || doc.Provenance.RevisionLineageKnown || doc.Facts.Recovery.Reason != "no_repair_not_requested" {
		t.Fatal("repair history was invented")
	}
	for _, r := range doc.Facts.Revisions {
		if !r.PhysicallyVerified || len(r.Sections) == 0 {
			t.Fatal("incomplete revision facts")
		}
	}
	return doc
}

func proofIncrement(t *testing.T, data []byte, extra, prevOverride string) []byte {
	t.Helper()
	old, _, err := classicStartXRef(data)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.Write(data)
	obj := out.Len()
	out.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	xref := out.Len()
	prev := fmt.Sprint(old)
	if prevOverride != "" {
		prev = prevOverride
	}
	fmt.Fprintf(&out, "xref\n1 1\n%010d 00000 n \ntrailer\n<< /Size 17 /Root 1 0 R %s /Prev %s >>\nstartxref\n%d\n%%%%EOF\n", obj, extra, prev, xref)
	return out.Bytes()
}

func TestPhysicalProofHostileLayouts(t *testing.T) {
	base := pdftest.Catalog(pdftest.CatalogXMP)
	doc := assertPhysicalProof(t, base)
	offset, _, _ := classicStartXRef(base)
	for _, tc := range []struct {
		name   string
		mutate func(*walker)
		want   string
	}{
		{"offset whitespace", func(w *walker) {
			w.checkInput = bytes.Replace(base, []byte(fmt.Sprintf("startxref\n%d", offset)), []byte(fmt.Sprintf("startxref\n%d", offset-1)), 1)
		}, "xref_offset_not_exact"},
		{"broken Prev", func(w *walker) { w.checkInput = proofIncrement(t, base, "", "99999999") }, "xref_offset_not_exact"},
		{"Prev cycle", func(w *walker) {
			b := proofIncrement(t, base, "", "")
			newOff, _, _ := classicStartXRef(b)
			w.checkInput = proofIncrement(t, base, "", fmt.Sprint(newOff))
		}, "xref_chain_cycle"},
		{"bad header", func(w *walker) { w.checkInput = bytes.Replace(base, []byte("1 0 obj"), []byte("9 0 obj"), 1) }, "xref_object_header_mismatch"},
		{"stream length repair", func(w *walker) { w.checkInput = recoveryProofFixture("<< /Length 0 >>\nstream\nq Q\nendstream", false) }, "xref_physical_layout_unverified"},
		{"depth limit", func(w *walker) { w.checkInput = proofIncrement(t, base, "", ""); w.limits.Depth = 1 }, "xref_revision_limit"},
		{"work limit", func(w *walker) { w.limits.Nodes = 1 }, "xref_entry_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := *doc.reader
			w.ctx = t.Context()
			w.nodes = 0
			tc.mutate(&w)
			f := EffectiveFacts{}
			w.observeReaderProofs(&f)
			if f.RevisionChainPhysicallyVerified || f.RevisionChainReason != tc.want {
				t.Fatalf("proof %v reason %s, want %s", f.RevisionChainPhysicallyVerified, f.RevisionChainReason, tc.want)
			}
		})
	}
}

func encryptedProofFixture(t *testing.T, revision int, user, owner string) *Document {
	t.Helper()
	var c *model.Configuration
	switch revision {
	case 2:
		c = model.NewRC4Configuration(user, owner, 40)
	case 3:
		c = model.NewRC4Configuration(user, owner, 128)
	case 4:
		c = model.NewAESConfiguration(user, owner, 128)
	case 6:
		c = model.NewAESConfiguration(user, owner, 256)
	default:
		t.Fatal("bad test revision")
	}
	c.Permissions = model.PermissionFlags(0xfffc)
	input := pdftest.Catalog(pdftest.CatalogXMP)
	if revision == 6 {
		input = bytes.Replace(input, []byte("%PDF-1.7"), []byte("%PDF-2.0"), 1)
	}
	var out bytes.Buffer
	if owner == "" {
		// The CLI encrypt helper requires a nonempty owner credential. The
		// lower-level writer can author the standard empty-owner test case.
		c.OwnerPW = "temporary-fixture-owner"
		c.Cmd = model.ENCRYPT
		cpu, err := api.ReadValidateAndOptimize(t.Context(), bytes.NewReader(input), c, nil)
		if err != nil {
			t.Fatal(err)
		}
		cpu.OwnerPW = ""
		if err := api.WriteContext(t.Context(), cpu, &out); err != nil {
			t.Fatal(err)
		}
	} else if err := api.Encrypt(t.Context(), bytes.NewReader(input), &out, c); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()
	if revision == 3 {
		data = bytes.Replace(data, []byte("/R 4"), []byte("/R 3"), 1)
		data = bytes.Replace(data, []byte("/V 4"), []byte("/V 2"), 1)
	}
	if owner == "" {
		// The production reader correctly retains its password refusal. Use
		// known fixture credentials only to reach the owned observer in tests.
		conf := readConfiguration(DefaultLimits())
		conf.UserPW = user
		cpu, err := api.ReadContext(t.Context(), bytes.NewReader(data), conf)
		if err != nil {
			t.Fatal(err)
		}
		doc := &Document{EncryptRef: objectRef(cpu.Encrypt)}
		w := &walker{ctx: t.Context(), cpu: cpu, limits: DefaultLimits(), checkInput: data, doc: doc}
		f, err := w.effectiveFacts()
		if err != nil {
			t.Fatal(err)
		}
		doc.Facts = f
		doc.reader = w
		return doc
	}
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestOwnedEmptyAuthentication(t *testing.T) {
	for _, revision := range []int{2, 3, 4, 6} {
		t.Run(fmt.Sprint(revision), func(t *testing.T) {
			doc := encryptedProofFixture(t, revision, "", "test-owner")
			f := doc.Facts.Encryption.Security
			if f == nil || !f.SourceVerified || f.R.Value == nil || *f.R.Value != revision || f.Authentication != "user_empty_authenticated" || !f.StandardParameters.Validated {
				t.Fatalf("security facts %+v", f)
			}
			if !doc.Facts.RevisionChainPhysicallyVerified {
				t.Fatalf("encrypted physical proof: %s", doc.Facts.RevisionChainReason)
			}
			w := *doc.reader
			w.ctx = t.Context()
			w.nodes = 0
			chain, err := w.physicalChain()
			if err != nil {
				t.Fatal(err)
			}
			var flat []*physicalXRef
			for _, r := range chain {
				flat = append(flat, r...)
			}
			in, err := w.readSecurity(flat)
			if err != nil {
				t.Fatal(err)
			}
			// A valid source with an inconsistent permission bit still has an
			// independent credential test, and gets its own parameter failure.
			if revision == 6 {
				in.perms = bytes.Repeat([]byte{0}, 16)
			} else {
				in.u = bytes.Repeat([]byte{0}, 32)
			}
			_, err = in.authenticate(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if revision == 6 {
				if got := in.parameterReason(make([]byte, 32), true); got != "permissions_block_invalid" {
					t.Fatal(got)
				}
			} else if in.facts.Authentication != "failed" {
				t.Fatalf("invalid hashes authenticated: %s", in.facts.Authentication)
			}
		})
	}
}

func TestOwnedOwnerOnlyAuthentication(t *testing.T) {
	// The owned observer can distinguish empty-owner access even when the
	// dependency's production password gate refuses it before publishing facts.
	for _, revision := range []int{6} {
		t.Run(fmt.Sprint(revision), func(t *testing.T) {
			doc := encryptedProofFixture(t, revision, "nonempty-user", "")
			if got := doc.Facts.Encryption.Security.Authentication; got != "owner_only" {
				t.Fatalf("authentication %s", got)
			}
		})
	}
}

func TestSecurityOutputContainsNoSecurityBytes(t *testing.T) {
	doc := encryptedProofFixture(t, 6, "", "test-owner")
	w := *doc.reader
	w.ctx = t.Context()
	w.nodes = 0
	chain, err := w.physicalChain()
	if err != nil {
		t.Fatal(err)
	}
	in, err := w.readSecurity(chain[0])
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := json.Marshal(doc.Facts)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range [][]byte{in.o, in.u, in.oe, in.ue, in.perms} {
		for _, encoded := range [][]byte{b, []byte(hex.EncodeToString(b)), []byte(base64.StdEncoding.EncodeToString(b))} {
			if len(encoded) > 0 && bytes.Contains(serialized, encoded) {
				t.Fatal("security material in JSON")
			}
		}
	}
	if strings.Contains(in.facts.SourceReason, "<<") {
		t.Fatal("source content in diagnostic")
	}
}
