package pdf

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestEffectiveFactsXRefKindsAndRevisions(t *testing.T) {
	classic := pdftest.Catalog(pdftest.CatalogXMP)
	stream, err := pdftest.ObjectStream(false)
	if err != nil {
		t.Fatal(err)
	}
	streamOffset, token, err := classicStartXRef(stream)
	if err != nil {
		t.Fatal(err)
	}
	streamDoc, err := Read(t.Context(), stream)
	if err != nil {
		t.Fatal(err)
	}
	var hybrid bytes.Buffer
	hybrid.Write(stream[:token])
	hybridXRef := hybrid.Len()
	hybrid.WriteString("xref\n0 1\n0000000000 65535 f \n")
	for _, id := range []int{2, 3, 4, 8} {
		entry := streamDoc.reader.cpu.Table[id]
		fmt.Fprintf(&hybrid, "%d 1\n%010d 00000 n \n", id, *entry.Offset)
	}
	fmt.Fprintf(&hybrid, "trailer\n<< /Size 9 /Root 1 0 R /XRefStm %d >>\nstartxref\n%d\n%%%%EOF\n", streamOffset, hybridXRef)
	old, _, err := classicStartXRef(classic)
	if err != nil {
		t.Fatal(err)
	}
	var increment bytes.Buffer
	increment.Write(classic)
	objectOffset := increment.Len()
	fmt.Fprintf(&increment, "1 0 obj\n%s\nendobj\n", pdftest.CatalogObjects(pdftest.CatalogXMP)[0])
	newXRef := increment.Len()
	fmt.Fprintf(&increment, "xref\n1 1\n%010d 00000 n \ntrailer\n<< /Size 17 /Root 1 0 R /Info 14 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", objectOffset, old, newXRef)
	for _, tc := range []struct {
		name                string
		data                []byte
		kind                string
		sections, revisions int
		objects             bool
	}{
		{"classic", classic, "classic", 1, 1, false},
		{"stream", stream, "stream", 1, 1, true},
		{"hybrid", hybrid.Bytes(), "hybrid", 2, 1, true},
		{"incremental", increment.Bytes(), "classic", 2, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Read(t.Context(), tc.data)
			if err != nil {
				t.Fatal(err)
			}
			f := doc.Facts
			if !f.RevisionChainPhysicallyVerified {
				t.Fatalf("physical proof failed: %s", f.RevisionChainReason)
			}
			if f.XRefKind != tc.kind || f.XRefSectionsSeen != tc.sections || f.RevisionsSeen == nil || *f.RevisionsSeen != tc.revisions || f.ObjectStreamsUsed != tc.objects || !f.XRefChainComplete || doc.Provenance.RevisionLineageKnown || f.Recovery.NoRepairReadVerified {
				t.Fatalf("facts %+v", f)
			}
		})
	}
}

func TestFactsIgnoreMarkersAndExposeIncompleteWalk(t *testing.T) {
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[13] = "<< /Title (startxref 7 %%EOF /Prev 1 /XRefStm 2) >>"
	doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Facts.XRefSectionsSeen != 1 || !doc.Facts.XRefChainComplete {
		t.Fatalf("marker-looking string changed facts: %+v", doc.Facts)
	}
	// A successfully recovered input can lack a strict terminal startxref. The
	// observation must remain incomplete, never a zero-revision proof.
	w := *doc.reader
	w.ctx = t.Context()
	w.checkInput = append(w.checkInput, []byte("trailing bytes")...)
	f, err := w.effectiveFacts()
	if err != nil || f.XRefChainComplete || f.RevisionsSeen != nil {
		t.Fatalf("incomplete walk %+v %v", f, err)
	}
	w.cpu.Read.Linearized = true
	w.checkInput = pdftest.SerializeWithInfo(objects, 14)
	f, err = w.effectiveFacts()
	if err != nil || !f.Linearized || f.RevisionsSeen != nil || f.XRefSectionsSeen != 1 {
		t.Fatalf("linearized revision uncertainty %+v %v", f, err)
	}
}

