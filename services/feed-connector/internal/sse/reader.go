// Package sse reads a Server-Sent Events stream one event at a time.
package sse

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// Event is one dispatched SSE event. Data keeps the bytes exactly as sent, with
// multi-line data joined by a newline as the SSE specification requires.
type Event struct {
	ID   string
	Name string
	Data []byte
}

// ErrLineTooLong means the stream sent a line above the configured limit.
var ErrLineTooLong = errors.New("sse line exceeds limit")

// Reader parses events from an SSE body.
type Reader struct {
	source  *bufio.Reader
	maxLine int
}

// NewReader wraps body; maxLine bounds memory use for one line.
func NewReader(body io.Reader, maxLine int) *Reader {
	return &Reader{source: bufio.NewReaderSize(body, 64<<10), maxLine: maxLine}
}

// Next returns the next complete event. An event cut off by the end of the stream is
// dropped and io.EOF is returned, because a partial event must be read again.
func (r *Reader) Next() (Event, error) {
	var event Event
	var data [][]byte
	pending := false
	for {
		line, err := r.readLine()
		if err != nil {
			return Event{}, err
		}
		if len(line) == 0 {
			if pending {
				event.Data = bytes.Join(data, []byte("\n"))
				return event, nil
			}
			continue
		}
		if applyField(&event, &data, line) {
			pending = true
		}
	}
}

func applyField(event *Event, data *[][]byte, line []byte) bool {
	if line[0] == ':' {
		return false
	}
	name, value, _ := bytes.Cut(line, []byte(":"))
	value = bytes.TrimPrefix(value, []byte(" "))
	switch string(name) {
	case "id":
		event.ID = string(value)
	case "event":
		event.Name = string(value)
	case "data":
		*data = append(*data, append([]byte(nil), value...))
	default:
		return false
	}
	return true
}

func (r *Reader) readLine() ([]byte, error) {
	var line []byte
	for {
		chunk, isPrefix, err := r.source.ReadLine()
		if err != nil {
			return nil, err
		}
		line = append(line, chunk...)
		if len(line) > r.maxLine {
			return nil, ErrLineTooLong
		}
		if !isPrefix {
			return bytes.TrimSuffix(line, []byte("\r")), nil
		}
	}
}
