package backup

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Environment variables read by the encryption path (values are never
// logged, put on a command line or included in errors).
const (
	EnvPassphrase = "AGENTIC_BACKUP_PASSPHRASE" // gpg --symmetric passphrase
	EnvRecipient  = "AGENTIC_BACKUP_RECIPIENT"  // age (or gpg) public key / recipient
	EnvIdentity   = "AGENTIC_BACKUP_IDENTITY"   // age identity file for decryption
)

// Encryption tools.
const (
	ToolGPG = "gpg"
	ToolAge = "age"
)

// LookPath finds encryption tools and systemctl (tests replace it).
var LookPath = exec.LookPath

// crypter is a resolved external encrypt/decrypt command.
type crypter struct {
	tool string
	bin  string
	args []string
	pass string // fed on fd 3, never on argv
}

// encrypter picks the encryption command:
//   - AGENTIC_BACKUP_RECIPIENT set: age -r R (or gpg --encrypt -r R without age);
//   - otherwise gpg --symmetric --cipher-algo AES256 (passphrase from
//     AGENTIC_BACKUP_PASSPHRASE on fd 3, else gpg asks via pinentry);
//   - otherwise age -p (asks on the terminal; age cannot read a passphrase
//     from the environment).
func encrypter() (*crypter, error) {
	rcpt, pass := os.Getenv(EnvRecipient), os.Getenv(EnvPassphrase)
	gpg, gerr := LookPath(ToolGPG)
	age, aerr := LookPath(ToolAge)
	if gerr != nil && aerr != nil {
		return nil, errors.New("--encrypt needs gpg or age on PATH (neither found); install one or run without --encrypt")
	}
	switch {
	case rcpt != "" && aerr == nil:
		return &crypter{tool: ToolAge, bin: age, args: []string{"-e", "-r", rcpt}}, nil
	case rcpt != "":
		return &crypter{tool: ToolGPG, bin: gpg, args: []string{"--batch", "--yes", "--quiet", "--encrypt", "--recipient", rcpt}}, nil
	case gerr == nil:
		c := &crypter{tool: ToolGPG, bin: gpg, args: []string{"--quiet", "--symmetric", "--cipher-algo", "AES256"}}
		if pass != "" {
			c.pass = pass
			c.args = append([]string{"--batch", "--yes", "--pinentry-mode", "loopback", "--passphrase-fd", "3"}, c.args...)
		}
		return c, nil
	case pass != "":
		return nil, fmt.Errorf("%s is set but only age is installed, and age reads passphrases from the terminal only; "+
			"install gpg or set %s to an age public key", EnvPassphrase, EnvRecipient)
	}
	return &crypter{tool: ToolAge, bin: age, args: []string{"-e", "-p"}}, nil
}

// decrypter returns the command that reverses tool.
func decrypter(tool string) (*crypter, error) {
	bin, err := LookPath(tool)
	if err != nil {
		return nil, fmt.Errorf("this backup is %s-encrypted but %s is not on PATH", tool, tool)
	}
	switch tool {
	case ToolGPG:
		c := &crypter{tool: tool, bin: bin, args: []string{"--quiet", "--decrypt"}}
		if p := os.Getenv(EnvPassphrase); p != "" {
			c.pass = p
			c.args = append([]string{"--batch", "--yes", "--pinentry-mode", "loopback", "--passphrase-fd", "3"}, c.args...)
		}
		return c, nil
	case ToolAge:
		c := &crypter{tool: tool, bin: bin, args: []string{"-d"}}
		if id := os.Getenv(EnvIdentity); id != "" {
			c.args = append(c.args, "-i", id)
		}
		return c, nil
	}
	return nil, fmt.Errorf("unknown encryption %q", tool)
}

// canDecryptQuietly reports whether decrypting tool needs no prompt.
func canDecryptQuietly(tool string) bool {
	switch tool {
	case ToolGPG:
		return os.Getenv(EnvPassphrase) != ""
	case ToolAge:
		return os.Getenv(EnvIdentity) != ""
	}
	return false
}

// cmdStream is a running filter command: write to it (encrypt) or read from
// it (decrypt); finish waits and reports the tool's error.
type cmdStream struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.ReadCloser
	stderr *bytes.Buffer
	tool   string
	done   bool
}

func (s *cmdStream) Write(p []byte) (int, error) { return s.in.Write(p) }
func (s *cmdStream) Read(p []byte) (int, error)  { return s.out.Read(p) }

func (s *cmdStream) finish() error {
	if s.done {
		return nil
	}
	s.done = true
	if s.in != nil {
		s.in.Close()
	}
	if s.out != nil {
		io.Copy(io.Discard, s.out)
	}
	if err := s.cmd.Wait(); err != nil {
		msg := strings.TrimSpace(s.stderr.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg != "" {
			return fmt.Errorf("%s failed: %v: %s", s.tool, err, msg)
		}
		return fmt.Errorf("%s failed: %v", s.tool, err)
	}
	return nil
}

// abort kills the command (used when the reader stops early).
func (s *cmdStream) abort() {
	if s.done {
		return
	}
	if s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	s.finish()
}

func (c *crypter) command() (*exec.Cmd, *os.File, error) {
	cmd := exec.Command(c.bin, c.args...)
	if c.pass == "" {
		return cmd, nil, nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	cmd.ExtraFiles = []*os.File{r} // fd 3
	go func() {
		io.WriteString(w, c.pass+"\n")
		w.Close()
	}()
	return cmd, r, nil
}

// start runs the encrypter with stdout = dst; write plaintext into the stream.
func (c *crypter) start(dst io.Writer) (*cmdStream, error) {
	cmd, r, err := c.command()
	if err != nil {
		return nil, err
	}
	s := &cmdStream{cmd: cmd, stderr: &bytes.Buffer{}, tool: c.tool}
	cmd.Stdout, cmd.Stderr = dst, s.stderr
	if s.in, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	err = cmd.Start()
	if r != nil {
		r.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", c.tool, err)
	}
	return s, nil
}

// open runs the decrypter with stdin = src; read plaintext from the stream.
func (c *crypter) open(src io.Reader) (*cmdStream, error) {
	cmd, r, err := c.command()
	if err != nil {
		return nil, err
	}
	s := &cmdStream{cmd: cmd, stderr: &bytes.Buffer{}, tool: c.tool}
	cmd.Stdin, cmd.Stderr = src, s.stderr
	if s.out, err = cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	err = cmd.Start()
	if r != nil {
		r.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", c.tool, err)
	}
	return s, nil
}
