package sourcehttp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"example.com/akuanaktehat/aggregator/internal/worker/poller"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// ForwardLimit is the largest body forwarded whole; it matches canonicalize.MaxPayloadBytes.
	ForwardLimit = 15 << 20
	// truncatedPrefix is what is kept of a larger body, so an operator can still see it.
	truncatedPrefix = 1 << 20
	// hashLimit stops reading a hostile endless body; beyond it the size is reported as at least this.
	hashLimit = 64 << 20
)

// Config names a source and the credential header it expects.
type Config struct {
	Name       string
	BaseURL    string
	Header     string
	Credential string
	Timeout    time.Duration
}

// Client calls one source with its own credential header.
type Client struct {
	config Config
	HTTP   *http.Client
}

func New(config Config) *Client {
	timeout := config.Timeout
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
		MaxConnsPerHost: 2, MaxIdleConnsPerHost: 2, MaxIdleConns: 4, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: timeout}
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	config.BaseURL = strings.TrimRight(config.BaseURL, "/")
	return &Client{config: config, HTTP: &http.Client{Timeout: timeout, CheckRedirect: noRedirect, Transport: transport}}
}

// Endpoint returns a fetch function for one path of this source.
func (c *Client) Endpoint(path string) poller.FetchFunc {
	return func(ctx context.Context, since time.Time, correlationID string) (poller.Response, error) {
		return c.get(ctx, path, since, correlationID)
	}
}

func (c *Client) get(ctx context.Context, path string, since time.Time, correlationID string) (result poller.Response, resultErr error) {
	started := time.Now()
	defer func() {
		observability.Outbound(observability.WithID(ctx, correlationID), c.config.Name, path, started, resultErr)
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.address(path, since), nil)
	if err != nil {
		return result, errors.New("invalid_source_url")
	}
	req.Header.Set(c.config.Header, c.config.Credential)
	req.Header.Set("X-Correlation-ID", correlationID)
	observability.InjectHTTP(ctx, req.Header)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return result, transportError(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return result, fmt.Errorf("source_http_%d", res.StatusCode)
	}
	result, err = readBody(res.Body)
	result.ServerTime = serverTime(res.Header)
	return result, err
}

func (c *Client) address(path string, since time.Time) string {
	if since.IsZero() {
		return c.config.BaseURL + path
	}
	return c.config.BaseURL + path + "?since=" + url.QueryEscape(since.UTC().Format(time.RFC3339Nano))
}

func transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return errors.New("source_timeout")
	}
	return errors.New("source_unavailable")
}

// readBody forwards bodies up to ForwardLimit whole. A larger body is still a valid
// fetch: it becomes an oversized unprocessed message instead of blocking the source.
func readBody(body io.Reader) (poller.Response, error) {
	head, err := io.ReadAll(io.LimitReader(body, ForwardLimit+1))
	if err != nil {
		return poller.Response{}, errors.New("source_body_unavailable")
	}
	if len(head) <= ForwardLimit {
		return poller.Response{Body: head}, nil
	}
	digest := sha256.New()
	digest.Write(head)
	rest, err := io.Copy(digest, io.LimitReader(body, hashLimit-int64(len(head))))
	if err != nil {
		return poller.Response{}, errors.New("source_body_unavailable")
	}
	truncation := poller.Truncation{Truncated: true, Size: int64(len(head)) + rest, SHA256: hex.EncodeToString(digest.Sum(nil))}
	return poller.Response{Body: head[:truncatedPrefix], Truncation: truncation}, nil
}

// serverTime is the source clock from the Date header. Positions follow the source,
// so a skewed clock on the Aggregator node cannot open a gap.
func serverTime(header http.Header) time.Time {
	stamp, err := http.ParseTime(header.Get("Date"))
	if err != nil {
		return time.Time{}
	}
	return stamp.UTC()
}

func (c *Client) Close() { c.HTTP.CloseIdleConnections() }
