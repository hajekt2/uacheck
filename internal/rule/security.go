package rule

var securityRules = []Definition{
	conformance(Definition{
		ID:          "encryption-permissions-present",
		Title:       "Encrypted file states its permissions",
		Description: "The encryption dictionary of an encrypted file has the permissions entry (P).",
		Clause:      "7.16", Conditions: []string{"26-001"},
		Remediation: "Encrypt the file again with a tool that writes the P entry, or remove encryption.",
	}),
	conformance(Definition{
		ID:          "encryption-allows-accessibility",
		Title:       "Encryption allows assistive technology",
		Description: "An encrypted file lets assistive technology read the text: bit 10 of the permission flags (P) is set, whatever the revision of the encryption.",
		Clause:      "7.16", Conditions: []string{"26-002"},
		Remediation: "Allow content access for accessibility in the security settings, or remove encryption.",
	}),
}
