package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"ua1.dev/uacheck/internal/pdftest"
)

func TestSyntaxValuesPreservePhysicalStates(t *testing.T) {
	objects := pdftest.DocumentFlagObjects("/Probe null /Lang <656e> /MarkInfo << /Marked 6 0 R >>", "")
	objects = append(objects, "true")
	doc, err := Read(t.Context(), pdftest.SerializeWithInfo(objects, 5))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := doc.SyntaxObject(t.Context(), *doc.CatalogRef)
	if err != nil || catalog.Kind != "dictionary" {
		t.Fatalf("catalog %+v, %v", catalog, err)
	}
	if catalog.Dict["Absent"].Kind != "" || catalog.Dict["Probe"].Kind != "null" || catalog.Dict["Lang"].Kind != "string" || string(catalog.Dict["Lang"].Bytes) != "en" {
		t.Fatal("physical null/type/string distinction lost")
	}
	ref := catalog.Dict["MarkInfo"].Dict["Marked"]
	if ref.Kind != "reference" || ref.Ref == nil {
		t.Fatal("reference edge lost")
	}
	value, err := doc.SyntaxObject(t.Context(), *ref.Ref)
	if err != nil || value.Kind != "boolean" || !value.Boolean {
		t.Fatalf("indirect bool %+v, %v", value, err)
	}
	value, err = doc.SyntaxObject(t.Context(), Ref{Object: 6, Generation: 1})
	if err != nil || value.Kind != "unverified" {
		t.Fatal("wrong generation supplied a value")
	}
	b, known, err := doc.SyntaxStreamBytes(t.Context(), Ref{Object: 4})
	if err != nil || !known || len(b) != 0 {
		t.Fatal("empty stream lost")
	}
	trailers, err := doc.SyntaxTrailers(t.Context())
	if err != nil || len(trailers) != 1 || trailers[0].Dict["Root"].Kind != "reference" {
		t.Fatal("trailer source lost")
	}
}

func TestSyntaxDuplicateDecodedKeys(t *testing.T) {
	doc, err := Read(t.Context(), pdftest.SerializeWithInfo(pdftest.DocumentFlagObjects("", ""), 5))
	if err != nil {
		t.Fatal(err)
	}
	// Strict loading rejects duplicates in actual inputs. Independently test
	// the physical decoder so an upstream parser relaxation cannot hide them.
	w := *doc.reader
	w.ctx = t.Context()
	w.nodes = 0
	l := objectRawLexer{w: &w, data: []byte("<< /Probe null /Pr#6fbe true >>")}
	n, err := l.value(0)
	if err != nil {
		t.Fatal(err)
	}
	v, err := syntaxValue(&w, n, 0)
	if err != nil || !v.Duplicate {
		t.Fatal("duplicate decoded dictionary key lost")
	}
}

func TestSyntaxRejectsMismatchedPhysicalAndCompressedIdentity(t *testing.T) {
	data := pdftest.SerializeWithInfo(pdftest.DocumentFlagObjects("", ""), 5)
	data = bytes.Replace(data, []byte("5 0 obj"), []byte("9 0 obj"), 1)
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	v, err := doc.SyntaxObject(t.Context(), Ref{Object: 5})
	if err != nil || v.Kind != "unverified" {
		t.Fatal("physical mismatch supplied value")
	}
	data, err = pdftest.ObjectStreamTitle(true, "(Title)")
	if err != nil {
		t.Fatal(err)
	}
	doc, err = Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	v, err = doc.SyntaxObject(t.Context(), Ref{Object: 5})
	if err != nil || v.Kind != "dictionary" || string(v.Dict["Title"].Bytes) != "Title" {
		t.Fatalf("compressed dictionary %+v, %v", v, err)
	}
	data = bytes.Replace(data, []byte("4 0 obj"), []byte("9 0 obj"), 1)
	doc, err = Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	v, err = doc.SyntaxObject(t.Context(), Ref{Object: 5})
	if err != nil || v.Kind != "unverified" {
		t.Fatal("wrong enclosing stream supplied value")
	}
}

// TestSyntaxCachedValuesMatchFreshDocument reads every object of one synthetic
// PDF twice through a document whose parse cache fills on the first pass and
// serves the second, and once through a fresh document with an empty cache.
// All three reads must give the same value or error for every object.
func TestSyntaxCachedValuesMatchFreshDocument(t *testing.T) {
	objects := pdftest.DocumentFlagObjects("/Probe null /Lang <656e> /MarkInfo << /Marked 6 0 R >> /Pair [1 (x) /N]", "")
	objects = append(objects, "true")
	data := pdftest.SerializeWithInfo(objects, 5)
	cached, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	first := syntaxObjectsOf(t, cached)
	if len(cached.syntaxCache.values) != len(first) {
		t.Fatalf("first pass kept %d entries for %d objects", len(cached.syntaxCache.values), len(first))
	}
	second := syntaxObjectsOf(t, cached)
	fresh, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	want := syntaxObjectsOf(t, fresh)
	if len(want) == 0 {
		t.Fatal("the synthetic PDF has no objects to compare")
	}
	if !reflect.DeepEqual(first, want) || !reflect.DeepEqual(second, want) {
		t.Fatalf("cached syntax values differ from a fresh document:\nfirst=%+v\nsecond=%+v\nfresh=%+v", first, second, want)
	}
}

