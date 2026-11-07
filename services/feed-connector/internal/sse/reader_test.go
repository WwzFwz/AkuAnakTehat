package sse

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestNextReturnsEventFields(t *testing.T) {
	reader := NewReader(strings.NewReader("id: 7\nevent: detection\ndata: {\"offset\":7}\n\n"), 1024)

	event, err := reader.Next()

	if err != nil || event.ID != "7" || event.Name != "detection" || string(event.Data) != `{"offset":7}` {
		t.Fatalf("event %+v err %v", event, err)
	}
}

func TestNextJoinsMultiLineData(t *testing.T) {
	reader := NewReader(strings.NewReader("data: a\ndata: b\n\n"), 1024)

	event, _ := reader.Next()

	if string(event.Data) != "a\nb" {
		t.Fatalf("data %q", event.Data)
	}
}

func TestNextSkipsCommentsAndBlankLines(t *testing.T) {
	reader := NewReader(strings.NewReader(": keepalive\n\n\nid: 1\ndata: x\n\n"), 1024)

	event, _ := reader.Next()

	if event.ID != "1" {
		t.Fatalf("event %+v", event)
	}
}

func TestNextDropsEventCutByEndOfStream(t *testing.T) {
	reader := NewReader(strings.NewReader("id: 1\ndata: x\n\nid: 2\ndata: partial"), 1024)
	_, _ = reader.Next()

	_, err := reader.Next()

	if !errors.Is(err, io.EOF) {
		t.Fatalf("err %v", err)
	}
}

func TestNextAcceptsCarriageReturnLineEndings(t *testing.T) {
	reader := NewReader(strings.NewReader("id: 3\r\ndata: y\r\n\r\n"), 1024)

	event, _ := reader.Next()

	if event.ID != "3" || string(event.Data) != "y" {
		t.Fatalf("event %+v", event)
	}
}

func TestNextRejectsLineAboveLimit(t *testing.T) {
	reader := NewReader(strings.NewReader("data: "+strings.Repeat("x", 100)+"\n\n"), 16)

	_, err := reader.Next()

	if !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("err %v", err)
	}
}
