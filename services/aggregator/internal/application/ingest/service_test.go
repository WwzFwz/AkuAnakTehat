package ingest

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
	"strings"
	"testing"
	"time"
)

var received = time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)

func seismicBody(id string, magnitude float64) string {
	return fmt.Sprintf(`[{"event_id":"%s","magnitude":%v,"depth_km":10,"epicenter_lat":-7.5,"epicenter_lon":110.4,"region_name":"Selatan Jawa","occurred_at":"2026-11-13T23:59:00Z","potential_tsunami":false}]`, id, magnitude)
}

func volcanicBody(id, volcano, alert string) string {
	return fmt.Sprintf(`[{"report_id":"%s","volcano_id":"%s","alert_level":"%s","eruption_count_24h":1,"ash_column_height_m":50,"reported_at":"2026-11-13T23:00:00Z"}]`, id, volcano, alert)
}

func pollMessage(id, endpoint, body string, offset int64) Message {
	return Message{ID: id, Kind: KindPollResponse, Source: canonicalize.Source(endpoint), Endpoint: endpoint,
		CorrelationID: "corr-" + id, ReceivedAt: received.Add(time.Duration(offset) * time.Second),
		PollPosition: received, Payload: []byte(body), Position: Position{Stream: "ingest/0", Offset: offset}}
}

func newService(store *memStore) *Service {
	return &Service{Store: store, Volcanoes: map[string]canonicalize.Volcano{"merapi": {Name: "Merapi", Latitude: -7.54, Longitude: 110.44}}}
}

func TestPollResponseStoresOnceAcrossRedelivery(t *testing.T) {
	store := newMemStore()
	service := newService(store)
	message := pollMessage("m1", canonicalize.SeismicEndpoint, seismicBody("E1", 6.7), 1)

	_, first := service.Handle(context.Background(), message)
	result, second := service.Handle(context.Background(), message)

	if first != nil || second != nil || result.Unchanged != 1 || len(store.state.outbox) != 1 {
		t.Fatalf("errors %v %v, result %+v, outbox %d", first, second, result, len(store.state.outbox))
	}
	stored := store.state.hazards[hazard.NewHazardID("BMKG", "E1")]
	if stored.Record.Version != 1 || stored.Record.Event.Severity != "SIAGA" {
		t.Fatalf("stored %+v", stored.Record)
	}
}

func TestPollResponseAdvancesPositionAfterRecords(t *testing.T) {
	store := newMemStore()
	message := pollMessage("m1", canonicalize.SeismicEndpoint, seismicBody("E1", 5), 1)

	_, err := newService(store).Handle(context.Background(), message)

	if err != nil || !store.positions[canonicalize.SeismicEndpoint].Equal(received) {
		t.Fatalf("err %v, positions %v", err, store.positions)
	}
	if len(store.polls) != 1 || store.polls[0].Outcome != PollHealthy {
		t.Fatalf("polls %+v", store.polls)
	}
}

func TestBadRecordIsParkedWhileOthersApply(t *testing.T) {
	store := newMemStore()
	body := `[` + strings.Trim(volcanicBody("VR-1", "merapi", "Siaga"), "[]") + `,` + strings.Trim(volcanicBody("VR-2", "merapi", "Siaga"), "[]") + `]`
	body = strings.Replace(body, `"report_id":"VR-2","volcano_id":"merapi","alert_level":"Siaga"`, `"report_id":"VR-2","volcano_id":"merapi","alert_level":3`, 1)

	result, err := newService(store).Handle(context.Background(), pollMessage("m1", canonicalize.VolcanicEndpoint, body, 1))

	if err != nil || result.Stored != 1 || result.Unprocessed != 1 {
		t.Fatalf("err %v result %+v", err, result)
	}
	row := store.state.unprocessed["m1#1"]
	if row.Status != StatusParked || row.Retryable || !strings.HasPrefix(row.Reason, "schema_incompatible") {
		t.Fatalf("row %+v", row)
	}
	if store.polls[0].Outcome != PollDegraded {
		t.Fatalf("poll status %+v", store.polls[0])
	}
}

func TestLaterRecordWaitsBehindParkedRecordAndKeepsOrder(t *testing.T) {
	store := newMemStore()
	service := newService(store)
	ctx := context.Background()
	_, _ = service.Handle(ctx, pollMessage("m1", canonicalize.VolcanicEndpoint, volcanicBody("VR-1", "kelud", "Siaga"), 1))
	_, _ = service.Handle(ctx, pollMessage("m2", canonicalize.VolcanicEndpoint, volcanicBody("VR-1", "kelud", "Awas"), 2))
	service.Volcanoes["kelud"] = canonicalize.Volcano{Name: "Kelud", Latitude: -7.93, Longitude: 112.31}

	first, err := service.Reprocess(ctx, store.state.unprocessed["m1#0"])
	store.markRecovered("m1#0")
	second, err2 := service.Reprocess(ctx, store.state.unprocessed["m2#0"])
	store.markRecovered("m2#0")

	if err != nil || err2 != nil || !first.Resolves("m1#0") || !second.Resolves("m2#0") {
		t.Fatalf("errors %v %v, results %+v %+v", err, err2, first, second)
	}
	stored := store.state.hazards[hazard.NewHazardID("PVMBG", "VR-1")]
	if stored.Record.Version != 2 || stored.Record.Event.Severity != "AWAS" || len(store.state.outbox) != 2 {
		t.Fatalf("version %d severity %s outbox %d", stored.Record.Version, stored.Record.Event.Severity, len(store.state.outbox))
	}
	if len(store.state.held) != 0 || len(store.openRows()) != 0 {
		t.Fatalf("held %v open %v", store.state.held, store.openRows())
	}
}