// TestSyntaxCacheSharesStoredValues pins the documented sharing contract of the
// syntax cache: a repeated SyntaxObject call returns the same map, slice and byte
// storage as the first call, and that storage holds the same values a fresh
// document parses. A change that copies on store or return must change this test.
func TestSyntaxCacheSharesStoredValues(t *testing.T) {
	objects := pdftest.DocumentFlagObjects("/Probe null /Lang <656e> /MarkInfo << /Marked 6 0 R >> /Pair [1 (x) /N]", "")
	objects = append(objects, "true")
	data := pdftest.SerializeWithInfo(objects, 5)
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	ref := *doc.CatalogRef
	first, err := doc.SyntaxObject(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	second, err := doc.SyntaxObject(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	want, err := fresh.SyntaxObject(t.Context(), *fresh.CatalogRef)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, want) || !reflect.DeepEqual(second, want) {
		t.Fatal("cached values differ from a fresh document")
	}
	if reflect.ValueOf(first.Dict).Pointer() != reflect.ValueOf(second.Dict).Pointer() {
		t.Fatal("repeated calls must share the stored dictionary map")
	}
	if &first.Keys[0] != &second.Keys[0] {
		t.Fatal("repeated calls must share the stored key slice")
	}
	if &first.Dict["Pair"].Array[0] != &second.Dict["Pair"].Array[0] {
		t.Fatal("repeated calls must share the stored array slice")
	}
	if &first.Dict["Lang"].Bytes[0] != &second.Dict["Lang"].Bytes[0] {
		t.Fatal("repeated calls must share the stored byte slice")
	}
}

// syntaxObjectResult is the value and error text one SyntaxObject call gives.
type syntaxObjectResult struct {
	value SyntaxValue
	err   string
}

// syntaxObjectsOf reads every live object of doc through SyntaxObject, in object
// order.
func syntaxObjectsOf(t *testing.T, doc *Document) []syntaxObjectResult {
	t.Helper()
	var results []syntaxObjectResult
	for _, object := range doc.Objects {
		if object.Free || object.Generation == nil {
			continue
		}
		value, err := doc.SyntaxObject(t.Context(), Ref{Object: object.Object, Generation: *object.Generation})
		result := syntaxObjectResult{value: value}
		if err != nil {
			result.err = err.Error()
		}
		results = append(results, result)
	}
	return results
}

// TestSyntaxObjectDecryptedStrings reads a Lang entry and an outline title from
// a real encrypted object. An empty user password keeps both the RC4 and the AES
// fixture readable without a password. The stored token still holds the written
// ciphertext spelling; only Bytes carries the decrypted value. A string slot the
// parser cannot pair stays unverified instead of falling back to ciphertext.
func TestSyntaxObjectDecryptedStrings(t *testing.T) {
	plain := pdftest.Serialize(graphObjects())
	for name, encrypt := range map[string]func([]byte) ([]byte, error){
		"RC4": func(data []byte) ([]byte, error) {
			return pdftest.EncryptWithRC4Passwords(t.Context(), data, "", "owner")
		},
		"AES": func(data []byte) ([]byte, error) {
			return pdftest.EncryptWithAESPasswords(t.Context(), data, "", "owner")
		},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := encrypt(plain)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			if doc.EncryptRef == nil {
				t.Fatal("fixture is not encrypted")
			}
			// Object 9 is the first outline item, written /Title <FEFF0041>.
			item, err := doc.SyntaxObject(t.Context(), Ref{Object: 9})
			if err != nil || item.Kind != "dictionary" {
				t.Fatalf("outline item %+v, %v", item, err)
			}
			title := item.Dict["Title"]
			if title.Kind != "string" || !bytes.Equal(title.Bytes, []byte{0xfe, 0xff, 0x00, 'A'}) {
				t.Fatalf("outline title bytes = %x", title.Bytes)
			}
			if len(title.Source) < 2 || title.Source[0] != '<' || title.Source[len(title.Source)-1] != '>' {
				t.Fatalf("stored spelling lost: %q", title.Source)
			}
			// Object 5 is a structure element, written /Lang (en).
			element, err := doc.SyntaxObject(t.Context(), Ref{Object: 5})
			if err != nil || string(element.Dict["Lang"].Bytes) != "en" {
				t.Fatalf("Lang = %q, %v", element.Dict["Lang"].Bytes, err)
			}
		})
	}
	// Simulate an unavailable decrypted string while keeping the physical source
	// intact. The pairing must report the slot unverified, never ciphertext.
	data, err := pdftest.EncryptWithRC4Passwords(t.Context(), plain, "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	doc.reader.cpu.Table[9].Object = types.Boolean(true)
	item, err := doc.SyntaxObject(t.Context(), Ref{Object: 9})
	if err != nil || item.Kind != "dictionary" || item.Dict["Title"].Kind != "unverified" {
		t.Fatalf("unpaired slot = %+v, %v", item.Dict["Title"], err)
	}
}

