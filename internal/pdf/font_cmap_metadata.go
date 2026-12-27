package pdf

import "fmt"

// These are literal declarations, not PostScript expressions. Both supported
// CIDSystemInfo spellings pass the same checks before any map can escape.
func validateCMapMetadata(key string, v SyntaxValue, unicode, tolerant bool) error {
	valid := false
	switch key {
	case "CIDSystemInfo":
		valid = v.Kind == "dictionary" && !v.Duplicate && len(v.Dict) == 3 &&
			v.Dict["Registry"].Kind == "string" && v.Dict["Ordering"].Kind == "string"
		n := v.Dict["Supplement"]
		valid = valid && n.Kind == "integer" && n.Integer != nil && *n.Integer >= 0
	case "CMapName":
		valid = v.Kind == "name"
	case "CMapType":
		want := int64(1)
		if unicode {
			want = 2
		}
		if v.Kind != "integer" || v.Integer == nil || *v.Integer != want {
			return fmt.Errorf("cmap_type_invalid")
		}
		return nil
	case "WMode":
		valid = v.Kind == "integer" && v.Integer != nil && (*v.Integer == 0 || *v.Integer == 1)
	case "Registry", "Ordering", "Copyright", "Version":
		valid = v.Kind == "string"
	case "Supplement":
		valid = v.Kind == "integer" && v.Integer != nil && *v.Integer >= 0
	case "UIDOffset":
		valid = v.Kind == "integer" && v.Integer != nil
	case "CMapVersion":
		valid = v.Kind == "integer" || v.Kind == "real"
	case "XUID":
		valid = v.Kind == "array"
		for _, item := range v.Array {
			valid = valid && item.Kind == "integer" && item.Integer != nil
		}
	default:
		// A key that ISO 32000-1 does not describe maps no code. The tolerant syntax
		// ignores it.
		if tolerant {
			return nil
		}
		return fmt.Errorf("cmap_definition_unsupported")
	}
	if !valid {
		return fmt.Errorf("cmap_definition_invalid")
	}
	return nil
}

// ISO 32000-1 table 120 describes encoding-stream metadata. For ToUnicode,
// section 9.10.3 makes only UseCMap pertinent; that entry is handled separately.
// Missing declarations remain missing observations, not validation findings.
func (f *fontReader) cmapStreamMetadata(v SyntaxValue, path string, unicode bool) error {
	if unicode {
		return nil
	}
	for _, key := range []string{"Type", "CMapName", "CIDSystemInfo", "WMode"} {
		raw, exists := v.Dict[key]
		if !exists {
			continue
		}
		s, value := f.g.slot(raw, path+"/"+key, "", 0, true)
		if s.State != "present" || value.Duplicate {
			return fmt.Errorf("cmap_stream_metadata_invalid_or_unavailable")
		}
		if key == "Type" {
			if value.Kind != "name" || value.Name != "CMap" {
				return fmt.Errorf("cmap_stream_metadata_invalid_or_unavailable")
			}
			continue
		}
		if key == "CIDSystemInfo" && value.Kind == "dictionary" {
			// Resolve each admitted field through the physical identity checks.
			info := map[string]SyntaxValue{}
			for _, field := range sortedSyntaxKeys(value.Dict) {
				slot, item := f.g.slot(value.Dict[field], path+"/"+key+"/"+field, "", 0, true)
				if slot.State != "present" {
					return fmt.Errorf("cmap_stream_metadata_invalid_or_unavailable")
				}
				info[field] = item
			}
			value.Dict = info
		}
		// validateCMapMetadata knows all keys read here, so tolerant changes nothing.
		if err := validateCMapMetadata(key, value, false, true); err != nil {
			return fmt.Errorf("cmap_stream_metadata_invalid_or_unavailable")
		}
	}
	return nil
}