func TestHeldRecordCannotJumpTheQueue(t *testing.T) {
	store := newMemStore()
	service := newService(store)
	ctx := context.Background()
	_, _ = service.Handle(ctx, pollMessage("m1", canonicalize.VolcanicEndpoint, volcanicBody("VR-1", "kelud", "Siaga"), 1))
	_, _ = service.Handle(ctx, pollMessage("m2", canonicalize.VolcanicEndpoint, volcanicBody("VR-1", "merapi", "Awas"), 2))

	result, err := service.Reprocess(ctx, store.state.unprocessed["m2#0"])

	if err != nil || result.Resolves("m2#0") || len(store.state.hazards) != 0 {
		t.Fatalf("err %v result %+v hazards %d", err, result, len(store.state.hazards))
	}
}

func TestOlderOffsetDoesNotOverwriteNewerData(t *testing.T) {
	store := newMemStore()
	service := newService(store)
	ctx := context.Background()
	_, _ = service.Handle(ctx, pollMessage("new", canonicalize.SeismicEndpoint, seismicBody("E1", 6.7), 9))

	result, err := service.Handle(ctx, pollMessage("old", canonicalize.SeismicEndpoint, seismicBody("E1", 5.1), 3))

	if err != nil || result.Stale != 1 || store.state.hazards[hazard.NewHazardID("BMKG", "E1")].Record.Event.Severity != "SIAGA" {
		t.Fatalf("err %v result %+v", err, result)
	}
}

func TestWarningRaisesSeverityOfStoredEarthquake(t *testing.T) {
	store := newMemStore()
	service := newService(store)
	ctx := context.Background()
	quake := strings.Replace(seismicBody("E1", 7), `"potential_tsunami":false`, `"potential_tsunami":true`, 1)
	_, _ = service.Handle(ctx, pollMessage("m1", canonicalize.SeismicEndpoint, quake, 5))
	warning := `[{"warning_id":"W1","related_event_id":"E1","threat_level":"Awas","affected_zones":["Pacitan"],"estimated_arrival":"2026-11-14T00:20:00Z"}]`

	_, err := service.Handle(ctx, pollMessage("m2", canonicalize.WarningEndpoint, warning, 2))

	stored := store.state.hazards[hazard.NewHazardID("BMKG", "E1")]
	if err != nil || stored.Record.Event.Severity != "AWAS" || stored.Record.Version != 2 {
		t.Fatalf("err %v severity %s version %d", err, stored.Record.Event.Severity, stored.Record.Version)
	}
}

func TestCatalogRecordsSkipTheOutbox(t *testing.T) {
	store := newMemStore()
	record := strings.Trim(seismicBody("CAT-1", 5.5), "[]")
	message := Message{ID: "c1", Kind: KindCatalogRecord, Source: "BMKG", Payload: []byte(record), Position: Position{Stream: "catalog/0", Offset: 1}}

	result, err := newService(store).Handle(context.Background(), message)

	if err != nil || result.Stored != 1 || len(store.state.outbox) != 0 || len(store.state.hazards) != 1 {
		t.Fatalf("err %v result %+v outbox %d", err, result, len(store.state.outbox))
	}
}

func TestCanonicalHazardWithWrongIDIsParked(t *testing.T) {
	store := newMemStore()
	body := `{"hazard_id":"00000000-1817-554e-9074-8530f89a72e2","source":"SATELIT","source_ref_id":"fire-0a41c7","hazard_type":"WILDFIRE","severity":"SIAGA","area_name":"Kalimantan Tengah","latitude":-2.5,"longitude":113.8,"occurred_at":"2026-11-12T02:43:00Z","attributes":{}}`

	_, err := newService(store).Handle(context.Background(), Message{ID: "f1", Kind: KindCanonicalHazard, Source: "SATELIT", Payload: []byte(body)})

	if err != nil || store.state.unprocessed["f1"].Reason != "hazard_id_mismatch" {
		t.Fatalf("err %v rows %+v", err, store.state.unprocessed)
	}
}

