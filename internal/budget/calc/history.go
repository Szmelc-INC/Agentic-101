package calc

import (
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
)

// Row is one history bucket: the last sample inside [Start, Start+step).
type Row struct {
	Start   time.Time `json:"start"`
	Samples int       `json:"samples"`
	H5      *float64  `json:"h5_pct"`
	D7      *float64  `json:"d7_pct"`
	Delta   *float64  `json:"d7_delta"` // vs previous non-empty bucket, nil across a reset
	Reset   bool      `json:"reset"`    // 7d window rolled over in this bucket
}

// AutoStep picks a bucket size giving a readable table for days of history.
func AutoStep(days int) time.Duration {
	switch {
	case days <= 1:
		return time.Hour
	case days <= 3:
		return 3 * time.Hour
	}
	return 6 * time.Hour
}

// Buckets groups snapshots from..to into step-sized rows (empty buckets kept,
// so the sparkline has a true time axis).
func Buckets(snaps []snap.Snapshot, from, to time.Time, step time.Duration) []Row {
	from = from.Truncate(step)
	var rows []Row
	for t := from; t.Before(to); t = t.Add(step) {
		rows = append(rows, Row{Start: t})
	}
	if len(rows) == 0 {
		return nil
	}
	for _, s := range snaps {
		i := int(time.Unix(s.TS, 0).Sub(from) / step)
		if i < 0 || i >= len(rows) {
			continue
		}
		r := &rows[i]
		r.Samples++
		if s.H5 != nil {
			r.H5 = s.H5
		}
		if s.D7 != nil {
			r.D7 = s.D7
		}
	}
	var prev *float64
	var prevReset int64
	for i := range rows {
		r := &rows[i]
		if r.D7 == nil {
			continue
		}
		reset := lastReset(snaps, r.Start, r.Start.Add(step))
		if prev != nil {
			if (reset != 0 && prevReset != 0 && !SameWindow(reset, prevReset)) || *prev-*r.D7 >= DropReset {
				r.Reset = true
			} else {
				d := *r.D7 - *prev
				r.Delta = &d
			}
		}
		prev, prevReset = r.D7, reset
	}
	return rows
}

func lastReset(snaps []snap.Snapshot, from, to time.Time) int64 {
	var out int64
	for _, s := range snaps {
		if s.TS >= from.Unix() && s.TS < to.Unix() && s.D7Reset != nil {
			out = *s.D7Reset
		}
	}
	return out
}

// Sparkline renders values (nil = gap) scaled to 0..100 as block glyphs.
func Sparkline(vals []*float64) string {
	blocks := []rune("▁▂▃▄▅▆▇█")
	out := make([]rune, 0, len(vals))
	for _, v := range vals {
		if v == nil {
			out = append(out, ' ')
			continue
		}
		i := int(clamp(*v, 0, 100)/100*float64(len(blocks)-1) + 0.5)
		out = append(out, blocks[i])
	}
	return string(out)
}
