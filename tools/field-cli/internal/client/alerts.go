package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Alert is one event of GET /v1/alerts/stream (docs/api/alerts.md). Raw keeps the
// whole event data for printing.
type Alert struct {
	AlertID    int64           `json:"alert_id"`
	HazardID   string          `json:"hazard_id"`
	Severity   string          `json:"severity"`
	Path       string          `json:"path"`
	ReceivedAt string          `json:"received_at"`
	Raw        json.RawMessage `json:"-"`
}

// Receipt is the answer of POST /v1/alerts/{alert_id}/receipt.
type Receipt struct {
	AlertID      int64  `json:"alert_id"`
	DeviceID     string `json:"device_id"`
	FirstReceipt bool   `json:"first_receipt"`
}

// StreamConfig says what to do with each alert. OnAlert runs once per alert_id even
// when the Notifier resends it; OnReceipt runs after every receipt attempt.
type StreamConfig struct {
	DeviceID    string
	OnAlert     func(Alert) error
	OnReceipt   func(Alert, Receipt, error)
	IdleTimeout time.Duration
	MaxBackoff  time.Duration
}

var deviceIDShape = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// errStreamEnded marks a stream that closed or went silent and should be reopened.
var errStreamEnded = errors.New("alert stream ended")

// StreamAlerts keeps the alert stream open until ctx ends. It reconnects with a
// growing pause after any failure, except a request the Notifier will always refuse.
func (c *Client) StreamAlerts(ctx context.Context, cfg StreamConfig) error {
	if !deviceIDShape.MatchString(cfg.DeviceID) || cfg.OnAlert == nil {
		return fmt.Errorf("%w: device id must be 1-64 of [A-Za-z0-9._-]", ErrInvalidConfiguration)
	}
	cfg = withStreamDefaults(cfg)
	seen := map[int64]bool{}
	pause := time.Second
	for {
		received, err := c.streamOnce(ctx, cfg, seen)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if permanent(err) {
			return err
		}
		if received {
			pause = time.Second
		}
		if !sleep(ctx, pause) {
			return ctx.Err()
		}
		pause = min(2*pause, cfg.MaxBackoff)
	}
}

func withStreamDefaults(cfg StreamConfig) StreamConfig {
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 45 * time.Second
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = 30 * time.Second
	}
	return cfg
}

// streamOnce reads one connection until it fails, closes, or stays silent longer
// than IdleTimeout. It reports whether any alert arrived.
func (c *Client) streamOnce(ctx context.Context, cfg StreamConfig, seen map[int64]bool) (bool, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := time.AfterFunc(cfg.IdleTimeout, cancel)
	defer idle.Stop()
	resp, err := c.openStream(streamCtx, cfg.DeviceID)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	received := false
	err = readEvents(resp, func() { idle.Reset(cfg.IdleTimeout) }, func(data []byte) error {
		received = true
		return c.handleAlert(ctx, cfg, seen, data)
	})
	if err == nil || streamCtx.Err() != nil {
		err = errStreamEnded
	}
	return received, err
}

func (c *Client) openStream(ctx context.Context, deviceID string) (*http.Response, error) {
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return nil, err
	}
	u := *c.apiURL
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/alerts/stream"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrInvalidConfiguration
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Device-ID", deviceID)
	resp, err := c.streamClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("opening alert stream: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	body, _ := readBody(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		c.tokens.invalidateToken(token)
	}
	return nil, &APIError{Status: resp.StatusCode, Code: errorCode(body)}
}

// readEvents parses Server-Sent Events. Every line, comments included, counts as
// life; each complete event's data goes to dispatch.
func readEvents(resp *http.Response, alive func(), dispatch func([]byte) error) error {
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), maxBodyBytes)
	var data strings.Builder
	for scanner.Scan() {
		alive()
		line := scanner.Text()
		switch {
		case line == "":
			if data.Len() > 0 {
				if err := dispatch([]byte(data.String())); err != nil {
					return err
				}
				data.Reset()
			}
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	return scanner.Err()
}

// handleAlert shows an alert the first time its alert_id arrives and confirms it
// every time, because the Notifier resends until a receipt is recorded.
func (c *Client) handleAlert(ctx context.Context, cfg StreamConfig, seen map[int64]bool, data []byte) error {
	var alert Alert
	if err := json.Unmarshal(data, &alert); err != nil || alert.AlertID <= 0 {
		return fmt.Errorf("%w: alert event", ErrInvalidResponse)
	}
	alert.Raw = append(json.RawMessage(nil), data...)
	if !seen[alert.AlertID] {
		if err := cfg.OnAlert(alert); err != nil {
			return err
		}
		seen[alert.AlertID] = true
	}
	receipt, err := c.SendReceipt(ctx, cfg.DeviceID, alert.AlertID)
	if cfg.OnReceipt != nil {
		cfg.OnReceipt(alert, receipt, err)
	}
	return nil
}

// SendReceipt confirms one alert for one device. Sending it again is safe.
func (c *Client) SendReceipt(ctx context.Context, deviceID string, alertID int64) (Receipt, error) {
	path := "/v1/alerts/" + strconv.FormatInt(alertID, 10) + "/receipt"
	body, err := c.call(ctx, apiRequest{method: http.MethodPost, path: path, header: http.Header{"X-Device-Id": {deviceID}}})
	if err != nil {
		return Receipt{}, err
	}
	var receipt Receipt
	if err := json.Unmarshal(body, &receipt); err != nil {
		return Receipt{}, ErrInvalidResponse
	}
	return receipt, nil
}

// permanent reports failures that reconnecting cannot fix.
func permanent(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusBadRequest || apiErr.Status == http.StatusForbidden
	}
	return errors.Is(err, ErrInvalidConfiguration)
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
