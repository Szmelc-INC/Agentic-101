// Package profile keeps named config bundles per harness and switches the
// live config between them. A profile uses the snapshot store format under
// <data>/profiles/<harness>/<name>/; the active name is recorded in
// <data>/profiles/<harness>/active. Use always snapshots the live config
// first, so every switch is undoable.
package profile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

const activeFile = "active"

// validName is snapshot.ValidName minus names with a meaning of their own
// ("active" is the marker file; "live" and "latest" are refs).
func validName(name string) error {
	switch name {
	case activeFile, snapshot.Live, snapshot.Latest:
		return fmt.Errorf("%q is reserved; pick another profile name", name)
	}
	return snapshot.ValidName(name)
}

// Profile is a stored set plus whether it is active.
type Profile struct {
	snapshot.Snapshot
	Active bool `json:"active"`
}

// Dir is <data>/profiles/<harness>.
func Dir(h harness.Harness) (string, error) { return snapshot.StoreDir(snapshot.KindProfile, h.Name) }

// Active returns the active profile name of h ("" = none recorded).
func Active(h harness.Harness) (string, error) {
	d, err := Dir(h)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(d, activeFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

func setActive(h harness.Harness, name string) error {
	d, err := Dir(h)
	if err != nil {
		return err
	}
	if err := snapshot.MkdirPrivate(d); err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(d, activeFile), []byte(name+"\n"), 0o600)
}

// New stores profile name of h from "live" (default), a snapshot id
// ("latest" ok, optional "snapshot:" prefix) or "profile:<other>". An
// existing profile is never overwritten.
func New(h harness.Harness, name, from string) (Profile, error) {
	if err := validName(name); err != nil {
		return Profile{}, err
	}
	d, err := Dir(h)
	if err != nil {
		return Profile{}, err
	}
	if _, err := os.Stat(filepath.Join(d, name)); err == nil {
		return Profile{}, fmt.Errorf("profile %q already exists (agentic profile delete %s first)", name, name)
	}
	m := snapshot.Manifest{Kind: snapshot.KindProfile, ID: name, Harness: h.Name, Time: time.Now()}
	var s snapshot.Snapshot
	switch {
	case from == "" || from == snapshot.Live:
		m.Source = snapshot.Live
		s, err = snapshot.Capture(h, d, m, false)
	case strings.HasPrefix(from, "profile:"):
		var src Profile
		if src, err = Show(h, strings.TrimPrefix(from, "profile:")); err != nil {
			return Profile{}, err
		}
		m.Source = "profile:" + src.ID
		s, err = snapshot.Copy(src.Snapshot, d, m, false)
	default:
		var src snapshot.Snapshot
		if src, err = snapshot.Load(h, strings.TrimPrefix(from, "snapshot:")); err != nil {
			return Profile{}, err
		}
		m.Source = "snapshot:" + src.ID
		s, err = snapshot.Copy(src, d, m, false)
	}
	if err != nil {
		return Profile{}, err
	}
	return Profile{Snapshot: s}, nil
}

// List lists profiles of h by name.
func List(h harness.Harness) ([]Profile, error) {
	d, err := Dir(h)
	if err != nil {
		return nil, err
	}
	ss, err := snapshot.ListDir(d)
	if err != nil {
		return nil, err
	}
	act, _ := Active(h)
	out := make([]Profile, 0, len(ss))
	for _, s := range ss {
		out = append(out, Profile{Snapshot: s, Active: s.ID == act})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Names lists profile names of h (for completion).
func Names(h harness.Harness) []string {
	ps, _ := List(h)
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return out
}

// Show loads profile name of h.
func Show(h harness.Harness, name string) (Profile, error) {
	if err := validName(name); err != nil {
		return Profile{}, err
	}
	d, err := Dir(h)
	if err != nil {
		return Profile{}, err
	}
	s, err := snapshot.LoadDir(filepath.Join(d, name))
	if errors.Is(err, fs.ErrNotExist) {
		return Profile{}, fmt.Errorf("no %s profile %q (agentic profile list)", h.Name, name)
	}
	if err != nil {
		return Profile{}, err
	}
	act, _ := Active(h)
	return Profile{Snapshot: s, Active: act == name}, nil
}

// Diff compares profile name (A) against "live" (default), another profile
// ("<name>" or "profile:<name>") or "snapshot:<id>" (B).
func Diff(h harness.Harness, name, against string) (snapshot.DiffResult, error) {
	p, err := Show(h, name)
	if err != nil {
		return snapshot.DiffResult{}, err
	}
	a := snapshot.StoredSide("profile:"+name, p.Snapshot)
	var b snapshot.Side
	switch {
	case against == "" || against == snapshot.Live:
		b, err = snapshot.LiveSide(h)
	case strings.HasPrefix(against, "snapshot:"):
		var s snapshot.Snapshot
		if s, err = snapshot.Load(h, strings.TrimPrefix(against, "snapshot:")); err == nil {
			b = snapshot.StoredSide("snapshot:"+s.ID, s)
		}
	default:
		var o Profile
		other := strings.TrimPrefix(against, "profile:")
		if o, err = Show(h, other); err == nil {
			b = snapshot.StoredSide("profile:"+other, o.Snapshot)
		}
	}
	if err != nil {
		return snapshot.DiffResult{}, err
	}
	return snapshot.Compare(h.Name, a, b), nil
}

// Use applies profile name to the live config: snapshot "pre-profile-<name>"
// first, then write like snapshot.Restore, then record it as active. With
// DryRun nothing is written (no snapshot, no active change).
func Use(h harness.Harness, name string, o snapshot.Options) (snapshot.Result, error) {
	p, err := Show(h, name)
	if err != nil {
		return snapshot.Result{}, err
	}
	r, err := snapshot.Apply(h, p.Snapshot, o, "pre-profile-"+name, "profile:"+name)
	if err != nil || o.DryRun {
		return r, err
	}
	if err := setActive(h, name); err != nil {
		return r, fmt.Errorf("applied, but recording the active profile failed: %w", err)
	}
	return r, nil
}

// Delete removes profile name of h. The active profile is refused unless
// force. The profile is first copied to the snapshot store (returned id), so
// `agentic profile new <name> --from <id>` brings it back.
func Delete(h harness.Harness, name string, force bool) (string, error) {
	p, err := Show(h, name)
	if err != nil {
		return "", err
	}
	if p.Active && !force {
		return "", fmt.Errorf("profile %q is active; switch first or pass --force", name)
	}
	sd, err := snapshot.StoreDir(snapshot.KindSnapshot, h.Name)
	if err != nil {
		return "", err
	}
	now := time.Now()
	keep, err := snapshot.Copy(p.Snapshot, sd, snapshot.Manifest{Kind: snapshot.KindSnapshot,
		ID: snapshot.NewID(now, "deleted-profile-"+name), Harness: h.Name, Time: now,
		Label: snapshot.Sanitize("deleted-profile-" + name), Source: "profile:" + name}, true)
	if err != nil {
		return "", fmt.Errorf("backup before delete failed, nothing deleted: %w", err)
	}
	if p.Active {
		d, _ := Dir(h)
		if err := os.Remove(filepath.Join(d, activeFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return keep.ID, err
		}
	}
	return keep.ID, os.RemoveAll(p.Dir)
}
