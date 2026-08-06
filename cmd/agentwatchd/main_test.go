package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/agentwatch/agentwatch/internal/ipc"
)

func TestCleanOrphansExpiresStaleActiveSession(t *testing.T) {
	d := NewDaemon()
	d.sessions["stale"] = ipc.AgentEvent{
		SessionID: "stale",
		Agent:     "codex",
		State:     ipc.StateRunning,
		Sequence:  4,
		Timestamp: time.Now().Add(-activeSessionStaleAfter - time.Second),
	}

	d.cleanOrphans()

	got := d.sessions["stale"]
	if got.State != ipc.StateOrphaned {
		t.Fatalf("state = %q, want %q", got.State, ipc.StateOrphaned)
	}
	if got.Sequence != 5 {
		t.Fatalf("sequence = %d, want 5", got.Sequence)
	}
}

func TestEventLogLineCancelled(t *testing.T) {
	tests := []struct {
		name, agent, line string
		want              bool
	}{
		{
			name:  "codex interrupted",
			agent: "codex",
			line:  `{"type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}`,
			want:  true,
		},
		{
			name:  "codex replaced",
			agent: "codex",
			line:  `{"type":"event_msg","payload":{"type":"turn_aborted","reason":"replaced"}}`,
		},
		{
			name:  "claude interrupted",
			agent: "claude",
			line:  `{"type":"user","message":{"role":"user","content":"[Request interrupted by user]"}}`,
			want:  true,
		},
		{
			name:  "claude ordinary user message",
			agent: "claude",
			line:  `{"type":"user","message":{"role":"user","content":"continue"}}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := eventLogLineCancelled(test.agent, []byte(test.line)); got != test.want {
				t.Fatalf("eventLogLineCancelled() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestEventLogWatcherPublishesCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	initial := []byte("{\"type\":\"session_meta\"}\n")
	if err := os.WriteFile(path, initial, 0600); err != nil {
		t.Fatal(err)
	}
	d := NewDaemon()
	d.publish(ipc.AgentEvent{
		SessionID: "codex:one",
		Agent:     "codex",
		State:     ipc.StateRunning,
		Source:    "codex-hook",
		Metadata: map[string]string{
			"hookEvent":      "userpromptsubmit",
			"eventLogPath":   path,
			"eventLogOffset": strconv.Itoa(len(initial)),
		},
	})
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(`{"type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}` + "\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		state := d.sessions["codex:one"].State
		source := d.sessions["codex:one"].Source
		d.mu.Unlock()
		if state == ipc.StateIdle {
			if source != "codex-event-log" {
				t.Fatalf("source = %q, want codex-event-log", source)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("watcher did not publish cancellation")
}

func TestTerminalEventStopsEventLogWatcher(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	d := NewDaemon()
	d.publish(ipc.AgentEvent{
		SessionID: "claude:one",
		Agent:     "claude",
		State:     ipc.StateRunning,
		Metadata: map[string]string{
			"hookEvent":      "userpromptsubmit",
			"eventLogPath":   path,
			"eventLogOffset": "0",
		},
	})
	d.publish(ipc.AgentEvent{SessionID: "claude:one", Agent: "claude", State: ipc.StateIdle, Source: "claude-hook"})
	if err := os.WriteFile(path, []byte(`{"type":"user","message":{"content":"[Request interrupted by user]"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)

	d.mu.Lock()
	defer d.mu.Unlock()
	if got := d.sessions["claude:one"]; got.State != ipc.StateIdle || got.Source != "claude-hook" {
		t.Fatalf("session = %#v, watcher should remain stopped", got)
	}
}

func TestClaudeWatcherReadsUnterminatedInterruptionRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	d := NewDaemon()
	d.publish(ipc.AgentEvent{
		SessionID: "claude:one",
		Agent:     "claude",
		State:     ipc.StateRunning,
		Metadata: map[string]string{
			"hookEvent":      "userpromptsubmit",
			"eventLogPath":   path,
			"eventLogOffset": "0",
		},
	})
	record := []byte(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`)
	if err := os.WriteFile(path, record, 0600); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		state := d.sessions["claude:one"].State
		d.mu.Unlock()
		if state == ipc.StateIdle {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("watcher did not parse unterminated Claude interruption record")
}