func TestDivertKeepsMessageAsRetrying(t *testing.T) {
	store := newMemStore()
	message := pollMessage("m1", canonicalize.SeismicEndpoint, seismicBody("E1", 5), 1)

	err := newService(store).Divert(context.Background(), message, context.DeadlineExceeded)

	row := store.state.unprocessed["m1"]
	if err != nil || row.Status != StatusRetrying || !row.Retryable || row.NextAttemptAt == nil {
		t.Fatalf("err %v row %+v", err, row)
	}
}

func TestStorageFailureIsReturnedForRetry(t *testing.T) {
	store := newMemStore()
	store.failTx = errors.New("connection refused")

	_, err := newService(store).Handle(context.Background(), pollMessage("m1", canonicalize.SeismicEndpoint, seismicBody("E1", 5), 1))

	if err == nil || len(store.state.unprocessed) != 0 {
		t.Fatalf("err %v rows %d", err, len(store.state.unprocessed))
	}
}

func TestFieldReportIsStoredOnce(t *testing.T) {
	store := newMemStore()
	service := newService(store)
	id := "0199b1c2-8f00-7000-8000-00000000f001"
	body := `{"report_id":"` + id + `","observed_at":"2026-11-14T00:10:00Z","category":"damage","area_name":"Palu","latitude":-0.89,"longitude":119.87,"description":"Jembatan retak","client_id":"field-team","received_at":"2026-11-14T00:10:02Z"}`
	message := Message{ID: id, Kind: KindFieldReport, Source: SourceFieldReport, Payload: []byte(body)}

	first, _ := service.Handle(context.Background(), message)
	second, err := service.Handle(context.Background(), message)

	if err != nil || first.Stored != 1 || second.Unchanged != 1 || len(store.reports) != 1 {
		t.Fatalf("err %v first %+v second %+v", err, first, second)
	}
}

func TestTruncatedPollResponseIsParkedAsOversized(t *testing.T) {
	store := newMemStore()
	message := pollMessage("m1", canonicalize.SeismicEndpoint, "[{", 1)
	message.Truncation = Truncation{Truncated: true, Size: 20 << 20, SHA256: strings.Repeat("a", 64)}

	_, err := newService(store).Handle(context.Background(), message)

	row := store.state.unprocessed["m1"]
	if err != nil || row.Reason != "oversized" || row.Truncation.Size != 20<<20 {
		t.Fatalf("err %v row %+v", err, row)
	}
}

func TestResentFieldReportIsDuplicateNotConflict(t *testing.T) {
	store := newMemStore()
	service := newService(store)
	id := "0199b1c2-8f00-7000-8000-00000000f002"
	body := `{"report_id":"` + id + `","observed_at":"2026-11-14T00:10:00Z","category":"damage","area_name":"Palu","latitude":-0.89,"longitude":119.87,"description":"Jembatan retak","client_id":"field-team","received_at":"%s"}`
	first := Message{ID: id, Kind: KindFieldReport, Source: SourceFieldReport, Payload: []byte(fmt.Sprintf(body, "2026-11-14T00:10:02Z"))}
	second := Message{ID: id, Kind: KindFieldReport, Source: SourceFieldReport, Payload: []byte(fmt.Sprintf(body, "2026-11-14T00:10:09Z"))}
	_, _ = service.Handle(context.Background(), first)

	report, _ := parseFieldReport(second)
	outcome, err := store.SaveFieldReport(context.Background(), report)

	if err != nil || outcome != ReportDuplicate {
		t.Fatalf("err %v outcome %s", err, outcome)
	}
}

func TestRefetchedStuckRecordIsStoredOnce(t *testing.T) {
	store := newMemStore()
	service := newService(store)
	ctx := context.Background()
	body := volcanicBody("VR-9", "kelud", "Siaga")
	_, _ = service.Handle(ctx, pollMessage("m1", canonicalize.VolcanicEndpoint, body, 1))
	_, _ = service.Handle(ctx, pollMessage("m2", canonicalize.VolcanicEndpoint, body, 2))

	result, err := service.Handle(ctx, pollMessage("m3", canonicalize.VolcanicEndpoint, body, 3))

	if err != nil || len(store.openRows()) != 1 || result.Resolves("m1#0") {
		t.Fatalf("err %v open %v result %+v", err, store.openRows(), result)
	}
}

func TestUnknownFieldsAreReportedOnce(t *testing.T) {
	body := strings.Replace(seismicBody("E7", 5), `"potential_tsunami":false`, `"potential_tsunami":false,"felt_reports":3`, 1)
	body = body[:len(body)-1] + "," + strings.Trim(strings.Replace(seismicBody("E8", 5), `"potential_tsunami":false`, `"potential_tsunami":false,"felt_reports":1`, 1), "[]") + "]"

	result, err := newService(newMemStore()).Handle(context.Background(), pollMessage("m1", canonicalize.SeismicEndpoint, body, 1))

	if err != nil || len(result.UnknownFields) != 1 || result.UnknownFields[0] != "felt_reports" {
		t.Fatalf("err %v unknown %v", err, result.UnknownFields)
	}
}
