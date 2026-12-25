package source

import (
	"context"
	"errors"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
)

// SnapshotSource reads the latest statusline snapshot.
type SnapshotSource struct {
	Path   string
	Params calc.Params
}

// Name implements Source.
func (s *SnapshotSource) Name() string { return Snapshots }

// Read implements Source. fresh is ignored (there is no cache).
func (s *SnapshotSource) Read(_ context.Context, now time.Time, _ bool) (calc.Reading, error) {
	snaps, err := snap.Load(s.Path, now.Add(-8*24*time.Hour).Unix())
	if err != nil {
		return calc.Reading{}, err
	}
	st := calc.Compute(snaps, now, s.Params)
	if !st.HaveData || st.D7Reset.IsZero() {
		return calc.Reading{}, errors.New("no usable snapshots in " + s.Path)
	}
	return calc.ReadingFromStatus(st, now), nil
}
