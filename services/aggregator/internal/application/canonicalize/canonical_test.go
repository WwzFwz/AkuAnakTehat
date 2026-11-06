package canonicalize

import (
	"errors"
	"strings"
	"testing"
)

const wildfire = `{"hazard_id":"3d6579af-1817-554e-9074-8530f89a72e2","source":"SATELIT","source_ref_id":"fire-0a41c7","hazard_type":"WILDFIRE","severity":"SIAGA","area_name":"Kalimantan Tengah","latitude":-2.5,"longitude":113.8,"occurred_at":"2026-11-12T02:43:00Z","attributes":{"detection_count":6}}`

func TestDecodeCanonicalAcceptsContractExample(t *testing.T) {
	item := DecodeCanonical([]byte(wildfire))

	if item.Err != nil || item.Canonical.Type != "WILDFIRE" || item.HazardID != "3d6579af-1817-554e-9074-8530f89a72e2" {
		t.Fatalf("got %+v", item)
	}
}

func TestDecodeCanonicalRejectsForeignHazardID(t *testing.T) {
	body := strings.Replace(wildfire, "3d6579af", "00000000", 1)

	item := DecodeCanonical([]byte(body))

	if !errors.Is(item.Err, ErrHazardIDMismatch) {
		t.Fatalf("got %v", item.Err)
	}
}

func TestDecodeCanonicalRejectsTypeFromOtherSource(t *testing.T) {
	body := strings.Replace(wildfire, `"hazard_type":"WILDFIRE"`, `"hazard_type":"SEISMIC"`, 1)

	item := DecodeCanonical([]byte(body))

	if !errors.Is(item.Err, ErrInvalidValue) {
		t.Fatalf("got %v", item.Err)
	}
}

func TestDecodeCanonicalRejectsPolledSource(t *testing.T) {
	body := strings.Replace(wildfire, `"source":"SATELIT"`, `"source":"BMKG"`, 1)

	item := DecodeCanonical([]byte(body))

	if !errors.Is(item.Err, ErrInvalidValue) {
		t.Fatalf("got %v", item.Err)
	}
}
