package calc

import (
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
)

func TestApplyLiveOverridesLevelsKeepsWindowRates(t *testing.T) {
	now := time.Unix(1798208000, 0)
	reset := now.Unix() + 36*3600
	var snaps []snap.Snapshot
	for h := int64(30); h >= 0; h-- { // 30 h of history at +0.2 %/h
		snaps = append(snaps, snap.Snapshot{TS: now.Unix() - h*3600, D7: snap.F(8 - 0.2*float64(h)/10), D7Reset: snap.I(reset)})
	}
	base := Compute(snaps, now, DefaultParams())
	r := Reading{Src: "live", At: now, U5: 0.48, R5: now.Add(time.Hour), U7: 0.19, R7: time.Unix(reset+30, 0)}
	st := ApplyLive(base, r, now, DefaultParams())
	if st.D7 != 19 || st.H5 != 48 || st.Stale || !st.Rates[2].OK || st.Rates[2].PerH != base.Rates[2].PerH {
		t.Fatalf("overlay: %+v", st)
	}
	if st.ProjSource != "24h rate" || st.Projected <= 19 {
		t.Errorf("projection: %s %.2f", st.ProjSource, st.Projected)
	}

	// A different 7d window: snapshot rates are dropped.
	r.R7 = now.Add(100 * time.Hour)
	st = ApplyLive(base, r, now, DefaultParams())
	if st.Rates[2].OK || st.ProjSource != "cycle average" {
		t.Errorf("foreign-window rates kept: %+v", st.Rates)
	}

	// No snapshots at all.
	st = ApplyLive(Compute(nil, now, DefaultParams()), r, now, DefaultParams())
	if !st.HaveData || len(st.Rates) != 3 || st.D7 != 19 {
		t.Errorf("empty history: %+v", st)
	}
}
