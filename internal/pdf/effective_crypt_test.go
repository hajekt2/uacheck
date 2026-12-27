package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// Build the encrypted fixture in memory, without files or binary test data. These fixed O/U/ID bytes describe an authored R4 file
// with an empty user password, Identity defaults and EncryptMetadata=false.
func plaintextCryptMetadata(definition string, extra ...string) []byte {
	return cryptMetadataFixture(definition, "/StmF /Identity /StrF /Identity", extra...)
}

func cryptMetadataFixture(definition, defaults string, extra ...string) []byte {
	return cryptMetadataNamesFixture(definition, defaults, false, extra...)
}

func cryptMetadataNamesFixture(definition, defaults string, escaped bool, extra ...string) []byte {
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /TestCF >>", pdftest.CatalogXMP)
	encryption := "<< /Filter /Standard /V 4 /R 4 /Length 128 /P -4 /CF << /TestCF " + definition + " >> " + defaults + " /EncryptMetadata false" +
		" /O <" + strings.Repeat("11", 32) + "> /U <2af3ccf774d562dc59abc906dbcf9cd500000000000000000000000000000000> >>"
	if escaped {
		names := strings.NewReplacer("/Filter", "/Filt#65r", "/Crypt", "/Cr#79pt",
			"/Standard", "/Stan#64ard", "/Identity", "/Ident#69ty",
			"/TestCF", "/Test#2343F", "/CF ", "/C#46 ", "/StmF", "/Stm#46", "/StrF", "/Str#46")
		objects[14] = names.Replace(objects[14])
		encryption = names.Replace(encryption)
	}
	objects = append(objects, encryption)
	objects = append(objects, extra...)
	trailer := "/Info 14 0 R /Encrypt 17 0 R /ID [<" + strings.Repeat("22", 16) + "> <" + strings.Repeat("22", 16) + ">]"
	return bytes.Replace(pdftest.SerializeWithInfo(objects, 14), []byte("/Info 14 0 R"), []byte(trailer), 1)
}

func TestEffectiveMetadataCryptDefinitions(t *testing.T) {
	for _, tc := range []struct {
		name, definition string
		want             SourceState
	}{
		{"AESV2", "<< /CFM /AESV2 /Length 16 >>", StatePresent},
		{"V2", "<< /CFM /V2 /Length 16 >>", StatePresent},
		{"escaped optional entries", "<< /Ty#70e /Crypt#46ilter /C#46M /AES#562 /Length 16 /Auth#45vent /Doc#4fpen >>", StatePresent},
		{"literal hash is not AESV2", "<< /CFM /AES#23562 /Length 16 >>", StateUnsupported},
		{"optional entries", "<< /Type /CryptFilter /CFM /AESV2 /Length 16 /AuthEvent /DocOpen >>", StatePresent},
		{"optional Length before PDF 2", "<< /CFM /AESV2 >>", StatePresent},
		{"method None", "<< /CFM /None /Length 16 /AuthEvent /DocOpen >>", StateUnsupported},
		{"unknown method", "<< /CFM /UnknownMethod /Length 16 /AuthEvent /DocOpen >>", StateUnsupported},
		{"missing CFM", "<< /Length 16 >>", StateUnsupported},
		{"null CFM", "<< /CFM null /Length 16 >>", StateUnsupported},
		{"string CFM", "<< /CFM (AESV2) /Length 16 >>", StateUnsupported},
		{"integer CFM", "<< /CFM 16 /Length 16 >>", StateUnsupported},
		{"AESV3 in V4", "<< /CFM /AESV3 /Length 32 >>", StateUnsupported},
		{"AESV4", "<< /CFM /AESV4 /Length 32 >>", StateUnsupported},
		{"unknown Type", "<< /Type /Other /CFM /AESV2 /Length 16 >>", StateUnsupported},
		{"null Type", "<< /Type null /CFM /AESV2 /Length 16 >>", StateUnsupported},
		{"wrong Type type", "<< /Type (CryptFilter) /CFM /AESV2 /Length 16 >>", StateUnsupported},
		{"EFOpen on metadata", "<< /CFM /AESV2 /Length 16 /AuthEvent /EFOpen >>", StateUnsupported},
		{"unknown AuthEvent", "<< /CFM /AESV2 /Length 16 /AuthEvent /Other >>", StateUnsupported},
		{"wrong AuthEvent type", "<< /CFM /AESV2 /Length 16 /AuthEvent (DocOpen) >>", StateUnsupported},
		{"null AuthEvent", "<< /CFM /AESV2 /Length 16 /AuthEvent null >>", StateUnsupported},
		{"null Length", "<< /CFM /AESV2 /Length null >>", StateUnsupported},
		{"string Length", "<< /CFM /AESV2 /Length (16) >>", StateUnsupported},
		{"real Length", "<< /CFM /AESV2 /Length 16.0 >>", StateUnsupported},
		{"discarded Length", "<< /CFM /AESV2 /Length <zz> >>", StateUnsupported},
		{"discarded AuthEvent", "<< /CFM /AESV2 /AuthEvent <zz> /Length 16 >>", StateUnsupported},
		{"zero Length", "<< /CFM /AESV2 /Length 0 >>", StateUnsupported},
		{"negative Length", "<< /CFM /AESV2 /Length -16 >>", StateUnsupported},
		{"wrong AES length", "<< /CFM /AESV2 /Length 15 >>", StateUnsupported},
		{"legacy bit count", "<< /CFM /AESV2 /Length 128 >>", StateUnsupported},
		{"inconsistent RC4 length", "<< /CFM /V2 /Length 5 >>", StateUnsupported},
		{"public key Recipients", "<< /CFM /V2 /Length 16 /Recipients (unsupported) >>", StateUnsupported},
		{"public key EncryptMetadata", "<< /CFM /V2 /Length 16 /EncryptMetadata false >>", StateUnsupported},
		{"null definition", "null", StateUnsupported},
		{"non dictionary", "/AESV2", StateUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Read(t.Context(), plaintextCryptMetadata(tc.definition))
			if err != nil {
				t.Fatal(err)
			}
			if doc.reader.cpu.E == nil || doc.reader.cpu.E.Emd {
				t.Fatal("fixture lost EncryptMetadata=false")
			}
			for range 2 {
				got, err := doc.EffectiveCatalogMetadata(t.Context())
				if err != nil || got.State != tc.want {
					t.Fatalf("state=%s diagnostic=%s err=%v; want %s", got.State, got.Diagnostic, err, tc.want)
				}
				if tc.want == StatePresent {
					if string(got.Bytes) != pdftest.CatalogXMP || got.Diagnostic != "" {
						t.Fatal("valid method changed plaintext metadata")
					}
				} else if got.Bytes != nil || got.Diagnostic != "metadata_crypt_filter_unsupported" {
					t.Fatalf("invalid method returned bytes or wrong diagnostic: state=%s diagnostic=%s", got.State, got.Diagnostic)
				}
			}
		})
	}
}

