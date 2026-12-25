package calc

import (
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
)

func TestBucketsDeltaAndReset(t *testing.T) {
	r1, r2 := t0+5*3600, t0+5*3600+168*3600
	snaps := []snap.Snapshot{
		s(t0+60, 80, r1), s(t0+1800, 82, r1), // bucket 0 -> 82
		s(t0+3700, 85, r1+20),  // bucket 1 -> 85, +3 (jitter ignored)
		s(t0+3*3600+60, 1, r2), // bucket 3 -> reset
	}
	rows := Buckets(snaps, time.Unix(t0, 0), time.Unix(t0+4*3600, 0), time.Hour)
	if len(rows) != 4 {
		t.Fatalf("rows %d", len(rows))
	}
	if rows[0].Samples != 2 || *rows[0].D7 != 82 || rows[0].Delta != nil {
		t.Fatalf("row0 %+v", rows[0])
	}
	if rows[1].Delta == nil || *rows[1].Delta != 3 {
		t.Fatalf("row1 delta %+v", rows[1])
	}
	if rows[2].Samples != 0 || rows[2].D7 != nil {
		t.Fatalf("row2 should be empty %+v", rows[2])
	}
	if !rows[3].Reset || rows[3].Delta != nil {
		t.Fatalf("row3 should be a reset %+v", rows[3])
	}
}

func TestSparkline(t *testing.T) {
	got := Sparkline([]*float64{snap.F(0), nil, snap.F(50), snap.F(100), snap.F(150)})
	if got != "▁ ▅██" {
		t.Fatalf("Sparkline = %q", got)
	}
}
