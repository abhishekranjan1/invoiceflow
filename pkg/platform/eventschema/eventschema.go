// Package eventschema checks event payloads and envelopes against the schemas in api/events.
package eventschema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v5"

	"github.com/abhishekranjan1/invoiceflow/api/events"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// Error codes returned (inside errx Invalid errors).
const (
	CodeInvalidPayload = "event.invalid_payload"
	CodeUnknownType    = "event.unknown_type"
)

const envelopeFile = "envelope.schema.json"

var (
	once    sync.Once
	schemas map[string]*jsonschema.Schema // keyed by file name without ".json"
	loadErr error
)

func load() {
	compiler := jsonschema.NewCompiler()
	compiler.Draft = jsonschema.Draft2020
	compiler.AssertFormat = true // so "time" must really be a date-time
	files, err := fs.Glob(events.FS, "*.json")
	if err != nil {
		loadErr = err
		return
	}
	for _, f := range files {
		b, err := fs.ReadFile(events.FS, f)
		if err != nil {
			loadErr = err
			return
		}
		if err := compiler.AddResource("mem:///"+f, bytes.NewReader(b)); err != nil {
			loadErr = fmt.Errorf("eventschema: %s: %w", f, err)
			return
		}
	}
	schemas = map[string]*jsonschema.Schema{}
	for _, f := range files {
		s, err := compiler.Compile("mem:///" + f)
		if err != nil {
			loadErr = fmt.Errorf("eventschema: %s: %w", f, err)
			return
		}
		schemas[strings.TrimSuffix(f, ".json")] = s
	}
}

var versioned = regexp.MustCompile(`\.v[0-9]+$`)

// lookup finds the schema for an event type such as "dispute.opened.v1"; a type without a
// version suffix means v1.
func lookup(eventType string) (*jsonschema.Schema, bool) {
	if s, ok := schemas[eventType]; ok && eventType != "envelope.schema" {
		return s, true
	}
	if !versioned.MatchString(eventType) {
		s, ok := schemas[eventType+".v1"]
		return s, ok
	}
	return nil, false
}

// Validate checks data (the JSON "data" member of an event) against the schema for eventType.
// A payload that does not match is errx Invalid code "event.invalid_payload" with one field
// error per problem; an unknown event type is errx Invalid code "event.unknown_type".
func Validate(eventType string, data []byte) error {
	once.Do(load)
	if loadErr != nil {
		return errx.NewInternal("event.schema_unavailable", "event schemas could not be loaded", loadErr)
	}
	s, ok := lookup(eventType)
	if !ok {
		return errx.NewInvalid(CodeUnknownType, "unknown event type "+eventType)
	}
	return check(s, data)
}

// ValidateEnvelope checks a whole CloudEvents envelope (not its data).
func ValidateEnvelope(envelope []byte) error {
	once.Do(load)
	if loadErr != nil {
		return errx.NewInternal("event.schema_unavailable", "event schemas could not be loaded", loadErr)
	}
	return check(schemas[strings.TrimSuffix(envelopeFile, ".json")], envelope)
}

func check(s *jsonschema.Schema, data []byte) error {
	var inst any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // keeps 1.5 apart from 1 so "integer" is checked on the real text
	if err := dec.Decode(&inst); err != nil || dec.More() {
		return errx.NewInvalid(CodeInvalidPayload, "event payload is not valid JSON").
			WithDetails(errx.FieldError{Field: "", Code: "json", Message: "not valid JSON"})
	}
	err := s.Validate(inst)
	if err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return errx.NewInternal("event.schema_unavailable", "event could not be validated", err)
	}
	var fields []errx.FieldError
	collect(ve, &fields)
	msg := "event payload is invalid"
	if len(fields) > 0 && fields[0].Field != "" {
		msg += ": " + fields[0].Field
	}
	return errx.NewInvalid(CodeInvalidPayload, msg, fields...)
}

var quoted = regexp.MustCompile(`'([^']+)'`)

// collect flattens the leaf causes into field errors. For "required" and
// "additionalProperties" the offending names are in the message, so they are named too.
func collect(ve *jsonschema.ValidationError, out *[]errx.FieldError) {
	if len(ve.Causes) > 0 {
		for _, c := range ve.Causes {
			collect(c, out)
		}
		return
	}
	base := strings.Join(strings.Split(strings.TrimPrefix(ve.InstanceLocation, "/"), "/"), ".")
	kw := ve.KeywordLocation[strings.LastIndex(ve.KeywordLocation, "/")+1:]
	if kw == "required" || kw == "additionalProperties" {
		for _, m := range quoted.FindAllStringSubmatch(ve.Message, -1) {
			f := m[1]
			if base != "" {
				f = base + "." + f
			}
			*out = append(*out, errx.FieldError{Field: f, Code: kw, Message: ve.Message})
		}
		if len(quoted.FindAllString(ve.Message, -1)) > 0 {
			return
		}
	}
	*out = append(*out, errx.FieldError{Field: base, Code: kw, Message: ve.Message})
}
