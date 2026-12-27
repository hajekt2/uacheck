package pdf

// A null dictionary value is equivalent to an absent entry (ISO 32000-1,
// 7.3.7). Keep its source state while applying the same optional default.
func syntaxAbsent(state SourceState) bool { return state == StateMissing || state == StateNull }

// parameterReason reports the first failure in a fixed order. This is a
// standard syntax certificate, not a registered encryption/accessibility check.
func (in *securityInput) parameterReason(key []byte, checkPerms bool) string {
	f := in.facts
	if !f.SourceVerified {
		return "security_source_unverified"
	}
	if f.Filter.Value == nil || *f.Filter.Value != "Standard" {
		return "filter_not_standard"
	}
	if !syntaxAbsent(f.SubFilter.State) {
		return "standard_subfilter_present"
	}
	if f.R.Value == nil {
		return "revision_missing_or_invalid"
	}
	r := *f.R.Value
	if r != 2 && r != 3 && r != 4 && r != 6 {
		return "security_revision_unsupported"
	}
	if f.V.Value == nil {
		return "version_missing_or_invalid"
	}
	v := *f.V.Value
	if r == 2 && v != 1 || r == 3 && v != 1 && v != 2 || r == 4 && v != 4 || r == 6 && v != 5 {
		return "version_revision_mismatch"
	}
	if !in.direct {
		return "security_entries_must_be_direct"
	}
	if !syntaxAbsent(f.Length.State) && f.Length.Value == nil {
		return "key_length_invalid_type"
	}
	bits := securityInt(f.Length, 40)
	if v == 1 && bits != 40 || (r == 3 || r == 4) && (bits < 40 || bits > 128 || bits%8 != 0) || r == 6 && bits != 256 {
		return "key_length_invalid"
	}
	if f.P.Value == nil {
		return "permissions_not_signed_int32"
	}
	p := uint32(*f.P.Value)
	reserved := uint32(0xfffff0c0)
	if r == 2 {
		reserved = 0xffffffc0
	}
	if p&3 != 0 || p&reserved != reserved {
		return "permissions_reserved_bits_invalid"
	}
	if r == 3 && v == 1 && p&0xf00 == 0xf00 {
		return "revision_permissions_mismatch"
	}
	if !syntaxAbsent(f.EncryptMetadata.State) && f.EncryptMetadata.Value == nil {
		return "encrypt_metadata_invalid_type"
	}
	size := 32
	if r == 6 {
		size = 48
	}
	if len(in.o) != size || f.O.State != StatePresent {
		return "owner_string_length_invalid"
	}
	if len(in.u) != size || f.U.State != StatePresent {
		return "user_string_length_invalid"
	}
	if r == 6 {
		if len(in.oe) != 32 || f.OE.State != StatePresent {
			return "owner_key_string_length_invalid"
		}
		if len(in.ue) != 32 || f.UE.State != StatePresent {
			return "user_key_string_length_invalid"
		}
		if len(in.perms) != 16 || f.Perms.State != StatePresent {
			return "permissions_string_length_invalid"
		}
	} else {
		if !syntaxAbsent(f.OE.State) || !syntaxAbsent(f.UE.State) || !syntaxAbsent(f.Perms.State) {
			return "revision6_strings_not_allowed"
		}
		if in.id == nil {
			return "file_identifier_unverified"
		}
	}
	if reason := in.cryptParameterReason(bits); reason != "" {
		return reason
	}
	if r == 6 && checkPerms {
		if len(key) == 0 {
			return "permissions_key_unavailable"
		}
		if !in.validPerms(key) {
			return "permissions_block_invalid"
		}
	}
	return ""
}

func (in *securityInput) cryptParameterReason(bits int) string {
	f := in.facts
	r := *f.R.Value
	if r < 4 {
		// Crypt-filter entries are meaningful only for V=4/5. Earlier
		// versions use the legacy algorithm regardless of these entries.
		return ""
	}
	if !syntaxAbsent(f.CFState) && f.CFState != StatePresent {
		return "crypt_filters_invalid_type"
	}
	filters := map[string]CryptFilterFact{}
	for _, c := range f.CryptFilters {
		// ISO 32000-1 Table 20: Identity is predefined. Its CF entry
		// is ignored, but the declared syntax remains in CryptFilters.
		if c.Name == "Identity" {
			continue
		}
		// ISO 32000-1 7.6.3.1 and ISO 32000-2 7.6.4.1 limit the
		// Standard handler to Identity and StdCF, even if CF defines
		// another name that the underlying parser can decrypt.
		if c.Name != "StdCF" {
			return "crypt_filter_name_unsupported"
		}
		filters[c.Name] = c
		if c.State != StatePresent {
			return "crypt_filter_invalid_type"
		}
		if !syntaxAbsent(c.Type.State) && (c.Type.Value == nil || *c.Type.Value != "CryptFilter") {
			return "crypt_filter_type_invalid"
		}
		if !syntaxAbsent(c.AuthEvent.State) && (c.AuthEvent.Value == nil || (*c.AuthEvent.Value != "DocOpen" && *c.AuthEvent.Value != "EFOpen")) {
			return "crypt_filter_auth_event_invalid"
		}
		// StdCF requires DocOpen regardless of how it is selected.
		// An absent/null AuthEvent has the same DocOpen default.
		if c.AuthEvent.Value != nil && *c.AuthEvent.Value != "DocOpen" {
			return "crypt_filter_auth_event_mismatch"
		}
		if c.Method.Value == nil {
			return "crypt_filter_method_missing_or_invalid"
		}
		method := *c.Method.Value
		if r == 6 && method != "AESV3" || r == 4 && method != "V2" && method != "AESV2" {
			return "crypt_filter_method_unsupported"
		}
		if method == "AESV2" && bits != 128 {
			return "crypt_filter_key_length_invalid"
		}
		if !syntaxAbsent(c.Length.State) && (c.Length.Value == nil || *c.Length.Value != bits/8) {
			return "crypt_filter_key_length_invalid"
		}
	}
	for _, selection := range []SourceValue[string]{f.StmF, f.StrF, f.EFF} {
		name := "Identity"
		if !syntaxAbsent(selection.State) {
			if selection.Value == nil {
				return "crypt_filter_selection_invalid"
			}
			name = *selection.Value
		}
		if name == "Identity" {
			continue
		}
		if name != "StdCF" {
			return "crypt_filter_selection_unsupported"
		}
		_, ok := filters[name]
		if !ok {
			return "crypt_filter_selection_missing"
		}
	}
	return ""
}
