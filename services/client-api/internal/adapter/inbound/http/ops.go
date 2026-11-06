package httpapi

import (
	"context"
	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authz"
	"io"
	"net/http"
	"net/url"
	"time"
)

// OpsForwarder calls the Aggregator ops routes with the internal credential.
type OpsForwarder interface {
	Forward(ctx context.Context, method, pathAndQuery string, body io.Reader) (application.Forwarded, error)
}

// opsRoutes serves the BNPB Internal Ops routes of docs/api/ops.md. Only the scope
// check happens here; the Aggregator owns the data and its validation.
type opsRoutes struct {
	gate     gate
	upstream OpsForwarder
}

const (
	opsTimeout       = 1500 * time.Millisecond
	reprocessTimeout = 2 * time.Minute
	maxOpsBody       = 4 << 10
)

func (o opsRoutes) list(w http.ResponseWriter, r *http.Request) {
	o.forward(w, r, opsCall{scope: "ops:failed:read", path: "/internal/unprocessed?" + r.URL.RawQuery, timeout: opsTimeout})
}

func (o opsRoutes) payload(w http.ResponseWriter, r *http.Request) {
	path := "/internal/unprocessed/" + url.PathEscape(r.PathValue("id")) + "/payload"
	o.forward(w, r, opsCall{scope: "ops:failed:read", path: path, timeout: opsTimeout})
}

func (o opsRoutes) reprocess(w http.ResponseWriter, r *http.Request) {
	o.forward(w, r, opsCall{scope: "ops:failed:write", path: "/internal/unprocessed/reprocess", timeout: reprocessTimeout,
		body: io.LimitReader(r.Body, maxOpsBody)})
}

type opsCall struct {
	scope   string
	path    string
	timeout time.Duration
	body    io.Reader
}

func (o opsRoutes) forward(w http.ResponseWriter, r *http.Request, call opsCall) {
	claims, release, ok := o.gate.enter(w, r)
	if !ok {
		return
	}
	defer release()
	if !authz.Has(claims.Scope, call.scope) {
		write(w, http.StatusForbidden, map[string]string{"error": "insufficient_scope"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), call.timeout)
	defer cancel()
	answer, err := o.upstream.Forward(ctx, r.Method, call.path, call.body)
	if err != nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "dependency_unavailable"})
		return
	}
	for _, header := range []string{"X-Payload-Sha256", "X-Payload-Truncated", "Retry-After"} {
		if value := answer.Headers.Get(header); value != "" {
			w.Header().Set(header, value)
		}
	}
	w.Header().Set("Content-Type", answer.ContentType)
	w.WriteHeader(answer.Status)
	_, _ = w.Write(answer.Body)
}
