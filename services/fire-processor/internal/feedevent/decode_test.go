package feedevent

import (
	"errors"
	"testing"
	"time"
)

const detection = `{"offset":2,"detection":{"version":"2.0NRT","scan":0.55,"acq_date":"2026-11-13","acq_time":2354,` +
	`"bright_ti4":367.0,"bright_ti5":303.59,"confidence":"h","daynight":"D","frp":7.82,"instrument":"VIIRS",` +
	`"latitude":0.91760,"longitude":116.02071,"satellite":"N","track":0.62}}`

func TestDecodeDetectionKeepsFeedTokensInKey(t *testing.T) {
	event, err := Decode("detection", []byte(detection))

	if err != nil || event.Detection.Key != "N|2026-11-13|2354|0.91760|116.02071" {
		t.Fatalf("key %q err %v", event.Detection.Key, err)
	}
}

func TestDecodeDetectionUsesSatelliteTimeInUTC(t *testing.T) {
	event, _ := Decode("detection", []byte(detection))

	want := time.Date(2026, 11, 13, 23, 54, 0, 0, time.UTC).Unix() / 60
	if event.Detection.Minute != want {
		t.Fatalf("minute %d want %d", event.Detection.Minute, want)
	}
}

func TestDecodeDetectionReadsShortAcqTime(t *testing.T) {
	body := `{"detection":{"acq_date":"2026-11-14","acq_time":7,"latitude":1,"longitude":2,"confidence":"n","frp":1,"satellite":"N21"}}`

	event, _ := Decode("detection", []byte(body))

	want := time.Date(2026, 11, 14, 0, 7, 0, 0, time.UTC).Unix() / 60
	if event.Detection.Minute != want || event.Detection.Key != "N21|2026-11-14|7|1|2" {
		t.Fatalf("event %+v", event.Detection)
	}
}

func TestDecodeDetectionStoresFRPInHundredths(t *testing.T) {
	event, _ := Decode("detection", []byte(detection))

	if event.Detection.FRPHundredths != 782 {
		t.Fatalf("frp %d", event.Detection.FRPHundredths)
	}
}

func TestDecodeDetectionRejectsInvalidTime(t *testing.T) {
	body := `{"detection":{"acq_date":"2026-11-14","acq_time":2475,"latitude":1,"longitude":2,"confidence":"n","frp":1,"satellite":"N"}}`

	_, err := Decode("detection", []byte(body))

	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err %v", err)
	}
}

func TestDecodeUpdateReadsChanges(t *testing.T) {
	body := `{"offset":11,"key":"N|2026-11-13|2354|0.91762|116.02071","changes":{"bright_ti5":272.46,"frp":3.32,"confidence":"l"}}`

	event, err := Decode("update", []byte(body))

	if err != nil || *event.Change.FRPHundredths != 332 || *event.Change.Confidence != "l" || event.Key == "" {
		t.Fatalf("event %+v err %v", event, err)
	}
}

func TestDecodeRetractReadsKey(t *testing.T) {
	event, err := Decode("retract", []byte(`{"offset":85,"reason":"false_positive","key":"N20|2026-11-13|2312|0.92292|116.01954"}`))

	if err != nil || event.Key != "N20|2026-11-13|2312|0.92292|116.01954" {
		t.Fatalf("event %+v err %v", event, err)
	}
}

func TestDecodeHeartbeatReadsVirtualTime(t *testing.T) {
	event, err := Decode("heartbeat", []byte(`{"offset":5633,"virtual_now":"2026-11-14T09:17:55Z"}`))

	if err != nil || event.VirtualSecond != time.Date(2026, 11, 14, 9, 17, 55, 0, time.UTC).Unix() {
		t.Fatalf("event %+v err %v", event, err)
	}
}

func TestDecodeRejectsUnknownKind(t *testing.T) {
	_, err := Decode("surprise", []byte(`{}`))

	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err %v", err)
	}
}
