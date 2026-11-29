package tools

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Schema builders. Every object they build has additionalProperties false and
// lists all its properties as required, which is what strict tool use needs.

// object builds a strict object schema. Every property is required.
func object(props map[string]any) map[string]any {
	req := make([]string, 0, len(props))
	for k := range props {
		req = append(req, k)
	}
	sort.Strings(req)
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             req,
		"additionalProperties": false,
	}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func integer(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func number(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }
func enum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": desc}
}
func array(desc string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": items, "description": desc}
}

// toolNameRe is the tool name format the API accepts.
var toolNameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// unsupported lists JSON Schema keywords strict tool use rejects or ignores
// (numeric and string limits, complex array limits) and keywords this package
// does not allow because they make recursion possible.
var unsupported = map[string]string{
	"minimum":           "numeric limits are not supported; check the value in code",
	"maximum":           "numeric limits are not supported; check the value in code",
	"exclusiveMinimum":  "numeric limits are not supported; check the value in code",
	"exclusiveMaximum":  "numeric limits are not supported; check the value in code",
	"multipleOf":        "numeric limits are not supported; check the value in code",
	"minLength":         "string length limits are not supported; check the value in code",
	"maxLength":         "string length limits are not supported; check the value in code",
	"maxItems":          "array size limits are not supported; check the value in code",
	"uniqueItems":       "complex array limits are not supported",
	"contains":          "complex array limits are not supported",
	"prefixItems":       "complex array limits are not supported",
	"patternProperties": "only fixed properties are allowed",
	"$ref":              "write the schema inline (references can make it recursive)",
	"$defs":             "write the schema inline (references can make it recursive)",
	"definitions":       "write the schema inline (references can make it recursive)",
}

// CheckStrictSchema reports the first problem that would make a schema fail
// strict tool use: an object without additionalProperties false, a required
// name that is not a property, an array without items, or an unsupported
// keyword. Propose tool content schemas are checked with it when the tool is
// built, so a bad schema fails at startup and not on the first API call.
func CheckStrictSchema(schema map[string]any) error {
	return checkSchema(schema, "$")
}

func checkSchema(s map[string]any, path string) error {
	if s == nil {
		return fmt.Errorf("%s: schema is empty", path)
	}
	for k, v := range s {
		if why, bad := unsupported[k]; bad {
			return fmt.Errorf("%s: %q: %s", path, k, why)
		}
		if k == "minItems" {
			if n, ok := asInt(v); !ok || n > 1 {
				return fmt.Errorf("%s: minItems may only be 0 or 1", path)
			}
		}
	}
	types := typeNames(s["type"])
	_, hasProps := s["properties"]
	if types["object"] || hasProps {
		if ap, ok := s["additionalProperties"]; !ok || ap != false {
			return fmt.Errorf("%s: an object needs additionalProperties false", path)
		}
		props, ok := s["properties"].(map[string]any)
		if !ok {
			return fmt.Errorf("%s: an object needs properties", path)
		}
		for _, r := range anyStrings(s["required"]) {
			if _, ok := props[r]; !ok {
				return fmt.Errorf("%s: required %q is not a property", path, r)
			}
		}
		names := make([]string, 0, len(props))
		for k := range props {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			child, ok := props[k].(map[string]any)
			if !ok {
				return fmt.Errorf("%s.%s: property schema must be an object", path, k)
			}
			if err := checkSchema(child, path+"."+k); err != nil {
				return err
			}
		}
	}
	if types["array"] {
		items, ok := s["items"].(map[string]any)
		if !ok {
			return fmt.Errorf("%s: an array needs an items schema", path)
		}
		if err := checkSchema(items, path+"[]"); err != nil {
			return err
		}
	}
	for _, k := range []string{"anyOf", "allOf"} {
		list, ok := s[k].([]any)
		if !ok {
			if typed, ok2 := s[k].([]map[string]any); ok2 {
				for i, c := range typed {
					if err := checkSchema(c, fmt.Sprintf("%s.%s[%d]", path, k, i)); err != nil {
						return err
					}
				}
			}
			continue
		}
		for i, c := range list {
			child, ok := c.(map[string]any)
			if !ok {
				return fmt.Errorf("%s.%s[%d]: must be a schema object", path, k, i)
			}
			if err := checkSchema(child, fmt.Sprintf("%s.%s[%d]", path, k, i)); err != nil {
				return err
			}
		}
	}
	if len(types) == 0 && !hasProps && s["enum"] == nil && s["const"] == nil && s["anyOf"] == nil && s["allOf"] == nil {
		return fmt.Errorf("%s: a schema needs a type", path)
	}
	return nil
}

func typeNames(v any) map[string]bool {
	out := map[string]bool{}
	switch t := v.(type) {
	case string:
		out[t] = true
	default:
		for _, s := range anyStrings(v) {
			out[s] = true
		}
	}
	return out
}

func anyStrings(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, x := range s {
			if str, ok := x.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), n == float64(int(n))
	}
	return 0, false
}

// checkToolName reports a name the API would reject.
func checkToolName(name string) error {
	if !toolNameRe.MatchString(name) {
		return fmt.Errorf("tool name %q must be 1 to 64 letters, digits, _ or -", name)
	}
	if strings.HasPrefix(name, "web_") {
		return fmt.Errorf("tool name %q clashes with the server web tools", name)
	}
	return nil
}
