// Package feed talks HTTP to the Feed Satelit of the course assistants.
package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"example.com/akuanaktehat/feed-connector/internal/relay"
)

// Named failures come from the relay package, so the relay picks a backoff without
// matching error text or importing this adapter.
var (
	ErrUnauthorized       = relay.ErrUnauthorized
	ErrTooManyConnections = relay.ErrTooManyConnections
	ErrUnavailable        = relay.ErrUnavailable
	ErrBadRequest         = relay.ErrBadRequest
)

// Client opens the SSE stream and reads the session state.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
	Observe func(operation string, started time.Time, err error)
}

// Session is the part of GET /v1/session the connector uses.
type Session struct {
	Profile      string `json:"profile"`
	Speed        int    `json:"speed"`
	LatestOffset int64  `json:"latest_offset"`
	VirtualNow   string `json:"virtual_now"`
}

// Open starts the stream at offset from (inclusive). A resumed stream sends
// Last-Event-ID with the last offset already stored, as SSE clients do.
func (c *Client) Open(ctx context.Context, from int64) (body io.ReadCloser, err error) {
	started := time.Now()
	defer func() { c.observe("stream", started, err) }()
	target := c.BaseURL + "/v1/stream"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if from > 0 {
		request.Header.Set("Last-Event-ID", strconv.FormatInt(from-1, 10))
	} else {
		request.URL.RawQuery = url.Values{"from": {"0"}}.Encode()
	}
	request.Header.Set("Accept", "text/event-stream")
	// A new stream always dials afresh, so a connection broken by a network cut is
	// never reused.
	c.HTTP.CloseIdleConnections()
	response, err := c.do(request)
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}

// ReadSession returns the feed session state.
func (c *Client) ReadSession(ctx context.Context) (session Session, err error) {
	started := time.Now()
	defer func() { c.observe("session", started, err) }()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/session", nil)
	if err != nil {
		return session, err
	}
	response, err := c.do(request)
	if err != nil {
		return session, err
	}
	defer response.Body.Close()
	err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&session)
	return session, err
}

func (c *Client) do(request *http.Request) (*http.Response, error) {
	request.Header.Set("Authorization", "Bearer "+c.Token)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if response.StatusCode == http.StatusOK {
		return response, nil
	}
	defer response.Body.Close()
	return nil, statusError(response)
}

// statusError maps the Appendix A error format to a named failure. The body code is
// kept for the log; the token is never part of it.
func statusError(response *http.Response) error {
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&body)
	named := ErrUnavailable
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		named = ErrUnauthorized
	case http.StatusTooManyRequests:
		named = ErrTooManyConnections
	case http.StatusBadRequest:
		named = ErrBadRequest
	}
	return fmt.Errorf("%w: status %d code %q", named, response.StatusCode, body.Error.Code)
}

func (c *Client) observe(operation string, started time.Time, err error) {
	if c.Observe != nil {
		c.Observe(operation, started, err)
	}
}
