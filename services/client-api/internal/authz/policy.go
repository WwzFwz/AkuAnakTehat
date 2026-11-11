package authz

import (
	"errors"
	"strings"
)

var ErrForbidden = errors.New("insufficient_scope")
var ErrFields = errors.New("invalid_fields")
var Summary = []string{"hazard_id", "source", "hazard_type", "severity", "area_name", "occurred_at", "ingested_at"}
var Raw = []string{"source_ref_id", "latitude", "longitude", "attributes"}

const (
	summaryScope = "hazard:read:summary"
	rawScope     = "hazard:read:raw"
)

func Has(scope, want string) bool {
	for _, s := range strings.Fields(scope) {
		if s == want {
			return true
		}
	}
	return false
}

// Allowed checks a summary read: the summary scope, and only fields the scope may see.
func Allowed(scope string, fields []string) error {
	if !Has(scope, summaryScope) {
		return ErrForbidden
	}
	return checkFields(scope, fields)
}

// AllowedRaw checks a raw read, which also needs the raw scope.
func AllowedRaw(scope string, fields []string) error {
	if !Has(scope, summaryScope) || !Has(scope, rawScope) {
		return ErrForbidden
	}
	return checkFields(scope, fields)
}

// checkFields reports protected fields before unknown ones, so an explicit request
// for a raw field without the raw scope stays 403 rather than 400.
func checkFields(scope string, fields []string) error {
	allowed := map[string]bool{}
	for _, s := range Summary {
		allowed[s] = true
	}
	for _, s := range Raw {
		allowed[s] = Has(scope, rawScope)
	}
	for _, s := range fields {
		if ok, known := allowed[s]; known && !ok {
			return ErrForbidden
		}
	}
	for _, s := range fields {
		if _, known := allowed[s]; !known {
			return ErrFields
		}
	}
	return nil
}
