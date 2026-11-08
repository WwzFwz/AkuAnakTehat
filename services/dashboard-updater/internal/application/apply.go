package application

import (
	"context"
	"example.com/akuanaktehat/dashboard-updater/internal/contract"
)

type View interface {
	Apply(context.Context, contract.Event, contract.Position) error
}
type Service struct{ Store View }

func (s *Service) Handle(ctx context.Context, e contract.Event, at contract.Position) error {
	return s.Store.Apply(ctx, e, at)
}
