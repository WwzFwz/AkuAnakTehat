package main

import (
	"context"
	"errors"
	httpapi "example.com/akuanaktehat/client-api/internal/adapter/inbound/http"
	"example.com/akuanaktehat/client-api/internal/adapter/outbound/aggregator"
	"example.com/akuanaktehat/client-api/internal/adapter/outbound/kafka"
	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authn"
	"example.com/akuanaktehat/client-api/internal/config"
	"example.com/akuanaktehat/client-api/internal/middleware"
	"example.com/akuanaktehat/client-api/internal/observability"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	log := observability.Logger()
	c, err := config.Load()
	if err != nil {
		log.Error("configuration failed", "error", err)
		os.Exit(1)
	}
	key, err := authn.LoadKey(c.PublicKey)
	if err != nil {
		log.Error("invalid verification key")
		os.Exit(1)
	}
	stopTracing, err := observability.StartTracing(context.Background())
	if err != nil {
		log.Error("tracing setup failed", "error", err)
		os.Exit(1)
	}
	defer shutdownTracing(stopTracing)
	metrics := observability.NewMetrics()
	upstream := aggregator.New(c.AggregatorURL, c.InternalKey, c.Timeout)
	upstream.HTTP.Transport = observability.Transport{
		Base: upstream.HTTP.Transport, Metrics: metrics, Dependency: "aggregator",
	}
	app := application.Service{Upstream: upstream}
	verifier := authn.Verifier{Key: key, Issuer: c.Issuer, Audience: c.Audience, Leeway: c.Leeway}
	reports, err := kafka.NewReportPublisher(c.KafkaBrokers, metrics)
	if err != nil {
		log.Error("configuration failed", "error", err)
		os.Exit(1)
	}
	defer reports.Close()
	extras := httpapi.Extras{Reports: reports, Ops: upstream}
	paging := httpapi.Paging{Default: c.PageDefault, Max: c.PageMax}
	admission := middleware.NewAdmission(c.Concurrent, c.Reserved)
	upstream.Observe = admission.Observe
	limits := middleware.New(c.Rate, c.Burst, admission)
	metrics.WatchAdmission(limits, middleware.Classes, middleware.RejectReasons)
	routes := observability.WithMetricsRoute(metrics, httpapi.NewWithExtras(app, verifier, limits, paging, extras))
	handler := observability.Middleware(log, metrics, routes)
	// WriteTimeout covers the longest route, an operator reprocess of up to 1000 messages.
	server := &http.Server{Addr: c.Addr, Handler: handler, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 130 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	log.Info("listening", "address", c.Addr)
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server failed", "error", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
	}
}

func shutdownTracing(stop func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := stop(ctx); err != nil {
		observability.Logger().Warn("tracing shutdown failed", "error", err)
	}
}
