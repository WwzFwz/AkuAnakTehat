package aggregator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/observability"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Client struct {
	BaseURL, Key string
	Timeout      time.Duration
	HTTP         *http.Client
	logger       *slog.Logger
	opsOnce      sync.Once
	ops          *http.Client
	// Observe, when set, hears whether each query attempt found the Aggregator
	// overloaded, so admission can shrink before requests queue into timeouts.
	Observe func(overloaded bool)
}

func New(base, key string, timeout time.Duration) *Client {
	return &Client{BaseURL: strings.TrimRight(base, "/"), Key: key, Timeout: timeout, HTTP: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext, MaxIdleConns: 100, MaxIdleConnsPerHost: 100, MaxConnsPerHost: 100, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: timeout}}}
}
func (c *Client) fetch(ctx context.Context, path string, out any) error {
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.BaseURL+path, nil)
	if err != nil {
		return application.ErrUnavailable
	}
	req.Header.Set("X-Internal-Key", c.Key)
	req.Header.Set("X-Correlation-ID", observability.ID(ctx))
	for attempt := 1; attempt <= 2; attempt++ {
		attemptCtx, cancel := c.attemptContext(ctx, attempt)
		retry, err := c.fetchAttempt(req.Clone(attemptCtx), attempt, out)
		cancel()
		if !retry || ctx.Err() != nil || attempt == 2 {
			return err
		}
		c.dropIdleConnections()
	}
	return application.ErrUnavailable
}

// firstAttemptShare is the part of the deadline the first attempt may use. During a
// rollout the first attempt can reach an Aggregator that is shutting down and never
// answers; without a share of its own the retry would start with no time left.
const firstAttemptShare = 0.6

func (c *Client) attemptContext(ctx context.Context, attempt int) (context.Context, context.CancelFunc) {
	if attempt > 1 || c.Timeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, time.Duration(float64(c.Timeout)*firstAttemptShare))
}

// dropIdleConnections makes the retry dial a fresh connection, which the Service
// routes to a ready pod, instead of reusing one to the pod that just failed.
func (c *Client) dropIdleConnections() {
	if transport, ok := c.HTTP.Transport.(interface{ CloseIdleConnections() }); ok {
		transport.CloseIdleConnections()
	}
}

// fetchAttempt measures one HTTP attempt through body consumption and decoding.
// Transport failures and bodies cut off mid-read may be retried, since every fetch
// is a GET; the caller owns the shared deadline.
func (c *Client) fetchAttempt(req *http.Request, attempt int, out any) (bool, error) {
	start := time.Now()
	status, result := 0, "success"
	defer func() {
		logger := c.logger
		if logger == nil {
			logger = observability.Logger()
		}
		logger.Info("upstream_request", "operation", "aggregator_get",
			"correlation_id", observability.ID(req.Context()), "attempt", attempt,
			"latency_ms", float64(time.Since(start))/float64(time.Millisecond),
			"status", status, "result", result)
		c.observe(status, result)
	}()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		result = "transport_error"
		if errors.Is(err, context.Canceled) {
			result = "canceled"
		} else if errors.Is(err, context.DeadlineExceeded) {
			result = "timeout"
		}
		return true, application.ErrUnavailable
	}
	status = resp.StatusCode
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil {
		result = "body_read_error"
		return true, application.ErrUnavailable
	}
	if len(b) > 8<<20 {
		result = "response_too_large"
		return false, application.ErrUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		result = "http_error"
		return false, classifyUpstream(resp.StatusCode, b)
	}
	if out != nil {
		decoder := json.NewDecoder(bytes.NewReader(b))
		decoder.UseNumber()
		if decoder.Decode(out) != nil {
			result = "invalid_json"
			return false, application.ErrUnavailable
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			result = "invalid_json"
			return false, application.ErrUnavailable
		}
	}
	return false, nil
}

// observe reports a timeout, 429, or 503 as overload and a success as health. Other
// outcomes, such as a refused connection or a 404, say nothing about load.
func (c *Client) observe(status int, result string) {
	if c.Observe == nil {
		return
	}
	switch {
	case result == "timeout" || status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable:
		c.Observe(true)
	case result == "success":
		c.Observe(false)
	}
}

func classifyUpstream(status int, body []byte) error {
	switch status {
	case http.StatusBadRequest:
		var response struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &response) != nil {
			return application.ErrQuery
		}
		switch response.Error {
		case "invalid_type":
			return application.ErrInvalidType
		case "invalid_severity":
			return application.ErrInvalidSeverity
		case "invalid_since":
			return application.ErrInvalidSince
		case "invalid_limit":
			return application.ErrInvalidLimit
		case "invalid_cursor":
			return application.ErrInvalidCursor
		default:
			return application.ErrQuery
		}
	case http.StatusNotFound:
		return application.ErrNotFound
	case http.StatusTooManyRequests:
		return application.ErrOverloaded
	default:
		return application.ErrUnavailable
	}
}
func (c *Client) List(ctx context.Context, q url.Values) (application.Page, error) {
	var p application.Page
	err := c.fetch(ctx, "/internal/hazards?"+q.Encode(), &p)
	if err == nil && (p.Data == nil || p.Sources == nil) {
		err = application.ErrUnavailable
	}
	return p, err
}
func (c *Client) Get(ctx context.Context, id string) (map[string]any, error) {
	var h map[string]any
	err := c.fetch(ctx, "/internal/hazards/"+url.PathEscape(id), &h)
	if err == nil && (h == nil || h["hazard_id"] == nil) {
		err = application.ErrUnavailable
	}
	return h, err
}

// maxForwardBytes bounds ops answers, which can carry a stored payload of 15 MiB.
const maxForwardBytes = 16 << 20

// Forward calls an Aggregator ops route once and returns its answer as it is. Ops
// calls are not retried: a reprocess must not run twice because of a lost reply.
func (c *Client) Forward(ctx context.Context, method, pathAndQuery string, body io.Reader) (application.Forwarded, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+pathAndQuery, body)
	if err != nil {
		return application.Forwarded{}, application.ErrUnavailable
	}
	req.Header.Set("X-Internal-Key", c.Key)
	req.Header.Set("X-Correlation-ID", observability.ID(ctx))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.opsClient().Do(req)
	if err != nil {
		return application.Forwarded{}, application.ErrUnavailable
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxForwardBytes+1))
	if err != nil || len(payload) > maxForwardBytes {
		return application.Forwarded{}, application.ErrUnavailable
	}
	return application.Forwarded{Status: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), Headers: resp.Header, Body: payload}, nil
}

// opsClient is the client for ops routes. Their deadline comes from the caller's
// context, two minutes for a reprocess, so the response header timeout of the query
// transport, which equals the 1.5 s query deadline, must not cut them short.
func (c *Client) opsClient() *http.Client {
	c.opsOnce.Do(func() {
		transport := c.HTTP.Transport
		if shared, ok := transport.(*http.Transport); ok {
			own := shared.Clone()
			own.ResponseHeaderTimeout = 0
			transport = own
		}
		c.ops = &http.Client{Transport: transport, CheckRedirect: c.HTTP.CheckRedirect}
	})
	return c.ops
}
