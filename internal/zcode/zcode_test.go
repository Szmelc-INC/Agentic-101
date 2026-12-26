package zcode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// allowed are the param keys of the strict app-server schemas (zcode 0.18.0).
var allowed = map[string][]string{
	"session/create": {"additionalDirectories", "sessionId", "workspace", "parentSessionId", "mode", "model",
		"persistence", "thoughtLevel", "titleGenerationEnabled", "mcpServers", "toolAllowlist", "toolDenylist",
		"importedHistory", "offPeakToolEnabled", "dynamicWorkflowEnabled", "dynamicWorkflowMode"},
	"session/subscribe": {"sessionId", "deliveryKind", "afterSeq", "includeSnapshot"},
	"session/send": {"sessionId", "modelSelection", "modelSelectionBasis", "modelExecution", "inputId", "queryId",
		"content", "attachments", "browserAmbientContext", "expectedRevision", "expectedProviderRevision",
		"automationId", "offPeakTaskId", "offPeakRunType", "botDeliveryTarget", "toolDenylist"},
	"session/usage":     {"sessionId"},
	"session/close":     {"sessionId", "expectedPersistence"},
	"session/stop":      {"sessionId"},
	"session/list":      {"limit"},
	"session/subagents": {"sessionId"},
}

func badKey(method string, p map[string]json.RawMessage) string {
	keys, ok := allowed[method]
	if !ok {
		return ""
	}
	for k := range p {
		if !slices.Contains(keys, k) {
			return k
		}
	}
	return ""
}

// fake is an in-process app-server speaking the NDJSON protocol.
type fake struct {
	t       testing.TB
	in      *bufio.Reader // client -> server
	out     io.Writer     // server -> client
	mu      sync.Mutex
	calls   []string
	answers map[string]frame // server-request id -> client answer
	// behaviour
	sendErr  *RPCError
	finish   string // "completed" | "failed" | "never"
	result   string // resultType for completed
	waitResp chan frame
}

func newFake(t *testing.T) (*fake, *Conn) {
	cr, sw := io.Pipe() // server writes, client reads
	sr, cw := io.Pipe() // client writes, server reads
	f := &fake{t: t, in: bufio.NewReader(sr), out: sw, answers: map[string]frame{}, finish: "completed",
		result: "success", waitResp: make(chan frame, 16)}
	t.Cleanup(func() { sw.Close(); cw.Close() })
	return f, NewConn(cr, cw)
}

func (f *fake) write(v any) {
	b, _ := json.Marshal(v)
	_, _ = f.out.Write(append(b, '\n'))
}

func (f *fake) event(session, typ string, payload any) {
	p, _ := json.Marshal(payload)
	f.write(map[string]any{"method": "session/event", "params": map[string]any{
		"eventId": "e", "sessionId": session, "seq": 1, "timestamp": 0, "type": typ, "payload": json.RawMessage(p)}})
}

// request sends a server->client request and waits for its answer.
func (f *fake) request(id any, method string, params any) frame {
	f.write(map[string]any{"id": id, "method": method, "params": params})
	select {
	case a := <-f.waitResp:
		return a
	case <-time.After(3 * time.Second):
		f.t.Errorf("no answer to %s", method)
		return frame{}
	}
}

