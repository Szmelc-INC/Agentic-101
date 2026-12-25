package backup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

// RunOptions tune Run.
type RunOptions struct {
	Label   string
	Encrypt bool
	Now     func() time.Time // tests
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// Run archives scopes into <data>/backups/<id>.tar.gz[.gpg|.age] and adds the
// entry to the index. Nothing is indexed unless the archive is complete.
func Run(scopes []Scope, o RunOptions) (Entry, error) {
	if len(scopes) == 0 {
		return Entry{}, errors.New("no scope given")
	}
	now := time.Now()
	if o.Now != nil {
		now = o.Now()
	}
	dir, err := Dir()
	if err != nil {
		return Entry{}, err
	}
	var enc *crypter
	if o.Encrypt {
		if enc, err = encrypter(); err != nil {
			return Entry{}, err
		}
	}
	// Collect first: a scope that cannot be read fails the run before any write.
	m := Manifest{Version: 1, Time: now}
	var files [][]liveFile
	used := map[string]bool{}
	for _, s := range scopes {
		src, err := source(s)
		if err != nil {
			return Entry{}, err
		}
		fs, err := collect(s, src)
		if err != nil {
			return Entry{}, err
		}
		p := basePrefix(s)
		for n := 2; used[p]; n++ {
			p = fmt.Sprintf("%s-%d", basePrefix(s), n)
		}
		used[p] = true
		m.Parts = append(m.Parts, Part{Scope: s.String(), Prefix: p, Source: src, Files: len(fs)})
		files = append(files, fs)
	}
	if err := snapshot.MkdirPrivate(dir); err != nil {
		return Entry{}, err
	}
	ix, err := loadIndex(dir)
	if err != nil {
		return Entry{}, err
	}
	base := snapshot.NewID(now, o.Label)
	id := base
	taken := func(id string) bool {
		for _, e := range ix.Backups {
			if e.ID == id {
				return true
			}
		}
		ms, _ := filepath.Glob(filepath.Join(dir, id+extTarGz+"*"))
		return len(ms) > 0
	}
	for n := 2; taken(id); n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	if err := snapshot.ValidName(id); err != nil {
		return Entry{}, err
	}
	m.ID = id
	name := id + extTarGz
	if enc != nil {
		name += "." + enc.tool
	}

	tmp, err := os.CreateTemp(dir, ".tmp-"+id+"-*")
	if err != nil {
		return Entry{}, err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	sum := sha256.New()
	cw := &countWriter{w: io.MultiWriter(tmp, sum)}
	var sink io.Writer = cw
	var stream *cmdStream
	if enc != nil {
		if stream, err = enc.start(cw); err != nil {
			return Entry{}, err
		}
		sink = stream
	}
	total, werr := writeArchive(sink, m, files)
	if stream != nil {
		if err := stream.finish(); werr == nil && err != nil {
			werr = err
		}
	}
	if werr != nil {
		return Entry{}, werr
	}
	if err := tmp.Sync(); err != nil {
		return Entry{}, err
	}
	if err := tmp.Close(); err != nil {
		return Entry{}, err
	}
	final := filepath.Join(dir, name)
	if _, err := os.Lstat(final); !errors.Is(err, fs.ErrNotExist) {
		return Entry{}, fmt.Errorf("%s already exists", final)
	}
	if err := os.Rename(tmpName, final); err != nil {
		return Entry{}, err
	}
	ok = true
	e := Entry{ID: id, Time: now, Label: snapshot.Sanitize(o.Label), File: name, Path: final, Size: cw.n,
		SHA256: hex.EncodeToString(sum.Sum(nil)), Files: total}
	for _, s := range scopes {
		e.Scopes = append(e.Scopes, s.String())
	}
	if enc != nil {
		e.Encrypted = enc.tool
	}
	// Re-read right before writing so a concurrent run's entry is kept.
	if ix, err = loadIndex(dir); err != nil {
		return e, fmt.Errorf("archive written to %s but the index could not be read: %w", final, err)
	}
	ix.Backups = append(ix.Backups, e)
	if err := saveIndex(dir, ix); err != nil {
		return e, fmt.Errorf("archive written to %s but the index could not be updated: %w", final, err)
	}
	return e, nil
}

// writeArchive writes the gzip'd tar (manifest first) and returns the file count.
func writeArchive(w io.Writer, m Manifest, files [][]liveFile) (int, error) {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	mb, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return 0, err
	}
	hdr := &tar.Header{Name: manifestName, Mode: 0o600, Size: int64(len(mb)), ModTime: m.Time, Typeflag: tar.TypeReg,
		Format: tar.FormatPAX}
	if err := tw.WriteHeader(hdr); err != nil {
		return 0, err
	}
	if _, err := tw.Write(mb); err != nil {
		return 0, err
	}
	total := 0
	for i, fs := range files {
		for _, f := range fs {
			name := m.Parts[i].Prefix + "/" + f.rel
			h := &tar.Header{Name: name, Mode: int64(f.mode.Perm()), ModTime: m.Time, Format: tar.FormatPAX}
			var data []byte
			if f.link != "" {
				h.Typeflag, h.Linkname = tar.TypeSymlink, f.link
			} else {
				if data, err = os.ReadFile(f.abs); err != nil {
					return total, fmt.Errorf("%s: %w", m.Parts[i].Scope, err)
				}
				if info, err := os.Lstat(f.abs); err == nil {
					h.ModTime = info.ModTime()
				}
				h.Typeflag, h.Size = tar.TypeReg, int64(len(data))
			}
			if err := tw.WriteHeader(h); err != nil {
				return total, err
			}
			if _, err := tw.Write(data); err != nil {
				return total, err
			}
			total++
		}
	}
	if err := tw.Close(); err != nil {
		return total, err
	}
	return total, gz.Close()
}
