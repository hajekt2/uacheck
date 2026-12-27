package document

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// accessibilityBit is bit position 10 of the permission flags, counted from 1
// (ISO 32000-1, Table 22).
const accessibilityBit = 1 << 9

const noPermissions = "encryption-permissions-missing"

// EncryptionPermissions checks that the encryption dictionary of an encrypted
// file has a P entry (ISO 14289-1, 7.16; Matterhorn 26-001).
func EncryptionPermissions(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "encryption-permissions-present"
	encryption, err := doc.Encryption(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	switch {
	case encryption.Ref == nil:
		return notEncrypted(id), nil
	case encryption.Permissions == facts.Unknown:
		return unknownPermissions(id, encryption), nil
	case encryption.Permissions == facts.Absent:
		return onEncryption(id, encryption, rule.OutcomeFail, rule.Counts{Failed: 1}, noPermissions,
			"The encryption dictionary has no P entry, so the file does not state its permissions. Encrypt the file again with a tool that writes the P entry, with access for assistive technology allowed, or remove the encryption."), nil
	}
	return passed(id), nil
}

// EncryptionAccessibility checks that bit 10 of the permission flags is set. ISO
// 14289-1, 7.16, asks for that bit whatever the revision of the security handler
// (Matterhorn 26-002).
func EncryptionAccessibility(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "encryption-allows-accessibility"
	encryption, err := doc.Encryption(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	switch {
	case encryption.Ref == nil:
		return notEncrypted(id), nil
	case encryption.Permissions == facts.Unknown:
		return unknownPermissions(id, encryption), nil
	case encryption.Permissions == facts.Absent:
		// Matterhorn 26-002 is about a P entry that is there. The missing one is 26-001.
		return onEncryption(id, encryption, rule.OutcomeUndecided, rule.Counts{}, noPermissions,
			"The encryption dictionary has no P entry, so there is no bit 10 to check. Encrypt the file again with a tool that writes the P entry, with access for assistive technology allowed, or remove the encryption."), nil
	case uint32(encryption.P)&accessibilityBit == 0:
		result := onEncryption(id, encryption, rule.OutcomeFail, rule.Counts{Failed: 1}, "accessibility-permission-off",
			"Bit 10 of the permission flags (P) is not set, so the encryption does not allow assistive technology to read the content. Allow content access for accessibility in the security settings and encrypt the file again, or remove the encryption.")
		result.Findings[0].Facts = map[string]any{"P": encryption.P}
		return result, nil
	}
	return passed(id), nil
}

func notEncrypted(id string) rule.Result {
	return rule.Result{RuleID: id, Outcome: rule.OutcomeNotApplicable}
}

func unknownPermissions(id string, encryption facts.Encryption) rule.Result {
	var cause string
	switch encryption.Why {
	case facts.WhyEncryptionUnverified:
		cause = "The cross-reference data does not prove which encryption dictionary is in force. The file may be damaged, have bytes before its header or after its end, or exceed a reader limit."
	case facts.WhyPermissionsRange:
		cause = "The P value is not a signed 32-bit integer."
	case facts.WhyWrongType:
		cause = "The encryption dictionary is not a dictionary, or its P value is not an integer."
	case facts.WhyDuplicateKey:
		cause = "The Encrypt key, the P key or a key of the cross-reference data is listed more than once."
	case facts.WhyMissing:
		cause = "The encryption dictionary or its P value is null or names an object that uacheck did not find."
	default:
		cause = "The object may be unreadable or exceed a reader limit."
	}
	return onEncryption(id, encryption, rule.OutcomeUndecided, rule.Counts{}, encryption.Why,
		"uacheck could not establish the permissions of this encrypted file. "+cause+" Encrypt the file again with a tool that writes a correct encryption dictionary, or remove the encryption.")
}

func onEncryption(id string, encryption facts.Encryption, outcome rule.Outcome, counts rule.Counts, code, message string) rule.Result {
	result := found(id, outcome, counts, code, message)
	result.Findings[0].Target = encryption
	return result
}