func TestReaderUnresolvedCryptReferences(t *testing.T) {
	for _, definition := range []string{
		"99 0 R", "<< /CFM 99 0 R /Length 16 >>", "<< /CFM /AESV2 /Length 99 0 R >>",
		"<< /CFM /AESV2 /Length 16 /AuthEvent 99 0 R >>", "<< /CFM /AESV2 /Length 16 /Type 99 0 R >>",
	} {
		t.Run(definition, func(t *testing.T) {
			doc, err := Read(t.Context(), plaintextCryptMetadata(definition))
			// The parser may refuse an unresolved Length before the adapter runs.
			if err == nil || doc != nil {
				t.Fatalf("unresolved crypt reference: doc=%t err=%v", doc != nil, err)
			}
		})
	}
}

func TestReaderDefaultCryptDefinition(t *testing.T) {
	for _, tc := range []struct {
		definition string
		valid      bool
	}{
		{"<< /CFM /AESV2 /Length 16 >>", true},
		{"<< /CFM /AESV2 /Length 16 /AuthEvent /EFOpen >>", true},
		{"<< /Length 16 >>", false},
		{"<< /CFM /AESV2 /Length 16 /Type null >>", false},
	} {
		t.Run(tc.definition, func(t *testing.T) {
			// EFF selects a named filter, but this file has no embedded streams.
			// An unused selection must not bypass the definition checks.
			data := cryptMetadataFixture(tc.definition, "/StmF /Identity /StrF /Identity /EFF /TestCF")
			doc, err := Read(t.Context(), data)
			if tc.valid {
				if err != nil || doc == nil {
					t.Fatalf("valid default crypt filter refused: %v", err)
				}
			} else if err == nil || doc != nil || err.Error() != "encryption_crypt_filter_unsupported" {
				t.Fatalf("malformed default crypt filter: doc=%t err=%v", doc != nil, err)
			}
		})
	}
}

func TestReaderEncryptionPhysicalReferences(t *testing.T) {
	definition := "<< /Type 22 0 R /CFM 19 0 R /Length 20 0 R /AuthEvent 21 0 R >>"
	data := plaintextCryptMetadata("18 0 R", definition, "/AESV2", "16", "/DocOpen", "/CryptFilter")
	for _, object := range []int{17, 18, 19, 20, 21, 22} {
		t.Run(fmt.Sprint(object), func(t *testing.T) {
			for _, mismatch := range []string{"matching", "generation", "number"} {
				t.Run(mismatch, func(t *testing.T) {
					input := data
					if mismatch != "matching" {
						input = wrongPhysicalIdentity(t, data, object, mismatch)
					}
					doc, err := Read(t.Context(), input)
					if mismatch != "matching" {
						if err == nil || doc != nil {
							t.Fatalf("encryption identity mismatch returned a document: %v", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					got, err := doc.EffectiveCatalogMetadata(t.Context())
					if err != nil || got.State != StatePresent || string(got.Bytes) != pdftest.CatalogXMP {
						t.Fatalf("matching encryption identity refused: state=%s diagnostic=%s err=%v", got.State, got.Diagnostic, err)
					}
				})
			}
		})
	}
}

func TestEscapedEncryptionAndCryptFilterNames(t *testing.T) {
	data := cryptMetadataNamesFixture("<< /Type /CryptFilter /CFM /AESV2 /Length 16 /AuthEvent /DocOpen >>", "/StmF /Identity /StrF /Identity", true)
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := doc.EffectiveCatalogMetadata(t.Context())
	if err != nil || metadata.State != StatePresent || string(metadata.Bytes) != pdftest.CatalogXMP {
		t.Fatalf("escaped handler, crypt pipeline or named lookup: %+v %v", metadata, err)
	}
	if len(metadata.Filters) != 1 || metadata.Filters[0].Name != "Crypt" {
		t.Fatalf("filter was not decoded: %+v", metadata.Filters)
	}
}
