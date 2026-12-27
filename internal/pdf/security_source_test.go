package pdf

import (
	"bytes"
	"crypto/aes"
	"fmt"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

func TestSecurityObserverUsesPhysicalSource(t *testing.T) {
	doc := encryptedProofFixture(t, 6, "", "test-owner")
	for _, tc := range []struct {
		name, replacement string
		wantRevision      int
		wantError         bool
	}{
		{"changed physical revision", "/R 7", 7, false},
		{"wrong type", "/R null", 0, false},
		{"stale reference", fmt.Sprintf("/R %d 1 R", doc.EncryptRef.Object), 0, true},
		{"cyclic reference", fmt.Sprintf("/R %d 0 R", doc.EncryptRef.Object), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := *doc.reader
			w.ctx = t.Context()
			w.nodes = 0
			chain, err := w.physicalChain()
			if err != nil {
				t.Fatal(err)
			}
			w.checkInput = bytes.Replace(w.checkInput, []byte("/R 6"), []byte(tc.replacement), 1)
			in, err := w.readSecurity(chain[0])
			if tc.wantError {
				if err == nil || in.facts.SourceVerified {
					t.Fatal("stale reference accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantRevision != 0 {
				if in.facts.R.Value == nil || *in.facts.R.Value != tc.wantRevision {
					t.Fatal("parser cache supplied revision")
				}
			} else if in.facts.R.Value != nil {
				t.Fatal("non-integer R accepted")
			}
		})
	}
	w := *doc.reader
	w.ctx = t.Context()
	w.nodes = 0
	chain, err := w.physicalChain()
	if err != nil {
		t.Fatal(err)
	}
	chain[0][0].trailer["Encrypt"] = nil
	in, err := w.readSecurity(chain[0])
	if err == nil || in.facts.SourceVerified {
		t.Fatal("null trailer inherited encryption")
	}
}

func TestSecurityTypedStates(t *testing.T) {
	for _, tc := range []struct {
		dict  types.Dict
		state SourceState
	}{
		{types.Dict{}, StateMissing}, {types.Dict{"x": nil}, StateNull}, {types.Dict{"x": types.Integer(3)}, StateUnsupported}, {types.Dict{"x": types.StringLiteral("ab\\nc")}, StatePresent},
	} {
		f, b := securityString(tc.dict, "x")
		if f.State != tc.state {
			t.Fatal(f.State)
		}
		if tc.state == StatePresent && (f.Length == nil || *f.Length != 4 || len(b) != 4) {
			t.Fatal("literal length did not use decoded bytes")
		}
	}
	f, b := securityString(types.Dict{"x": types.HexLiteral("00ff")}, "x")
	if f.State != StatePresent || *f.Length != 2 || len(b) != 2 {
		t.Fatal("hex length")
	}
}

func TestRevision6PermsBindings(t *testing.T) {
	in := securityFixtureInput(t, encryptedProofFixture(t, 6, "", "test-owner"))
	key, err := in.authenticate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c, _ := aes.NewCipher(key)
	original := make([]byte, 16)
	c.Decrypt(original, in.perms)
	for _, position := range []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11} {
		plain := bytes.Clone(original)
		plain[position] ^= 1
		corrupt := make([]byte, 16)
		c.Encrypt(corrupt, plain)
		in.perms = corrupt
		if in.validPerms(key) {
			t.Fatalf("Perms byte %d not checked", position)
		}
	}
	in.facts.EncryptMetadata = presentSyntax(false)
	original[8] = 'F'
	in.perms = make([]byte, 16)
	c.Encrypt(in.perms, original)
	if !in.validPerms(key) {
		t.Fatal("plaintext metadata binding refused")
	}
	if in.validPerms(nil) {
		t.Fatal("missing key accepted")
	}
}