func (f *fake) serve() {
	for {
		line, err := f.in.ReadBytes('\n')
		if err != nil {
			return
		}
		var fr frame
		if json.Unmarshal(line, &fr) != nil {
			f.t.Errorf("bad line %q", line)
			continue
		}
		if fr.Method == "" { // answer to a server request
			f.waitResp <- fr
			continue
		}
		f.mu.Lock()
		f.calls = append(f.calls, fr.Method)
		f.mu.Unlock()
		var p map[string]json.RawMessage
		_ = json.Unmarshal(fr.Params, &p)
		if bad := badKey(fr.Method, p); bad != "" {
			f.t.Errorf("%s: unrecognized key %q", fr.Method, bad)
			f.write(map[string]any{"id": fr.ID, "error": map[string]any{"code": -32602, "message": "unrecognized key " + bad}})
			continue
		}
		var sid string
		_ = json.Unmarshal(p["sessionId"], &sid)
		switch fr.Method {
		case "session/create":
			f.write(map[string]any{"id": fr.ID, "result": map[string]any{"session": map[string]any{"sessionId": sid}}})
		case "session/subscribe":
			f.write(map[string]any{"id": fr.ID, "result": map[string]any{"eventSeq": 0, "events": []any{}, "sessionId": sid}})
		case "session/send":
			if f.sendErr != nil {
				f.write(map[string]any{"id": fr.ID, "error": f.sendErr})
				continue
			}
			var input string
			_ = json.Unmarshal(p["inputId"], &input)
			go f.turn(fr.ID, sid, input)
		case "session/subagents":
			if sid == "sess_none" {
				f.write(map[string]any{"id": fr.ID, "error": map[string]any{"code": -32004, "message": "Session not found: " + sid}})
				continue
			}
			f.write(map[string]any{"id": fr.ID, "result": map[string]any{"childSessionIds": []any{}}})
		case "session/usage":
			if sid == "sess_none" || sid == "sess_empty" {
				f.write(map[string]any{"id": fr.ID, "result": map[string]any{"sessionId": sid, "totalTokens": 0}})
				continue
			}
			f.write(map[string]any{"id": fr.ID, "result": map[string]any{"sessionId": sid, "totalTokens": 120,
				"inputTokens": 100, "outputTokens": 20, "modelRequestCount": 1, "inputBaselineBySource": map[string]any{}}})
		case "session/list":
			f.write(map[string]any{"id": fr.ID, "result": map[string]any{"sessions": []any{map[string]any{
				"sessionId": "sess_x", "title": "t", "status": "idle", "mode": "build", "sessionKind": "interactive",
				"workspace": map[string]any{"workspacePath": "/w", "workspaceKey": "/w"}}}}})
		default: // close, stop
			f.write(map[string]any{"id": fr.ID, "result": map[string]any{}})
		}
	}
}

// turn plays one prompt: server requests (ids colliding with client ids), a
// >64 KB line, a foreign-session event, then the end of the turn.
func (f *fake) turn(sendID json.RawMessage, sid, input string) {
	f.write(map[string]any{"id": sendID, "result": map[string]any{"accepted": true, "sessionId": sid, "stateRevision": 1}})
	f.event(sid, "turn.started", map[string]any{"turnNumber": 1, "input": "hi", "inputId": input})
	ans := f.request(1, methodPermission, map[string]any{"toolName": "Bash", "riskLevel": "high", "sessionId": sid,
		"toolCallId": "tc1", "reason": "run", "input": map[string]any{}, "requestId": "r1", "turnId": "t1",
		"options": []any{}})
	f.record("perm-bash", ans)
	f.record("perm-read", f.request("2", methodPermission, map[string]any{"toolName": "Read", "riskLevel": "low",
		"sessionId": sid, "toolCallId": "tc2", "reason": "read", "input": map[string]any{}, "requestId": "r2",
		"turnId": "t1", "options": []any{}}))
	f.record("headers", f.request(3, methodRuntimeHeaders, map[string]any{"requestId": "h1", "sessionId": sid}))
	f.record("prefs", f.request(4, "session/requestRuntimePreferences", map[string]any{"sessionId": sid}))
	f.event(sid, "part.delta", map[string]any{"messageId": "m", "partId": "p", "field": "text",
		"delta": strings.Repeat("x", 100<<10)})
	f.event("sess_other", "turn.completed", map[string]any{"response": "wrong", "tokenCount": 1, "toolCallCount": 0,
		"duration": 1, "resultType": "success"})
	switch f.finish {
	case "completed":
		f.event(sid, "turn.completed", map[string]any{"response": "hello", "tokenCount": 42, "toolCallCount": 2,
			"duration": 1.5, "inputId": input, "resultType": f.result, "usage": map[string]any{"in": 1}})
	case "failed":
		f.event(sid, "turn.failed", map[string]any{"error": map[string]any{"type": "ProviderError",
			"message": "headers not applied", "code": "AUTH"}, "turnPhase": "model", "inputId": input})
	}
}

