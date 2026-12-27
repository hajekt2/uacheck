package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestEffectiveInfoReferenceIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, title, target, infoRef string
		want                         SourceState
	}{
		{"matching title", "17 0 R", "(Indirect title)", "14 0 R", StatePresent},
		{"stale title", "17 1 R", "(Indirect title)", "14 0 R", StateUnsupported},
		{"stale Info", "(Direct title)", "null", "14 1 R", StateUnsupported},
		{"matching null", "17 0 R", "null", "14 0 R", StateNull},
		{"stale null", "17 1 R", "null", "14 0 R", StateUnsupported},
		{"missing title object", "99 0 R", "null", "14 0 R", StateUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[13] = "<< /Title " + tc.title + " >>"
			objects = append(objects, tc.target)
			data := bytes.Replace(pdftest.SerializeWithInfo(objects, 14), []byte("/Info 14 0 R"), []byte("/Info "+tc.infoRef), 1)
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.EffectiveInfoString(t.Context(), "Title")
			if err != nil || got.State != tc.want {
				t.Fatalf("Info %+v %v; want %s", got, err, tc.want)
			}
			if tc.want == StatePresent {
				if string(got.Bytes) != "Indirect title" {
					t.Fatalf("wrong title bytes: %+v", got)
				}
			} else if got.Bytes != nil {
				t.Fatalf("unresolved identity returned bytes: %+v", got)
			}
		})
	}
}

func TestEffectiveCatalogReferenceIdentity(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"catalog", "/Root 1 0 R", "/Root 1 1 R"},
		{"metadata", "/Metadata 15 0 R", "/Metadata 15 1 R"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Replace(pdftest.Catalog(pdftest.CatalogXMP), []byte(tc.old), []byte(tc.replacement), 1)
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.EffectiveCatalogMetadata(t.Context())
			if err != nil || got.State != StateUnsupported || got.Bytes != nil {
				t.Fatalf("unresolved identity returned metadata: %+v %v", got, err)
			}
		})
	}
}

func TestEffectiveInfoNonzeroGeneration(t *testing.T) {
	for _, generation := range []int{2, 3} {
		t.Run(fmt.Sprint(generation), func(t *testing.T) {
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[13] = fmt.Sprintf("<< /Title 17 %d R >>", generation)
			objects = append(objects, "(Reused object)")
			data := pdftest.SerializeWithInfo(objects, 14)
			offset := bytes.Index(data, []byte("17 0 obj"))
			data = bytes.Replace(data, []byte("17 0 obj"), []byte("17 2 obj"), 1)
			data = bytes.Replace(data, fmt.Appendf(nil, "%010d 00000 n", offset), fmt.Appendf(nil, "%010d 00002 n", offset), 1)
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.EffectiveInfoString(t.Context(), "Title")
			if err != nil {
				t.Fatal(err)
			}
			if generation == 2 {
				if got.State != StatePresent || string(got.Bytes) != "Reused object" {
					t.Fatalf("matching nonzero generation refused: %+v", got)
				}
			} else if got.State != StateUnsupported || got.Bytes != nil {
				t.Fatalf("mismatched nonzero generation returned bytes: %+v", got)
			}
		})
	}
}

func TestEffectiveMetadataCryptNames(t *testing.T) {
	for _, tc := range []struct {
		name, params string
		want         SourceState
	}{
		{"undefined name", "/DecodeParms << /Name /NonIdentity >>", StateUnsupported},
		{"undefined StdCF", "/DecodeParms << /Name /StdCF >>", StateUnsupported},
		{"Identity", "/DecodeParms << /Name /Identity >>", StatePresent},
		{"escaped Identity and parameter Type", "/DecodeParms << /Ty#70e /CryptFilterDecode#50arms /Na#6de /Ident#69ty >>", StatePresent},
		{"literal hash is not Identity", "/DecodeParms << /Name /Ident#2369ty >>", StateUnsupported},
		{"default Identity", "", StatePresent},
		{"omitted name", "/DecodeParms << >>", StatePresent},
		{"wrong name type", "/DecodeParms << /Name (Identity) >>", StateUnsupported},
		{"null name", "/DecodeParms << /Name null >>", StateUnsupported},
		{"discarded name", "/DecodeParms << /Name <zz> >>", StateUnsupported},
		{"parameter Type", "/DecodeParms << /Type /CryptFilterDecodeParms /Name /Identity >>", StatePresent},
		{"wrong parameter Type", "/DecodeParms << /Type /Other /Name /Identity >>", StateUnsupported},
		{"null parameter Type", "/DecodeParms << /Type null /Name /Identity >>", StateUnsupported},
		{"array parameters", "/DecodeParms [<< /Name /Identity >>]", StatePresent},
		{"indirect Identity", "/DecodeParms << /Name 17 0 R >>", StatePresent},
		{"stale Identity", "/DecodeParms << /Name 17 1 R >>", StateUnsupported},
		{"indirect parameters", "/DecodeParms 18 0 R", StatePresent},
		{"stale parameters", "/DecodeParms 18 1 R", StateUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt "+tc.params, pdftest.CatalogXMP)
			objects = append(objects, "/Identity", "<< /Name /Identity >>")
			doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.EffectiveCatalogMetadata(t.Context())
			if err != nil || got.State != tc.want {
				t.Fatalf("metadata %+v %v; want %s", got, err, tc.want)
			}
			if tc.want == StatePresent {
				if string(got.Bytes) != pdftest.CatalogXMP || got.Diagnostic != "" {
					t.Fatalf("Identity changed metadata: %+v", got)
				}
			} else if got.Bytes != nil || !strings.HasPrefix(got.Diagnostic, "metadata_") {
				t.Fatalf("unsupported Crypt returned bytes or no diagnostic: %+v", got)
			}
		})
	}
}

