package httpapi

import (
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/analytics"
	"example.com/akuanaktehat/aggregator/internal/application/query"
	"example.com/akuanaktehat/aggregator/internal/application/unprocessed"
	"net/http"
)

var errInvalidBody = errors.New("invalid_body")

var badRequests = []struct {
	err     error
	code    string
	message string
}{
	{query.ErrInvalidQuery, "invalid_query", "query is invalid"},
	{query.ErrInvalidType, "invalid_type", "type is invalid"},
	{query.ErrInvalidSeverity, "invalid_severity", "severity is invalid"},
	{query.ErrInvalidSince, "invalid_since", "since is invalid"},
	{query.ErrInvalidLimit, "invalid_limit", "limit is invalid"},
	{query.ErrInvalidCursor, "invalid_cursor", "cursor is invalid"},
	{analytics.ErrInvalidRange, "invalid_range", "time range is invalid"},
	{analytics.ErrInvalidBucket, "invalid_bucket", "bucket is invalid"},
	{unprocessed.ErrBadRequest, "invalid_query", "query is invalid"},
	{errInvalidBody, "invalid_body", "request body is invalid"},
}

func classifyError(err error) errorBody {
	for _, bad := range badRequests {
		if errors.Is(err, bad.err) {
			return errorBody{http.StatusBadRequest, bad.code, bad.message}
		}
	}
	switch {
	case errors.Is(err, query.ErrNotFound), errors.Is(err, unprocessed.ErrNotFound):
		return errorBody{http.StatusNotFound, "not_found", "resource was not found"}
	case errors.Is(err, query.ErrUnitUnavailable):
		return errorBody{http.StatusServiceUnavailable, "unit_unavailable", "every copy of the owning shard is unreachable"}
	}
	return errorBody{http.StatusServiceUnavailable, "dependency_unavailable", "storage is unavailable"}
}
