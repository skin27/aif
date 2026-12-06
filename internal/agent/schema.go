package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"
)

// schema is the part of JSON Schema the tools use: objects with
// additionalProperties false, strings with a length and a pattern, integers
// with bounds, arrays, enums. It renders as JSON Schema for the model and
// validates what the model sends: with eager input streaming the API passes
// tool input on unchecked.
type schema struct {
	Type        []string // one, or several for a scalar of any of them
	Description string
	Enum        []string
	Pattern     string
	MaxLength   int // in characters; 0 for none
	MinLength   int
	Minimum     *int
	Maximum     *int
	MaxItems    int
	Items       *schema
	Properties  map[string]*schema
	Required    []string

	re *regexp.Regexp
}

func str(desc string, maxLength int) *schema {
	return &schema{Type: []string{"string"}, Description: desc, MaxLength: maxLength, MinLength: 1}
}

func integer(desc string, minimum, maximum int) *schema {
	return &schema{Type: []string{"integer"}, Description: desc, Minimum: &minimum, Maximum: &maximum}
}

func enum(desc string, values ...string) *schema {
	return &schema{Type: []string{"string"}, Description: desc, Enum: values}
}

func array(desc string, maxItems int, items *schema) *schema {
	return &schema{Type: []string{"array"}, Description: desc, MaxItems: maxItems, Items: items}
}

func object(required []string, props map[string]*schema) *schema {
	return &schema{Type: []string{"object"}, Properties: props, Required: required}
}

// MarshalJSON renders the schema; keys are sorted, so the same schema is
// always the same bytes.
func (s *schema) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	if len(s.Type) == 1 {
		m["type"] = s.Type[0]
	} else {
		m["type"] = s.Type
	}
	if s.Description != "" {
		m["description"] = s.Description
	}
	if len(s.Enum) > 0 {
		m["enum"] = s.Enum
	}
	if s.Pattern != "" {
		m["pattern"] = s.Pattern
	}
	if s.MaxLength > 0 {
		m["maxLength"] = s.MaxLength
	}
	if s.MinLength > 0 {
		m["minLength"] = s.MinLength
	}
	if s.Minimum != nil {
		m["minimum"] = *s.Minimum
	}
	if s.Maximum != nil {
		m["maximum"] = *s.Maximum
	}
	if s.MaxItems > 0 {
		m["maxItems"] = s.MaxItems
	}
	if s.Items != nil {
		m["items"] = s.Items
	}
	if slices.Contains(s.Type, "object") {
		props := s.Properties
		if props == nil {
			props = map[string]*schema{}
		}
		m["properties"] = props
		m["additionalProperties"] = false
		if len(s.Required) > 0 {
			m["required"] = s.Required
		}
	}
	return json.Marshal(m)
}

// matching gives a string schema a pattern, compiled once.
func (s *schema) matching(pattern string) *schema {
	s.Pattern, s.re = pattern, regexp.MustCompile(pattern)
	return s
}

// validate checks that raw is one JSON value that satisfies the schema, and
// says what is wrong otherwise.
func (s *schema) validate(raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("the input is not JSON: %v", err)
	}
	if dec.More() {
		return fmt.Errorf("the input holds more than one JSON value")
	}
	return s.check("input", v)
}

func (s *schema) check(path string, v any) error {
	switch x := v.(type) {
	case map[string]any:
		if !slices.Contains(s.Type, "object") {
			return fmt.Errorf("%s must be %s, not an object", path, s.typeName())
		}
		for _, key := range slices.Sorted(maps.Keys(x)) {
			prop, ok := s.Properties[key]
			if !ok {
				return fmt.Errorf("%s has an unknown field %q", path, key)
			}
			if err := prop.check(path+"."+key, x[key]); err != nil {
				return err
			}
		}
		for _, key := range s.Required {
			if _, ok := x[key]; !ok {
				return fmt.Errorf("%s.%s is required", path, key)
			}
		}
	case []any:
		if !slices.Contains(s.Type, "array") {
			return fmt.Errorf("%s must be %s, not an array", path, s.typeName())
		}
		if s.MaxItems > 0 && len(x) > s.MaxItems {
			return fmt.Errorf("%s has more than %d items", path, s.MaxItems)
		}
		for i, item := range x {
			if err := s.Items.check(path+"["+strconv.Itoa(i)+"]", item); err != nil {
				return err
			}
		}
	case string:
		if !slices.Contains(s.Type, "string") {
			return fmt.Errorf("%s must be %s, not a string", path, s.typeName())
		}
		n := utf8.RuneCountInString(x)
		switch {
		case len(s.Enum) > 0 && !slices.Contains(s.Enum, x):
			return fmt.Errorf("%s must be one of %v", path, s.Enum)
		case s.MinLength > 0 && n < s.MinLength:
			return fmt.Errorf("%s must not be empty", path)
		case s.MaxLength > 0 && n > s.MaxLength:
			return fmt.Errorf("%s is longer than %d characters", path, s.MaxLength)
		case s.re != nil && !s.re.MatchString(x):
			return fmt.Errorf("%s does not match %s", path, s.Pattern)
		}
	case json.Number:
		if slices.Contains(s.Type, "number") {
			return nil
		}
		if !slices.Contains(s.Type, "integer") {
			return fmt.Errorf("%s must be %s, not a number", path, s.typeName())
		}
		n, err := strconv.ParseInt(x.String(), 10, 64)
		if err != nil {
			return fmt.Errorf("%s must be a whole number", path)
		}
		if (s.Minimum != nil && n < int64(*s.Minimum)) || (s.Maximum != nil && n > int64(*s.Maximum)) {
			return fmt.Errorf("%s must be from %d to %d", path, *s.Minimum, *s.Maximum)
		}
	case bool:
		if !slices.Contains(s.Type, "boolean") {
			return fmt.Errorf("%s must be %s, not a boolean", path, s.typeName())
		}
	case nil:
		return fmt.Errorf("%s must be %s, not null", path, s.typeName())
	}
	return nil
}

func (s *schema) typeName() string {
	if len(s.Type) == 1 {
		return "a " + s.Type[0]
	}
	return fmt.Sprintf("one of %v", s.Type)
}