func TestMetadataStandardFilters(t *testing.T) {
	for _, name := range []string{"FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode", "Flate#44ecode", "LZW#44ecode", "ASCIIHex#44ecode", "ASCII85#44ecode", "RunLength#44ecode"} {
		t.Run(name, func(t *testing.T) {
			decodedName, err := types.DecodeName(name)
			if err != nil {
				t.Fatal(err)
			}
			codec, err := filter.NewFilter(decodedName, nil)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := codec.Encode(strings.NewReader(pdftest.CatalogXMP))
			if err != nil {
				t.Fatal(err)
			}
			payload, err := io.ReadAll(encoded)
			if err != nil {
				t.Fatal(err)
			}
			objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
			objects[14] = pdftest.Stream("/Ty#70e /Meta#64ata /Subt#79pe /X#4dL /Filt#65r /"+name, string(payload))
			doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.EffectiveCatalogMetadata(t.Context())
			if err != nil || got.State != StatePresent || !got.FilterPresent || string(got.Bytes) != pdftest.CatalogXMP {
				t.Fatalf("metadata %+v %v", got, err)
			}
			got.Bytes[0] = '!'
			again, err := doc.EffectiveCatalogMetadata(t.Context())
			if err != nil || string(again.Bytes) != pdftest.CatalogXMP {
				t.Fatal("metadata bytes alias parser state")
			}
		})
	}
}

