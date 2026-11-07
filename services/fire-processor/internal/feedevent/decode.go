// Package feedevent decodes the raw Feed Satelit events stored by feed-connector.
package feedevent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"example.com/akuanaktehat/fire-processor/internal/fire"
)

// Kind is the SSE event name carried in the kind header.
type Kind string

// Event kinds of the feed.
const (
	KindDetection Kind = "detection"
	KindUpdate    Kind = "update"
	KindRetract   Kind = "retract"
	KindHeartbeat Kind = "heartbeat"
)

// ErrInvalid means the event cannot be used; the processor counts and skips it.
var ErrInvalid = errors.New("invalid feed event")

// Event is a decoded feed event. Only the fields of its kind are set.
type Event struct {
	Kind          Kind
	Detection     fire.Detection
	Key           string
	Change        fire.Change
	VirtualSecond int64
}

// Decode turns one record value into an Event.
func Decode(kind string, value []byte) (Event, error) {
	switch Kind(kind) {
	case KindDetection:
		return decodeDetection(value)
	case KindUpdate:
		return decodeUpdate(value)
	case KindRetract:
		return decodeRetract(value)
	case KindHeartbeat:
		return decodeHeartbeat(value)
	}
	return Event{}, fmt.Errorf("%w: unknown kind %q", ErrInvalid, kind)
}

type rawDetection struct {
	Satellite  string          `json:"satellite"`
	AcqDate    string          `json:"acq_date"`
	AcqTime    json.RawMessage `json:"acq_time"`
	Latitude   json.RawMessage `json:"latitude"`
	Longitude  json.RawMessage `json:"longitude"`
	Confidence string          `json:"confidence"`
	FRP        *float64        `json:"frp"`
}

func decodeDetection(value []byte) (Event, error) {
	var body struct {
		Detection *rawDetection `json:"detection"`
	}
	if err := json.Unmarshal(value, &body); err != nil || body.Detection == nil {
		return Event{}, fmt.Errorf("%w: detection body", ErrInvalid)
	}
	d, err := toDetection(*body.Detection)
	return Event{Kind: KindDetection, Detection: d}, err
}

func toDetection(raw rawDetection) (fire.Detection, error) {
	acqTime, latText, lonText := token(raw.AcqTime), token(raw.Latitude), token(raw.Longitude)
	minute, err := minuteOf(raw.AcqDate, acqTime)
	lat, latErr := strconv.ParseFloat(latText, 64)
	lon, lonErr := strconv.ParseFloat(lonText, 64)
	switch {
	case err != nil:
		return fire.Detection{}, err
	case latErr != nil || lonErr != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180:
		return fire.Detection{}, fmt.Errorf("%w: coordinates", ErrInvalid)
	case raw.Satellite == "" || raw.Confidence == "" || raw.FRP == nil:
		return fire.Detection{}, fmt.Errorf("%w: missing satellite, confidence, or frp", ErrInvalid)
	}
	key := raw.Satellite + "|" + raw.AcqDate + "|" + acqTime + "|" + latText + "|" + lonText
	return fire.Detection{Key: key, Satellite: raw.Satellite, Minute: minute, Latitude: lat, Longitude: lon,
		Confidence: raw.Confidence, FRPHundredths: hundredths(*raw.FRP)}, nil
}

// token returns the JSON token text unchanged, or the content of a JSON string.
// The detection key must use the feed's own text, for example -2.51230 keeps its zero.
func token(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return text
		}
	}
	return string(raw)
}

// minuteOf joins acq_date and acq_time (HHMM, UTC) into Unix minutes.
func minuteOf(date, hhmm string) (int64, error) {
	day, err := time.Parse("2006-01-02", date)
	clock, clockErr := strconv.Atoi(hhmm)
	if err != nil || clockErr != nil || clock < 0 || clock/100 > 23 || clock%100 > 59 {
		return 0, fmt.Errorf("%w: acq_date or acq_time", ErrInvalid)
	}
	return day.Unix()/60 + int64(clock/100*60+clock%100), nil
}

func hundredths(mw float64) int64 { return int64(math.Round(mw * 100)) }

func decodeUpdate(value []byte) (Event, error) {
	var body struct {
		Key     string `json:"key"`
		Changes struct {
			FRP        *float64 `json:"frp"`
			Confidence *string  `json:"confidence"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(value, &body); err != nil || body.Key == "" {
		return Event{}, fmt.Errorf("%w: update body", ErrInvalid)
	}
	change := fire.Change{Confidence: body.Changes.Confidence}
	if body.Changes.FRP != nil {
		frp := hundredths(*body.Changes.FRP)
		change.FRPHundredths = &frp
	}
	return Event{Kind: KindUpdate, Key: body.Key, Change: change}, nil
}

func decodeRetract(value []byte) (Event, error) {
	var body struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(value, &body); err != nil || body.Key == "" {
		return Event{}, fmt.Errorf("%w: retract body", ErrInvalid)
	}
	return Event{Kind: KindRetract, Key: body.Key}, nil
}

func decodeHeartbeat(value []byte) (Event, error) {
	var body struct {
		VirtualNow time.Time `json:"virtual_now"`
	}
	if err := json.Unmarshal(value, &body); err != nil || body.VirtualNow.IsZero() {
		return Event{}, fmt.Errorf("%w: heartbeat body", ErrInvalid)
	}
	return Event{Kind: KindHeartbeat, VirtualSecond: body.VirtualNow.Unix()}, nil
}
