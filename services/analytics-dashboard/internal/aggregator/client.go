package aggregator

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const summaryPath = "/internal/analytics/summary"

// maxSummaryBytes bounds one answer; by_area grows with the number of areas only.
const maxSummaryBytes = 4 << 20

// ErrInvalidPeriod means the Aggregator rejected the requested range or bucket.
var ErrInvalidPeriod = errors.New("invalid_period")

// ErrUnavailable means no summary could be read: the Aggregator is down, every
// shard is unreachable, the credential is wrong, or the answer is malformed.
var ErrUnavailable = errors.New("dependency_unavailable")

type Client struct {
	baseURL, key string
	http         *http.Client
}

// New uses client as given, so the caller sets its timeout and an instrumented transport.
func New(baseURL, key string, client *http.Client) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), key: key, http: client}
}

// Summary asks the Aggregator once. It never caches, so the numbers always match a
// direct count through the Audit API.
func (c *Client) Summary(ctx context.Context, period Period) (Summary, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.summaryURL(period), nil)
	if err != nil {
		return Summary{}, ErrUnavailable
	}
	request.Header.Set("X-Internal-Key", c.key)
	response, err := c.http.Do(request)
	if err != nil {
		return Summary{}, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Summary{}, statusError(response.StatusCode)
	}
	return decodeSummary(response.Body)
}

func (c *Client) summaryURL(period Period) string {
	query := period.query().Encode()
	if query == "" {
		return c.baseURL + summaryPath
	}
	return c.baseURL + summaryPath + "?" + query
}

func statusError(status int) error {
	if status == http.StatusBadRequest {
		return ErrInvalidPeriod
	}
	return ErrUnavailable
}

func decodeSummary(body io.Reader) (Summary, error) {
	var summary Summary
	decoder := json.NewDecoder(io.LimitReader(body, maxSummaryBytes))
	if err := decoder.Decode(&summary); err != nil || summary.Totals == nil {
		return Summary{}, ErrUnavailable
	}
	if summary.UnavailableUnits == nil {
		summary.UnavailableUnits = []string{}
	}
	return summary, nil
}