// TestSyntaxObjectUnavailableDecryptionStaysUnverified keeps an object whose
// decryption fails unverified. The table entry holds a lazy object-stream member
// whose decode reports an error, which is how the parser's Dereference fails on a
// real encrypted file. The raw syntax is still readable, so only the failure
// decides the value: it must never fall back to the stored ciphertext.
func TestSyntaxObjectUnavailableDecryptionStaysUnverified(t *testing.T) {
	data, err := pdftest.EncryptWithRC4Passwords(t.Context(), pdftest.Serialize(graphObjects()), "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.EncryptRef == nil {
		t.Fatal("fixture is not encrypted")
	}
	doc.reader.cpu.Table[9].Object = types.NewLazyObjectStreamObject(
		&types.ObjectStreamDict{Content: []byte{}}, 0, 0,
		func(context.Context, string) (types.Object, error) { return nil, errors.New("unavailable decryption") },
	)
	item, err := doc.SyntaxObject(t.Context(), Ref{Object: 9})
	if err != nil || item.Kind != "unverified" {
		t.Fatalf("failed decryption supplied %+v, %v", item, err)
	}
}

// TestSyntaxObjectCompressedMemberKeepsStreamBytes keeps an encrypted
// object-stream member's own bytes. The enclosing stream is already decrypted,
// so no pairing runs for the member. The parser value holds another string to
// prove it: only the stream supplies the plaintext, and a pairing against that
// value would put "wrong" in the slot.
func TestSyntaxObjectCompressedMemberKeepsStreamBytes(t *testing.T) {
	plain := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] /Lang (member) >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
	})
	// Authoring the file with object streams first and then encrypting that file
	// keeps the Pages entry compressed. Encrypting the flat file would not.
	conf := model.NewStatelessConfiguration()
	conf.Cmd = model.OPTIMIZE
	conf.WriteObjectStream, conf.WriteXRefStream = true, true
	cpu, err := api.ReadValidateAndOptimize(t.Context(), bytes.NewReader(plain), conf, nil)
	if err != nil {
		t.Fatal(err)
	}
	var staged bytes.Buffer
	if err := api.WriteContext(t.Context(), cpu, &staged); err != nil {
		t.Fatal(err)
	}
	data, err := pdftest.EncryptWithRC4Passwords(t.Context(), staged.Bytes(), "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.EncryptRef == nil {
		t.Fatal("fixture is not encrypted")
	}
	if entry := doc.reader.cpu.Table[2]; entry == nil || entry.ObjectStream == nil {
		t.Fatal("fixture lost the object stream")
	}
	doc.reader.cpu.Table[2].Object = types.StringLiteral("wrong")
	pages, err := doc.SyntaxObject(t.Context(), Ref{Object: 2})
	if err != nil || pages.Kind != "dictionary" {
		t.Fatalf("compressed member %+v, %v", pages, err)
	}
	lang := pages.Dict["Lang"]
	if lang.Kind != "string" || string(lang.Bytes) != "member" {
		t.Fatalf("compressed member Lang = %+v", lang)
	}
}

func zlibBytes(data []byte, finish bool) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write(data)
	if finish {
		_ = w.Close()
	} else {
		_ = w.Flush()
	}
	return buf.Bytes()
}

func ascii85Bytes(data []byte) []byte {
	var buf bytes.Buffer
	w := ascii85.NewEncoder(&buf)
	_, _ = w.Write(data)
	_ = w.Close()
	buf.WriteString("~>")
	return buf.Bytes()
}

