package pdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"fmt"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Read only the declared extent. Never search for an endstream marker. The second
// result reports whether the marker proves that extent exactly (see endsExactly);
// white space and comments before the marker are accepted without that proof.
func (w *walker) physicalStream(l *objectRawLexer, d types.Dict) ([]byte, bool, error) {
	word, err := l.word()
	if err != nil || word != "stream" {
		return nil, false, fmt.Errorf("stream_keyword_invalid")
	}
	start := l.pos
	if start < len(l.data) && l.data[start] == '\r' {
		start++
		if start < len(l.data) && l.data[start] == '\n' {
			start++
		}
	} else if start < len(l.data) && l.data[start] == '\n' {
		start++
	} else {
		return nil, false, fmt.Errorf("stream_eol_invalid")
	}
	length, ok := d["Length"].(types.Integer)
	if !ok {
		if ref := objectRef(d["Length"]); ref != nil {
			value, known := w.linearizationStreamLength(objectRawNode{ref: ref})
			if !known {
				return nil, false, fmt.Errorf("stream_length_reference_unverified")
			}
			length = types.Integer(value)
		} else {
			return nil, false, fmt.Errorf("stream_length_not_integer")
		}
	}
	if length < 0 || int64(length) > w.limits.Bytes || int64(length) > int64(len(l.data)-start) {
		return nil, false, fmt.Errorf("stream_length_invalid")
	}
	end := start + int(length)
	tail := objectRawLexer{w: w, data: l.data[end:], skipNestedCharges: true}
	word, err = tail.word()
	if err != nil || word != "endstream" {
		return nil, false, fmt.Errorf("stream_extent_invalid")
	}
	word, err = tail.word()
	if err != nil || word != "endobj" {
		return nil, false, fmt.Errorf("stream_endobj_invalid")
	}
	return l.data[start:end], endsExactly(l.data[end:]), nil
}

// endsExactly reports whether endstream follows the payload directly or after one
// line ending: CR, LF or both. Anything else in between may belong to the payload.
// The parser's no-repair reading, which VerifyNoRepair requests, has the same rule.
func endsExactly(rest []byte) bool {
	rest = bytes.TrimPrefix(rest, []byte("\r"))
	rest = bytes.TrimPrefix(rest, []byte("\n"))
	return bytes.HasPrefix(rest, []byte("endstream"))
}

func physicalFilters(d types.Dict) ([]types.PDFFilter, error) {
	var names []types.Object
	switch v := d["Filter"].(type) {
	case nil:
		return nil, nil
	case types.Name:
		names = []types.Object{v}
	case types.Array:
		names = v
	default:
		return nil, fmt.Errorf("stream_filter_invalid")
	}
	if len(names) > 8 {
		return nil, fmt.Errorf("stream_filter_limit")
	}
	var parms []types.Object
	switch v := d["DecodeParms"].(type) {
	case nil:
		parms = make([]types.Object, len(names))
	case types.Dict:
		if len(names) != 1 {
			return nil, fmt.Errorf("stream_decode_parms_invalid")
		}
		parms = []types.Object{v}
	case types.Array:
		parms = v
	default:
		return nil, fmt.Errorf("stream_decode_parms_invalid")
	}
	if len(parms) != len(names) {
		return nil, fmt.Errorf("stream_decode_parms_invalid")
	}
	pipeline := make([]types.PDFFilter, 0, len(names))
	for i, o := range names {
		n, ok := o.(types.Name)
		if !ok {
			return nil, fmt.Errorf("stream_filter_invalid")
		}
		switch n {
		case "FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode":
		default:
			return nil, fmt.Errorf("stream_filter_unsupported")
		}
		var p types.Dict
		if parms[i] != nil {
			var ok bool
			p, ok = parms[i].(types.Dict)
			if !ok {
				return nil, fmt.Errorf("stream_decode_parms_invalid")
			}
			for _, v := range p {
				if _, ok := v.(types.Integer); !ok {
					return nil, fmt.Errorf("stream_decode_parms_invalid")
				}
			}
		}
		pipeline = append(pipeline, types.PDFFilter{Name: string(n), DecodeParms: p})
	}
	return pipeline, nil
}

func (w *walker) decodePhysicalStream(d types.Dict, raw []byte) ([]byte, error) {
	pipeline, err := physicalFilters(d)
	if err != nil {
		return nil, err
	}
	if err := w.budget(0); err != nil {
		return nil, err
	}
	sd := types.StreamDict{Dict: d, Raw: raw, FilterPipeline: pipeline}
	if err := sd.DecodeWithLimit(w.limits.Bytes); err != nil {
		return nil, fmt.Errorf("physical_stream_decode_failed")
	}
	if int64(len(sd.Content)) > w.limits.Bytes {
		return nil, fmt.Errorf("physical_stream_decode_limit")
	}
	return sd.Content, nil
}

func decryptObjectStream(raw, key []byte, ref Ref, f *SecurityFacts) ([]byte, error) {
	if f == nil {
		return raw, nil
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("object_stream_authentication_unavailable")
	}
	method := "V2"
	if *f.V.Value >= 4 {
		name := "Identity"
		if f.StmF.Value != nil {
			name = *f.StmF.Value
		}
		if name == "Identity" {
			return raw, nil
		}
		method = ""
		for _, c := range f.CryptFilters {
			if c.Name == name && c.Method.Value != nil {
				method = *c.Method.Value
			}
		}
	}
	if method == "AESV3" {
		return unpadCBC(raw, key)
	}
	if method != "V2" && method != "AESV2" {
		return nil, fmt.Errorf("object_stream_crypt_method_unsupported")
	}
	material := append(bytes.Clone(key), byte(ref.Object), byte(ref.Object>>8), byte(ref.Object>>16), byte(ref.Generation), byte(ref.Generation>>8))
	if method == "AESV2" {
		material = append(material, []byte("sAlT")...)
	}
	h := md5.Sum(material)
	objectKey := h[:min(len(key)+5, 16)]
	if method == "V2" {
		return rc4Bytes(objectKey, raw), nil
	}
	return unpadCBC(raw, objectKey)
}

func unpadCBC(raw, key []byte) ([]byte, error) {
	if len(raw) < 32 || len(raw)%16 != 0 {
		return nil, fmt.Errorf("object_stream_ciphertext_invalid")
	}
	c, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("object_stream_key_invalid")
	}
	plain := make([]byte, len(raw)-16)
	cipher.NewCBCDecrypter(c, raw[:16]).CryptBlocks(plain, raw[16:])
	n := int(plain[len(plain)-1])
	if n < 1 || n > 16 || !bytes.Equal(plain[len(plain)-n:], bytes.Repeat([]byte{byte(n)}, n)) {
		return nil, fmt.Errorf("object_stream_padding_invalid")
	}
	return plain[:len(plain)-n], nil
}
