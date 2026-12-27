package pdf

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" // Required by ISO 32000-1 legacy security handlers.
	"crypto/rc4" // Required by ISO 32000-1 legacy security handlers.
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
)

// ISO 32000-1, 7.6.3.3, Algorithms 2-7. These algorithms are used only
// to read existing PDFs, not to create encrypted data.
var passwordPadding = []byte{0x28, 0xbf, 0x4e, 0x5e, 0x4e, 0x75, 0x8a, 0x41, 0x64, 0x00, 0x4e, 0x56, 0xff, 0xfa, 0x01, 0x08, 0x2e, 0x2e, 0x00, 0xb6, 0xd0, 0x68, 0x3e, 0x80, 0x2f, 0x0c, 0xa9, 0xfe, 0x64, 0x53, 0x69, 0x7a}

func securityInt(f SourceValue[int], fallback int) int {
	if f.Value != nil {
		return *f.Value
	}
	return fallback
}
func metadataEncrypted(f *SecurityFacts) bool {
	return f.EncryptMetadata.Value == nil || *f.EncryptMetadata.Value
}

func (in *securityInput) legacyKey(password []byte) []byte {
	f := in.facts
	r := *f.R.Value
	n := securityInt(f.Length, 40) / 8
	if r == 2 {
		n = 5
	}
	padded := append(bytes.Clone(password), passwordPadding...)
	padded = padded[:32]
	h := md5.New()
	h.Write(padded)
	h.Write(in.o)
	var p [4]byte
	binary.LittleEndian.PutUint32(p[:], uint32(*f.P.Value))
	h.Write(p[:])
	h.Write(in.id)
	if r >= 4 && !metadataEncrypted(f) {
		h.Write([]byte{255, 255, 255, 255})
	}
	digest := h.Sum(nil)
	if r >= 3 {
		for range 50 {
			sum := md5.Sum(digest[:n])
			digest = sum[:]
		}
	}
	return bytes.Clone(digest[:n])
}

func rc4Bytes(key, data []byte) []byte {
	c, _ := rc4.NewCipher(key)
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out
}
func xorKey(key []byte, round byte) []byte {
	out := bytes.Clone(key)
	for i := range out {
		out[i] ^= round
	}
	return out
}

func (in *securityInput) legacyUser(password []byte) ([]byte, bool) {
	key := in.legacyKey(password)
	if *in.facts.R.Value == 2 {
		return key, subtle.ConstantTimeCompare(rc4Bytes(key, passwordPadding), in.u) == 1
	}
	h := md5.New()
	h.Write(passwordPadding)
	h.Write(in.id)
	u := h.Sum(nil)
	for round := byte(0); round < 20; round++ {
		u = rc4Bytes(xorKey(key, round), u)
	}
	return key, subtle.ConstantTimeCompare(u, in.u[:16]) == 1
}

func (in *securityInput) legacyOwner() ([]byte, bool) {
	digest := md5.Sum(passwordPadding)
	hash := digest[:]
	if *in.facts.R.Value >= 3 {
		for range 50 {
			sum := md5.Sum(hash)
			hash = sum[:]
		}
	}
	n := securityInt(in.facts.Length, 40) / 8
	if *in.facts.R.Value == 2 {
		n = 5
	}
	key := hash[:n]
	password := bytes.Clone(in.o)
	if *in.facts.R.Value == 2 {
		password = rc4Bytes(key, password)
	} else {
		for round := 19; round >= 0; round-- {
			password = rc4Bytes(xorKey(key, byte(round)), password)
		}
	}
	return in.legacyUser(password)
}

// ISO 32000-2, 7.6.4.3.4 Algorithm 2.B, with the PDF Association erratum
// clarifying that the whole K0 sequence repeats 64 times. At most 287 rounds
// are possible: the last byte is <=255 and the termination threshold grows.
func revision6Hash(ctx context.Context, password, salt, user []byte) ([]byte, error) {
	if len(password) > 127 || len(salt) != 8 || len(user) != 0 && len(user) != 48 {
		return nil, fmt.Errorf("r6_hash_input_invalid")
	}
	initial := append(append(bytes.Clone(password), salt...), user...)
	first := sha256.Sum256(initial)
	k := first[:]
	for round := 1; round <= 287; round++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		block := append(append(bytes.Clone(password), k...), user...)
		e := bytes.Repeat(block, 64)
		c, _ := aes.NewCipher(k[:16])
		cipher.NewCBCEncrypter(c, k[16:32]).CryptBlocks(e, e)
		selector := 0
		for _, b := range e[:16] {
			selector = (selector + int(b)) % 3
		}
		switch selector {
		case 0:
			s := sha256.Sum256(e)
			k = s[:]
		case 1:
			s := sha512.Sum384(e)
			k = s[:]
		case 2:
			s := sha512.Sum512(e)
			k = s[:]
		}
		if round >= 64 && int(e[len(e)-1]) <= round-32 {
			return bytes.Clone(k[:32]), nil
		}
	}
	return nil, fmt.Errorf("r6_hash_round_limit")
}

