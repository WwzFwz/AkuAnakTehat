// Package sensor calls the Sensor Pantai HTTP API with a short deadline per call.
package sensor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"example.com/akuanaktehat/sensor-adapter/internal/observability"
	"example.com/akuanaktehat/sensor-adapter/internal/poller"
)

// maxBody bounds memory use for one response.
const maxBody = 8 << 20

// Client is safe for concurrent use; the poller still calls it one request at a time.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
	Timeout time.Duration
	Observe func(operation string, started time.Time, err error)
}

// Observations fetches one page after cursor.
func (c *Client) Observations(ctx context.Context, cursor string, limit int) ([]byte, error) {
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	return c.get(ctx, "observations", "/v1/observations?"+query.Encode())
}

// Stations fetches the station list.
func (c *Client) Stations(ctx context.Context) ([]byte, error) {
	return c.get(ctx, "stations", "/v1/stations")
}

func (c *Client) get(ctx context.Context, operation, path string) (body []byte, err error) {
	started := time.Now()
	ctx, span := observability.StartSpan(ctx, "GET sensor", attribute.String("bnpb.operation", operation))
	defer func() {
		c.Observe(operation, started, err)
		if err != nil {
			span.SetStatus(codes.Error, "sensor call failed")
		}
		span.End()
	}()
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.Token)
	observability.InjectHTTP(ctx, request.Header)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", poller.ErrUnavailable, err)
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxBody))
	if response.StatusCode != http.StatusOK {
		return nil, statusError(response)
	}
	if readErr != nil {
		return body, fmt.Errorf("%w: %v", poller.ErrTruncated, readErr)
	}
	return body, nil
}

func statusError(response *http.Response) error {
	switch response.StatusCode {
	case http.StatusTooManyRequests:
		return &poller.RetryAfterError{Wait: retryAfter(response.Header.Get("Retry-After"))}
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w: status %d", poller.ErrUnauthorized, response.StatusCode)
	case http.StatusBadRequest:
		return fmt.Errorf("%w: status %d", poller.ErrRejected, response.StatusCode)
	}
	return fmt.Errorf("%w: status %d", poller.ErrUnavailable, response.StatusCode)
}

// retryAfter reads seconds or an HTTP date; anything else means one second.
func retryAfter(value string) time.Duration {
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(time.Until(at), 0)
	}
	return time.Second
}
