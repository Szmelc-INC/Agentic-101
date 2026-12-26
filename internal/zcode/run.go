package zcode

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultModel is the model a run uses when none is given.
const DefaultModel = "account:zai-individual-coding-plan/GLM-5.3"

// Model is a {providerId, modelId} selection.
type Model struct {
	ProviderID string `json:"providerId"`
	ModelID    string `json:"modelId"`
}

// ParseModel splits "providerId/modelId" at the first slash.
func ParseModel(s string) (Model, error) {
	p, m, ok := strings.Cut(strings.TrimSpace(s), "/")
	if !ok || strings.TrimSpace(p) == "" || strings.TrimSpace(m) == "" {
		return Model{}, fmt.Errorf("model %q: want providerId/modelId (e.g. %s)", s, DefaultModel)
	}
	return Model{ProviderID: strings.TrimSpace(p), ModelID: strings.TrimSpace(m)}, nil
}

func (m Model) String() string { return m.ProviderID + "/" + m.ModelID }

// Modes accepted by session/create.
var Modes = []string{"guarded", "plan", "build", "edit", "auto", "yolo"}

// RunOptions configure one prompt.
type RunOptions struct {
	Workspace  string        // absolute directory; workspacePath = workspaceKey
	Mode       string        // default guarded
	Model      Model         // sent at create and on send
	Prompt     string        // message text
	Timeout    time.Duration // whole turn; 0 = until ctx ends
	AllowTools []string      // permission requests for these tool names are allowed ("*" = any)
	DenyTools  []string      // toolDenylist on send: the model never sees these tools
	APIKey     string        // answers provider runtime-header requests; never logged
	Thought    string        // thoughtLevel at create (optional)
	OnEvent    func(Event)   // optional live sink (text deltas, tools, permissions)
}

// Event is one session/event notification.
type Event struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId"`
	TurnID    string          `json:"turnId,omitempty"`
	Seq       int64           `json:"seq"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// Usage is the session/usage meter (sqlite totals for the whole session).
type Usage struct {
	TotalTokens         int64 `json:"total_tokens"`
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	ReasoningTokens     int64 `json:"reasoning_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	CacheReadTokens     int64 `json:"cache_read_tokens"`
	ModelRequests       int64 `json:"model_requests"`
	ModelErrors         int64 `json:"model_errors"`
}

type wireUsage struct {
	SessionID           string `json:"sessionId"`
	TotalTokens         int64  `json:"totalTokens"`
	InputTokens         int64  `json:"inputTokens"`
	OutputTokens        int64  `json:"outputTokens"`
	ReasoningTokens     int64  `json:"reasoningTokens"`
	CacheCreationTokens int64  `json:"cacheCreationTokens"`
	CacheReadTokens     int64  `json:"cacheReadTokens"`
	ModelRequestCount   int64  `json:"modelRequestCount"`
	ModelErrorCount     int64  `json:"modelErrorCount"`
}

func (w wireUsage) usage() *Usage {
	return &Usage{w.TotalTokens, w.InputTokens, w.OutputTokens, w.ReasoningTokens,
		w.CacheCreationTokens, w.CacheReadTokens, w.ModelRequestCount, w.ModelErrorCount}
}

// ErrorInfo is why a run did not succeed.
type ErrorInfo struct {
	Stage   string `json:"stage"` // start|create|subscribe|send|turn|timeout|interrupted
	Code    int    `json:"code,omitempty"`
	Type    string `json:"type,omitempty"`
	Message string `json:"message"`
}

// Denial is a permission request the driver refused.
type Denial struct {
	Tool string `json:"tool"`
	Risk string `json:"risk,omitempty"`
}

