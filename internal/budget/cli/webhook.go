package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/alert"
)

// printJSONLine prints v as one compact JSON line.
func printJSONLine(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }

var embedColors = map[string]int{"ok": 0x105c5c, "warn": 0xc0c0c0, "fail": 0x750f0f}

// webhookBody is the Discord message for one alert.
func webhookBody(pingUser string, a alert.Alert) ([]byte, error) {
	type field struct {
		Name   string `json:"name"`
		Value  string `json:"value"`
		Inline bool   `json:"inline"`
	}
	var fields []field
	for _, f := range a.Fields {
		fields = append(fields, field{f[0], f[1], true})
	}
	msg := map[string]any{
		"username": "claude-budget",
		"embeds": []map[string]any{{
			"title": a.Title, "description": a.Desc, "color": embedColors[a.Severity],
			"fields": fields, "timestamp": time.Now().UTC().Format(time.RFC3339),
		}},
		"allowed_mentions": map[string]any{"parse": []string{}},
	}
	if a.Ping && pingUser != "" {
		msg["content"] = "<@" + pingUser + ">"
		msg["allowed_mentions"] = map[string]any{"users": []string{pingUser}}
	}
	return json.Marshal(msg)
}

// postWebhook sends the alert as a Discord embed. The URL comes only from
// the config or CLAUDE_BUDGET_WEBHOOK; it is never printed.
func postWebhook(url, pingUser string, a alert.Alert) error {
	body, err := webhookBody(pingUser, a)
	if err != nil {
		return err
	}
	cl := &http.Client{Timeout: 20 * time.Second}
	resp, err := cl.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("webhook: request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("webhook: HTTP %d %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return nil
}
