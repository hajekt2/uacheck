package facts

import (
	"context"
	"errors"
	"math"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

// Why the permissions of an encrypted file are not known, besides the reasons for an object.
const (
	WhyEncryptionUnverified = "encryption-dictionary-unverified" // the trailers do not prove which dictionary is in force
	WhyPermissionsRange     = "permissions-out-of-range"         // P is not a signed 32-bit integer
)

// Encryption is what the encryption dictionary of a file says about permissions.
type Encryption struct {
	// Ref is the encryption dictionary. It is nil when the file is not encrypted.
	Ref *pdf.Ref
	// Permissions says whether the dictionary of an encrypted file has a P entry.
	Permissions State
	// P holds the permission flags when Permissions is Present (ISO 32000-1, Table 22).
	P int32
	// Why is the reason when Permissions is Unknown.
	Why string
}

// Encryption reads the encryption dictionary once. The error is that of a stop.
func (d *Document) Encryption(ctx context.Context) (Encryption, error) {
	if err := ctx.Err(); err != nil {
		return Encryption{}, err
	}
	if d == nil || d.PDF == nil {
		return Encryption{}, errors.New("facts: no document to read the encryption of")
	}
	if d.encryption != nil {
		return *d.encryption, nil
	}
	src := &source{ctx: ctx, doc: d.PDF}
	encryption := src.encryption()
	if err := src.stopped(); err != nil {
		return Encryption{}, err
	}
	d.encryption = &encryption
	return encryption, nil
}

// Locate is the encryption dictionary. It is on no page.
func (e Encryption) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	location, identity, err := rule.DocumentTarget().Locate(ctx)
	if e.Ref != nil && e.Ref.Generation <= maxGeneration {
		location.Object = objectName(*e.Ref)
	}
	return location, identity, err
}

func (s *source) encryption() Encryption {
	if s.doc.EncryptRef == nil {
		return Encryption{}
	}
	ref := *s.doc.EncryptRef
	unknown := func(why string) Encryption { return Encryption{Ref: &ref, Why: why} }
	dictionary, why := s.resolve(reference(ref), "dictionary")
	if why == "" && dictionary.Kind == "" {
		why = WhyMissing
	}
	if why == "" {
		why = s.encryptionInForce()
	}
	if why != "" {
		return unknown(why)
	}
	p, why := s.get(s.newDict(dictionary), "P", "integer")
	switch {
	case why != "":
		return unknown(why)
	case p.Kind == "":
		return Encryption{Ref: &ref, Permissions: Absent}
	case p.Integer == nil || *p.Integer < math.MinInt32 || *p.Integer > math.MaxInt32:
		return unknown(WhyPermissionsRange)
	}
	return Encryption{Ref: &ref, Permissions: Present, P: int32(*p.Integer)}
}

// encryptionInForce returns why it is not proven that the dictionary the reader
// used is the one the file names. In a damaged file, or one with bytes around
// it, the reader can take it from an earlier revision or from a copy that no
// table lists.
func (s *source) encryptionInForce() string {
	security := s.doc.Facts.Encryption.Security
	if !s.doc.Facts.XRefChainComplete || security != nil && !security.SourceVerified {
		return WhyEncryptionUnverified
	}
	trailers, err := s.doc.SyntaxTrailers(s.ctx)
	if err != nil {
		s.note(err)
		return WhyUnreadable
	}
	// The newest trailer comes first, and the first with the Encrypt entry names
	// the dictionary. Every trailer can lead the reader to older ones.
	named := false
	for _, trailer := range trailers {
		if pdf.RepeatsXRefChainKey(trailer) {
			return WhyDuplicateKey
		}
		if !named {
			// Also when the value the parser kept is null: another one is then hidden.
			if s.newDict(value{SyntaxValue: trailer}).duplicates["Encrypt"] {
				return WhyDuplicateKey
			}
			kind := trailer.Dict["Encrypt"].Kind
			named = kind != "" && kind != "null"
		}
	}
	return ""
}
