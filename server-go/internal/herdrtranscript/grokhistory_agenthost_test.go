package herdrtranscript

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	grokHostID   = "5a7113b1-1234-5678-9abc-def012345678"
	grokHostCwd  = "/Users/alvin/Work/Alma-bot"
	grokHostDir  = "Users-alvin-Work-Alma-bot"
	grokHostChat = `{"role":"user","message":{"content":[{"type":"text","text":"<user_query>\n你好\n</user_query>"}]}}
{"role":"assistant","timestamp":"2026-12-01T10:11:12Z","message":{"content":[{"type":"text","text":"你好！有什么我可以帮你的？"},{"type":"text","text":"  "}]}}
{"role":"assistant","message":{"content":[{"type":"thinking","thinking":"Read the file"},{"type":"tool_use","id":"call_1","name":"Read","input":{"path":"a.go"}}]}}
{"role":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call_1","content":"ok","is_error":true}]}}
`
)

func writeGrokHostFile(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func grokHostFixture(t *testing.T, home, slug, id, content string) string {
	t.Helper()
	file := filepath.Join(home, "agent-host", "projects", slug, "agent-transcripts", id, id+".jsonl")
	writeGrokHostFile(t, file, content)
	return file
}

func TestGrokAgentHostSessionDir(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".grok")
	sessions := filepath.Join(home, "sessions")
	file := grokHostFixture(t, home, grokHostDir, grokHostID, grokHostChat)
	if dir, ok := GrokSessionDir(grokHostID, sessions); !ok || dir != filepath.Dir(file) {
		t.Errorf("GrokSessionDir with no legacy sessions = (%q, %v), want %q", dir, ok, filepath.Dir(file))
	}

	legacyDir := filepath.Join(sessions, url.PathEscape(grokHostCwd), grokHostID)
	writeGrokHostFile(t, filepath.Join(legacyDir, "chat_history.jsonl"), `{"type":"user","content":"legacy"}`+"\n")
	if dir, ok := GrokSessionDir(grokHostID, sessions); !ok || dir != legacyDir {
		t.Errorf("GrokSessionDir with both layouts = (%q, %v), want legacy %q", dir, ok, legacyDir)
	}
	if dir, ok := GrokSessionDir("not-a-uuid", sessions); ok || dir != "" {
		t.Errorf("GrokSessionDir accepted invalid ID: (%q, %v)", dir, ok)
	}
}

func TestGrokAgentHostSessionsIn(t *testing.T) {
	home := t.TempDir()
	sessions := filepath.Join(home, "sessions")
	olderID := "5a7113b2-1234-5678-9abc-def012345678"
	newFile := grokHostFixture(t, home, grokHostDir, grokHostID, grokHostChat)
	oldFile := grokHostFixture(t, home, grokHostDir, olderID, grokHostChat)
	newTime := time.Unix(1_800_000_000, 0)
	oldTime := newTime.Add(-time.Minute)
	if err := os.Chtimes(newFile, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	got := GrokSessionsIn(grokHostCwd, sessions, false)
	want := []GrokSessionCandidate{{ID: grokHostID, Written: float64(newTime.UnixMilli())}, {ID: olderID, Written: float64(oldTime.UnixMilli())}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("GrokSessionsIn = %+v, want %+v", got, want)
	}
	if id, ok := GrokSessionIn(grokHostCwd, float64(oldTime.UnixMilli()+1), sessions, false); !ok || id != grokHostID {
		t.Errorf("GrokSessionIn = (%q, %v), want %q", id, ok, grokHostID)
	}
	if got := GrokSessionsIn("/Users/alvin/Work/Other", sessions, false); len(got) != 0 {
		t.Errorf("GrokSessionsIn for another project = %+v", got)
	}

	legacyFile := filepath.Join(sessions, url.PathEscape(grokHostCwd), olderID, "chat_history.jsonl")
	writeGrokHostFile(t, legacyFile, `{"type":"user","content":"legacy"}`+"\n")
	legacyTime := newTime.Add(time.Minute)
	if err := os.Chtimes(legacyFile, legacyTime, legacyTime); err != nil {
		t.Fatal(err)
	}
	got = GrokSessionsIn(grokHostCwd, sessions, false)
	want = []GrokSessionCandidate{{ID: olderID, Written: float64(legacyTime.UnixMilli())}, want[0]}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("GrokSessionsIn with both layouts = %+v, want %+v", got, want)
	}
}

