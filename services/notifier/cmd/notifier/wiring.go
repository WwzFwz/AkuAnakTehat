package main

import (
	"context"
	"time"

	"example.com/akuanaktehat/notifier/internal/alerts"
	"example.com/akuanaktehat/notifier/internal/authn"
	"example.com/akuanaktehat/notifier/internal/config"
	"example.com/akuanaktehat/notifier/internal/observability"
)

// loadVerifier returns nil when no key is configured: the alert routes then answer
// 503 instead of serving alerts without authentication.
func loadVerifier(c config.Alerts) (*authn.Verifier, error) {
	if c.PublicKeyFile == "" {
		return nil, nil
	}
	key, err := authn.LoadKey(c.PublicKeyFile)
	if err != nil {
		return nil, err
	}
	return &authn.Verifier{Key: key, Issuer: c.Issuer, Audience: c.Audience, Leeway: c.Leeway}, nil
}

// watchGauges refreshes the pending-receipt and stream gauges every few seconds.
func watchGauges(ctx context.Context, store *alerts.Store, hub *alerts.Hub, metrics *observability.Metrics) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if n, err := store.Unreceipted(queryCtx); err == nil {
			metrics.Pending.Set(float64(n))
		}
		cancel()
		metrics.Streams.Set(float64(hub.Connected()))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