// Result is the final JSON of a run (docs/agentic-zcode.md freezes it).
type Result struct {
	OK                bool            `json:"ok"`
	SessionID         string          `json:"session_id,omitempty"`
	Provider          string          `json:"provider"`
	Model             string          `json:"model"`
	Mode              string          `json:"mode"`
	Workspace         string          `json:"workspace"`
	Response          string          `json:"response"`
	ResultType        string          `json:"result_type,omitempty"`
	Error             *ErrorInfo      `json:"error,omitempty"`
	ToolCalls         int             `json:"tool_calls"`
	PermissionDenials []Denial        `json:"permission_denials,omitempty"`
	DurationMS        int64           `json:"duration_ms"`
	TurnTokens        int64           `json:"turn_tokens,omitempty"`
	TurnUsage         json.RawMessage `json:"turn_usage,omitempty"`
	Usage             *Usage          `json:"usage,omitempty"`
	Events            int             `json:"events"`
}

type workspace struct {
	WorkspacePath string `json:"workspacePath"`
	WorkspaceKey  string `json:"workspaceKey"`
}

type createParams struct {
	SessionID   string    `json:"sessionId"`
	Workspace   workspace `json:"workspace"`
	Mode        string    `json:"mode,omitempty"`
	Model       *Model    `json:"model,omitempty"`
	Persistence string    `json:"persistence,omitempty"`
	Thought     string    `json:"thoughtLevel,omitempty"`
}

type subscribeParams struct {
	SessionID    string `json:"sessionId"`
	DeliveryKind string `json:"deliveryKind"`
}

type sendParams struct {
	SessionID      string   `json:"sessionId"`
	Content        string   `json:"content"`
	ModelSelection *Model   `json:"modelSelection,omitempty"`
	InputID        string   `json:"inputId"`
	ToolDenylist   []string `json:"toolDenylist,omitempty"`
}

type sessionRef struct {
	SessionID string `json:"sessionId"`
}

type turnCompleted struct {
	Response      string          `json:"response"`
	TokenCount    int64           `json:"tokenCount"`
	Usage         json.RawMessage `json:"usage"`
	ToolCallCount int             `json:"toolCallCount"`
	Duration      float64         `json:"duration"`
	InputID       string          `json:"inputId"`
	ResultType    string          `json:"resultType"`
}