func (f *fake) record(k string, a frame) {
	f.mu.Lock()
	f.answers[k] = a
	f.mu.Unlock()
}

func (f *fake) called(m string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, m)
}

func opts() RunOptions {
	return RunOptions{Workspace: "/w", Model: Model{"account:p", "M-1"}, Prompt: "hi", AllowTools: []string{"Read"},
		Timeout: 5 * time.Second}
}

func run(t *testing.T, f *fake, c *Conn, o RunOptions) (*Result, error) {
	t.Helper()
	ss := NewSession(c, o)
	go c.Serve()
	go f.serve()
	return ss.Run(context.Background())
}

func decision(t *testing.T, a frame) string {
	t.Helper()
	var d struct{ Decision string }
	if err := json.Unmarshal(a.Result, &d); err != nil {
		t.Fatalf("answer %+v: %v", a, err)
	}
	return d.Decision
}

func TestRunSuccess(t *testing.T) {
	f, c := newFake(t)
	r, err := run(t, f, c, opts())
	if err != nil {
		t.Fatalf("run: %v (%+v)", err, r.Error)
	}
	if !r.OK || r.Response != "hello" || r.ResultType != "success" || r.ToolCalls != 2 || r.TurnTokens != 42 {
		t.Fatalf("result %+v", r)
	}
	if r.Usage == nil || r.Usage.TotalTokens != 120 || r.Usage.ModelRequests != 1 {
		t.Fatalf("usage %+v", r.Usage)
	}
	if len(r.PermissionDenials) != 1 || r.PermissionDenials[0].Tool != "Bash" || r.PermissionDenials[0].Risk != "high" {
		t.Fatalf("denials %+v", r.PermissionDenials)
	}
	if r.Events < 3 || !strings.HasPrefix(r.SessionID, "sess_") {
		t.Fatalf("events %d session %q", r.Events, r.SessionID)
	}
	if d := decision(t, f.answers["perm-bash"]); d != "deny" {
		t.Errorf("Bash: %s", d)
	}
	if d := decision(t, f.answers["perm-read"]); d != "allow" {
		t.Errorf("Read: %s", d)
	}
	if string(f.answers["perm-read"].ID) != `"2"` || string(f.answers["perm-bash"].ID) != "1" {
		t.Errorf("ids not echoed verbatim: %s %s", f.answers["perm-read"].ID, f.answers["perm-bash"].ID)
	}
	if h := string(f.answers["headers"].Result); !strings.Contains(h, `"headersApplied":false`) {
		t.Errorf("headers without key: %s", h)
	}
	if e := f.answers["prefs"].Error; e == nil || e.Code != codeMethodNotFound {
		t.Errorf("unknown request answered %+v", f.answers["prefs"])
	}
	time.Sleep(50 * time.Millisecond) // close is deferred after usage
	if !f.called("session/close") || !f.called("session/usage") {
		t.Errorf("calls %v", f.calls)
	}
}

func TestRunAPIKeyAnswersHeadersButIsNotReported(t *testing.T) {
	f, c := newFake(t)
	o := opts()
	o.APIKey = "sk-secret-123"
	r, err := run(t, f, c, o)
	if err != nil {
		t.Fatal(err)
	}
	if h := string(f.answers["headers"].Result); !strings.Contains(h, `"apiKey":"sk-secret-123"`) ||
		!strings.Contains(h, `"headersApplied":true`) {
		t.Errorf("headers: %s", h)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "sk-secret") {
		t.Errorf("key leaked into result: %s", b)
	}
}

func TestRunTurnFailed(t *testing.T) {
	f, c := newFake(t)
	f.finish = "failed"
	r, err := run(t, f, c, opts())
	if err == nil || r.OK || r.Error == nil || r.Error.Stage != "turn" || r.Error.Type != "ProviderError" ||
		!strings.Contains(r.Error.Message, "AUTH") {
		t.Fatalf("err %v result %+v %+v", err, r, r.Error)
	}
}

