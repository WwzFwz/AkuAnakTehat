package ingest

import (
	"context"
	"encoding/json"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
	"time"
)

var sourceStates = map[string]bool{"HEALTHY": true, "DEGRADED": true, "DOWN": true}

type pollStatusBody struct {
	Endpoint    string    `json:"endpoint"`
	OK          bool      `json:"ok"`
	Code        string    `json:"code"`
	AttemptedAt time.Time `json:"attempted_at"`
}

func (s *Service) handlePollStatus(ctx context.Context, message Message) (Result, error) {
	var body pollStatusBody
	err := json.Unmarshal(message.Payload, &body)
	if err != nil || body.OK || canonicalize.Source(body.Endpoint) != message.Source || body.AttemptedAt.IsZero() {
		return s.park(ctx, message, fmt.Errorf("%w: poll_status tidak valid", canonicalize.ErrSchemaIncompatible), recordRef{})
	}
	status := PollStatus{Endpoint: body.Endpoint, Outcome: PollFailed, Code: body.Code, AttemptedAt: body.AttemptedAt.UTC()}
	return Result{Stored: 1}, s.Store.RecordPoll(ctx, status)
}

func (s *Service) handleSourceStatus(ctx context.Context, message Message) (Result, error) {
	var status SourceStatus
	if err := json.Unmarshal(message.Payload, &status); err != nil || !validSourceStatus(status, message.Source) {
		return s.park(ctx, message, fmt.Errorf("%w: source_status tidak valid", canonicalize.ErrSchemaIncompatible), recordRef{})
	}
	status.ObservedAt = status.ObservedAt.UTC()
	return Result{Stored: 1}, s.Store.RecordSourceStatus(ctx, status)
}

func validSourceStatus(status SourceStatus, headerSource string) bool {
	adapterSource := status.Source == hazard.SourceSatelit || status.Source == hazard.SourceSensorPantai
	staleKnown := status.Status == "HEALTHY" || status.StaleSince != nil
	return adapterSource && status.Source == headerSource && sourceStates[status.Status] && staleKnown && !status.ObservedAt.IsZero()
}
