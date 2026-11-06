package canonicalize

import (
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// MaxPayloadBytes leaves room for Kafka headers under the 16 MiB topic limit.
const MaxPayloadBytes = 15 << 20

// MaxDepth bounds JSON nesting before any decoder allocates for it.
const MaxDepth = 64

// Problems that no retry can fix. Each is a reason code in docs/api/ops.md.
var (
	ErrOversized          = errors.New("oversized")
	ErrInvalidUTF8        = errors.New("invalid_utf8")
	ErrTooDeep            = errors.New("too_deep")
	ErrTruncated          = errors.New("truncated")
	ErrMalformed          = errors.New("malformed")
	ErrSchemaIncompatible = errors.New("schema_incompatible")
	ErrInvalidValue       = errors.New("invalid_value")
	ErrUnknownReference   = errors.New("unknown_reference")
	ErrHazardIDMismatch   = errors.New("hazard_id_mismatch")
)

// CheckReadable rejects payloads that must not reach a JSON decoder.
func CheckReadable(body []byte) error {
	if len(body) > MaxPayloadBytes {
		return ErrOversized
	}
	if !utf8.Valid(body) {
		return ErrInvalidUTF8
	}
	depth, unterminated := scanNesting(body)
	if depth > MaxDepth {
		return ErrTooDeep
	}
	if unterminated {
		return ErrTruncated
	}
	if !json.Valid(body) {
		return ErrMalformed
	}
	return nil
}

func scanNesting(body []byte) (maxDepth int, unterminated bool) {
	depth, inString, escaped := 0, false, false
	for _, b := range body {
		if inString {
			switch {
			case escaped:
				escaped = false
			case b == '\\':
				escaped = true
			case b == '"':
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '[', '{':
			depth++
			maxDepth = max(maxDepth, depth)
		case ']', '}':
			depth--
		}
	}
	return maxDepth, inString || depth > 0
}
