package canonicalize

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestCheckReadableClassifiesBrokenPayloads(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		want error
	}{
		{"oversized", bytes.Repeat([]byte(" "), 15<<20+1), ErrOversized},
		{"invalid utf8", []byte("[\"\xff\"]"), ErrInvalidUTF8},
		{"too deep", []byte(strings.Repeat("[", 65) + strings.Repeat("]", 65)), ErrTooDeep},
		{"truncated array", []byte(`[{"event_id":"E1"`), ErrTruncated},
		{"truncated string", []byte(`["abc`), ErrTruncated},
		{"malformed", []byte(`[1,,2]`), ErrMalformed},
		{"empty", []byte(""), ErrMalformed},
	}
	for _, c := range cases {
		err := CheckReadable(c.body)

		if !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestCheckReadableAcceptsBracketsInsideStrings(t *testing.T) {
	err := CheckReadable([]byte(`[{"note":"a [ \" { b"}]`))

	if err != nil {
		t.Fatalf("valid JSON rejected: %v", err)
	}
}

func TestCheckReadableAcceptsExactDepthLimit(t *testing.T) {
	err := CheckReadable([]byte(strings.Repeat("[", 64) + strings.Repeat("]", 64)))

	if err != nil {
		t.Fatalf("depth 64 rejected: %v", err)
	}
}
