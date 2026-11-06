package canonicalize

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

// fieldReader consumes required fields from one record and keeps the first problem.
// Whatever is left afterwards is the set of unknown fields.
type fieldReader struct {
	values map[string]json.RawMessage
	err    error
}

func (f *fieldReader) text(key string) string {
	var value string
	f.read(key, "string", &value)
	return value
}

func (f *fieldReader) number(key string) float64 {
	var value float64
	f.read(key, "number", &value)
	return value
}

func (f *fieldReader) boolean(key string) bool {
	var value bool
	f.read(key, "boolean", &value)
	return value
}

func (f *fieldReader) texts(key string) []string {
	var value []string
	f.read(key, "array", &value)
	return value
}

func (f *fieldReader) object(key string) map[string]json.RawMessage {
	value := map[string]json.RawMessage{}
	f.read(key, "object", &value)
	return value
}

func (f *fieldReader) integer(key string) int {
	value := f.number(key)
	if f.err == nil && (value != math.Trunc(value) || math.Abs(value) > 1<<31) {
		f.fail(fmt.Errorf("%w: field '%s' bukan bilangan bulat", ErrInvalidValue, key))
	}
	return int(value)
}

func (f *fieldReader) stamp(key string) time.Time {
	text := f.text(key)
	if f.err != nil {
		return time.Time{}
	}
	value, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		f.fail(fmt.Errorf("%w: field '%s' bukan waktu RFC 3339", ErrInvalidValue, key))
	}
	return value.UTC().Truncate(time.Microsecond)
}

func (f *fieldReader) read(key, expected string, dst any) {
	raw, ok := f.values[key]
	delete(f.values, key)
	if f.err != nil {
		return
	}
	if !ok {
		f.fail(fmt.Errorf("%w: field wajib '%s' hilang", ErrSchemaIncompatible, key))
		return
	}
	if actual := jsonKind(raw); actual != expected {
		f.fail(fmt.Errorf("%w: field '%s' berubah dari %s menjadi %s", ErrSchemaIncompatible, key, expected, actual))
		return
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		f.fail(fmt.Errorf("%w: field '%s' tidak dapat dibaca", ErrInvalidValue, key))
	}
}

func (f *fieldReader) fail(err error) {
	if f.err == nil {
		f.err = err
	}
}

func (f *fieldReader) require(valid bool, detail string) {
	if !valid {
		f.fail(fmt.Errorf("%w: %s", ErrInvalidValue, detail))
	}
}

func jsonKind(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "kosong"
	}
	switch trimmed[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}