func TestRunNonSuccessResultType(t *testing.T) {
	f, c := newFake(t)
	f.result = "error_max_turns"
	r, err := run(t, f, c, opts())
	if err == nil || r.OK || r.ResultType != "error_max_turns" || r.Response != "hello" {
		t.Fatalf("err %v result %+v", err, r)
	}
}

func TestRunSendRejected(t *testing.T) {
	f, c := newFake(t)
	f.sendErr = &RPCError{Code: -32031, Message: "Provider runtime headers were not applied"}
	r, err := run(t, f, c, opts())
	if err == nil || r.Error == nil || r.Error.Stage != "send" || r.Error.Code != -32031 {
		t.Fatalf("err %v result %+v", err, r.Error)
	}
	time.Sleep(50 * time.Millisecond)
	if !f.called("session/close") {
		t.Errorf("no close after failed send: %v", f.calls)
	}
}

func TestRunTimeoutStops(t *testing.T) {
	f, c := newFake(t)
	f.finish = "never"
	o := opts()
	o.Timeout = 300 * time.Millisecond
	r, err := run(t, f, c, o)
	if err == nil || r.Error == nil || r.Error.Stage != "timeout" || r.ResultType != "cancelled" {
		t.Fatalf("err %v result %+v", err, r.Error)
	}
	if !f.called("session/stop") {
		t.Errorf("no stop on timeout: %v", f.calls)
	}
}

func TestStreamSink(t *testing.T) {
	f, c := newFake(t)
	o := opts()
	var mu sync.Mutex
	var types []string
	o.OnEvent = func(e Event) { mu.Lock(); types = append(types, e.Type); mu.Unlock() }
	if _, err := run(t, f, c, o); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(types, "part.delta") || !slices.Contains(types, "turn.completed") {
		t.Fatalf("events %v", types)
	}
}

func TestListSessions(t *testing.T) {
	f, c := newFake(t)
	go c.Serve()
	go f.serve()
	l, err := ListSessions(context.Background(), c, 0)
	if err != nil || len(l) != 1 || l[0].SessionID != "sess_x" || l[0].Workspace.WorkspacePath != "/w" {
		t.Fatalf("%v %+v", err, l)
	}
}

func TestStoredUsage(t *testing.T) {
	f, c := newFake(t)
	go c.Serve()
	go f.serve()
	ctx := context.Background()
	if u, err := StoredUsage(ctx, c, "sess_x"); err != nil || u.TotalTokens != 120 || f.called("session/subagents") {
		t.Fatalf("used session: %+v %v", u, err)
	}
	if u, err := StoredUsage(ctx, c, "sess_empty"); err != nil || *u != (Usage{}) {
		t.Fatalf("unused session: %+v %v", u, err)
	}
	if u, err := StoredUsage(ctx, c, "sess_none"); !errors.Is(err, ErrUnknownSession) || u != nil {
		t.Fatalf("unknown session: %+v %v", u, err)
	}
}

func TestCallAfterServerExit(t *testing.T) {
	r, w := io.Pipe()
	c := NewConn(r, io.Discard)
	go c.Serve()
	w.Close()
	<-c.Done()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Call(ctx, "session/list", struct{}{}, nil); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("err %v", err)
	}
}

func TestParseModel(t *testing.T) {
	m, err := ParseModel(DefaultModel)
	if err != nil || m.ProviderID != "account:zai-individual-coding-plan" || m.ModelID != "GLM-5.3" {
		t.Fatalf("%v %+v", err, m)
	}
	for _, bad := range []string{"", "GLM-5.3", "/x", "p/"} {
		if _, err := ParseModel(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if fmt.Sprint(m) != DefaultModel {
		t.Errorf("String %s", m)
	}
}

func TestNewID(t *testing.T) {
	a, b := newID(), newID()
	if a == b || len(a) != 36 || a[14] != '4' {
		t.Fatalf("%s %s", a, b)
	}
}