// TestSyntaxStrictStreamBytes verifies that SyntaxStrictStreamBytes requires
// exact physical extent and complete bounded decoding on fresh data, does not
// mutate shared stream state or retain decoder buffers, preserves effective
// reference checks, indirect lengths, supported filters and encrypted forms,
// and cannot be masked by an earlier permissive SyntaxStreamBytes read.
func TestSyntaxStrictStreamBytes(t *testing.T) {
	const payload = "<xdp/>"
	flateFull := zlibBytes([]byte(payload), true)
	flateUnfinished := zlibBytes([]byte(payload), false)
	flateTrunc := flateFull[:len(flateFull)-2]
	hexFull := []byte(strings.ToUpper(hex.EncodeToString([]byte(payload))) + ">")
	hexNoEOD := hexFull[:len(hexFull)-1]
	hexFlateFull := []byte(strings.ToUpper(hex.EncodeToString(flateFull)) + ">")
	hexFlateUnfinished := []byte(strings.ToUpper(hex.EncodeToString(flateUnfinished)) + ">")
	a85Full := ascii85Bytes([]byte(payload))
	a85NoEOD := a85Full[:len(a85Full)-2]
	rleFull := append(append([]byte{byte(len(payload) - 1)}, payload...), 0x80)
	rleNoEOD := rleFull[:len(rleFull)-1]
	// Valid LZW with initial CLEAR (256), 'A' (65), EOD (257) and a truncated counterpart without EOD.
	lzwFull := []byte{0x80, 0x10, 0x60, 0x20}
	lzwNoEOD := []byte{0x80, 0x10, 0x40}

	makeDoc := func(t *testing.T, streamObj string, extra ...string) *Document {
		t.Helper()
		objs := append([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /S 4 0 R >> >> >>",
			streamObj,
		}, extra...)
		doc, err := Read(t.Context(), pdftest.Serialize(objs))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	rawObj := func(dict, length string, body []byte) string {
		return fmt.Sprintf("<< %s /Length %s >>\nstream\n%s\nendstream", dict, length, body)
	}

	t.Run("supported filters intact and incomplete", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			dict   string
			body   []byte
			want   string
			strict bool
		}{
			{"plain", "", []byte(payload), payload, true},
			{"empty plain", "", nil, "", true},
			{"flate intact", "/Filter /FlateDecode", flateFull, payload, true},
			{"flate unfinished", "/Filter /FlateDecode", flateUnfinished, "", false},
			{"flate truncated checksum", "/Filter /FlateDecode", flateTrunc, "", false},
			{"flate empty", "/Filter /FlateDecode", nil, "", false},
			{"asciihex intact", "/Filter /ASCIIHexDecode", hexFull, payload, true},
			{"asciihex missing eod", "/Filter /ASCIIHexDecode", hexNoEOD, "", false},
			{"ascii85 intact", "/Filter /ASCII85Decode", a85Full, payload, true},
			{"ascii85 missing eod", "/Filter /ASCII85Decode", a85NoEOD, "", false},
			{"runlength intact", "/Filter /RunLengthDecode", rleFull, payload, true},
			{"runlength missing eod", "/Filter /RunLengthDecode", rleNoEOD, "", false},
			{"lzw intact", "/Filter /LZWDecode", lzwFull, "A", true},
			{"lzw missing eod", "/Filter /LZWDecode", lzwNoEOD, "", false},
			{"chained asciihex flate intact", "/Filter [/ASCIIHexDecode /FlateDecode]", hexFlateFull, payload, true},
			{"chained asciihex flate unfinished", "/Filter [/ASCIIHexDecode /FlateDecode]", hexFlateUnfinished, "", false},
			{"unsupported filter", "/Filter /DCTDecode", []byte(payload), "", false},
			{"crypt filter", "/Filter /Crypt", []byte(payload), "", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				doc := makeDoc(t, rawObj(tc.dict, fmt.Sprint(len(tc.body)), tc.body))
				got, known, err := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4})
				if tc.strict {
					if err != nil || !known || string(got) != tc.want {
						t.Fatalf("got=%q known=%v err=%v, want %q", got, known, err, tc.want)
					}
					// Strict decode must not retain decoder buffers on the shared stream dict.
					if sd, ok := doc.reader.cpu.Table[4].Object.(types.StreamDict); ok && len(sd.FilterPipeline) > 0 && sd.Content != nil {
						t.Fatalf("shared stream dict retained decoded Content (%d bytes)", len(sd.Content))
					}
				} else if known || got != nil {
					t.Fatalf("incomplete stream returned got=%q known=%v err=%v", got, known, err)
				}
			})
		}
	})

	t.Run("permissive read cannot mask incomplete input", func(t *testing.T) {
		for name, tc := range map[string]struct {
			obj  string
			want string
		}{
			"shortened length":         {rawObj("", fmt.Sprint(len(payload)), []byte(payload+"extra")), payload},
			"unfinished flate":         {rawObj("/Filter /FlateDecode", fmt.Sprint(len(flateUnfinished)), flateUnfinished), payload},
			"truncated flate checksum": {rawObj("/Filter /FlateDecode", fmt.Sprint(len(flateTrunc)), flateTrunc), payload},
			"missing asciihex eod":     {rawObj("/Filter /ASCIIHexDecode", fmt.Sprint(len(hexNoEOD)), hexNoEOD), payload},
			"missing runlength eod":    {rawObj("/Filter /RunLengthDecode", fmt.Sprint(len(rleNoEOD)), rleNoEOD), payload},
			"missing lzw eod":          {rawObj("/Filter /LZWDecode", fmt.Sprint(len(lzwNoEOD)), lzwNoEOD), "A"},
		} {
			t.Run(name, func(t *testing.T) {
				doc := makeDoc(t, tc.obj)
				// Permissive read keeps its existing behavior and succeeds with the prefix.
				perm, permKnown, permErr := doc.SyntaxStreamBytes(t.Context(), Ref{Object: 4})
				if permErr != nil || !permKnown || string(perm) != tc.want {
					t.Fatalf("permissive read changed: got=%q known=%v err=%v", perm, permKnown, permErr)
				}
				// Even if a prior caller cached repaired Content on the shared stream entry,
				// the strict reader must decode fresh data and still refuse incomplete input.
				sd := doc.reader.cpu.Table[4].Object.(types.StreamDict)
				sd.Content = bytes.Clone(perm)
				doc.reader.cpu.Table[4].Object = sd

				strict, strictKnown, _ := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4})
				if strictKnown || strict != nil {
					t.Fatalf("strict read masked by prior permissive read: got=%q known=%v", strict, strictKnown)
				}
				// Permissive read remains unaffected after the strict read.
				perm2, permKnown2, permErr2 := doc.SyntaxStreamBytes(t.Context(), Ref{Object: 4})
				if permErr2 != nil || !permKnown2 || string(perm2) != tc.want {
					t.Fatalf("permissive read altered after strict read: got=%q known=%v err=%v", perm2, permKnown2, permErr2)
				}
			})
		}
	})

	t.Run("indirect lengths and effective reference checks", func(t *testing.T) {
		intact := makeDoc(t, rawObj("/Filter /FlateDecode", "5 0 R", flateFull), fmt.Sprint(len(flateFull)))
		got, known, err := intact.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4})
		if err != nil || !known || string(got) != payload {
			t.Fatalf("indirect length intact: got=%q known=%v err=%v", got, known, err)
		}
		short := makeDoc(t, rawObj("", "5 0 R", []byte(payload+"extra")), fmt.Sprint(len(payload)))
		if got, known, _ := short.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
			t.Fatalf("indirect length shortened returned %q", got)
		}
		staleFilter := makeDoc(t, rawObj("/Filter 5 1 R", fmt.Sprint(len(flateFull)), flateFull), "/FlateDecode")
		if got, known, _ := staleFilter.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
			t.Fatalf("stale filter reference returned %q", got)
		}
		external := makeDoc(t, rawObj("/FFilter /FlateDecode", fmt.Sprint(len(payload)), []byte(payload)))
		if got, known, _ := external.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
			t.Fatalf("external FFilter returned %q", got)
		}
		nullF := makeDoc(t, rawObj("/F null", fmt.Sprint(len(payload)), []byte(payload)))
		if got, known, _ := nullF.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
			t.Fatalf("null F returned %q", got)
		}
	})

	t.Run("encrypted streams", func(t *testing.T) {
		plain := pdftest.Serialize([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /A 4 0 R /B 5 0 R >> >> >>",
			rawObj("/Filter /FlateDecode", fmt.Sprint(len(flateFull)), flateFull),
			rawObj("/Filter /FlateDecode", fmt.Sprint(len(flateUnfinished)), flateUnfinished),
		})
		for name, encrypt := range map[string]func(context.Context, []byte, string, string) ([]byte, error){
			"RC4": pdftest.EncryptWithRC4Passwords,
			"AES": pdftest.EncryptWithAESPasswords,
		} {
			t.Run(name, func(t *testing.T) {
				enc, err := encrypt(t.Context(), plain, "", "owner")
				if err != nil {
					t.Fatal(err)
				}
				doc, err := Read(t.Context(), enc)
				if err != nil {
					t.Fatal(err)
				}
				got, known, err := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4})
				if err != nil || !known || string(got) != payload {
					t.Fatalf("encrypted intact flate: got=%q known=%v err=%v", got, known, err)
				}
				if got, known, _ := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 5}); known || got != nil {
					t.Fatalf("encrypted unfinished flate returned %q", got)
				}
			})
		}
	})

	t.Run("byte limits", func(t *testing.T) {
		exact := strings.Repeat("a", int(maxMetadataBytes))
		exactFlate := zlibBytes([]byte(exact), true)
		overFlate := zlibBytes([]byte(exact+"x"), true)
		doc := makeDoc(t, rawObj("/Filter /FlateDecode", fmt.Sprint(len(exactFlate)), exactFlate))
		got, known, err := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4})
		if err != nil || !known || len(got) != int(maxMetadataBytes) {
			t.Fatalf("exact limit: len=%d known=%v err=%v", len(got), known, err)
		}
		docOver := makeDoc(t, rawObj("/Filter /FlateDecode", fmt.Sprint(len(overFlate)), overFlate))
		if got, known, _ := docOver.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
			t.Fatalf("over limit returned %d bytes", len(got))
		}
	})

	t.Run("filter order and DecodeParms proved from syntax", func(t *testing.T) {
		pngValid := []byte(strings.ToUpper(hex.EncodeToString(zlibBytes(append([]byte{0}, payload...), true))) + ">")
		pngMissing := []byte(strings.ToUpper(hex.EncodeToString(flateFull)) + ">")
		// TIFF Predictor 2 with Colors=1, BPC=8, Columns=len(payload): store horizontal differences.
		tiffPayload := make([]byte, len(payload))
		tiffPayload[0] = payload[0]
		for i := 1; i < len(payload); i++ {
			tiffPayload[i] = payload[i] - payload[i-1]
		}
		tiffFlate := zlibBytes(tiffPayload, true)

		// Valid cases: direct, indirect DecodeParms array, indirect Predictor/Columns/Colors/BPC,
		// indirect dict in array, single-element Filter array with dict or array, TIFF Predictor 2,
		// indirect Filter array/elements, empty Filter array with null/empty DecodeParms, null param value.
		for _, tc := range []struct {
			name  string
			dict  string
			body  []byte
			extra []string
			want  string
		}{
			{
				name: "inline png predictor",
				dict: fmt.Sprintf("/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms [null << /Predictor 10 /Columns %d >>]", len(payload)),
				body: pngValid,
				want: payload,
			},
			{
				name:  "indirect decode parms array",
				dict:  "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 5 0 R",
				body:  pngValid,
				extra: []string{fmt.Sprintf("[null << /Predictor 10 /Columns %d >>]", len(payload))},
				want:  payload,
			},
			{
				name:  "indirect predictor and columns and colors and bpc",
				dict:  "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms [null << /Predictor 5 0 R /Columns 6 0 R /Colors 7 0 R /BitsPerComponent 8 0 R >>]",
				body:  pngValid,
				extra: []string{"10", fmt.Sprint(len(payload)), "1", "8"},
				want:  payload,
			},
			{
				name:  "indirect dict inside indirect array",
				dict:  "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 5 0 R",
				body:  pngValid,
				extra: []string{"[null 6 0 R]", fmt.Sprintf("<< /Predictor 7 0 R /Columns %d >>", len(payload)), "10"},
				want:  payload,
			},
			{
				name:  "single filter array with dict decode parms",
				dict:  "/Filter [/FlateDecode] /DecodeParms 5 0 R",
				body:  tiffFlate,
				extra: []string{fmt.Sprintf("<< /Predictor 2 /Columns %d >>", len(payload))},
				want:  payload,
			},
			{
				name:  "single filter name with indirect tiff predictor",
				dict:  fmt.Sprintf("/Filter /FlateDecode /DecodeParms << /Predictor 5 0 R /Columns %d /Colors null >>", len(payload)),
				body:  tiffFlate,
				extra: []string{"2"},
				want:  payload,
			},
			{
				name:  "indirect filter array and elements",
				dict:  "/Filter 5 0 R /DecodeParms 8 0 R",
				body:  pngValid,
				extra: []string{"[6 0 R 7 0 R]", "/ASCIIHexDecode", "/FlateDecode", fmt.Sprintf("[null << /Predictor 10 /Columns %d >>]", len(payload))},
				want:  payload,
			},
			{
				name: "empty filter array with empty decode parms array",
				dict: "/Filter [] /DecodeParms []",
				body: []byte(payload),
				want: payload,
			},
			{
				name: "null filter with null decode parms",
				dict: "/Filter null /DecodeParms null",
				body: []byte(payload),
				want: payload,
			},
		} {
			t.Run("valid/"+tc.name, func(t *testing.T) {
				doc := makeDoc(t, rawObj(tc.dict, fmt.Sprint(len(tc.body)), tc.body), tc.extra...)
				got, known, err := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4})
				if err != nil || !known || string(got) != tc.want {
					t.Fatalf("got=%q known=%v err=%v, want %q", got, known, err, tc.want)
				}
			})
		}

		// Malformed/unprovable cases must return unreadable, never silently default.
		for _, tc := range []struct {
			name  string
			dict  string
			body  []byte
			extra []string
		}{
			{"indirect array missing png row byte", "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 5 0 R", pngMissing, []string{fmt.Sprintf("[null << /Predictor 10 /Columns %d >>]", len(payload))}},
			{"indirect predictor missing png row byte", fmt.Sprintf("/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms [null << /Predictor 5 0 R /Columns %d >>]", len(payload)), pngMissing, []string{"10"}},
			{"mismatched indirect parms array length", "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 5 0 R", hexFlateFull, []string{"[null]"}},
			{"dict parms for multi-filter array", "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms << /Predictor 1 >>", hexFlateFull, nil},
			{"array parms for single-name filter", "/Filter /FlateDecode /DecodeParms [<< /Predictor 1 >>]", flateFull, nil},
			{"non-null parms without filter", "/DecodeParms << /Predictor 1 >>", []byte(payload), nil},
			{"non-null parms with empty filter array", "/Filter [] /DecodeParms << /Predictor 1 >>", []byte(payload), nil},
			{"non-empty parms on asciihex", "/Filter /ASCIIHexDecode /DecodeParms << /Predictor 1 >>", hexFull, nil},
			{"earlychange on flate", "/Filter /FlateDecode /DecodeParms << /EarlyChange 0 >>", flateFull, nil},
			{"invalid earlychange 2 on lzw", "/Filter /LZWDecode /DecodeParms << /EarlyChange 2 >>", lzwFull, nil},
			{"unsupported predictor 10 on lzw", "/Filter /LZWDecode /DecodeParms << /Predictor 5 0 R >>", lzwFull, []string{"10"}},
			{"invalid predictor 0 on flate", "/Filter /FlateDecode /DecodeParms << /Predictor 0 >>", flateFull, nil},
			{"invalid predictor 3 on flate", "/Filter /FlateDecode /DecodeParms << /Predictor 3 >>", flateFull, nil},
			{"invalid colors 0", "/Filter /FlateDecode /DecodeParms << /Predictor 1 /Colors 0 >>", flateFull, nil},
			{"invalid bpc 3", "/Filter /FlateDecode /DecodeParms << /Predictor 1 /BitsPerComponent 3 >>", flateFull, nil},
			{"invalid columns 0", "/Filter /FlateDecode /DecodeParms << /Predictor 1 /Columns 0 >>", flateFull, nil},
			{"unknown parameter key", "/Filter /FlateDecode /DecodeParms << /Extra 1 >>", flateFull, nil},
			{"non-integer predictor", "/Filter /FlateDecode /DecodeParms << /Predictor (10) >>", flateFull, nil},
			{"real predictor", "/Filter /FlateDecode /DecodeParms << /Predictor 10.0 >>", flateFull, nil},
			{"duplicate key in indirect parms", "/Filter /FlateDecode /DecodeParms 5 0 R", flateFull, []string{"<< /Predictor 10 /Predictor 1 >>"}},
			{"cycle in indirect parms", "/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 5 0 R", hexFlateFull, []string{"5 0 R"}},
			{"cycle in indirect predictor", "/Filter /FlateDecode /DecodeParms << /Predictor 5 0 R >>", flateFull, []string{"5 0 R"}},
			{"abbreviated filter alias", "/Filter /Fl", flateFull, nil},
		} {
			t.Run("reject/"+tc.name, func(t *testing.T) {
				doc := makeDoc(t, rawObj(tc.dict, fmt.Sprint(len(tc.body)), tc.body), tc.extra...)
				if got, known, _ := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
					t.Fatalf("unprovable parameters returned got=%q known=%v", got, known)
				}
			})
		}

		// Prior permissive read (even with cached Content) on dropped indirect DecodeParms
		// must not mask malformed PNG-predicted input, and permissive read stays unchanged.
		for name, tc := range map[string]struct {
			dict  string
			extra []string
		}{
			"indirect parms array": {"/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 5 0 R", []string{fmt.Sprintf("[null << /Predictor 10 /Columns %d >>]", len(payload))}},
			"indirect predictor":   {fmt.Sprintf("/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms [null << /Predictor 5 0 R /Columns %d >>]", len(payload)), []string{"10"}},
		} {
			t.Run("permissive/"+name, func(t *testing.T) {
				doc := makeDoc(t, rawObj(tc.dict, fmt.Sprint(len(pngMissing)), pngMissing), tc.extra...)
				perm, permKnown, permErr := doc.SyntaxStreamBytes(t.Context(), Ref{Object: 4})
				if permErr != nil || !permKnown || string(perm) != payload {
					t.Fatalf("permissive read = %q known=%v err=%v", perm, permKnown, permErr)
				}
				sd := doc.reader.cpu.Table[4].Object.(types.StreamDict)
				sd.Content = bytes.Clone(perm)
				doc.reader.cpu.Table[4].Object = sd

				if got, known, _ := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
					t.Fatalf("strict read masked by prior permissive read: got=%q known=%v", got, known)
				}
			})
		}

		// Cancellation during indirect DecodeParms resolution propagates cleanly and retries.
		doc := makeDoc(t, rawObj("/Filter [/ASCIIHexDecode /FlateDecode] /DecodeParms 5 0 R", fmt.Sprint(len(pngValid)), pngValid),
			fmt.Sprintf("[null << /Predictor 10 /Columns %d >>]", len(payload)))
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if got, known, err := doc.SyntaxStrictStreamBytes(canceled, Ref{Object: 4}); !errors.Is(err, context.Canceled) || known || got != nil {
			t.Fatalf("canceled = %q known=%v err=%v", got, known, err)
		}
		if got, known, err := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); err != nil || !known || string(got) != payload {
			t.Fatalf("retry after cancel = %q known=%v err=%v", got, known, err)
		}
	})

	t.Run("ascii85 lexical rules and trailing data after EOD", func(t *testing.T) {
		a85WithPDFWS := append(append([]byte(nil), a85Full[:2]...), '\x00', '\t', '\n', '\x0c', '\r', ' ')
		a85WithPDFWS = append(a85WithPDFWS, a85Full[2:]...)
		a85WithControl := append(append([]byte(nil), a85Full[:2]...), 0x01)
		a85WithControl = append(a85WithControl, a85Full[2:]...)
		// Valid edge groups: 0x00000000 ('z'), 0xFFFFFFFF ('s8W-!'), 1-byte 0xFF ('rn'), 3-byte 0xFFFFFF ('s8W-').
		for _, tc := range []struct {
			name string
			dict string
			body []byte
			want []byte
		}{
			{"ascii85 pdf whitespace and CRLF", "/Filter /ASCII85Decode", append(a85WithPDFWS, '\r', '\n'), []byte(payload)},
			{"ascii85 z group", "/Filter /ASCII85Decode", []byte("z~>"), []byte{0, 0, 0, 0}},
			{"ascii85 max 5-char group", "/Filter /ASCII85Decode", []byte("s8W-!~>"), []byte{0xff, 0xff, 0xff, 0xff}},
			{"ascii85 max 2-char partial", "/Filter /ASCII85Decode", []byte("rr~>"), []byte{0xff}},
			{"ascii85 max 3-char partial", "/Filter /ASCII85Decode", []byte("s8N~>"), []byte{0xff, 0xff}},
			{"ascii85 max 4-char partial", "/Filter /ASCII85Decode", []byte("s8W*~>"), []byte{0xff, 0xff, 0xff}},
			{"flate trailing LF", "/Filter /FlateDecode", append(bytes.Clone(flateFull), '\n'), []byte(payload)},
			{"flate trailing CR", "/Filter /FlateDecode", append(bytes.Clone(flateFull), '\r'), []byte(payload)},
			{"flate trailing CRLF", "/Filter /FlateDecode", append(bytes.Clone(flateFull), '\r', '\n'), []byte(payload)},
			{"asciihex trailing LF", "/Filter /ASCIIHexDecode", append(bytes.Clone(hexFull), '\n'), []byte(payload)},
			{"runlength trailing CRLF", "/Filter /RunLengthDecode", append(bytes.Clone(rleFull), '\r', '\n'), []byte(payload)},
			{"lzw trailing LF", "/Filter /LZWDecode", append(bytes.Clone(lzwFull), '\n'), []byte("A")},
		} {
			t.Run("valid/"+tc.name, func(t *testing.T) {
				doc := makeDoc(t, rawObj(tc.dict, fmt.Sprint(len(tc.body)), tc.body))
				got, known, err := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4})
				if err != nil || !known || !bytes.Equal(got, tc.want) {
					t.Fatalf("got=%x known=%v err=%v, want %x", got, known, err, tc.want)
				}
			})
		}

		for _, tc := range []struct {
			name string
			dict string
			body []byte
		}{
			{"ascii85 control byte 0x01", "/Filter /ASCII85Decode", a85WithControl},
			{"ascii85 vertical tab 0x0b", "/Filter /ASCII85Decode", append(append([]byte(nil), a85Full[:2]...), 0x0b, a85Full[2], '~', '>')},
			{"ascii85 5-char overflow", "/Filter /ASCII85Decode", []byte(`s8W-"~>`)},
			{"ascii85 2-char partial overflow", "/Filter /ASCII85Decode", []byte("s8~>")},
			{"ascii85 4-char partial overflow", "/Filter /ASCII85Decode", []byte("s8W-~>")},
			{"ascii85 z mid-group", "/Filter /ASCII85Decode", []byte("!z~>")},
			{"ascii85 1-char partial group", "/Filter /ASCII85Decode", []byte("!~>")},
			{"ascii85 trailing second payload", "/Filter /ASCII85Decode", append(bytes.Clone(a85Full), a85Full...)},
			{"ascii85 intermediate control byte", "/Filter [/FlateDecode /ASCII85Decode]", zlibBytes(a85WithControl, true)},
			{"flate trailing second payload", "/Filter /FlateDecode", append(bytes.Clone(flateFull), flateFull...)},
			{"flate two trailing LFs", "/Filter /FlateDecode", append(bytes.Clone(flateFull), '\n', '\n')},
			{"flate trailing space", "/Filter /FlateDecode", append(bytes.Clone(flateFull), ' ')},
			{"asciihex trailing second payload", "/Filter /ASCIIHexDecode", append(bytes.Clone(hexFull), hexFull...)},
			{"runlength trailing second payload", "/Filter /RunLengthDecode", append(bytes.Clone(rleFull), rleFull...)},
			{"lzw trailing second payload", "/Filter /LZWDecode", append(bytes.Clone(lzwFull), lzwFull...)},
			{"chained inner flate trailing payload", "/Filter [/ASCIIHexDecode /FlateDecode]", []byte(strings.ToUpper(hex.EncodeToString(append(bytes.Clone(flateFull), flateFull...))) + ">")},
		} {
			t.Run("reject/"+tc.name, func(t *testing.T) {
				doc := makeDoc(t, rawObj(tc.dict, fmt.Sprint(len(tc.body)), tc.body))
				if got, known, _ := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
					t.Fatalf("malformed/excess stream returned got=%q known=%v", got, known)
				}
			})
		}

		// Permissive SyntaxStreamBytes still accepts control byte and trailing Flate payload,
		// and calling it first (even with cached Content) must not mask SyntaxStrictStreamBytes.
		for name, tc := range map[string]struct {
			dict string
			body []byte
		}{
			"ascii85 control byte": {"/Filter /ASCII85Decode", a85WithControl},
			"double flate":         {"/Filter /FlateDecode", append(bytes.Clone(flateFull), flateFull...)},
			"double asciihex":      {"/Filter /ASCIIHexDecode", append(bytes.Clone(hexFull), hexFull...)},
		} {
			t.Run("permissive/"+name, func(t *testing.T) {
				doc := makeDoc(t, rawObj(tc.dict, fmt.Sprint(len(tc.body)), tc.body))
				perm, permKnown, permErr := doc.SyntaxStreamBytes(t.Context(), Ref{Object: 4})
				if permErr != nil || !permKnown || string(perm) != payload {
					t.Fatalf("permissive read = %q known=%v err=%v", perm, permKnown, permErr)
				}
				sd := doc.reader.cpu.Table[4].Object.(types.StreamDict)
				sd.Content = bytes.Clone(perm)
				doc.reader.cpu.Table[4].Object = sd
				if got, known, _ := doc.SyntaxStrictStreamBytes(t.Context(), Ref{Object: 4}); known || got != nil {
					t.Fatalf("strict read masked by prior permissive read: got=%q known=%v", got, known)
				}
			})
		}
	})
}
