package report

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// jsonSchema checks values against the keywords that our schema uses. An unknown
// keyword is an error, so that a new one cannot be ignored. So is a field that the
// schema does not list: readers must accept one, but our output must not have it.
type jsonSchema struct{ root map[string]any }

func readSchema(t *testing.T) jsonSchema {
	t.Helper()
	data, err := os.ReadFile("../../spec/uacheck-report-1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s jsonSchema
	if err := json.Unmarshal(data, &s.root); err != nil {
		t.Fatal(err)
	}
	return s
}

// CheckSchema checks v as it is written against a part of the schema. It is
// exported for the tests in package report_test, which can import the engine.
func CheckSchema(t *testing.T, ref string, v any) error {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(encode(t, v)), &value); err != nil {
		t.Fatal(err)
	}
	return readSchema(t).check(ref, value)
}

func (s jsonSchema) check(ref string, value any) error {
	node := s.root
	for _, step := range strings.Split(strings.TrimPrefix(ref, "#"), "/")[1:] {
		next, ok := node[step].(map[string]any)
		if !ok {
			return fmt.Errorf("schema has no %s", ref)
		}
		node = next
	}
	return s.match(node, value, ref)
}

// knownToday finds the values that a description lists for an open field. The
// schema accepts others, because version 1 may add them. We must list ours.
var knownToday = regexp.MustCompile(`Known today: ([a-z0-9, -]+)\.$`)

func (s jsonSchema) match(node map[string]any, value any, at string) error {
	object, _ := value.(map[string]any)
	list, _ := value.([]any)
	number, _ := value.(float64)
	str, _ := value.(string)
	for _, keyword := range slices.Sorted(maps.Keys(node)) {
		want, ok := node[keyword], true
		switch keyword {
		case "$schema", "$defs", "title":
		case "description":
			if list := knownToday.FindStringSubmatch(want.(string)); list != nil {
				ok = slices.Contains(strings.Split(list[1], ", "), str)
			}
		case "$ref":
			if err := s.check(want.(string), value); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
		case "type":
			ok = isType(want.(string), value)
		case "const":
			ok = reflect.DeepEqual(want, value)
		case "enum":
			ok = slices.Contains(want.([]any), value)
		case "pattern":
			ok = regexp.MustCompile(want.(string)).MatchString(str)
		case "minimum":
			ok = number >= want.(float64)
		case "maxLength":
			ok = utf8.RuneCountInString(str) <= int(want.(float64))
		case "minItems":
			ok = len(list) >= int(want.(float64))
		case "maxItems":
			ok = len(list) <= int(want.(float64))
		case "required":
			for _, name := range want.([]any) {
				if _, has := object[name.(string)]; !has {
					return fmt.Errorf("%s: no %s", at, name)
				}
			}
		case "items":
			for i, item := range list {
				if err := s.match(want.(map[string]any), item, fmt.Sprintf("%s[%d]", at, i)); err != nil {
					return err
				}
			}
		case "properties", "additionalProperties":
			if keyword == "additionalProperties" && node["properties"] != nil {
				continue // Handled with the properties.
			}
			known, _ := node["properties"].(map[string]any)
			for name, item := range object {
				sub, listed := known[name].(map[string]any)
				if !listed {
					sub, listed = node["additionalProperties"].(map[string]any)
				}
				if !listed {
					return fmt.Errorf("%s: unexpected %s", at, name)
				}
				if err := s.match(sub, item, at+"."+name); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("%s: schema keyword %s is not supported", at, keyword)
		}
		if !ok {
			return fmt.Errorf("%s: %v does not satisfy %s %v", at, value, keyword, want)
		}
	}
	return nil
}

func isType(name string, value any) bool {
	switch v := value.(type) {
	case map[string]any:
		return name == "object"
	case []any:
		return name == "array"
	case string:
		return name == "string"
	case bool:
		return name == "boolean"
	case float64:
		return name == "number" || name == "integer" && v == float64(int64(v))
	}
	return false
}
