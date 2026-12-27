package pdf

import (
	"bytes"
	"fmt"
	"testing"
)

// replaceSecurityDictionary appends an incremental Encrypt replacement while
// retaining the original ID and all existing physical object offsets.
func replaceSecurityDictionary(t *testing.T, doc *Document, change func([]byte) []byte) []byte {
	t.Helper()
	w := *doc.reader
	w.ctx = t.Context()
	w.nodes = 0
	p := objectRawProof{w: &w, cache: map[Ref]objectRawNode{}}
	node, known, err := p.object(*doc.EncryptRef)
	if err != nil || !known {
		t.Fatal("security source unavailable")
	}
	changed := change(bytes.Clone(node.data))
	if bytes.Equal(changed, node.data) {
		t.Fatal("security source unchanged")
	}
	old, _, err := classicStartXRef(w.checkInput)
	if err != nil {
		t.Fatal(err)
	}
	chain, err := w.physicalChain()
	if err != nil {
		t.Fatal(err)
	}
	id := chain[0][0].trailer["ID"]
	var out bytes.Buffer
	out.Write(w.checkInput)
	offset := out.Len()
	fmt.Fprintf(&out, "%d 0 obj\n", doc.EncryptRef.Object)
	out.Write(changed)
	out.WriteString("\nendobj\n")
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n%d 1\n%010d 00000 n \ntrailer\n<< /Size %d /Root %d 0 R /Encrypt %d 0 R /ID %s /Prev %d >>\nstartxref\n%d\n%%%%EOF\n",
		doc.EncryptRef.Object, offset, *w.cpu.Size, doc.CatalogRef.Object, doc.EncryptRef.Object, id.PDFString(), old, xref)
	return out.Bytes()
}

func TestStandardCryptFilterNames(t *testing.T) {
	for _, revision := range []int{4, 6} {
		t.Run(fmt.Sprintf("R%d", revision), func(t *testing.T) {
			base := encryptedProofFixture(t, revision, "", "test-owner")
			for _, tc := range []struct {
				name, wantReason string
				change           func([]byte) []byte
				identityFact     bool
			}{
				{
					name: "nonstandard filter name", wantReason: "crypt_filter_name_unsupported",
					change: func(b []byte) []byte {
						return bytes.ReplaceAll(b, []byte("/StdCF"), []byte("/BadCF"))
					},
				},
				{
					name: "ignored Identity redefinition", identityFact: true,
					change: func(b []byte) []byte {
						return bytes.Replace(b, []byte("/CF<<"), []byte("/CF<</Identity << >> "), 1)
					},
				},
				{
					name: "escaped standard filter name",
					change: func(b []byte) []byte {
						return bytes.ReplaceAll(b, []byte("/StdCF"), []byte("/Std#43F"))
					},
				},
				{
					name: "escaped ignored Identity redefinition", identityFact: true,
					change: func(b []byte) []byte {
						return bytes.Replace(b, []byte("/CF<<"), []byte("/CF<</Ident#69ty << >> "), 1)
					},
				},
				{
					name: "public key filter name", wantReason: "crypt_filter_name_unsupported",
					change: func(b []byte) []byte {
						return bytes.ReplaceAll(b, []byte("/StdCF"), []byte("/DefaultCryptFilter"))
					},
				},
				{
					name: "literal hash is not StdCF", wantReason: "crypt_filter_name_unsupported",
					change: func(b []byte) []byte {
						return bytes.ReplaceAll(b, []byte("/StdCF"), []byte("/Std#2343F"))
					},
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					data := replaceSecurityDictionary(t, base, tc.change)
					doc, err := Read(t.Context(), data)
					if err != nil {
						t.Fatalf("reader refused: %v", err)
					}
					f := doc.Facts.Encryption.Security
					if !f.SourceVerified || f.Authentication != "user_empty_authenticated" {
						t.Fatalf("source verified=%v authentication=%s", f.SourceVerified, f.Authentication)
					}
					if got := f.StandardParameters; got.Validated != (tc.wantReason == "") || got.Reason != tc.wantReason {
						t.Errorf("certificate=%+v, want reason %q", got, tc.wantReason)
					}
					if tc.identityFact {
						if len(f.CryptFilters) != 2 || f.CryptFilters[0].Name != "Identity" ||
							f.CryptFilters[0].State != StatePresent || f.CryptFilters[0].Method.State != StateMissing {
							t.Error("ignored Identity definition lost its declared syntax facts")
						}
					}
					if doc.Facts.Recovery.NoRepairReadVerified || doc.Provenance.RevisionLineageKnown {
						t.Error("crypt filter certificate invented recovery or lineage proof")
					}
				})
			}
		})
	}
}

