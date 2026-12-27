// Package spec holds the published formats.
package spec

import _ "embed"

// ReportSchema is the JSON Schema of uacheck-report-1.
//
//go:embed uacheck-report-1.schema.json
var ReportSchema string