func TestMetadataTypedStatesAndLimits(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  SourceState
	}{
		{"", StateMissing}, {"null", StateNull}, {"7", StateUnsupported}, {"15 0 R", StatePresent}, {"15 1 R", StateUnsupported},
	} {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[0] = strings.Replace(objects[0], " /Metadata 15 0 R", "", 1)
		if tc.value != "" {
			objects[0] = strings.TrimSuffix(objects[0], " >>") + " /Metadata " + tc.value + " >>"
		}
		doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
		if err != nil {
			t.Fatal(err)
		}
		got, err := doc.EffectiveCatalogMetadata(t.Context())
		if err != nil || got.State != tc.want {
			t.Fatalf("%s: %+v %v", tc.value, got, err)
		}
	}
	// A small compressed payload may expand beyond the 1 MiB metadata ceiling.
	payload := strings.Repeat("x", int(maxMetadataBytes)+1)
	codec, err := filter.NewFilter("FlateDecode", nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := codec.Encode(strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(encoded)
	if err != nil {
		t.Fatal(err)
	}
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode", string(b))
	doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.EffectiveCatalogMetadata(t.Context())
	if err != nil || got.State != StateUnsupported || len(got.Bytes) != 0 {
		t.Fatalf("expansion bypassed limit: %+v %v", got, err)
	}
	// The dependency bypasses limits for cached Content; the adapter must not.
	entry := doc.reader.cpu.Table[15]
	sd := entry.Object.(types.StreamDict)
	sd.Content = []byte(payload)
	entry.Object = sd
	got, err = doc.EffectiveCatalogMetadata(t.Context())
	if err != nil || got.State != StateUnsupported || len(got.Bytes) != 0 {
		t.Fatal("cached metadata bypassed limit")
	}
}

func TestEmptyPasswordDecryptionAndExplicitRefusals(t *testing.T) {
	for _, bits := range []int{0, 128, 256} {
		t.Run(fmt.Sprint(bits), func(t *testing.T) {
			var conf *model.Configuration
			if bits == 0 {
				conf = model.NewRC4Configuration("", "owned-fixture-owner", 128)
			} else {
				conf = model.NewAESConfiguration("", "owned-fixture-owner", bits)
			}
			var encrypted bytes.Buffer
			if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.Catalog(pdftest.CatalogXMP)), &encrypted, conf); err != nil {
				t.Fatal(err)
			}
			doc, err := Read(t.Context(), encrypted.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if doc.Facts.Encryption.State != "decrypted_empty_password" || doc.Facts.Encryption.Handler != "Standard" || doc.EncryptRef == nil {
				t.Fatalf("encryption %+v", doc.Facts.Encryption)
			}
			source, text, err := doc.InfoTextString(t.Context(), "Title")
			if err != nil || source.State != StatePresent || text.Text != "Original test document" {
				t.Fatalf("decrypted title %+v %+v %v", source, text, err)
			}
			metadata, err := doc.EffectiveCatalogMetadata(t.Context())
			if err != nil || metadata.State != StatePresent || string(metadata.Bytes) != pdftest.CatalogXMP {
				t.Fatalf("decrypted metadata %+v %v", metadata, err)
			}
		})
	}
	encrypted, err := pdftest.EncryptWithRC4Passwords(t.Context(), pdftest.Form(false), "required", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if doc, err := Read(t.Context(), encrypted); err == nil || doc != nil || !strings.Contains(err.Error(), "password_required") {
		t.Fatalf("password refusal %+v %v", doc, err)
	}
	// Unknown handler refuses before any plaintext or assessment is exposed.
	unknown := bytes.Replace(encrypted, []byte("/Standard"), []byte("/Other___"), 1)
	if bytes.Equal(unknown, encrypted) {
		t.Fatal("handler mutation missed")
	}
	if doc, err := Read(context.Background(), unknown); err == nil || doc != nil || !strings.Contains(err.Error(), "security_handler_or_encryption_unsupported") {
		t.Fatalf("handler refusal %+v %v", doc, err)
	}
}

func TestReaderEscapedNamesAndIndirectNull(t *testing.T) {
	for _, tc := range []struct {
		entry, info string
		state       SourceState
	}{
		{"/Metadat#61 null", "<< /Title null >>", StateNull},
		{"/Metadata 17 0 R", "<< /Title null >>", StateNull},
		{"/Metadata 15 0 R", "<< /Titl#65 null >>", StatePresent},
	} {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[0] = strings.Replace(objects[0], "/Metadata 15 0 R", tc.entry, 1)
		objects[13] = tc.info
		objects = append(objects, "null")
		doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
		if err != nil {
			t.Fatal(err)
		}
		metadata, err := doc.EffectiveCatalogMetadata(t.Context())
		if err != nil || metadata.State != tc.state {
			t.Fatalf("metadata %s: %+v %v", tc.entry, metadata, err)
		}
		info, err := doc.EffectiveInfoString(t.Context(), "Title")
		if err != nil || info.State != StateNull {
			t.Fatalf("Info %s: %+v %v", tc.info, info, err)
		}
	}
}

func TestMetadataFilterChainAndUnsupportedImage(t *testing.T) {
	payload := []byte(pdftest.CatalogXMP)
	for _, name := range []string{"FlateDecode", "ASCII85Decode"} {
		codec, err := filter.NewFilter(name, nil)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := codec.Encode(bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		payload, err = io.ReadAll(encoded)
		if err != nil {
			t.Fatal(err)
		}
	}
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter [/ASCII85Decode /FlateDecode]", string(payload))
	doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := doc.EffectiveCatalogMetadata(t.Context())
	if err != nil || metadata.State != StatePresent || string(metadata.Bytes) != pdftest.CatalogXMP {
		t.Fatalf("chained metadata %+v %v", metadata, err)
	}
	objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /DCTDecode", pdftest.CatalogXMP)
	doc, err = Read(t.Context(), pdftest.SerializeWithInfo(objects, 14))
	if err != nil {
		t.Fatal(err)
	}
	metadata, err = doc.EffectiveCatalogMetadata(t.Context())
	if err != nil || metadata.State != StateUnsupported || metadata.Diagnostic != "metadata_filter_unsupported" || len(metadata.Bytes) > 0 {
		t.Fatalf("opaque image filter treated as XML: %+v %v", metadata, err)
	}
}
