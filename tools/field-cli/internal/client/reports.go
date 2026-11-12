package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"example.com/akuanaktehat/field-cli/internal/report"
)

// SendReport posts one report. Client API answers 202 only after Kafka holds it.
func (c *Client) SendReport(ctx context.Context, r report.Report) error {
	if err := r.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	header := http.Header{"Content-Type": {"application/json"}}
	_, err = c.call(ctx, apiRequest{method: http.MethodPost, path: "/field-reports", body: body, header: header})
	return err
}

// SendPending sends every spooled report that is not accepted yet, keeping its
// report_id, and marks each one accepted after a 2xx answer. It stops at the first
// failure so the remaining reports stay spooled for the next attempt.
func (c *Client) SendPending(ctx context.Context, spool *report.Spool) (int, error) {
	pending, err := spool.Pending()
	if err != nil {
		return 0, err
	}
	for sent, r := range pending {
		if err := c.SendReport(ctx, r); err != nil {
			return sent, fmt.Errorf("report %s is still pending: %w", r.ReportID, err)
		}
		if err := spool.MarkAccepted(r.ReportID); err != nil {
			return sent, err
		}
	}
	return len(pending), nil
}

// IsRetryable reports whether sending again later can succeed: the network failed,
// or the service answered 429 or a 5xx such as 503 while Kafka is unavailable.
func IsRetryable(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return err != nil && !errors.Is(err, report.ErrInvalidReport) && !errors.Is(err, ErrInvalidConfiguration)
	}
	return apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= 500
}