func TestEffectiveMetadataFilterReferenceIdentity(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  SourceState
	}{
		{"17 0 R", StatePresent},
		{"17 1 R", StateUnsupported},
		{"[17 0 R]", StatePresent},
		{"[17 1 R]", StateUnsupported},
	} {
		t.Run(tc.value, func(t *testing.T) {
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter "+tc.value, pdftest.CatalogXMP)
			objects = append(objects, "/Crypt")
			doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.EffectiveCatalogMetadata(t.Context())
			if err != nil || got.State != tc.want {
				t.Fatalf("metadata state=%s diagnostic=%s err=%v; want %s", got.State, got.Diagnostic, err, tc.want)
			}
			if tc.want == StatePresent {
				if string(got.Bytes) != pdftest.CatalogXMP {
					t.Fatal("matching filter reference changed metadata")
				}
			} else if got.Bytes != nil || got.Diagnostic != "metadata_reference_mismatch" {
				t.Fatalf("stale filter reference returned bytes or wrong diagnostic: state=%s diagnostic=%s", got.State, got.Diagnostic)
			}
		})
	}
}

func TestEffectiveMetadataDefinedCryptFilter(t *testing.T) {
	for _, bits := range []int{128, 256} {
		t.Run(fmt.Sprint(bits), func(t *testing.T) {
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /StdCF >>", pdftest.CatalogXMP)
			var encrypted bytes.Buffer
			conf := model.NewAESConfiguration("", "owned-fixture-owner", bits)
			if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.SerializeWithInfo(objects, 14)), &encrypted, conf); err != nil {
				t.Fatal(err)
			}
			doc, err := Read(t.Context(), encrypted.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.EffectiveCatalogMetadata(t.Context())
			if err != nil || got.State != StatePresent || string(got.Bytes) != pdftest.CatalogXMP || got.Diagnostic != "" {
				t.Fatalf("defined crypt filter refused: state=%s diagnostic=%s err=%v", got.State, got.Diagnostic, err)
			}
			if len(got.Filters) == 0 || got.Filters[0].Name != "Crypt" || !strings.Contains(got.Filters[0].DecodeParams, "/StdCF") {
				t.Fatalf("fixture lost its named crypt filter: %+v", got.Filters)
			}
		})
	}
}

func TestEffectiveMetadataCryptFilterChain(t *testing.T) {
	codec, err := filter.NewFilter("ASCIIHexDecode", nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := codec.Encode(strings.NewReader(pdftest.CatalogXMP))
	if err != nil {
		t.Fatal(err)
	}
	var payload bytes.Buffer
	if _, err := payload.ReadFrom(encoded); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, pipeline string
		want           SourceState
	}{
		{"Identity first", "/Filter [/Crypt /ASCIIHexDecode] /DecodeParms [<< /Name /Identity >> null]", StatePresent},
		{"undefined first", "/Filter [/Crypt /ASCIIHexDecode] /DecodeParms [<< /Name /NonIdentity >> null]", StateUnsupported},
		{"Crypt second", "/Filter [/ASCIIHexDecode /Crypt] /DecodeParms [null << /Name /Identity >>]", StateUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML "+tc.pipeline, payload.String())
			doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.EffectiveCatalogMetadata(t.Context())
			if err != nil || got.State != tc.want {
				t.Fatalf("metadata state=%s diagnostic=%s err=%v; want %s", got.State, got.Diagnostic, err, tc.want)
			}
			if tc.want == StatePresent {
				if string(got.Bytes) != pdftest.CatalogXMP {
					t.Fatal("Crypt chain changed metadata")
				}
			} else if got.Bytes != nil || got.Diagnostic != "metadata_crypt_filter_unsupported" {
				t.Fatalf("invalid Crypt chain returned bytes or wrong diagnostic: state=%s diagnostic=%s", got.State, got.Diagnostic)
			}
		})
	}
}

func TestReaderEncryptionReferenceIdentity(t *testing.T) {
	var encrypted bytes.Buffer
	conf := model.NewAESConfiguration("", "owned-fixture-owner", 128)
	if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.Catalog(pdftest.CatalogXMP)), &encrypted, conf); err != nil {
		t.Fatal(err)
	}
	doc, err := Read(t.Context(), encrypted.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	ref := doc.EncryptRef
	old := fmt.Appendf(nil, "/Encrypt %d %d R", ref.Object, ref.Generation)
	replacement := fmt.Appendf(nil, "/Encrypt %d %d R", ref.Object, ref.Generation+1)
	data := bytes.Replace(encrypted.Bytes(), old, replacement, 1)
	if bytes.Equal(data, encrypted.Bytes()) {
		t.Fatal("fixture mutation missed the encryption reference")
	}
	if doc, err := Read(t.Context(), data); err == nil || doc != nil || err.Error() != "encryption_reference_mismatch" {
		t.Fatalf("stale encryption reference: doc=%v err=%v", doc != nil, err)
	}
}
