package offsets

import (
	"context"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/notifier/internal/contract"
)

type stored map[int32]int64

func (s stored) NextOffsets(context.Context, string) (map[int32]int64, error) { return s, nil }
func (s stored) SaveOffset(context.Context, contract.Position) error          { return nil }

func TestStartUsesSQLiteInsteadOfGroupCommit(t *testing.T) {
	assigned := map[string]map[int32]kgo.Offset{"t": {0: kgo.NewOffset().At(500), 1: kgo.NewOffset().At(700)}}

	start, err := Start(context.Background(), stored{0: 42}, assigned)

	if err != nil || start["t"][0].EpochOffset().Offset != 42 || start["t"][1].EpochOffset().Offset != -2 {
		t.Fatalf("start %+v err %v", start, err)
	}
}
