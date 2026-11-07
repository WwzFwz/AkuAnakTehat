package contract

import (
	"strings"
	"testing"
	"time"
)

const validItem = `{"observation_id":"obs-000001","station_id":"stn-a","observed_at":"2026-11-14T00:00:00Z",` +
	`"sea_level_anomaly_m":0.42,"wave_height_m":1.8,"quality":"ok","critical":false}`

func check() Check {
	return Check{
		Stations:    Network{"stn-a": {ID: "stn-a"}},
		GeneratedAt: time.Date(2026, 11, 14, 0, 1, 0, 0, time.UTC),
		Limits: Limits{SeaLevelMin: -20, SeaLevelMax: 20, WaveMin: 0, WaveMax: 30, FutureTolerance: time.Minute,
			Qualities: map[string]bool{"ok": true, "suspect": true}},
	}
}

func reasonOf(t *testing.T, item string) string {
	t.Helper()
	_, violation := Validate([]byte(item), check())
	if violation == nil {
		return ""
	}
	return violation.Reason
}

func TestValidateAcceptsContractItem(t *testing.T) {
	obs, violation := Validate([]byte(validItem), check())

	if violation != nil || obs.StationID != "stn-a" || obs.WaveHeight != 1.8 || obs.ObservedAtText != "2026-11-14T00:00:00Z" {
		t.Fatalf("obs %+v violation %v", obs, violation)
	}
}

func TestValidateRejectsMissingField(t *testing.T) {
	item := strings.Replace(validItem, `"wave_height_m":1.8,`, "", 1)

	if reason := reasonOf(t, item); reason != ReasonMissingField {
		t.Fatalf("reason %q", reason)
	}
}

func TestValidateRejectsNullAsMissing(t *testing.T) {
	item := strings.Replace(validItem, `"quality":"ok"`, `"quality":null`, 1)

	if reason := reasonOf(t, item); reason != ReasonMissingField {
		t.Fatalf("reason %q", reason)
	}
}

func TestValidateRejectsNumberSentAsText(t *testing.T) {
	item := strings.Replace(validItem, `"wave_height_m":1.8`, `"wave_height_m":"1.8"`, 1)

	if reason := reasonOf(t, item); reason != ReasonWrongType {
		t.Fatalf("reason %q", reason)
	}
}

func TestValidateRejectsUnparsableTime(t *testing.T) {
	item := strings.Replace(validItem, `2026-11-14T00:00:00Z`, `14/11/2026`, 1)

	if reason := reasonOf(t, item); reason != ReasonWrongType {
		t.Fatalf("reason %q", reason)
	}
}

func TestValidateRejectsValueOutOfRange(t *testing.T) {
	item := strings.Replace(validItem, `"wave_height_m":1.8`, `"wave_height_m":-3`, 1)

	if reason := reasonOf(t, item); reason != ReasonOutOfRange {
		t.Fatalf("reason %q", reason)
	}
}

func TestValidateRejectsUnknownStation(t *testing.T) {
	item := strings.Replace(validItem, `stn-a`, `stn-z`, 1)

	if reason := reasonOf(t, item); reason != ReasonUnknownStation {
		t.Fatalf("reason %q", reason)
	}
}

func TestValidateRejectsObservationFromTheFuture(t *testing.T) {
	item := strings.Replace(validItem, `2026-11-14T00:00:00Z`, `2026-11-14T03:00:00Z`, 1)

	if reason := reasonOf(t, item); reason != ReasonFutureObserved {
		t.Fatalf("reason %q", reason)
	}
}

func TestValidateRejectsUnknownQuality(t *testing.T) {
	item := strings.Replace(validItem, `"quality":"ok"`, `"quality":"great"`, 1)

	if reason := reasonOf(t, item); reason != ReasonBadQuality {
		t.Fatalf("reason %q", reason)
	}
}

func TestValidateRejectsItemThatIsNotObject(t *testing.T) {
	if reason := reasonOf(t, `[1,2]`); reason != ReasonMalformed {
		t.Fatalf("reason %q", reason)
	}
}

func TestParsePageKeepsItemsRaw(t *testing.T) {
	page, err := ParsePage([]byte(`{"items":[` + validItem + `,{"x":1}],"next_cursor":"eyJvIjoyfQ","generated_at":"2026-11-14T00:01:00Z"}`))

	if err != nil || len(page.Items) != 2 || page.NextCursor != "eyJvIjoyfQ" || page.GeneratedAt.IsZero() {
		t.Fatalf("page %+v err %v", page, err)
	}
}

func TestParsePageRejectsTruncatedBody(t *testing.T) {
	body := []byte(`{"items":[` + validItem[:40])

	_, err := ParsePage(body)

	if err != ErrBody || BodyViolation(body).Reason != ReasonTruncatedBody {
		t.Fatalf("err %v", err)
	}
}

func TestParseStationsReadsWrappedList(t *testing.T) {
	network, err := ParseStations([]byte(`{"items":[{"station_id":"stn-a","name":"Cilacap","province":"Jawa Tengah","latitude":-7.7,"longitude":109.0}]}`))

	if err != nil || network["stn-a"].Province != "Jawa Tengah" || network["stn-a"].Latitude != -7.7 {
		t.Fatalf("network %+v err %v", network, err)
	}
}

func TestParseStationsReadsBareArray(t *testing.T) {
	network, err := ParseStations([]byte(`[{"station_id":"stn-b"}]`))

	if err != nil || !network.Known("stn-b") {
		t.Fatalf("network %+v err %v", network, err)
	}
}
