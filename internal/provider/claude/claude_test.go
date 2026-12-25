package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/source"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

func TestProbeFromReading(t *testing.T) {
	now := time.Unix(1798208000, 0)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	os.WriteFile(cfg, []byte(`{}`), 0o644)
	r := calc.Reading{Src: source.OAuthSrc, At: now, U5: 0.02, R5: now.Add(4 * time.Hour), U7: 0.21, R7: now.Add(36 * time.Hour)}
	s := &Source{Config: cfg, Now: func() time.Time { return now },
		Chain: func(config.Config) source.Source {
			return source.Func{N: "fake", F: func(context.Context, time.Time, bool) (calc.Reading, error) { return r, nil }}
		}}
	st, err := s.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.State != provider.StateOK || st.Source != "oauth" || len(st.Windows) != 2 || st.Windows[1].Used != 0.21 ||
		st.Windows[0].Origin != provider.OriginMeasured || st.Extra["tier"] != "MAX" {
		b, _ := json.Marshal(st)
		t.Fatalf("status: %s", b)
	}
	if provider.Get(Name) == nil {
		t.Fatal("not registered")
	}
}

func TestSnapshotsAreUnknownOrigin(t *testing.T) {
	now := time.Unix(1798208000, 0)
	r := calc.Reading{Src: "snapshots", At: now, U5: 0.95, R5: now.Add(time.Hour), U7: 0.5, R7: now.Add(48 * time.Hour)}
	st := FromReading(r, planFor(r, now), now)
	if st.Windows[0].Origin != provider.OriginUnknown || st.State != provider.StateLimited {
		t.Fatalf("got %+v", st)
	}
}

func planFor(r calc.Reading, now time.Time) plan.Result { return plan.Plan(r, now, plan.Defaults()) }
