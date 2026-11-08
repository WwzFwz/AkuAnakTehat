package consumer

import (
	"context"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/dashboard-updater/internal/contract"
)

type storedOffsets map[int32]int64

func (s storedOffsets) NextOffsets(context.Context, string) (map[int32]int64, error) { return s, nil }
func (s storedOffsets) SaveOffset(context.Context, contract.Position) error          { return nil }

func TestStartOffsetsUseSQLiteInsteadOfGroupCommit(t *testing.T) {
	assigned := map[string]map[int32]kgo.Offset{"t": {0: kgo.NewOffset().At(500), 1: kgo.NewOffset().At(700)}}

	start, err := startOffsets(context.Background(), storedOffsets{0: 42}, assigned)

	if err != nil || start["t"][0].EpochOffset().Offset != 42 || start["t"][1].EpochOffset().Offset != -2 {
		t.Fatalf("start %+v err %v", start, err)
	}
}
