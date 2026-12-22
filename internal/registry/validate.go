package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Validate checks a JSON value against the definition's type and constraints.
// A type with no validator is rejected, so a new type can never be stored
// unchecked. Errors describe the rule, and never echo a sensitive value.
func (d Definition) Validate(raw json.RawMessage) error {
	if err := d.validate(d.Type, raw); err != nil {
		if d.Sensitive {
			return errors.New("the value is not valid for this setting")
		}
		return err
	}
	return nil
}

func (d Definition) validate(typ Type, raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return errors.New("the value is not valid JSON")
	}
	if dec.More() {
		return errors.New("the value has trailing data")
	}

	switch typ {
	case TypeBool:
		if _, ok := v.(bool); !ok {
			return errors.New("must be true or false")
		}
		return nil

	case TypeInt:
		n, ok := v.(json.Number)
		if !ok {
			return errors.New("must be a whole number")
		}
		i, err := n.Int64()
		if err != nil {
			return errors.New("must be a whole number")
		}
		return d.checkRange(float64(i))

	case TypeNumber:
		n, ok := v.(json.Number)
		if !ok {
			return errors.New("must be a number")
		}
		f, err := n.Float64()
		if err != nil {
			return errors.New("must be a number")
		}
		return d.checkRange(f)

	case TypeList:
		items, ok := v.([]any)
		if !ok {
			return errors.New("must be a list")
		}
		for i, item := range items {
			itemRaw, err := json.Marshal(item)
			if err != nil {
				return fmt.Errorf("item %d is not valid", i+1)
			}
			if d.Elem == TypeObject && d.Item != nil {
				err = d.Item.validate(TypeObject, itemRaw)
			} else {
				err = d.validate(d.Elem, itemRaw)
			}
			if err != nil {
				return fmt.Errorf("item %d: %w", i+1, err)
			}
		}
		return nil

	case TypeObject:
		return d.validateObject(v)
	}

	// Every remaining type with a validator is a JSON string.
	s, ok := v.(string)
	if !ok {
		return errors.New("must be text")
	}
	switch typ {
	case TypeString:
		if d.Key == "hosting.web_zone" && (s == "local" || strings.HasSuffix(s, ".local")) {
			return errors.New(".local is reserved for multicast DNS (RFC 6762): macOS, iOS and many Linux computers never ask the firm's DNS servers for it, " +
				"so names would fail unpredictably. Use a subdomain of the firm's internal domain, or one under .internal")
		}
		if d.Pattern == "" {
			return nil
		}
		re, err := regexp.Compile(d.Pattern)
		if err != nil {
			return fmt.Errorf("the setting's own pattern is broken: %w", err)
		}
		if !re.MatchString(s) {
			return fmt.Errorf("must match %s", d.Pattern)
		}
		return nil

	case TypeEnum:
		if !slices.Contains(d.Allowed, s) {
			return fmt.Errorf("must be one of: %s", strings.Join(d.Allowed, ", "))
		}
		return nil

	case TypeDuration:
		dur, err := time.ParseDuration(s)
		if err != nil || dur < 0 {
			return errors.New(`must be a duration such as "30m" or "2h"`)
		}
		return d.checkRange(dur.Seconds())

	case TypeRegex:
		re, err := regexp.Compile(s)
		if err != nil {
			return errors.New("must be a valid regular expression")
		}
		if d.Key == "audit.command_redaction" && re.MatchString("") {
			return errors.New("must match something: this expression also matches an empty line")
		}
		return nil

	case TypeCIDR:
		if _, err := netip.ParsePrefix(s); err != nil {
			return errors.New(`must be a network in CIDR form, such as "10.0.0.0/8"`)
		}
		return nil

	case TypeDomain:
		if !ValidDomain(s) {
			return errors.New(`must be a domain name, such as "example.com" or "*.example.com"`)
		}
		return nil
	}
	return fmt.Errorf("values of type %q cannot be validated yet", typ)
}

func (d Definition) checkRange(v float64) error {
	if d.Min != nil && v < *d.Min {
		return fmt.Errorf("must be at least %v", *d.Min)
	}
	if d.Max != nil && v > *d.Max {
		return fmt.Errorf("must be at most %v", *d.Max)
	}
	return nil
}

var domainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidDomain accepts a lower-case DNS name with at least two labels, with an
// optional single leading "*." wildcard. IP addresses are not domains.
func ValidDomain(s string) bool {
	s = strings.TrimPrefix(s, "*.")
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !domainLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// ParseSeed turns the text of an environment variable into the setting's JSON
// value and validates it. Lists are comma-separated; text values are taken
// as they are, without JSON quoting.
func (d Definition) ParseSeed(text string) (json.RawMessage, error) {
	raw, err := seedJSON(d.Type, d.Elem, text)
	if err != nil {
		return nil, err
	}
	if err := d.Validate(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func seedJSON(typ, elem Type, text string) (json.RawMessage, error) {
	text = strings.TrimSpace(text)
	switch typ {
	case TypeBool:
		if text != "true" && text != "false" {
			return nil, errors.New("must be true or false")
		}
		return json.RawMessage(text), nil
	case TypeInt, TypeNumber:
		if !json.Valid([]byte(text)) {
			return nil, errors.New("must be a number")
		}
		return json.RawMessage(text), nil
	case TypeList:
		items := make([]json.RawMessage, 0)
		for i, part := range strings.Split(text, ",") {
			item, err := seedJSON(elem, "", part)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i+1, err)
			}
			items = append(items, item)
		}
		return json.Marshal(items)
	}
	return json.Marshal(text)
}

// validateObject checks an object against its declared parts: fixed keys
// (Fields, each optional and checked by its own definition; with Required,
// present) or free keys matching KeyPattern with values of one type (Values).
// An object with neither has no validator and is refused.
func (d Definition) validateObject(v any) error {
	obj, ok := v.(map[string]any)
	if !ok {
		return errors.New("must be an object")
	}
	switch {
	case len(d.Fields) > 0:
		for key, value := range obj {
			i := slices.IndexFunc(d.Fields, func(f Definition) bool { return f.Key == key })
			if i < 0 {
				return fmt.Errorf("%q is not one of its parts", key)
			}
			if err := d.Fields[i].validateValue(value); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		for _, f := range d.Fields {
			if _, present := obj[f.Key]; f.Required && !present {
				return fmt.Errorf("%s is required", f.Key)
			}
		}
		return nil
	case d.Values != nil:
		re, err := regexp.Compile(d.KeyPattern)
		if err != nil || d.KeyPattern == "" {
			return errors.New("this setting has no valid key pattern")
		}
		for key, value := range obj {
			if !re.MatchString(key) {
				return fmt.Errorf("%q is not a valid name here", key)
			}
			if err := d.Values.validateValue(value); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		return nil
	}
	return errors.New("this object has no declared parts")
}

func (d Definition) validateValue(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return errors.New("the value is not valid")
	}
	return d.validate(d.Type, raw)
}
