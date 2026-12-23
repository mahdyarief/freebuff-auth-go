package gateway

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNativeChatBuildPayloadOmitsNullOptionsAndKeepsEmptyTools(t *testing.T) {
	obj := map[string]json.RawMessage{
		"model":             json.RawMessage(`"freebuff-auto"`),
		"stream":            json.RawMessage(`false`),
		"temperature":       json.RawMessage(`0`),
		"top_p":             json.RawMessage(`null`),
		"stop":              json.RawMessage(`null`),
		"tools":             json.RawMessage(`[]`),
		"tool_choice":       json.RawMessage(`null`),
		"messages":          json.RawMessage(`[{"role":"user","content":"hello"}]`),
		"codebuff_metadata": json.RawMessage(`{"client_id":"spoofed"}`),
	}
	info := nativeSessionInfo{ID: "sess-1", Model: "locked-model", ExpiresAt: time.Now().Add(time.Hour)}
	payload, err := nativeChatBuildPayload(obj, info, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if string(got["tools"]) != "[]" {
		t.Error("expected empty tools preserved")
	}
	for _, k := range []string{"top_p", "stop", "tool_choice"} {
		if _, ok := got[k]; ok {
			t.Errorf("key %q should be omitted: %s", k, payload)
		}
	}
	for _, k := range []string{"stream", "temperature", "messages", "codebuff_metadata", "model"} {
		if _, ok := got[k]; !ok {
			t.Errorf("key %q should be preserved: %s", k, payload)
		}
	}
	var stream bool
	if err := json.Unmarshal(got["stream"], &stream); err != nil || stream {
		t.Errorf("stream false not preserved: %s", got["stream"])
	}
	var temp float64
	if err := json.Unmarshal(got["temperature"], &temp); err != nil || temp != 0 {
		t.Errorf("zero temperature not preserved: %s", got["temperature"])
	}
	var model string
	if err := json.Unmarshal(got["model"], &model); err != nil || model != "locked-model" {
		t.Errorf("model not locked: %s", got["model"])
	}
	var messages []map[string]any
	if err := json.Unmarshal(got["messages"], &messages); err != nil || len(messages) != 2 ||
		messages[0]["role"] != "system" || messages[1]["content"] != "hello" {
		t.Errorf("messages not preserved after Buffy preamble: %s", got["messages"])
	}
	if first, _ := messages[0]["content"].(string); !strings.HasPrefix(first, nativeChatBuffyPrefix) {
		t.Errorf("first message = %q, want Buffy preamble", first)
	}
	var meta map[string]string
	if err := json.Unmarshal(got["codebuff_metadata"], &meta); err != nil {
		t.Fatalf("metadata invalid: %s", got["codebuff_metadata"])
	}
	if meta["freebuff_instance_id"] != "sess-1" || meta["run_id"] != "run-1" || meta["cost_mode"] != "free" ||
		meta["client_id"] == "spoofed" || meta["freebuff_multi_session"] != "1" || meta["surface"] != "cli" {
		t.Errorf("metadata not rebuilt from trusted facts: %#v", meta)
	}
}

func TestNativeChatBuildPayloadKeepsNonEmptyToolsAndRequiredValues(t *testing.T) {
	tools := json.RawMessage(`[{"type":"function","function":{"name":"lookup"}}]`)
	obj := map[string]json.RawMessage{
		"model":      json.RawMessage(`"freebuff-auto"`),
		"tools":      tools,
		"max_tokens": json.RawMessage(`16`),
		"user":       json.RawMessage(`"alice"`),
		"stream":     json.RawMessage(`true`),
		"messages":   json.RawMessage(`null`),
	}
	info := nativeSessionInfo{ID: "sess-2", Model: "locked-model", ExpiresAt: time.Now().Add(time.Hour)}
	payload, err := nativeChatBuildPayload(obj, info, "run-2")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if string(got["tools"]) != string(tools) {
		t.Errorf("nonempty tools changed: %s", got["tools"])
	}
	for _, k := range []string{"max_tokens", "user", "stream", "messages"} {
		if _, ok := got[k]; !ok {
			t.Errorf("required/real value %q dropped: %s", k, payload)
		}
	}
}
