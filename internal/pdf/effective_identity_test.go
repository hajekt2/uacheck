package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

// The reference agrees with the xref generation, but the selected physical header still has generation zero.
func wrongPhysicalIdentity(t *testing.T, data []byte, object int, mismatch string) []byte {
	t.Helper()
	header := fmt.Appendf(nil, "%d 0 obj", object)
	offset := bytes.Index(data, header)
	if offset < 0 {
		t.Fatalf("fixture has no object %d", object)
	}
	switch mismatch {
	case "generation":
		data = bytes.ReplaceAll(data, fmt.Appendf(nil, "%d 0 R", object), fmt.Appendf(nil, "%d 1 R", object))
		before := fmt.Appendf(nil, "%010d 00000 n", offset)
		if !bytes.Contains(data, before) {
			t.Fatal("fixture has no classic xref entry")
		}
		return bytes.Replace(data, before, fmt.Appendf(nil, "%010d 00001 n", offset), 1)
	case "number":
		// Preserve the header width so offsets remain correct.
		other := object + 10
		if object < 10 {
			other = 9
		}
		return bytes.Replace(data, header, fmt.Appendf(nil, "%d 0 obj", other), 1)
	default:
		t.Fatal("unknown mismatch")
		return nil
	}
}

func TestEffectivePhysicalReferenceIdentity(t *testing.T) {
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[13] = "<< /Title 17 0 R >>"
	objects[14] = pdftest.Stream("/Type 22 0 R /Subtype /XML /Filter 18 0 R /DecodeParms 19 0 R", pdftest.CatalogXMP)
	objects = append(objects, "(Indirect title)", "/Crypt", "<< /Name 20 0 R >>", "/Identity", fmt.Sprint(len(pdftest.CatalogXMP)), "/Metadata")
	objects[14] = strings.Replace(objects[14], fmt.Sprintf("/Length %d", len(pdftest.CatalogXMP)), "/Length 21 0 R", 1)
	data := pdftest.SerializeWithInfo(objects, 14)
	for _, tc := range []struct {
		name   string
		object int
		info   bool
	}{
		{"Info", 14, true}, {"title", 17, true}, {"catalog", 1, false},
		{"Metadata", 15, false}, {"Filter", 18, false}, {"DecodeParms", 19, false},
		{"Crypt Name", 20, false}, {"Length", 21, false}, {"Type", 22, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A matching document must return bytes, including repeated cached reads.
			for _, mismatch := range []string{"matching", "generation", "number"} {
				t.Run(mismatch, func(t *testing.T) {
					input := data
					if mismatch != "matching" {
						input = wrongPhysicalIdentity(t, data, tc.object, mismatch)
					}
					doc, err := Read(t.Context(), input)
					if err != nil {
						t.Fatal(err)
					}
					if tc.name == "Length" {
						// decryptStreamContent/ensureStreamLength replaces this
						// source reference with a derived integer in the cache.
						sd := doc.reader.cpu.Table[15].Object.(types.StreamDict)
						sd.Dict["Length"] = types.Integer(len(pdftest.CatalogXMP))
						doc.reader.cpu.Table[15].Object = sd
					}
					for range 2 {
						var state SourceState
						var value []byte
						if tc.info {
							got, err := doc.EffectiveInfoString(t.Context(), "Title")
							if err != nil {
								t.Fatal(err)
							}
							state, value = got.State, got.Bytes
						} else {
							got, err := doc.EffectiveCatalogMetadata(t.Context())
							if err != nil {
								t.Fatal(err)
							}
							state, value = got.State, got.Bytes
						}
						if mismatch == "matching" {
							if state != StatePresent || len(value) == 0 {
								t.Fatalf("matching source refused: state=%s", state)
							}
						} else if state != StateUnsupported || value != nil {
							t.Fatalf("wrong physical identity returned state=%s bytes=%d", state, len(value))
						}
					}
				})
			}
		})
	}
}

func TestEffectiveCompressedReferenceIdentity(t *testing.T) {
	for _, flate := range []bool{false, true} {
		for _, mismatch := range []string{"matching", "member", "generation", "stream header", "stream filter", "stream crypt"} {
			t.Run(fmt.Sprintf("flate=%t/%s", flate, mismatch), func(t *testing.T) {
				data, err := pdftest.ObjectStreamTitle(flate, "7 0 R")
				if err != nil {
					t.Fatal(err)
				}
				if mismatch == "stream header" {
					data = bytes.Replace(data, []byte("4 0 obj"), []byte("4 1 obj"), 1)
				}
				doc, err := Read(t.Context(), data)
				if err != nil {
					t.Fatal(err)
				}
				// Select the real compressed string through its physical Info source.
				info, err := doc.reader.cpu.DereferenceDict(*types.NewIndirectRef(5, 0))
				if err != nil {
					t.Fatal(err)
				}
				switch mismatch {
				case "member":
					// Point at a different existing prolog slot while keeping the
					// cached string. Number-only lookup would still return it.
					index := 2
					doc.reader.cpu.Table[7].ObjectStreamInd = &index
				case "generation":
					generation := 1
					doc.reader.cpu.Table[7].Generation = &generation
					info["Title"] = *types.NewIndirectRef(7, 1)
				case "stream filter":
					osd := doc.reader.cpu.Table[4].Object.(types.ObjectStreamDict)
					osd.Dict["Filter"] = *types.NewIndirectRef(99, 0)
					doc.reader.cpu.Table[4].Object = osd
				case "stream crypt":
					osd := doc.reader.cpu.Table[4].Object.(types.ObjectStreamDict)
					osd.FilterPipeline = []types.PDFFilter{{Name: "Crypt", DecodeParms: types.Dict{"Name": types.Name("Unknown")}}}
					doc.reader.cpu.Table[4].Object = osd
				}
				for range 2 {
					got, err := doc.EffectiveInfoString(t.Context(), "Title")
					if err != nil {
						t.Fatal(err)
					}
					if mismatch == "matching" {
						if got.State != StatePresent || string(got.Bytes) != "source bytes" {
							t.Fatalf("matching compressed source refused: %+v", got)
						}
					} else if got.State != StateUnsupported || got.Bytes != nil {
						t.Fatalf("wrong compressed identity returned bytes: %+v", got)
					}
				}
			})
		}
	}
}
