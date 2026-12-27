package pdf

import (
	"bytes"
	"context"
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// refuseUnreadEncryption refuses a file whose encryption the parser left out. The
// parser follows Encrypt only through a reference and takes the file as not
// encrypted otherwise, so every rule would judge encrypted bytes. ISO 32000-1
// allows a dictionary written in the trailer: 7.3.10 lets any value be direct
// unless its description says otherwise, and Table 15 does not for Encrypt. When the
// parser repairs a damaged file, it can also lose the trailer that has the reference.
func (d *Document) refuseUnreadEncryption(ctx context.Context) error {
	trailers, err := d.SyntaxTrailers(ctx)
	if stopped := ctx.Err(); stopped != nil {
		return stopped
	}
	refusal := &readerRefusal{code: "encryption_not_followed"}
	// Bytes that belong to nothing, or a section or an offset that is wrong, can make the
	// parser read other trailers and objects than these. Physical verification rules that out.
	known := err == nil && d.Facts.XRefChainComplete && (d.EncryptRef != nil || d.Facts.XRefEntriesVerified) &&
		!slices.ContainsFunc(trailers, func(t SyntaxValue) bool { return t.Duplicate })
	if !known {
		if d.EncryptRef == nil && encryptionWritten(d.reader.checkInput) {
			return refusal
		}
		return nil
	}
	// Newest first: the first trailer that has the entry decides.
	for _, trailer := range trailers {
		switch trailer.Dict["Encrypt"].Kind {
		case "", "null":
			continue
		case "reference":
			if d.EncryptRef != nil {
				return nil
			}
		}
		return refusal
	}
	return nil
}

// encryptionWritten reports whether a name Encrypt stands anywhere in data with
// anything but a whole null after it. The end of the data counts as a value that was
// cut off, and a comment as one that it hides. This also finds a name that is no
// trailer entry, so it serves only files whose trailers are not all known.
func encryptionWritten(data []byte) bool {
	for {
		slash := bytes.IndexByte(data, '/')
		if slash < 0 {
			return false
		}
		data = data[slash+1:]
		if len(data) == 0 || data[0] != 'E' && data[0] != '#' {
			continue
		}
		end := 0
		// Every byte of the name may be written as an escape of three.
		for end < len(data) && end <= 3*len("Encrypt") && !rawPDFDelimiter(data[end]) {
			end++
		}
		if name, err := types.DecodeName(string(data[:end])); err != nil || name != "Encrypt" {
			continue
		}
		data = bytes.TrimLeft(data[end:], "\x00\t\n\f\r ")
		if !bytes.HasPrefix(data, []byte("null")) || len(data) == len("null") || !rawPDFDelimiter(data[len("null")]) {
			return true
		}
	}
}
