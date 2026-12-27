package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"ua1.dev/uacheck/internal/pdftest"
)

func zlibCompress(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngUpEncode(data []byte) []byte {
	// Predictor 12 (PNG Up), Colors 1, BitsPerComponent 8, Columns 1:
	// each 1-byte row is prefixed by filter byte 2 (Up) and delta from previous byte.
	out := make([]byte, 0, len(data)*2)
	var prev byte
	for _, b := range data {
		out = append(out, 2, b-prev)
		prev = b
	}
	return out
}

func asciiHexEncode(t *testing.T, data []byte) []byte {
	t.Helper()
	codec, err := filter.NewFilter("ASCIIHexDecode", nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := codec.Encode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := out.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func ascii85Encode(t *testing.T, data []byte) []byte {
	t.Helper()
	codec, err := filter.NewFilter("ASCII85Decode", nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := codec.Encode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := out.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func strictMetaPDF(streamObj string, extra ...string) []byte {
	objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
	objects[14] = streamObj
	objects = append(objects, extra...)
	return pdftest.SerializeWithInfo(objects, 14)
}

func rawStreamObj(dict string, payload []byte) string {
	return "<< " + dict + " >>\nstream\n" + string(payload) + "\nendstream"
}

func TestStrictMetadataStreamSevenReproductionsRefused(t *testing.T) {
	xmp := []byte(pdftest.CatalogXMP)
	fl := zlibCompress(t, xmp)
	for _, tc := range []struct {
		name     string
		stream   string
		wantDiag string
	}{
		{"Length 9999 on valid packet", rawStreamObj("/Type /Metadata /Subtype /XML /Length 9999", xmp), "metadata_extent_unproven"},
		{"Length -5 on valid packet", rawStreamObj("/Type /Metadata /Subtype /XML /Length -5", xmp), "metadata_extent_unproven"},
		{"Length 5 plain", rawStreamObj("/Type /Metadata /Subtype /XML /Length 5", xmp), "metadata_extent_unproven"},
		{"Length 10 Flate", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length 10", fl), "metadata_extent_unproven"},
		{"truncated zlib final 4 bytes stripped", rawStreamObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length %d", len(fl)-4), fl[:len(fl)-4]), "metadata_decode_failed"},
		{"zlib with trailing XXXXX", rawStreamObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length %d", len(fl)+5), append(bytes.Clone(fl), []byte("XXXXX")...)), "metadata_decode_failed"},
		{"invalid ASCII85 overflow uuuuu~>", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 7", []byte("uuuuu~>")), "metadata_decode_failed"},
		{"invalid ASCII85 boundary overflow s8W-\"~>", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 7", []byte("s8W-\"~>")), "metadata_decode_failed"},
		{"invalid ASCII85 single-char final group a~>", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 3", []byte("a~>")), "metadata_decode_failed"},
		{"invalid ASCII85 out-of-range digit v~>", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 3", []byte("v~>")), "metadata_decode_failed"},
		{"invalid ASCII85 mid-group z", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 7", []byte("aazaa~>")), "metadata_decode_failed"},
		{"invalid ASCII85 missing EOD", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 10", []byte("9999999999")), "metadata_decode_failed"},
		{"invalid ASCII85 trailing garbage", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length 11", []byte("99999~>XXXX")), "metadata_decode_failed"},
		{"invalid ASCIIHex bad digit GG>", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCIIHexDecode /Length 3", []byte("GG>")), "metadata_decode_failed"},
		{"invalid ASCIIHex missing EOD", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCIIHexDecode /Length 4", []byte("4142")), "metadata_decode_failed"},
		{"invalid ASCIIHex trailing garbage", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /ASCIIHexDecode /Length 9", []byte("4142>XXXX")), "metadata_decode_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Read(t.Context(), strictMetaPDF(tc.stream))
			if err != nil {
				t.Fatal(err)
			}
			got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
			if err != nil || ok || got != nil || diag != tc.wantDiag {
				t.Errorf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v), want (nil, false, %q, nil)", len(got), ok, diag, err, tc.wantDiag)
			}
		})
	}

	// ISO 32000-1 7.4.3: '9'-'!' = 24, so each 5-tuple "99999" evaluates to
	// 1,267,729,464 (0x4b900438) < 2^32-1, and "s8W-!" evaluates to 2^32-1
	// (0xffffffff). Both are valid ASCII85 that decode to exact binary bytes
	// (which then fail XML parsing, not filter decoding).
	for _, tc := range []struct {
		name string
		raw  string
		want []byte
	}{
		{"valid ASCII85 9999999999~>", "9999999999~>", []byte{0x4b, 0x90, 0x04, 0x38, 0x4b, 0x90, 0x04, 0x38}},
		{"valid ASCII85 max uint32 s8W-!~>", "s8W-!~>", []byte{0xff, 0xff, 0xff, 0xff}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := rawStreamObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode /Length %d", len(tc.raw)), []byte(tc.raw))
			doc, err := Read(t.Context(), strictMetaPDF(stream))
			if err != nil {
				t.Fatal(err)
			}
			got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
			if err != nil || !ok || diag != "" || !bytes.Equal(got, tc.want) {
				t.Errorf("StrictMetadataStreamBytes = (%x, ok=%t, diag=%q, err=%v), want (%x, true, \"\", nil)", got, ok, diag, err, tc.want)
			}
		})
	}
}

// Prior EffectiveCatalogMetadata callers outside the three conformance rules
// retain their existing behavior while StrictMetadataStreamBytes refuses
// unproven/repaired streams.
func TestEffectiveCatalogMetadataPreservedAlongsideStrict(t *testing.T) {
	xmp := []byte(pdftest.CatalogXMP)
	fl := zlibCompress(t, xmp)
	stream := rawStreamObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length %d", len(fl)+5), append(bytes.Clone(fl), []byte("XXXXX")...))
	doc, err := Read(t.Context(), strictMetaPDF(stream))
	if err != nil {
		t.Fatal(err)
	}
	eff, err := doc.EffectiveCatalogMetadata(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if eff.State != StatePresent || !bytes.Equal(eff.Bytes, xmp) {
		t.Errorf("EffectiveCatalogMetadata = (state=%v, len=%d), want preserved permissive read", eff.State, len(eff.Bytes))
	}
	if got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15}); err != nil || ok || got != nil || diag != "metadata_decode_failed" {
		t.Errorf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v), want metadata_decode_failed", len(got), ok, diag, err)
	}
}

func TestStrictMetadataStreamPositiveControls(t *testing.T) {
	xmp := []byte(pdftest.CatalogXMP)
	fl := zlibCompress(t, xmp)
	predFl := zlibCompress(t, pngUpEncode(xmp))
	hexData := asciiHexEncode(t, xmp)
	a85Data := ascii85Encode(t, xmp)

	for _, tc := range []struct {
		name   string
		stream string
		extra  []string
	}{
		{"plain direct Length", pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP), nil},
		{"plain indirect Length", rawStreamObj("/Type /Metadata /Subtype /XML /Length 17 0 R", xmp), []string{fmt.Sprint(len(xmp))}},
		{"indirect Subtype /XML", pdftest.Stream("/Type /Metadata /Subtype 17 0 R", pdftest.CatalogXMP), []string{"/XML"}},
		{"intact FlateDecode", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode", string(fl)), nil},
		{"intact FlateDecode indirect Length", rawStreamObj("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Length 17 0 R", fl), []string{fmt.Sprint(len(fl))}},
		{"intact FlateDecode with Predictor 12", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 1 >>", string(predFl)), nil},
		{"intact FlateDecode indirect DecodeParms and Predictor", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode /DecodeParms 17 0 R", string(predFl)), []string{"<< /Predictor 18 0 R /Columns 1 /Colors null >>", "12"}},
		{"intact ASCIIHexDecode", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /ASCIIHexDecode", string(hexData)), nil},
		{"intact ASCII85Decode", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /ASCII85Decode", string(a85Data)), nil},
		{"Crypt default Identity", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt", pdftest.CatalogXMP), nil},
		{"Crypt explicit Identity", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /Identity >>", pdftest.CatalogXMP), nil},
		{"Crypt array Identity parms", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms [<< /Name /Identity >>]", pdftest.CatalogXMP), nil},
		{"Crypt indirect Identity", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name 17 0 R >>", pdftest.CatalogXMP), []string{"/Identity"}},
		{"Crypt Identity then FlateDecode", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter [/Crypt /FlateDecode] /DecodeParms [<< /Name /Identity >> null]", string(fl)), nil},
		{"Crypt Identity then FlateDecode with Predictor", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter [/Crypt /FlateDecode] /DecodeParms [<< /Name /Identity >> << /Predictor 12 /Columns 1 >>]", string(predFl)), nil},
		{"Crypt Identity then ASCIIHexDecode", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter [/Crypt /ASCIIHexDecode] /DecodeParms [<< /Name /Identity >> null]", string(hexData)), nil},
		{"unrelated duplicate key tolerated", pdftest.Stream("/Type /Metadata /Subtype /XML /Other 1 /Other 2", pdftest.CatalogXMP), nil},
		{"duplicate Type tolerated when unencrypted", pdftest.Stream("/Type /Metadata /Type /Other /Subtype /XML", pdftest.CatalogXMP), nil},
		{"direct F null treated as omitted", pdftest.Stream("/Type /Metadata /Subtype /XML /F null", pdftest.CatalogXMP), nil},
		{"indirect F null treated as omitted", pdftest.Stream("/Type /Metadata /Subtype /XML /F 17 0 R", pdftest.CatalogXMP), []string{"null"}},
		{"FFilter without F ignored", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter /FlateDecode", pdftest.CatalogXMP), nil},
		{"FDecodeParms without F ignored", pdftest.Stream("/Type /Metadata /Subtype /XML /FDecodeParms << /Predictor 12 >>", pdftest.CatalogXMP), nil},
		{"F null with FFilter ignored", pdftest.Stream("/Type /Metadata /Subtype /XML /F null /FFilter /FlateDecode", pdftest.CatalogXMP), nil},
		{"undefined indirect FFilter without F ignored", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter 99 0 R", pdftest.CatalogXMP), nil},
		{"cyclic indirect FFilter without F ignored", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter 17 0 R", pdftest.CatalogXMP), []string{"18 0 R", "17 0 R"}},
		{"duplicate FFilter without F ignored", pdftest.Stream("/Type /Metadata /Subtype /XML /FFilter /FlateDecode /FFilter /ASCIIHexDecode", pdftest.CatalogXMP), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Read(t.Context(), strictMetaPDF(tc.stream, tc.extra...))
			if err != nil {
				t.Fatal(err)
			}
			got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
			if err != nil || !ok || diag != "" || !bytes.Equal(got, xmp) {
				t.Errorf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v), want exact XMP", len(got), ok, diag, err)
			}
		})
	}
}

func TestStrictMetadataStreamRefusalsAndLimits(t *testing.T) {
	xmp := []byte(pdftest.CatalogXMP)
	fl := zlibCompress(t, xmp)
	overLimit := bytes.Repeat([]byte(" "), int(maxMetadataBytes)+1)
	overLimitFlate := zlibCompress(t, overLimit)

	for _, tc := range []struct {
		name     string
		stream   string
		extra    []string
		wantDiag string
	}{
		{"over 1 MiB uncompressed", pdftest.Stream("/Type /Metadata /Subtype /XML", string(overLimit)), nil, "metadata_byte_limit"},
		{"over 1 MiB Flate decompressed", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode", string(overLimitFlate)), nil, "metadata_byte_limit"},
		{"unsupported filter DCTDecode", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /DCTDecode", pdftest.CatalogXMP), nil, "metadata_filter_unsupported"},
		{"external stream F", pdftest.Stream("/Type /Metadata /Subtype /XML /F (ext.xmp)", ""), nil, "external_metadata_stream"},
		{"indirect external stream F", pdftest.Stream("/Type /Metadata /Subtype /XML /F 17 0 R", ""), []string{"(ext.xmp)"}, "external_metadata_stream"},
		{"cyclic indirect F", pdftest.Stream("/Type /Metadata /Subtype /XML /F 17 0 R", pdftest.CatalogXMP), []string{"18 0 R", "17 0 R"}, "metadata_unreadable"},
		{"Crypt second in chain", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter [/FlateDecode /Crypt] /DecodeParms [null << /Name /Identity >>]", string(fl)), nil, "metadata_crypt_filter_unsupported"},
		{"Crypt undefined name", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /NonIdentity >>", pdftest.CatalogXMP), nil, "metadata_crypt_filter_unsupported"},
		{"Crypt null name", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name null >>", pdftest.CatalogXMP), nil, "metadata_crypt_filter_unsupported"},
		{"Crypt wrong parameter Type", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Type /Other /Name /Identity >>", pdftest.CatalogXMP), nil, "metadata_crypt_filter_unsupported"},
		{"Crypt null parameter Type", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Type null /Name /Identity >>", pdftest.CatalogXMP), nil, "metadata_crypt_filter_unsupported"},
		{"Crypt unknown parameter key", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /Identity /Extra 1 >>", pdftest.CatalogXMP), nil, "metadata_crypt_filter_unsupported"},
		{"Crypt Identity + truncated Flate", rawStreamObj(fmt.Sprintf("/Type /Metadata /Subtype /XML /Filter [/Crypt /FlateDecode] /DecodeParms [<< /Name /Identity >> null] /Length %d", len(fl)-4), fl[:len(fl)-4]), nil, "metadata_decode_failed"},
		{"invalid Predictor 99", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode /DecodeParms << /Predictor 99 >>", string(fl)), nil, "metadata_filter_unproven"},
		{"duplicate Filter key", pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /FlateDecode /Filter /FlateDecode", string(fl)), nil, "duplicate_key"},
		{"duplicate Length key", fmt.Sprintf("<< /Type /Metadata /Subtype /XML /Length %d /Length %d >>\nstream\n%s\nendstream", len(xmp), len(xmp), pdftest.CatalogXMP), nil, "duplicate_key"},
		{"stale indirect Subtype ref", pdftest.Stream("/Type /Metadata /Subtype 17 1 R", pdftest.CatalogXMP), []string{"/XML"}, "metadata_extent_unproven"},
		{"stale indirect Length ref", rawStreamObj("/Type /Metadata /Subtype /XML /Length 17 1 R", xmp), []string{fmt.Sprint(len(xmp))}, "metadata_extent_unproven"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Read(t.Context(), strictMetaPDF(tc.stream, tc.extra...))
			if err != nil {
				t.Fatal(err)
			}
			got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
			if err != nil || ok || got != nil || diag != tc.wantDiag {
				t.Errorf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v), want (nil, false, %q, nil)", len(got), ok, diag, err, tc.wantDiag)
			}
		})
	}
}

func TestStrictMetadataStreamEncryptionAndXFAContract(t *testing.T) {
	// 1. Encrypted AES-128 & AES-256 with default and named StdCF crypt filter.
	for _, bits := range []int{128, 256} {
		for _, withCrypt := range []bool{false, true} {
			name := fmt.Sprintf("AES-%d-crypt=%t", bits, withCrypt)
			t.Run(name, func(t *testing.T) {
				objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
				if withCrypt {
					objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /StdCF >>", pdftest.CatalogXMP)
				}
				var encrypted bytes.Buffer
				conf := model.NewAESConfiguration("", "owned-fixture-owner", bits)
				if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.SerializeWithInfo(objects, 14)), &encrypted, conf); err != nil {
					t.Fatal(err)
				}
				doc, err := Read(t.Context(), encrypted.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
				if err != nil || !ok || diag != "" || string(got) != pdftest.CatalogXMP {
					t.Fatalf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v)", len(got), ok, diag, err)
				}
			})
		}
	}

	// 2. V4 EncryptMetadata=false: without explicit Crypt and with explicit /Crypt /Identity pass plaintext;
	// explicit non-Identity /Crypt /TestCF overrides EncryptMetadata=false (ISO 32000-1 7.6.5) and returns
	// metadata_crypt_filter_unsupported rather than accepting ciphertext as XML.
	t.Run("EncryptMetadata=false no Crypt passes plaintext", func(t *testing.T) {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML", pdftest.CatalogXMP)
		encryption := "<< /Filter /Standard /V 4 /R 4 /Length 128 /P -4 /CF << /StdCF << /CFM /AESV2 /Length 16 >> >> /StmF /Identity /StrF /Identity /EncryptMetadata false" +
			" /O <1111111111111111111111111111111111111111111111111111111111111111> /U <2af3ccf774d562dc59abc906dbcf9cd500000000000000000000000000000000> >>"
		objects = append(objects, encryption)
		trailer := "/Info 14 0 R /Encrypt 17 0 R /ID [<22222222222222222222222222222222> <22222222222222222222222222222222>]"
		data := bytes.Replace(pdftest.SerializeWithInfo(objects, 14), []byte("/Info 14 0 R"), []byte(trailer), 1)
		doc, err := Read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
		if err != nil || !ok || diag != "" || string(got) != pdftest.CatalogXMP {
			t.Fatalf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v)", len(got), ok, diag, err)
		}
	})
	t.Run("EncryptMetadata=false explicit Identity passes plaintext", func(t *testing.T) {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /Identity >>", pdftest.CatalogXMP)
		encryption := "<< /Filter /Standard /V 4 /R 4 /Length 128 /P -4 /CF << /StdCF << /CFM /AESV2 /Length 16 >> >> /StmF /Identity /StrF /Identity /EncryptMetadata false" +
			" /O <1111111111111111111111111111111111111111111111111111111111111111> /U <2af3ccf774d562dc59abc906dbcf9cd500000000000000000000000000000000> >>"
		objects = append(objects, encryption)
		trailer := "/Info 14 0 R /Encrypt 17 0 R /ID [<22222222222222222222222222222222> <22222222222222222222222222222222>]"
		data := bytes.Replace(pdftest.SerializeWithInfo(objects, 14), []byte("/Info 14 0 R"), []byte(trailer), 1)
		doc, err := Read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
		if err != nil || !ok || diag != "" || string(got) != pdftest.CatalogXMP {
			t.Fatalf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v)", len(got), ok, diag, err)
		}
	})
	t.Run("EncryptMetadata=false explicit non-Identity TestCF refused", func(t *testing.T) {
		doc, err := Read(t.Context(), plaintextCryptMetadata("<< /CFM /AESV2 /Length 16 >>"))
		if err != nil {
			t.Fatal(err)
		}
		got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
		if err != nil || ok || got != nil || diag != "metadata_crypt_filter_unsupported" {
			t.Fatalf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v), want metadata_crypt_filter_unsupported", len(got), ok, diag, err)
		}
	})
	t.Run("EncryptMetadata=false invalid CFM None", func(t *testing.T) {
		doc, err := Read(t.Context(), plaintextCryptMetadata("<< /CFM /None /Length 16 >>"))
		if err != nil {
			t.Fatal(err)
		}
		got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
		if err != nil || ok || got != nil || diag != "metadata_crypt_filter_unsupported" {
			t.Fatalf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v)", len(got), ok, diag, err)
		}
	})
	// 2b. RC4 V2 R3 (ISO 32000-1 Table 21: EncryptMetadata only applies when V >= 4).
	t.Run("RC4 V2 R3 normal encrypted metadata decrypts cleanly", func(t *testing.T) {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		var encrypted bytes.Buffer
		conf := model.NewRC4Configuration("", "owned-fixture-owner", 128)
		if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.SerializeWithInfo(objects, 14)), &encrypted, conf); err != nil {
			t.Fatal(err)
		}
		// Convert V4/R4 RC4 to V2/R3 in place (preserving xref offsets).
		raw := bytes.Replace(encrypted.Bytes(), []byte("/R 4"), []byte("/R 3"), 1)
		raw = bytes.Replace(raw, []byte("/V 4"), []byte("/V 2"), 1)
		doc, err := Read(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
		if err != nil || !ok || diag != "" || string(got) != pdftest.CatalogXMP {
			t.Fatalf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v)", len(got), ok, diag, err)
		}
	})
	t.Run("RC4 V2 R3 with EncryptMetadata false never returns ciphertext as XML", func(t *testing.T) {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		var encrypted bytes.Buffer
		conf := model.NewRC4Configuration("", "owned-fixture-owner", 128)
		if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.SerializeWithInfo(objects, 14)), &encrypted, conf); err != nil {
			t.Fatal(err)
		}
		// Convert V4/R4 RC4 to V2/R3 and replace the V4-only /CF dict with
		// /EncryptMetadata false padded with spaces to the exact same byte length
		// (and blank out /StmF and /StrF), keeping every xref offset intact.
		raw := bytes.Replace(encrypted.Bytes(), []byte("/R 4"), []byte("/R 3"), 1)
		raw = bytes.Replace(raw, []byte("/V 4"), []byte("/V 2"), 1)
		blank := func(b, pat []byte) []byte {
			return bytes.Replace(b, pat, bytes.Repeat([]byte(" "), len(pat)), 1)
		}
		raw = blank(raw, []byte("/StmF /StdCF"))
		raw = blank(raw, []byte("/StrF /StdCF"))
		cfAt := bytes.Index(raw, []byte("/CF"))
		if cfAt < 0 {
			t.Fatal("missing /CF in RC4 encrypt dict")
		}
		// Find matching end of nested /CF << /StdCF << ... >> >>.
		depth, end := 0, -1
		for i := cfAt; i+1 < len(raw); i++ {
			if raw[i] == '<' && raw[i+1] == '<' {
				depth++
				i++
			} else if raw[i] == '>' && raw[i+1] == '>' {
				depth--
				i++
				if depth == 0 {
					end = i + 1
					break
				}
			}
		}
		if end < 0 {
			t.Fatal("unterminated /CF dict in RC4 encrypt dict")
		}
		repl := []byte("/EncryptMetadata false")
		span := end - cfAt
		if len(repl) > span {
			t.Fatalf("replacement longer than /CF span: %d > %d", len(repl), span)
		}
		padded := append(repl, bytes.Repeat([]byte(" "), span-len(repl))...)
		patched := append(append(bytes.Clone(raw[:cfAt]), padded...), raw[end:]...)
		doc, err := Read(t.Context(), patched)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Facts.Encryption.Security == nil || doc.Facts.Encryption.Security.V.Value == nil || *doc.Facts.Encryption.Security.V.Value != 2 {
			t.Fatalf("expected V=2 security facts, got %+v", doc.Facts.Encryption.Security)
		}
		got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		// Either cleanly decrypted to exact XMP or refused as decode failure;
		// must NEVER return raw ciphertext as ok=true.
		if ok {
			if string(got) != pdftest.CatalogXMP {
				t.Fatalf("returned non-XMP bytes (ciphertext!) as ok=true: len=%d", len(got))
			}
		} else if diag != "metadata_decode_failed" {
			t.Fatalf("unexpected diag=%q, want metadata_decode_failed", diag)
		}
	})

	// 3. Duplicate Type is refused when encrypted (security-relevant under EncryptMetadata=false).
	t.Run("duplicate Type refused when encrypted", func(t *testing.T) {
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[14] = pdftest.Stream("/Type /Metadata /Type /Other /Subtype /XML", pdftest.CatalogXMP)
		encryption := "<< /Filter /Standard /V 4 /R 4 /Length 128 /P -4 /CF << /StdCF << /CFM /AESV2 /Length 16 >> >> /StmF /Identity /StrF /Identity /EncryptMetadata false" +
			" /O <1111111111111111111111111111111111111111111111111111111111111111> /U <2af3ccf774d562dc59abc906dbcf9cd500000000000000000000000000000000> >>"
		objects = append(objects, encryption)
		trailer := "/Info 14 0 R /Encrypt 17 0 R /ID [<22222222222222222222222222222222> <22222222222222222222222222222222>]"
		data := bytes.Replace(pdftest.SerializeWithInfo(objects, 14), []byte("/Info 14 0 R"), []byte(trailer), 1)
		doc, err := Read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
		if err != nil || ok || got != nil || diag != "duplicate_key" {
			t.Fatalf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v), want duplicate_key", len(got), ok, diag, err)
		}
	})

	// 4. XFA contract preserved: SyntaxStrictStreamBytes still refuses Crypt Identity,
	// unrelated duplicate keys, and /F null.
	t.Run("SyntaxStrictStreamBytes keeps XFA Crypt, duplicate, and F null refusal", func(t *testing.T) {
		for _, stream := range []string{
			pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt /DecodeParms << /Name /Identity >>", pdftest.CatalogXMP),
			pdftest.Stream("/Type /Metadata /Subtype /XML /Other 1 /Other 2", pdftest.CatalogXMP),
			pdftest.Stream("/Type /Metadata /Subtype /XML /F null", pdftest.CatalogXMP),
		} {
			doc, err := Read(t.Context(), strictMetaPDF(stream))
			if err != nil {
				t.Fatal(err)
			}
			got, ok, err := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 15})
			if err != nil || ok || got != nil {
				t.Errorf("SyntaxStrictStreamBytes accepted restricted stream: ok=%t err=%v", ok, err)
			}
		}
	})

	// 5. Cancellation and timeout with real canceling contexts (closing Done())
	// must propagate context errors instead of returning non-error refusals.
	t.Run("canceled context", func(t *testing.T) {
		doc, err := Read(t.Context(), pdftest.Catalog(pdftest.CatalogXMP))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, _, _, err := doc.StrictMetadataStreamBytes(ctx, Ref{Object: 15}); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	})

	t.Run("timeout mid-flight on Crypt and encrypted indirect Type", func(t *testing.T) {
		var extraKeys strings.Builder
		for i := range 4000 {
			fmt.Fprintf(&extraKeys, " /K%d %d", i, i)
		}
		cryptStream := pdftest.Stream("/Type /Metadata /Subtype /XML /Filter /Crypt"+extraKeys.String()+" /DecodeParms << /Name /Identity >>", pdftest.CatalogXMP)
		cryptPDF := strictMetaPDF(cryptStream)

		// Encrypted (EncryptMetadata=false) with an indirect /Type chain and many unrelated keys.
		encObjects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		encObjects[14] = pdftest.Stream("/Type 18 0 R /Subtype /XML"+extraKeys.String(), pdftest.CatalogXMP)
		encryption := "<< /Filter /Standard /V 4 /R 4 /Length 128 /P -4 /CF << /StdCF << /CFM /AESV2 /Length 16 >> >> /StmF /Identity /StrF /Identity /EncryptMetadata false" +
			" /O <1111111111111111111111111111111111111111111111111111111111111111> /U <2af3ccf774d562dc59abc906dbcf9cd500000000000000000000000000000000> >>"
		encObjects = append(encObjects, encryption)
		for i := range 20 {
			encObjects = append(encObjects, fmt.Sprintf("%d 0 R", 19+i))
		}
		encObjects = append(encObjects, "/Metadata")
		trailer := "/Info 14 0 R /Encrypt 17 0 R /ID [<22222222222222222222222222222222> <22222222222222222222222222222222>]"
		encPDF := bytes.Replace(pdftest.SerializeWithInfo(encObjects, 14), []byte("/Info 14 0 R"), []byte(trailer), 1)

		for _, tc := range []struct {
			name string
			data []byte
		}{
			{"Crypt Identity with 4000 keys", cryptPDF},
			{"encrypted EncryptMetadata=false with indirect Type chain", encPDF},
		} {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := Read(t.Context(), tc.data)
				if err != nil {
					t.Fatal(err)
				}
				t0 := time.Now()
				got, ok, diag, err := doc.StrictMetadataStreamBytes(context.Background(), Ref{Object: 15})
				baseline := time.Since(t0)
				if err != nil || !ok || diag != "" || string(got) != pdftest.CatalogXMP {
					t.Fatalf("baseline = (len=%d, ok=%t, diag=%q, err=%v)", len(got), ok, diag, err)
				}
				hitTimeout := false
				steps := 25
				for i := range steps {
					d := time.Duration(i+1) * max(baseline/time.Duration(steps), time.Microsecond)
					ctx, cancel := context.WithTimeout(context.Background(), d)
					got, ok, diag, err := doc.StrictMetadataStreamBytes(ctx, Ref{Object: 15})
					cancel()
					if err != nil {
						if !errors.Is(err, context.DeadlineExceeded) {
							t.Fatalf("timeout %v: err = %v, want DeadlineExceeded", d, err)
						}
						hitTimeout = true
						// Immediate retry with live context must succeed cleanly.
						rGot, rOK, rDiag, rErr := doc.StrictMetadataStreamBytes(context.Background(), Ref{Object: 15})
						if rErr != nil || !rOK || rDiag != "" || string(rGot) != pdftest.CatalogXMP {
							t.Fatalf("retry after timeout %v = (len=%d, ok=%t, diag=%q, err=%v)", d, len(rGot), rOK, rDiag, rErr)
						}
						continue
					}
					if !ok || diag != "" || string(got) != pdftest.CatalogXMP {
						t.Fatalf("timeout %v swallowed cancellation: (len=%d, ok=%t, diag=%q, err=%v)", d, len(got), ok, diag, err)
					}
				}
				if !hitTimeout {
					// Guarantee at least one real timeout hit with 1ns deadline.
					ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
					time.Sleep(time.Millisecond)
					_, ok, diag, err := doc.StrictMetadataStreamBytes(ctx, Ref{Object: 15})
					cancel()
					if !errors.Is(err, context.DeadlineExceeded) || ok || diag != "" {
						t.Fatalf("expired timeout = (ok=%t, diag=%q, err=%v), want DeadlineExceeded", ok, diag, err)
					}
				}
			})
		}
	})
}

// When the trailers do not prove which encryption dictionary is in force, that is why
// the stream is not decrypted, and not a crypt filter of a dictionary that may be the
// wrong one.
func TestStrictMetadataStreamBytesUnverifiedEncryption(t *testing.T) {
	const unverified, unsupported = "encryption_dictionary_unverified", "metadata_crypt_filter_unsupported"
	refused := func(t *testing.T, doc *Document, want string) {
		t.Helper()
		got, ok, diag, err := doc.StrictMetadataStreamBytes(t.Context(), Ref{Object: 15})
		if err != nil || ok || got != nil || diag != want {
			t.Errorf("StrictMetadataStreamBytes = (len=%d, ok=%t, diag=%q, err=%v), want %q", len(got), ok, diag, err, want)
		}
	}
	const crypt = " /Filter /Crypt /DecodeParms << /Name /StdCF >>"
	encrypted := func(t *testing.T, entries string) []byte {
		t.Helper()
		objects := pdftest.CatalogObjects(pdftest.CatalogXMP)
		objects[14] = pdftest.Stream("/Type /Metadata /Subtype /XML"+entries, pdftest.CatalogXMP)
		var out bytes.Buffer
		if err := api.Encrypt(t.Context(), bytes.NewReader(pdftest.SerializeWithInfo(objects, 14)), &out, model.NewAESConfiguration("", "owned-fixture-owner", 128)); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	for entries, data := range map[string][]byte{"": encrypted(t, ""), " and named filter": encrypted(t, crypt)} {
		for name, damaged := range map[string][]byte{
			"bytes before the file": append([]byte("junk\n"), data...),
			"xref entry":            bytes.Replace(data, []byte("65535 f"), []byte("99999 f"), 1),
		} {
			t.Run(name+entries, func(t *testing.T) {
				doc, err := Read(t.Context(), damaged)
				if err != nil {
					t.Fatal(err)
				}
				if security := doc.Facts.Encryption.Security; security.SourceVerified || security.V.Value != nil {
					t.Fatalf("the dictionary is known: %+v", security)
				}
				refused(t, doc, unverified)
			})
		}
	}
	// These dictionaries were read, but another one may be in force.
	for name, tc := range map[string]struct {
		method string
		change func(*Document)
	}{
		"filter that is not StmF": {"AESV2", func(*Document) {}},
		"method not supported":    {"None", func(*Document) {}},
		"version unknown":         {"AESV2", func(d *Document) { d.Facts.Encryption.Security.V.Value = nil }},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := Read(t.Context(), plaintextCryptMetadata("<< /CFM /"+tc.method+" /Length 16 >>"))
			if err != nil {
				t.Fatal(err)
			}
			tc.change(doc)
			refused(t, doc, unsupported)
			doc.Facts.Encryption.Security.SourceVerified = false
			refused(t, doc, unverified)
		})
	}
}
