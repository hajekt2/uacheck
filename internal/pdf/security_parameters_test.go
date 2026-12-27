package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func presentSyntax[T any](v T) SourceValue[T] { return SourceValue[T]{State: StatePresent, Value: &v} }

func securityFixtureInput(t *testing.T, doc *Document) *securityInput {
	t.Helper()
	w := *doc.reader
	w.ctx = t.Context()
	w.nodes = 0
	chain, err := w.physicalChain()
	if err != nil {
		t.Fatal(err)
	}
	flat := []*physicalXRef{}
	for _, r := range chain {
		flat = append(flat, r...)
	}
	in, err := w.readSecurity(flat)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestParameterCertificates(t *testing.T) {
	base := securityFixtureInput(t, encryptedProofFixture(t, 6, "", "test-owner"))
	key, err := base.authenticate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		change     func(*securityInput)
	}{
		{"valid", "", func(*securityInput) {}},
		{"source", "security_source_unverified", func(in *securityInput) { in.facts.SourceVerified = false }},
		{"filter", "filter_not_standard", func(in *securityInput) { in.facts.Filter = presentSyntax("Other") }},
		{"subfilter", "standard_subfilter_present", func(in *securityInput) { in.facts.SubFilter = presentSyntax("Other") }},
		{"revision type", "revision_missing_or_invalid", func(in *securityInput) { in.facts.R = SourceValue[int]{State: StateNull} }},
		{"R5", "security_revision_unsupported", func(in *securityInput) { in.facts.R = presentSyntax(5) }},
		{"version type", "version_missing_or_invalid", func(in *securityInput) { in.facts.V = SourceValue[int]{State: StateUnsupported} }},
		{"version revision", "version_revision_mismatch", func(in *securityInput) { in.facts.V = presentSyntax(4) }},
		{"indirect strings", "security_entries_must_be_direct", func(in *securityInput) { in.direct = false }},
		{"length type", "key_length_invalid_type", func(in *securityInput) { in.facts.Length = SourceValue[int]{State: StateUnsupported} }},
		{"length value", "key_length_invalid", func(in *securityInput) { in.facts.Length = presentSyntax(128) }},
		{"P type", "permissions_not_signed_int32", func(in *securityInput) { in.facts.P.Value = nil }},
		{"P bits", "permissions_reserved_bits_invalid", func(in *securityInput) { in.facts.P.SourceValue = presentSyntax(int32(4)) }},
		{"metadata type", "encrypt_metadata_invalid_type", func(in *securityInput) { in.facts.EncryptMetadata = SourceValue[bool]{State: StateUnsupported} }},
		{"O length", "owner_string_length_invalid", func(in *securityInput) { in.o = nil }},
		{"U length", "user_string_length_invalid", func(in *securityInput) { in.u = nil }},
		{"OE length", "owner_key_string_length_invalid", func(in *securityInput) { in.oe = nil }},
		{"UE length", "user_key_string_length_invalid", func(in *securityInput) { in.ue = nil }},
		{"Perms length", "permissions_string_length_invalid", func(in *securityInput) { in.perms = nil }},
		{"CF type", "crypt_filters_invalid_type", func(in *securityInput) { in.facts.CFState = StateUnsupported }},
		{"CF definition", "crypt_filter_invalid_type", func(in *securityInput) { in.facts.CryptFilters[0].State = StateNull }},
		{"CF type name", "crypt_filter_type_invalid", func(in *securityInput) { in.facts.CryptFilters[0].Type = presentSyntax("Other") }},
		{"CF event", "crypt_filter_auth_event_invalid", func(in *securityInput) { in.facts.CryptFilters[0].AuthEvent = presentSyntax("Other") }},
		{"CF method missing", "crypt_filter_method_missing_or_invalid", func(in *securityInput) { in.facts.CryptFilters[0].Method = SourceValue[string]{State: StateMissing} }},
		{"CF method", "crypt_filter_method_unsupported", func(in *securityInput) { in.facts.CryptFilters[0].Method = presentSyntax("V2") }},
		{"CF length", "crypt_filter_key_length_invalid", func(in *securityInput) { in.facts.CryptFilters[0].Length = presentSyntax(16) }},
		{"selection type", "crypt_filter_selection_invalid", func(in *securityInput) { in.facts.StmF = SourceValue[string]{State: StateUnsupported} }},
		{"selection name", "crypt_filter_selection_unsupported", func(in *securityInput) { in.facts.StrF = presentSyntax("Missing") }},
		{"selection missing definition", "crypt_filter_selection_missing", func(in *securityInput) { in.facts.CryptFilters = nil }},
		{"selection event", "crypt_filter_auth_event_mismatch", func(in *securityInput) { in.facts.CryptFilters[0].AuthEvent = presentSyntax("EFOpen") }},
		{"Perms ciphertext", "permissions_block_invalid", func(in *securityInput) { in.perms = make([]byte, 16) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := *base
			var f SecurityFacts
			b, _ := json.Marshal(base.facts)
			if err := json.Unmarshal(b, &f); err != nil {
				t.Fatal(err)
			}
			copy.facts = &f
			tc.change(&copy)
			if got := copy.parameterReason(key, true); got != tc.want {
				t.Fatalf("reason %s, want %s", got, tc.want)
			}
		})
	}
	if got := base.parameterReason(nil, true); got != "permissions_key_unavailable" {
		t.Fatal(got)
	}
}

