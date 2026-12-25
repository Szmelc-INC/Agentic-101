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
	"os"
	"path"
	"strings"
)

// VerifyResult reports the integrity of one backup.
type VerifyResult struct {
	ID         string `json:"id"`
	OK         bool   `json:"ok"`
	ChecksumOK bool   `json:"checksum_ok"`
	TarChecked bool   `json:"tar_checked"`
	Files      int    `json:"files"`
	Note       string `json:"note,omitempty"`
	Error      string `json:"error,omitempty"`
}

// VerifyOptions tune Verify.
type VerifyOptions struct {
	// NoPrompt skips the content check of an encrypted archive when
	// decrypting would need an interactive prompt (TUI).
	NoPrompt bool
}

// Verify checks the archive sha256 against the index and that the tar
// stream (decrypted if needed) reads to the end with every entry valid.
// A failed check is reported in the result, not as an error.
func Verify(id string, o VerifyOptions) (VerifyResult, error) {
	e, err := Get(id)
	if err != nil {
		return VerifyResult{ID: id}, err
	}
	r := VerifyResult{ID: e.ID}
	fail := func(err error) (VerifyResult, error) {
		r.Error = err.Error()
		return r, nil
	}
	dir, err := Dir()
	if err != nil {
		return r, err
	}
	p, err := archivePath(dir, e)
	if err != nil {
		return fail(err)
	}
	if err := checkSum(p, e); err != nil {
		return fail(err)
	}
	r.ChecksumOK = true
	if e.Encrypted != "" && o.NoPrompt && !canDecryptQuietly(e.Encrypted) {
		r.OK = true
		r.Note = "checksum ok; contents not checked (encrypted, no " + EnvPassphrase + "/" + EnvIdentity + " set)"
		return r, nil
	}
	n := 0
	_, err = readArchive(p, e, func(m Manifest, pi int, rel string, h *tar.Header, _ io.Reader) error {
		n++
		return nil
	})
	if err != nil {
		return fail(err)
	}
	r.TarChecked, r.Files = true, n
	if n != e.Files {
		return fail(fmt.Errorf("archive has %d files, index says %d", n, e.Files))
	}
	r.OK = true
	return r, nil
}

func checkSum(p string, e Entry) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != e.SHA256 || n != e.Size {
		return fmt.Errorf("checksum mismatch: archive is corrupt or was modified (sha256 %s.., want %s..)", short(got), short(e.SHA256))
	}
	return nil
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// entryFunc gets each validated file entry: its part index, rel path inside
// the part, header and content.
type entryFunc func(m Manifest, part int, rel string, h *tar.Header, r io.Reader) error

// readArchive streams an archive (decrypting if needed), validates the
// manifest and every entry, and calls fn for each file entry. Any invalid
// entry aborts with an error (zip-slip, hardlinks, devices, out of scope).
func readArchive(p string, e Entry, fn entryFunc) (Manifest, error) {
	f, err := os.Open(p)
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	var src io.Reader = f
	if e.Encrypted != "" {
		d, err := decrypter(e.Encrypted)
		if err != nil {
			return Manifest{}, err
		}
		s, err := d.open(f)
		if err != nil {
			return Manifest{}, err
		}
		defer s.abort()
		m, err := readTar(s, fn)
		if ferr := s.finish(); ferr != nil {
			err = ferr // wrong passphrase / missing key beats "not a gzip archive"
		}
		return m, err
	}
	return readTar(src, fn)
}

func readTar(src io.Reader, fn entryFunc) (Manifest, error) {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return Manifest{}, fmt.Errorf("not a gzip archive: %w", err)
	}
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	if err != nil || h.Name != manifestName || h.Typeflag != tar.TypeReg || h.Size > 1<<20 {
		return Manifest{}, errors.New("archive does not start with " + manifestName)
	}
	var m Manifest
	if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("%s: %w", manifestName, err)
	}
	scopes, err := m.scopes()
	if err != nil {
		return m, err
	}
	seen, links, dirs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return m, fmt.Errorf("read archive: %w", err)
		}
		if h.Typeflag == tar.TypeDir {
			if !cleanRel(strings.TrimSuffix(h.Name, "/")) {
				return m, fmt.Errorf("rejected %q: absolute or non-local path", h.Name)
			}
			continue // directories are implied by their files
		}
		pi, rel, err := m.locate(h.Name)
		if err != nil {
			return m, err
		}
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeSymlink:
		default:
			return m, fmt.Errorf("rejected %q: unsupported entry type %q (only files and symlinks)", h.Name, string(h.Typeflag))
		}
		if !inScope(scopes[pi], rel) {
			return m, fmt.Errorf("rejected %q: outside scope %s or excluded", h.Name, m.Parts[pi].Scope)
		}
		if seen[h.Name] {
			return m, fmt.Errorf("rejected %q: duplicate entry", h.Name)
		}
		for d := path.Dir(h.Name); d != "." && d != "/"; d = path.Dir(d) {
			if links[d] {
				return m, fmt.Errorf("rejected %q: parent %q is a symlink in the archive", h.Name, d)
			}
		}
		if h.Typeflag == tar.TypeSymlink && dirs[h.Name] {
			return m, fmt.Errorf("rejected %q: symlink over a directory of the archive", h.Name)
		}
		seen[h.Name] = true
		if h.Typeflag == tar.TypeSymlink {
			links[h.Name] = true
		}
		for d := path.Dir(h.Name); d != "." && d != "/"; d = path.Dir(d) {
			dirs[d] = true
		}
		if err := fn(m, pi, rel, h, tr); err != nil {
			return m, err
		}
	}
	// Drain the gzip stream so its checksum is verified.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return m, fmt.Errorf("read archive: %w", err)
	}
	return m, nil
}

func (m Manifest) scopes() ([]Scope, error) {
	if m.Version != 1 {
		return nil, fmt.Errorf("%s: unsupported version %d", manifestName, m.Version)
	}
	out := make([]Scope, len(m.Parts))
	prefixes := map[string]bool{}
	for i, p := range m.Parts {
		s, err := ParseScope(p.Scope)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", manifestName, err)
		}
		if !cleanRel(p.Prefix) || p.Prefix == manifestName || prefixes[p.Prefix] {
			return nil, fmt.Errorf("%s: invalid prefix %q", manifestName, p.Prefix)
		}
		prefixes[p.Prefix] = true
		out[i] = s
	}
	return out, nil
}

// locate maps an archive name to (part index, rel) or rejects it.
func (m Manifest) locate(name string) (int, string, error) {
	n := strings.TrimSuffix(name, "/")
	if n == "" || strings.HasPrefix(name, "/") || path.Clean(n) != n || !cleanRel(n) {
		return 0, "", fmt.Errorf("rejected %q: absolute or non-local path", name)
	}
	best, rel := -1, ""
	for i, p := range m.Parts {
		if r, ok := strings.CutPrefix(n, p.Prefix+"/"); ok && (best < 0 || len(p.Prefix) > len(m.Parts[best].Prefix)) {
			best, rel = i, r
		}
	}
	if best < 0 {
		return 0, "", fmt.Errorf("rejected %q: not inside any backup scope", name)
	}
	return best, rel, nil
}