func revision6EntryLength(n int) bool {
	return n == 48 || n == 127
}

func (in *securityInput) revision6Credential(ctx context.Context, owner bool) ([]byte, bool, error) {
	entry, wrapped, user := in.u, in.ue, []byte(nil)
	if owner {
		entry, wrapped, user = in.o, in.oe, in.u[:48]
	}
	entry = entry[:48]
	h, err := revision6Hash(ctx, nil, entry[32:40], user)
	if err != nil {
		return nil, false, err
	}
	if subtle.ConstantTimeCompare(h, entry[:32]) != 1 {
		return nil, false, nil
	}
	h, err = revision6Hash(ctx, nil, entry[40:48], user)
	if err != nil {
		return nil, false, err
	}
	c, _ := aes.NewCipher(h)
	key := make([]byte, 32)
	cipher.NewCBCDecrypter(c, make([]byte, 16)).CryptBlocks(key, wrapped)
	return key, true, nil
}

func (in *securityInput) authenticate(ctx context.Context) ([]byte, error) {
	f := in.facts
	f.Authentication = "unsupported"
	f.AuthenticationReason = ""
	// Check structural prerequisites before any slice or cryptographic operation.
	if reason := in.authenticationPrerequisite(); reason != "" {
		f.Authentication = "unsupported"
		f.AuthenticationReason = reason
		return nil, nil
	}
	var key []byte
	var ok bool
	var err error
	if *f.R.Value == 6 {
		key, ok, err = in.revision6Credential(ctx, false)
	} else {
		key, ok = in.legacyUser(nil)
	}
	if err != nil {
		return nil, err
	}
	if ok {
		f.Authentication = "user_empty_authenticated"
		return key, nil
	}
	if *f.R.Value == 6 {
		key, ok, err = in.revision6Credential(ctx, true)
	} else {
		key, ok = in.legacyOwner()
	}
	if err != nil {
		return nil, err
	}
	if ok {
		f.Authentication = "owner_only"
		return key, nil
	}
	f.Authentication = "failed"
	f.AuthenticationReason = "empty_credentials_rejected"
	return nil, nil
}

func (in *securityInput) authenticationPrerequisite() string {
	f := in.facts
	if !f.SourceVerified {
		return "security_source_unverified"
	}
	if f.Filter.Value == nil || *f.Filter.Value != "Standard" {
		return "filter_not_standard"
	}
	if f.R.Value == nil {
		return "revision_missing_or_invalid"
	}
	r := *f.R.Value
	if r != 2 && r != 3 && r != 4 && r != 6 {
		return "security_revision_unsupported"
	}
	if r == 6 {
		if !revision6EntryLength(len(in.o)) || !revision6EntryLength(len(in.u)) || len(in.oe) != 32 || len(in.ue) != 32 {
			return "authentication_string_length_invalid"
		}
		return ""
	}
	bits := securityInt(f.Length, 40)
	if r == 2 {
		bits = 40
	}
	if bits < 40 || bits > 128 || bits%8 != 0 {
		return "key_length_invalid"
	}
	if f.P.Value == nil || !syntaxAbsent(f.EncryptMetadata.State) && f.EncryptMetadata.Value == nil {
		return "authentication_parameter_invalid"
	}
	if len(in.o) != 32 || len(in.u) != 32 {
		return "authentication_string_length_invalid"
	}
	if in.id == nil {
		return "file_identifier_unverified"
	}
	return ""
}

func (in *securityInput) validPerms(key []byte) bool {
	if len(key) != 32 || len(in.perms) != 16 {
		return false
	}
	c, _ := aes.NewCipher(key)
	plain := make([]byte, 16)
	c.Decrypt(plain, in.perms)
	want := byte('T')
	if !metadataEncrypted(in.facts) {
		want = 'F'
	}
	return binary.LittleEndian.Uint32(plain[:4]) == uint32(*in.facts.P.Value) && bytes.Equal(plain[4:8], []byte{255, 255, 255, 255}) && plain[8] == want && bytes.Equal(plain[9:12], []byte("adb"))
}
