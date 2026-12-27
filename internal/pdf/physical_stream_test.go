package pdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func cbcTestCiphertext(key, plain []byte) []byte {
	iv := bytes.Repeat([]byte{0x31}, 16)
	out := append(bytes.Clone(iv), make([]byte, len(plain))...)
	c, _ := aes.NewCipher(key)
	cipher.NewCBCEncrypter(c, iv).CryptBlocks(out[16:], plain)
	return out
}

func TestPhysicalObjectStreamDecryption(t *testing.T) {
	plain := []byte("an authored object-stream payload")
	ref := Ref{Object: 258, Generation: 7}
	for _, method := range []string{"V2", "AESV2", "AESV3", "Identity"} {
		t.Run(method, func(t *testing.T) {
			key := []byte("0123456789abcdef")
			if method == "AESV3" {
				key = bytes.Repeat([]byte{0x61}, 32)
			}
			f := &SecurityFacts{V: presentSyntax(4), StmF: presentSyntax("TestCF"), CryptFilters: []CryptFilterFact{{Name: "TestCF", Method: presentSyntax(method)}}}
			var raw []byte
			if method == "Identity" {
				f.StmF = presentSyntax("Identity")
				raw = plain
			} else {
				objectKey := key
				if method != "AESV3" {
					material := append(bytes.Clone(key), []byte{2, 1, 0, 7, 0}...)
					if method == "AESV2" {
						material = append(material, []byte("sAlT")...)
					}
					h := md5.Sum(material)
					objectKey = h[:]
				}
				if method == "V2" {
					c, _ := rc4.NewCipher(objectKey)
					raw = make([]byte, len(plain))
					c.XORKeyStream(raw, plain)
				} else {
					padding := 16 - len(plain)%16
					raw = cbcTestCiphertext(objectKey, append(bytes.Clone(plain), bytes.Repeat([]byte{byte(padding)}, padding)...))
				}
			}
			got, err := decryptObjectStream(raw, key, ref, f)
			if err != nil || !bytes.Equal(got, plain) {
				t.Fatalf("decryption failed: %v", err)
			}
			if method == "V2" {
				f.V = presentSyntax(2)
				got, err = decryptObjectStream(raw, key, ref, f)
				if err != nil || !bytes.Equal(got, plain) {
					t.Fatal("legacy RC4 failed")
				}
			}
		})
	}
	if _, err := decryptObjectStream(plain, nil, ref, &SecurityFacts{}); err == nil {
		t.Fatal("missing key accepted")
	}
	if _, err := decryptObjectStream(plain, make([]byte, 16), ref, &SecurityFacts{V: presentSyntax(4), StmF: presentSyntax("Missing")}); err == nil {
		t.Fatal("missing crypt filter accepted")
	}
	for _, raw := range [][]byte{nil, make([]byte, 16), make([]byte, 31)} {
		if _, err := unpadCBC(raw, make([]byte, 16)); err == nil {
			t.Fatal("invalid CBC extent accepted")
		}
	}
	if _, err := unpadCBC(make([]byte, 32), make([]byte, 3)); err == nil {
		t.Fatal("invalid AES key accepted")
	}
	for _, padding := range []byte{0, 17, 2} {
		plain := make([]byte, 16)
		plain[15] = padding
		raw := cbcTestCiphertext(make([]byte, 16), plain)
		if _, err := unpadCBC(raw, make([]byte, 16)); err == nil {
			t.Fatal("invalid CBC padding accepted")
		}
	}
}

func TestPhysicalFilterControls(t *testing.T) {
	for _, d := range []types.Dict{
		{"Filter": types.Integer(1)},
		{"Filter": types.Name("DCTDecode")},
		{"Filter": types.Array{types.Integer(1)}},
		{"Filter": types.Array{types.Name("FlateDecode"), types.Name("ASCIIHexDecode")}, "DecodeParms": types.Dict{}},
		{"Filter": types.Name("FlateDecode"), "DecodeParms": types.Integer(1)},
		{"Filter": types.Name("FlateDecode"), "DecodeParms": types.Array{}},
		{"Filter": types.Name("FlateDecode"), "DecodeParms": types.Array{types.Integer(1)}},
		{"Filter": types.Name("FlateDecode"), "DecodeParms": types.Dict{"Predictor": types.Name("Other")}},
	} {
		if _, err := physicalFilters(d); err == nil {
			t.Fatal("invalid physical filter accepted")
		}
	}
	filters := types.Array{}
	for range 9 {
		filters = append(filters, types.Name("FlateDecode"))
	}
	if _, err := physicalFilters(types.Dict{"Filter": filters}); err == nil {
		t.Fatal("filter limit ignored")
	}
	if _, err := physicalFilters(types.Dict{"Filter": types.Array{types.Name("ASCIIHexDecode")}, "DecodeParms": types.Array{nil}}); err != nil {
		t.Fatal(err)
	}
	doc := assertPhysicalProof(t, pdftest.Catalog(pdftest.CatalogXMP))
	w := *doc.reader
	w.ctx = t.Context()
	w.nodes = 0
	got, err := w.decodePhysicalStream(types.Dict{"Filter": types.Name("ASCIIHexDecode")}, []byte("4142>"))
	if err != nil || string(got) != "AB" {
		t.Fatal("standard filter decode")
	}
	if _, err := w.decodePhysicalStream(types.Dict{"Filter": types.Name("FlateDecode")}, []byte("invalid flate")); err == nil {
		t.Fatal("invalid compressed bytes accepted")
	}
	w.nodes = w.limits.Nodes
	if _, err := w.decodePhysicalStream(types.Dict{}, nil); err == nil {
		t.Fatal("work limit ignored")
	}
}
