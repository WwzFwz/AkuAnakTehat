package httpapi

import (
	"example.com/akuanaktehat/client-api/internal/authn"
	"example.com/akuanaktehat/client-api/internal/middleware"
	"net/http"
	"strings"
)

// gate admits a request: a valid bearer token, then a slot under the rate and
// concurrency limits of its client. Every protected route goes through it.
type gate struct {
	verifier authn.Verifier
	limits   *middleware.Limits
}

// enter writes the rejection itself and returns ok=false when the request may not continue.
// The caller must call release once the request is done.
func (g gate) enter(w http.ResponseWriter, r *http.Request) (claims authn.Claims, release func(), ok bool) {
	w.Header().Set("Cache-Control", "no-store")
	header := strings.Fields(r.Header.Get("Authorization"))
	if len(header) != 2 || !strings.EqualFold(header[0], "Bearer") {
		write(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return claims, nil, false
	}
	claims, err := g.verifier.Verify(header[1])
	if err != nil {
		write(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return claims, nil, false
	}
	release, admitted := g.limits.Enter(claims.Subject)
	if admitted != middleware.Allowed {
		w.Header().Set("Retry-After", "1")
		code := "rate_limited"
		if admitted == middleware.ConcurrencyLimited {
			code = "upstream_overloaded"
		}
		write(w, http.StatusTooManyRequests, map[string]string{"error": code})
		return claims, nil, false
	}
	return claims, release, true
}
