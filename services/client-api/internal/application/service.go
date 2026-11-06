package application

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/client-api/internal/authz"
	"example.com/akuanaktehat/client-api/internal/projection"
	"net/url"
)

var ErrUnavailable = errors.New("dependency_unavailable")
var ErrNotFound = errors.New("not_found")
var ErrQuery = errors.New("invalid_query")
var ErrInvalidType = errors.New("invalid_type")
var ErrInvalidSeverity = errors.New("invalid_severity")
var ErrInvalidSince = errors.New("invalid_since")
var ErrInvalidLimit = errors.New("invalid_limit")
var ErrInvalidCursor = errors.New("invalid_cursor")
var ErrOverloaded = errors.New("upstream_overloaded")

type Source struct {
	Source     string `json:"source"`
	Status     string `json:"status"`
	StaleSince string `json:"stale_since,omitempty"`
}

// Page is one page of hazards. Partial and UnavailableUnits come from the Aggregator
// unchanged: a page read while a shard is down must say so to the client.
type Page struct {
	Data             []map[string]any `json:"data"`
	NextCursor       string           `json:"next_cursor,omitempty"`
	Sources          []Source         `json:"sources"`
	Partial          bool             `json:"partial"`
	UnavailableUnits []string         `json:"unavailable_units"`
}
type Aggregator interface {
	List(context.Context, url.Values) (Page, error)
	Get(context.Context, string) (map[string]any, error)
	Ready(context.Context) error
}
type Service struct{ Upstream Aggregator }

func (s Service) List(ctx context.Context, scope string, query url.Values, fields []string, raw bool) (Page, error) {
	if err := authz.Allowed(scope, fields, raw); err != nil {
		return Page{}, err
	}
	p, err := s.Upstream.List(ctx, query)
	if err != nil {
		return Page{}, err
	}
	result := Page{NextCursor: p.NextCursor, Sources: p.Sources, Partial: p.Partial, UnavailableUnits: p.UnavailableUnits,
		Data: make([]map[string]any, 0, len(p.Data))}
	if result.UnavailableUnits == nil {
		result.UnavailableUnits = []string{}
	}
	for _, h := range p.Data {
		result.Data = append(result.Data, projection.Project(h, scope, fields))
	}
	return result, nil
}
func (s Service) Get(ctx context.Context, scope, id string, fields []string, raw bool) (map[string]any, error) {
	if err := authz.Allowed(scope, fields, raw); err != nil {
		return nil, err
	}
	h, err := s.Upstream.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	result := projection.Project(h, scope, fields)
	// Freshness metadata is public, independent of the requested hazard fields.
	var sources []Source
	encoded, err := json.Marshal(h["sources"])
	if err != nil || json.Unmarshal(encoded, &sources) != nil {
		return nil, ErrUnavailable
	}
	if sources == nil {
		sources = []Source{}
	}
	result["sources"] = sources
	return result, nil
}