type turnFailed struct {
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"error"`
	TurnPhase string `json:"turnPhase"`
	InputID   string `json:"inputId"`
}

type permissionRequest struct {
	ToolName  string `json:"toolName"`
	RiskLevel string `json:"riskLevel"`
	SessionID string `json:"sessionId"`
}

// Server requests the driver answers itself; anything else gets -32601,
// which the app-server treats as "client lacks this, use defaults".
const (
	methodPermission     = "interaction/requestPermission"
	methodRuntimeHeaders = "interaction/requestProviderRuntimeHeaders"
)

// newID returns a random v4 UUID.
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// runState collects what the handlers see while a turn runs.
type runState struct {
	mu      sync.Mutex
	opt     RunOptions
	session string
	input   string
	events  int
	denials []Denial
	done    chan struct{}
	once    sync.Once
	final   func(*Result)
}

func (s *runState) finish(f func(*Result)) {
	s.once.Do(func() {
		s.mu.Lock()
		s.final = f
		s.mu.Unlock()
		close(s.done)
	})
}

func (s *runState) handle(method string, params json.RawMessage) (any, *RPCError) {
	switch method {
	case methodPermission:
		var p permissionRequest
		_ = json.Unmarshal(params, &p)
		if slices.Contains(s.opt.AllowTools, "*") || slices.Contains(s.opt.AllowTools, p.ToolName) {
			return map[string]string{"decision": "allow", "reason": "zcode-run: allowed by --allow-tool"}, nil
		}
		s.mu.Lock()
		s.denials = append(s.denials, Denial{Tool: p.ToolName, Risk: p.RiskLevel})
		s.mu.Unlock()
		return map[string]string{"decision": "deny",
			"reason": "zcode-run: non-interactive run, tool not in --allow-tool"}, nil
	case methodRuntimeHeaders:
		if s.opt.APIKey == "" {
			return map[string]any{"headersApplied": false,
				"errorMessage": "zcode-run: no API key; the app-server takes account auth from its client (set the --api-key-env variable)"}, nil
		}
		return map[string]any{"headersApplied": true, "requestAuth": map[string]string{"apiKey": s.opt.APIKey}}, nil
	}
	return nil, &RPCError{Code: codeMethodNotFound, Message: "zcode-run: client does not handle " + method}
}

func (s *runState) notify(method string, params json.RawMessage) {
	if method != "session/event" {
		return
	}
	var ev Event
	if json.Unmarshal(params, &ev) != nil {
		return
	}
	s.mu.Lock()
	mine := ev.SessionID == s.session
	if mine {
		s.events++
	}
	input := s.input
	s.mu.Unlock()
	if !mine {
		return // child sessions and other sessions of the same server
	}
	if s.opt.OnEvent != nil {
		s.opt.OnEvent(ev)
	}
	switch ev.Type {
	case "turn.completed":
		var p turnCompleted
		if json.Unmarshal(ev.Payload, &p) != nil || (p.InputID != "" && p.InputID != input) {
			return
		}
		s.finish(func(r *Result) {
			r.Response, r.ResultType, r.ToolCalls = p.Response, p.ResultType, p.ToolCallCount
			r.TurnTokens, r.TurnUsage = p.TokenCount, p.Usage
			if r.ResultType == "" {
				r.ResultType = "success"
			}
			r.OK = r.ResultType == "success"
			if !r.OK {
				r.Error = &ErrorInfo{Stage: "turn", Type: r.ResultType, Message: "turn ended with " + r.ResultType}
			}
		})
	case "turn.failed":
		var p turnFailed
		if json.Unmarshal(ev.Payload, &p) != nil || (p.InputID != "" && p.InputID != input) {
			return
		}
		s.finish(func(r *Result) {
			msg := p.Error.Message
			if p.Error.Code != "" {
				msg += " (" + p.Error.Code + ")"
			}
			r.ResultType = "failed"
			r.Error = &ErrorInfo{Stage: "turn", Type: p.Error.Type, Message: msg}
		})
	}
}

// Session wires a Conn to the run state; Start (process) or tests build the Conn.
type Session struct {
	Conn  *Conn
	state *runState
}

// NewSession prepares handlers on c for one run; call before c.Serve.
func NewSession(c *Conn, opt RunOptions) *Session {
	if opt.Mode == "" {
		opt.Mode = "guarded"
	}
	s := &runState{opt: opt, session: "sess_" + newID(), input: newID(), done: make(chan struct{})}
	c.Handle, c.Notify = s.handle, s.notify
	return &Session{Conn: c, state: s}
}

// ID is the session id the run creates.
func (ss *Session) ID() string { return ss.state.session }

// Run creates the session, sends the prompt, waits for the turn to end and
// reads the usage meter. The Result is always filled; err is non-nil when the
// run did not succeed (Result.Error says where).
func (ss *Session) Run(ctx context.Context) (*Result, error) {
	s, c, opt := ss.state, ss.Conn, ss.state.opt
	start := time.Now()
	r := &Result{Provider: opt.Model.ProviderID, Model: opt.Model.ModelID, Mode: opt.Mode, Workspace: opt.Workspace}
	fail := func(stage string, err error) (*Result, error) {
		r.Error = &ErrorInfo{Stage: stage, Message: err.Error()}
		var re *RPCError
		if errors.As(err, &re) {
			r.Error.Code = re.Code
		}
		r.DurationMS = time.Since(start).Milliseconds()
		return r, fmt.Errorf("%s: %w", stage, err)
	}
	if opt.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opt.Timeout)
		defer cancel()
	}
	model := &opt.Model
	if model.ProviderID == "" {
		model = nil
	}
	ws := workspace{WorkspacePath: opt.Workspace, WorkspaceKey: opt.Workspace}
	if err := c.Call(ctx, "session/create", createParams{SessionID: s.session, Workspace: ws, Mode: opt.Mode,
		Model: model, Persistence: "deferred", Thought: opt.Thought}, nil); err != nil {
		return fail("create", err)
	}
	r.SessionID = s.session
	// "deferred": the server stores the session only once a prompt is
	// accepted, so a failed create/send leaves no empty row in ZCode history.
	// Best-effort cleanup on every path after create, on a fresh context
	// (ctx may be the one that just expired).
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = c.Call(cctx, "session/close", sessionRef{s.session}, nil)
	}()
	if err := c.Call(ctx, "session/subscribe", subscribeParams{SessionID: s.session, DeliveryKind: "desktop-continuous"}, nil); err != nil {
		return fail("subscribe", err)
	}
	if err := c.Call(ctx, "session/send", sendParams{SessionID: s.session, Content: opt.Prompt, ModelSelection: model,
		InputID: s.input, ToolDenylist: opt.DenyTools}, nil); err != nil {
		return fail("send", err)
	}
	select {
	case <-s.done:
	case <-c.Done():
		return fail("turn", errors.New("app-server exited before the turn ended"))
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = c.Call(sctx, "session/stop", sessionRef{s.session}, nil)
		cancel()
		ss.collect(r)
		r.ResultType = "cancelled"
		stage := "timeout"
		if errors.Is(ctx.Err(), context.Canceled) {
			stage = "interrupted"
		}
		return fail(stage, ctx.Err())
	}
	s.mu.Lock()
	final := s.final
	s.mu.Unlock()
	final(r)
	ss.collect(r)
	uctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if u, err := ReadUsage(uctx, c, s.session); err == nil {
		r.Usage = u
	}
	r.DurationMS = time.Since(start).Milliseconds()
	if !r.OK {
		return r, fmt.Errorf("turn: %s", r.Error.Message)
	}
	return r, nil
}

func (ss *Session) collect(r *Result) {
	ss.state.mu.Lock()
	r.Events, r.PermissionDenials = ss.state.events, ss.state.denials
	ss.state.mu.Unlock()
}

// ReadUsage calls session/usage; it works for any stored session and costs
// no model tokens.
func ReadUsage(ctx context.Context, c *Conn, sessionID string) (*Usage, error) {
	var w wireUsage
	if err := c.Call(ctx, "session/usage", sessionRef{sessionID}, &w); err != nil {
		return nil, err
	}
	return w.usage(), nil
}

// ErrUnknownSession means ZCode has no stored session with the given id.
var ErrUnknownSession = errors.New("unknown session")

// codeNoSession is the server's "Session not found" error code.
const codeNoSession = -32004

// StoredUsage is ReadUsage for an id that may not exist: session/usage answers
// all zeros for an unknown one, so an empty meter is checked with
// session/subagents, a read-only call that fails for an unknown id. Any other
// failure of that check is ignored and the zeros are returned.
func StoredUsage(ctx context.Context, c *Conn, sessionID string) (*Usage, error) {
	u, err := ReadUsage(ctx, c, sessionID)
	if err != nil || *u != (Usage{}) {
		return u, err
	}
	var re *RPCError
	if err := c.Call(ctx, "session/subagents", sessionRef{sessionID}, nil); errors.As(err, &re) && re.Code == codeNoSession {
		return nil, fmt.Errorf("%w: %s", ErrUnknownSession, sessionID)
	}
	return u, nil
}

// maxSessions asks for "all" sessions: without a limit the server returns 50.
const maxSessions = 100000

// SessionInfo is one row of session/list.
type SessionInfo struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Mode      string `json:"mode"`
	Kind      string `json:"sessionKind"`
	CreatedAt any    `json:"createdAt,omitempty"`
	UpdatedAt any    `json:"updatedAt,omitempty"`
	Workspace struct {
		WorkspacePath string `json:"workspacePath"`
	} `json:"workspace"`
}

// ListSessions calls session/list (read-only) for the newest limit sessions (<= 0 = all).
func ListSessions(ctx context.Context, c *Conn, limit int) ([]SessionInfo, error) {
	if limit <= 0 {
		limit = maxSessions
	}
	var out struct {
		Sessions []SessionInfo `json:"sessions"`
	}
	if err := c.Call(ctx, "session/list", map[string]int{"limit": limit}, &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}