func TestLegacyCertificatesAndOwnerAlgorithm(t *testing.T) {
	for _, r := range []int{2, 3, 4} {
		in := securityFixtureInput(t, encryptedProofFixture(t, r, "", ""))
		key, ok := in.legacyOwner()
		if !ok || len(key) == 0 {
			t.Fatalf("R%d empty owner check failed", r)
		}
		if got := in.parameterReason(key, true); got != "" {
			t.Fatalf("R%d: %s", r, got)
		}
		in.facts.OE.State = StateUnsupported
		if got := in.parameterReason(key, true); got != "revision6_strings_not_allowed" {
			t.Fatal(got)
		}
		in.facts.OE.State = StateMissing
		in.id = nil
		if got := in.parameterReason(key, true); got != "file_identifier_unverified" {
			t.Fatal(got)
		}
	}
}

func TestAuthenticationUnsupportedAndCancelled(t *testing.T) {
	in := securityFixtureInput(t, encryptedProofFixture(t, 6, "", "test-owner"))
	in.facts.R = presentSyntax(5)
	if key, err := in.authenticate(t.Context()); err != nil || key != nil || in.facts.Authentication != "unsupported" {
		t.Fatal("R5 was authenticated")
	}
	in.facts.R = presentSyntax(6)
	in.o = append(in.o, bytes.Repeat([]byte{1}, 79)...)
	in.u = append(in.u, bytes.Repeat([]byte{2}, 79)...)
	if _, err := in.authenticate(t.Context()); err != nil || in.facts.Authentication != "user_empty_authenticated" {
		t.Fatal("long R6 entries were not authenticated")
	}
	in = securityFixtureInput(t, encryptedProofFixture(t, 6, "nonempty-user", ""))
	in.o = append(in.o, bytes.Repeat([]byte{1}, 79)...)
	if _, err := in.authenticate(t.Context()); err != nil || in.facts.Authentication != "owner_only" {
		t.Fatal("long R6 owner entry was not authenticated")
	}
	for _, length := range []int{49, 50, 126, 128, 129} {
		in = securityFixtureInput(t, encryptedProofFixture(t, 6, "", "test-owner"))
		in.u = append(in.u, bytes.Repeat([]byte{1}, length-48)...)
		if _, err := in.authenticate(t.Context()); err != nil || in.facts.Authentication != "unsupported" {
			t.Fatalf("R6 %d-byte entry was accepted", length)
		}
	}
	in = securityFixtureInput(t, encryptedProofFixture(t, 6, "", "test-owner"))
	in.o = append(in.o, bytes.Repeat([]byte{1}, 79)...)
	in.u = append(in.u, bytes.Repeat([]byte{2}, 79)...)
	in.u[0] ^= 1
	if _, err := in.authenticate(t.Context()); err != nil || in.facts.Authentication != "failed" {
		t.Fatal("R6 hash mismatch authenticated")
	}
	in.u = nil
	if _, err := in.authenticate(t.Context()); err != nil || in.facts.Authentication != "unsupported" {
		t.Fatal("short U accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := revision6Hash(ctx, nil, make([]byte, 8), nil); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := revision6Hash(t.Context(), bytes.Repeat([]byte{1}, 128), make([]byte, 8), nil); err == nil {
		t.Fatal("unbounded password")
	}
}

func TestOptionalNullsAndRevision3Version1(t *testing.T) {
	in := securityFixtureInput(t, encryptedProofFixture(t, 6, "", "test-owner"))
	key, err := in.authenticate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	in.facts.EncryptMetadata = SourceValue[bool]{State: StateNull}
	in.facts.SubFilter = SourceValue[string]{State: StateNull}
	in.facts.CryptFilters[0].Type = SourceValue[string]{State: StateNull}
	if reason := in.parameterReason(key, true); reason != "" {
		t.Fatal(reason)
	}
	in = securityFixtureInput(t, encryptedProofFixture(t, 3, "", "test-owner"))
	in.facts.V = presentSyntax(1)
	in.facts.Length = presentSyntax(40)
	if reason := in.parameterReason(nil, true); reason != "revision_permissions_mismatch" {
		t.Fatal(reason)
	}
	in.facts.P.SourceValue = presentSyntax(int32(-260))
	if reason := in.parameterReason(nil, true); reason != "" {
		t.Fatal(reason)
	}
}