func TestGrokAgentHostLines(t *testing.T) {
	home := t.TempDir()
	const filtered = `{"role":"user","message":{"content":[{"type":"text","text":"<user_info>hidden</user_info>"}]}}
{"role":"user","message":{"content":[{"type":"text","text":"<system-reminder>hidden</system-reminder>"}]}}
{"role":"user","synthetic_reason":"rules","message":{"content":[{"type":"text","text":"hidden"}]}}
`
	const repeated = `{"role":"user","message":{"content":[{"type":"text","text":"repeat"}]}}` + "\n"
	const unfinished = `{"role":"assistant","message":{"content":[{"type":"text","text":"not yet framed"}]}}`
	file := grokHostFixture(t, home, grokHostDir, grokHostID, grokHostChat+filtered+repeated+repeated+unfinished)
	lines, ok := GrokLines(filepath.Dir(file))
	if !ok || len(lines) != 6 {
		t.Fatalf("GrokLines returned %d lines, ok=%v, want 6 complete, visible lines", len(lines), ok)
	}
	if got := lines[0].Line.Val("sessionId"); got != grokHostID {
		t.Errorf("sessionId = %v, want %q", got, grokHostID)
	}
	if got := lines[1].Line.Val("timestamp"); got != "2026-12-01T10:11:12Z" {
		t.Errorf("timestamp = %v", got)
	}
	if lines[4].Key == lines[5].Key {
		t.Errorf("identical user rows share key %q", lines[4].Key)
	}
	var copy strings.Builder
	for _, line := range lines {
		copy.WriteString(jsonx.MarshalString(line.Line))
		copy.WriteByte('\n')
	}
	items, err := (&Transcript{Format: Grok}).Parse([]byte(copy.String()), nil)
	if err != nil || len(items) != 6 {
		t.Fatalf("Parse returned %d items, err=%v, want 6 items", len(items), err)
	}
	if items[0].Kind != "user" || items[0].Text != "你好" || items[1].Kind != "assistant" || items[1].Text != "你好！有什么我可以帮你的？" {
		t.Errorf("unexpected messages: %+v, %+v", items[0], items[1])
	}
	if items[2].Kind != "thinking" || items[2].Text != "Read the file" {
		t.Errorf("unexpected thinking item: %+v", items[2])
	}
	tool := items[3].Tool
	if tool == nil || tool.ID() != "call_1" || tool.Name() != "Read" || tool.Input() == nil || tool.Input().Val("path") != "a.go" || !tool.Done() || tool.Result() != "ok" || !tool.IsError() {
		t.Errorf("tool call and result did not round-trip: %+v", items[3])
	}
}

func TestGrokAgentHostHistoryCopy(t *testing.T) {
	home := t.TempDir()
	sessions := filepath.Join(home, "sessions")
	file := grokHostFixture(t, home, grokHostDir, grokHostID, grokHostChat)
	copies := t.TempDir()
	path, ok := GrokHistoryCopy(grokHostID, sessions, copies)
	if !ok {
		t.Fatal("GrokHistoryCopy failed for an agent-host session")
	}
	if title := GrokSessionTitle(grokHostID, sessions); title != "" {
		t.Errorf("GrokSessionTitle without summary = %q, want empty", title)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const next = `{"role":"assistant","message":{"content":[{"type":"text","text":"Follow-up"}]}}` + "\n"
	writeGrokHostFile(t, file, grokHostChat+next)
	changed := time.Now().Add(time.Minute)
	if err := os.Chtimes(file, changed, changed); err != nil {
		t.Fatal(err)
	}
	if got, ok := GrokHistoryCopy(grokHostID, sessions, copies); !ok || got != path {
		t.Fatalf("second GrokHistoryCopy = (%q, %v), want %q", got, ok, path)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(after, before) {
		t.Fatal("updating the copy rewrote existing bytes")
	}
	items, err := (&Transcript{Path: path, Format: Grok}).Parse(after, nil)
	if err != nil || len(items) != 5 {
		t.Fatalf("Parse returned %d items, err=%v, want 5 items", len(items), err)
	}
	if items[0].Text != "你好" || items[1].Text != "你好！有什么我可以帮你的？" || items[4].Text != "Follow-up" {
		t.Errorf("updated transcript is missing conversation text: %q, %q, %q", items[0].Text, items[1].Text, items[4].Text)
	}
}
