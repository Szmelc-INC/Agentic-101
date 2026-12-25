// Package zcode drives the ZCode agent CLI (`zcode app-server`) over its
// NDJSON stdio protocol: one JSON object per line, requests {id,method,params}
// answered by {id,result|error}, notifications {method,params} and, the other
// way round, server requests that the client must answer.
//
// The protocol has no "jsonrpc" key and its param schemas are strict: an
// unknown key is rejected with -32602, so every params struct here carries
// only documented fields.
package zcode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
)

// RPCError is an error object of a response frame.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("zcode rpc %d: %s", e.Code, e.Message) }

// Method not found: the app-server falls back to its defaults for optional
// client callbacks (runtime preferences, reply language) on this code.
const codeMethodNotFound = -32601

// frame is any line of the protocol; its shape says what it is:
// id+method = server request, id only = response, method only = notification.
type frame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

// Handler answers a server request: a result (marshalled to JSON) or an error.
type Handler func(method string, params json.RawMessage) (any, *RPCError)

// Conn is one protocol connection. Notify and Handle must be set before
// Serve; Handle runs on its own goroutine per request, Notify on the reader
// goroutine in arrival order.
type Conn struct {
	Notify func(method string, params json.RawMessage)
	Handle Handler

	r   *bufio.Reader
	w   io.Writer
	wmu sync.Mutex

	mu      sync.Mutex
	next    int64
	pending map[string]chan frame
	closed  chan struct{}
	eof     bool // set under mu once pending is drained; no new calls after
	err     error
}

// NewConn wraps a reader (server stdout) and writer (server stdin).
func NewConn(r io.Reader, w io.Writer) *Conn {
	return &Conn{r: bufio.NewReaderSize(r, 1<<16), w: w, pending: map[string]chan frame{}, closed: make(chan struct{})}
}

// Done is closed when the reader stops (EOF or a read error).
func (c *Conn) Done() <-chan struct{} { return c.closed }

// Err is why the reader stopped (nil on clean EOF).
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Serve reads frames until EOF. Lines may be of any length (session
// snapshots easily exceed 64 KB); non-JSON lines are skipped.
func (c *Conn) Serve() {
	var rerr error
	for {
		line, err := c.r.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 && line[0] == '{' {
			var f frame
			if json.Unmarshal(line, &f) == nil {
				c.dispatch(f)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				rerr = err
			}
			break
		}
	}
	c.mu.Lock()
	c.err, c.eof = rerr, true
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
	close(c.closed)
}

func (c *Conn) dispatch(f frame) {
	switch {
	case f.Method != "" && len(f.ID) > 0: // server -> client request
		go c.answer(f)
	case f.Method != "": // notification
		if c.Notify != nil {
			c.Notify(f.Method, f.Params)
		}
	case len(f.ID) > 0: // response to one of our calls
		c.mu.Lock()
		ch, ok := c.pending[string(f.ID)]
		delete(c.pending, string(f.ID))
		c.mu.Unlock()
		if ok {
			ch <- f
		}
	}
}

func (c *Conn) answer(f frame) {
	var res any
	rerr := &RPCError{Code: codeMethodNotFound, Message: "zcode-run: client does not handle " + f.Method}
	if c.Handle != nil {
		res, rerr = c.Handle(f.Method, f.Params)
	}
	out := frame{ID: f.ID} // echo the server's id verbatim
	if rerr != nil {
		out.Error = rerr
	} else {
		b, err := json.Marshal(res)
		if err != nil {
			out.Error = &RPCError{Code: -32603, Message: "zcode-run: " + err.Error()}
		} else {
			out.Result = b
		}
	}
	_ = c.write(out)
}

func (c *Conn) write(f frame) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.w.Write(append(b, '\n'))
	return err
}

// Call sends a request and decodes the result into out (nil = discard).
func (c *Conn) Call(ctx context.Context, method string, params, out any) error {
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	ch := make(chan frame, 1)
	c.mu.Lock()
	if c.eof {
		c.mu.Unlock()
		return c.closedErr(method)
	}
	c.next++
	id := strconv.FormatInt(c.next, 10)
	c.pending[id] = ch
	c.mu.Unlock()
	drop := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	if err := c.write(frame{ID: json.RawMessage(id), Method: method, Params: p}); err != nil {
		drop()
		return fmt.Errorf("%s: write: %w", method, err)
	}
	select {
	case f, ok := <-ch:
		if !ok {
			return c.closedErr(method)
		}
		if f.Error != nil {
			return f.Error
		}
		if out != nil && len(f.Result) > 0 {
			if err := json.Unmarshal(f.Result, out); err != nil {
				return fmt.Errorf("%s: decode result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		drop()
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

func (c *Conn) closedErr(method string) error {
	if err := c.Err(); err != nil {
		return fmt.Errorf("%s: connection closed: %w", method, err)
	}
	return fmt.Errorf("%s: connection closed (app-server exited)", method)
}