func TestStandardCryptFilterNameRules(t *testing.T) {
	for _, revision := range []int{4, 6} {
		t.Run(fmt.Sprintf("R%d", revision), func(t *testing.T) {
			bits, method := 128, "AESV2"
			if revision == 6 {
				bits, method = 256, "AESV3"
			}
			for _, tc := range []struct {
				name, want string
				change     func(*SecurityFacts)
			}{
				{"Identity without CF", "", func(f *SecurityFacts) { f.CryptFilters = nil }},
				{"unused nonstandard definition", "crypt_filter_name_unsupported", func(f *SecurityFacts) { f.CryptFilters[0].Name = "BadCF" }},
				{"case sensitive definition", "crypt_filter_name_unsupported", func(f *SecurityFacts) { f.CryptFilters[0].Name = "stdcf" }},
				{"Identity prefix is not reserved", "crypt_filter_name_unsupported", func(f *SecurityFacts) { f.CryptFilters[0].Name = "IdentityExtra" }},
				{"ignored invalid Identity definition", "", func(f *SecurityFacts) {
					f.CryptFilters = append(f.CryptFilters, CryptFilterFact{Name: "Identity", State: StateUnsupported})
				}},
				{"ignored Identity method and event", "", func(f *SecurityFacts) {
					f.CryptFilters = append(f.CryptFilters, CryptFilterFact{Name: "Identity", State: StatePresent, Method: presentSyntax("Other"), AuthEvent: presentSyntax("Other")})
				}},
				{"ignored Identity cannot define StdCF", "crypt_filter_selection_missing", func(f *SecurityFacts) {
					f.CryptFilters[0].Name = "Identity"
					f.StmF = presentSyntax("StdCF")
				}},
				{"nonstandard stream selection", "crypt_filter_selection_unsupported", func(f *SecurityFacts) { f.StmF = presentSyntax("BadCF") }},
				{"nonstandard string selection", "crypt_filter_selection_unsupported", func(f *SecurityFacts) { f.StrF = presentSyntax("DefaultCryptFilter") }},
				{"nonstandard embedded selection", "crypt_filter_selection_unsupported", func(f *SecurityFacts) { f.EFF = presentSyntax("DefEmbeddedFile") }},
				{"null selections default to Identity", "", func(f *SecurityFacts) {
					f.StmF.State, f.StrF.State, f.EFF.State = StateNull, StateNull, StateNull
				}},
				{"StdCF selections", "", func(f *SecurityFacts) {
					f.StmF, f.StrF, f.EFF = presentSyntax("StdCF"), presentSyntax("StdCF"), presentSyntax("StdCF")
				}},
				{"null event defaults to DocOpen", "", func(f *SecurityFacts) { f.CryptFilters[0].AuthEvent = SourceValue[string]{State: StateNull} }},
				{"unused StdCF requires DocOpen", "crypt_filter_auth_event_mismatch", func(f *SecurityFacts) { f.CryptFilters[0].AuthEvent = presentSyntax("EFOpen") }},
				{"embedded StdCF requires DocOpen", "crypt_filter_auth_event_mismatch", func(f *SecurityFacts) {
					f.EFF = presentSyntax("StdCF")
					f.CryptFilters[0].AuthEvent = presentSyntax("EFOpen")
				}},
				{"definition name fails before its fields", "crypt_filter_name_unsupported", func(f *SecurityFacts) {
					f.CryptFilters[0] = CryptFilterFact{Name: "BadCF", State: StateUnsupported}
					f.StrF = presentSyntax("Missing")
				}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					f := &SecurityFacts{R: presentSyntax(revision), CFState: StatePresent,
						StmF: presentSyntax("Identity"), StrF: presentSyntax("Identity"), EFF: presentSyntax("Identity"),
						CryptFilters: []CryptFilterFact{{Name: "StdCF", State: StatePresent, Method: presentSyntax(method),
							Type: SourceValue[string]{State: StateMissing}, AuthEvent: SourceValue[string]{State: StateMissing},
							Length: SourceValue[int]{State: StateMissing}}}}
					tc.change(f)
					if got := (&securityInput{facts: f}).cryptParameterReason(bits); got != tc.want {
						t.Fatalf("reason=%q, want %q", got, tc.want)
					}
				})
			}
		})
	}
}
