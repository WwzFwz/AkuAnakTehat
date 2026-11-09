package authz

import (
	"errors"
	"testing"
)

const (
	media     = "hazard:read:summary"
	fieldTeam = "hazard:read:summary hazard:read:raw field-report:write alert:read"
)

func TestSummaryReadNeedsTheSummaryScope(t *testing.T) {
	err := Allowed("alert:read", nil)

	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("err %v", err)
	}
}

func TestSummaryReadAllowsSummaryFields(t *testing.T) {
	err := Allowed(media, []string{"hazard_id", "severity"})

	if err != nil {
		t.Fatalf("err %v", err)
	}
}

func TestSummaryReadHidesRawFieldsFromMedia(t *testing.T) {
	err := Allowed(media, []string{"hazard_id", "attributes"})

	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("err %v", err)
	}
}

func TestSummaryReadShowsRawFieldsToRawScope(t *testing.T) {
	err := Allowed(fieldTeam, []string{"latitude"})

	if err != nil {
		t.Fatalf("err %v", err)
	}
}

func TestUnknownFieldIsInvalid(t *testing.T) {
	err := Allowed(media, []string{"future_internal_field"})

	if !errors.Is(err, ErrFields) {
		t.Fatalf("err %v", err)
	}
}

func TestProtectedFieldWinsOverUnknownField(t *testing.T) {
	err := Allowed(media, []string{"future_internal_field", "source_ref_id"})

	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("err %v", err)
	}
}

func TestRawReadNeedsTheRawScope(t *testing.T) {
	err := AllowedRaw(media, nil)

	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("err %v", err)
	}
}

func TestRawReadAllowsTheRawScope(t *testing.T) {
	err := AllowedRaw(fieldTeam, []string{"attributes"})

	if err != nil {
		t.Fatalf("err %v", err)
	}
}

func TestRawReadStillChecksFields(t *testing.T) {
	err := AllowedRaw(fieldTeam, []string{"secret_column"})

	if !errors.Is(err, ErrFields) {
		t.Fatalf("err %v", err)
	}
}
