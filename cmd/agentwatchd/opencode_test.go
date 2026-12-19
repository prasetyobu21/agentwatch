package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentwatch/agentwatch/internal/ipc"
)

func TestParseOpenCodeUsage(t *testing.T) {
	body := []byte(`{
  "location": {"directory": "/Users/mac"},
  "data": {
    "workspace": {"id": "org_1", "name": "Personal"},
    "go": {
      "rolling": {"percent": 8, "limited": false, "resetsAt": 1797663148000},
      "weekly": {"percent": 3, "limited": false, "resetsAt": 1797811200000},
      "monthly": {"percent": 1, "limited": false, "resetsAt": 1800323067000}
    },
    "budgets": [
      {"id": "budget_1", "limit": 50, "spent": 12.5, "resetsAt": 1800000000000}
    ]
  }
}`)
	windows, message, err := parseOpenCodeUsage(body)
	if err != nil || len(windows) != 4 {
		t.Fatalf("parseOpenCodeUsage() = (%#v, %q, %v)", windows, message, err)
	}
	if windows[0].Label != "Rolling limit" || windows[0].UsedPercent != 8 || windows[0].ResetsAt != 1797663148 {
		t.Fatalf("rolling window = %#v", windows[0])
	}
	if windows[1].Label != "Current week" || windows[1].UsedPercent != 3 || windows[1].ResetsAt != 1797811200 {
		t.Fatalf("weekly window = %#v", windows[1])
	}
	if windows[2].Label != "Current month" || windows[2].UsedPercent != 1 || windows[2].ResetsAt != 1800323067 {
		t.Fatalf("monthly window = %#v", windows[2])
	}
	if windows[3].Label != "Console budget" || windows[3].UsedPercent != 25 || windows[3].ResetsAt != 1800000000 {
		t.Fatalf("budget window = %#v", windows[3])
	}
	if message != "" {
		t.Fatalf("message = %q", message)
	}
}

func TestParseOpenCodeUsageLimitedAndMissing(t *testing.T) {
	limited := []byte(`{"data":{"go":{"rolling":{"percent":100,"limited":true,"resetsAt":1797663148000},"weekly":{"percent":0,"limited":false,"resetsAt":0},"monthly":{"percent":0,"limited":false,"resetsAt":0}},"budgets":[]}}`)
	windows, message, err := parseOpenCodeUsage(limited)
	if err != nil || len(windows) != 3 || message != "Usage limit reached" {
		t.Fatalf("limited usage = (%#v, %q, %v)", windows, message, err)
	}
	if windows[1].ResetsAt != 0 {
		t.Fatalf("zero reset time must stay omitted, got %d", windows[1].ResetsAt)
	}

	if _, _, err := parseOpenCodeUsage([]byte(`{"data":null}`)); err == nil || err.Error() != "OpenCode is not signed in" {
		t.Fatalf("signed-out error = %v", err)
	}
	if _, _, err := parseOpenCodeUsage([]byte(`{"data":{"budgets":[]}}`)); err == nil {
		t.Fatal("empty limits must return an error")
	}
	if _, _, err := parseOpenCodeUsage([]byte(`not json`)); err == nil {
		t.Fatal("invalid response must return an error")
	}
}

func TestOpenCodeAgentEventMappings(t *testing.T) {
	tools := make(map[string]string)
	steps := []struct {
		eventType string
		data      openCodeEventData
		ok        bool
		state     ipc.AgentState
		summary   string
		tool      string
		source    string
	}{
		{eventType: "session.created", data: openCodeEventData{SessionID: "s1"}, ok: true, state: ipc.StateIdle, summary: "Ready"},
		{eventType: "session.execution.started", data: openCodeEventData{SessionID: "s1"}, ok: true, state: ipc.StateRunning, summary: "Running"},
		{eventType: "session.tool.input.started", data: openCodeEventData{SessionID: "s1", ID: "t1", Name: "write"}, ok: false},
		{eventType: "session.tool.called", data: openCodeEventData{SessionID: "s1", ID: "t1"}, ok: true, state: ipc.StateExecutingTool, summary: "write", tool: "write"},
		{eventType: "permission.asked", data: openCodeEventData{SessionID: "s1", Action: "bash"}, ok: true, state: ipc.StatePermissionRequired, summary: "Permission required", tool: "bash"},
		{eventType: "permission.replied", data: openCodeEventData{SessionID: "s1"}, ok: true, state: ipc.StateRunning, summary: "Running"},
		{eventType: "session.tool.success", data: openCodeEventData{SessionID: "s1", ID: "t1"}, ok: true, state: ipc.StateRunning, summary: "Running"},
		{eventType: "form.created", data: openCodeEventData{Form: openCodeForm{SessionID: "s1"}}, ok: true, state: ipc.StateInputRequired, summary: "Input required"},
		{eventType: "form.replied", data: openCodeEventData{SessionID: "s1"}, ok: true, state: ipc.StateRunning, summary: "Running"},
		{eventType: "session.execution.interrupted", data: openCodeEventData{SessionID: "s1"}, ok: true, state: ipc.StateIdle, summary: "Turn cancelled", source: "opencode-events-unfinished"},
		{eventType: "session.execution.failed", data: openCodeEventData{SessionID: "s1"}, ok: true, state: ipc.StateFailed, summary: "Turn failed"},
		{eventType: "session.execution.succeeded", data: openCodeEventData{SessionID: "s1"}, ok: true, state: ipc.StateIdle, summary: "Turn complete"},
		{eventType: "session.execution.started", data: openCodeEventData{}, ok: false},
		{eventType: "session.text.delta", data: openCodeEventData{SessionID: "s1"}, ok: false},
	}
	for _, step := range steps {
		event, ok := openCodeAgentEvent(step.eventType, step.data, tools)
		if ok != step.ok {
			t.Fatalf("%s ok = %v, want %v", step.eventType, ok, step.ok)
		}
		if !ok {
			continue
		}
		if event.SessionID != "opencode:s1" || event.Agent != "opencode" || event.State != step.state || event.Summary != step.summary || event.Tool != step.tool {
			t.Fatalf("%s event = %#v", step.eventType, event)
		}
		wantSource := step.source
		if wantSource == "" {
			wantSource = "opencode-events"
		}
		if event.Source != wantSource {
			t.Fatalf("%s source = %q, want %q", step.eventType, event.Source, wantSource)
		}
	}
}

func TestOpenCodeParsingHelpers(t *testing.T) {
	processes := parseOpenCodeServeProcesses(`  40800 /opt/homebrew/bin/opencode serve --service
  54228 opencode serve --hostname=127.0.0.1 --port=55639
  60000 /usr/local/bin/opencode serve --port 4000 --hostname 127.0.0.1
  60001 vim opencode
`)
	if len(processes) != 2 || processes[0].PID != 54228 || processes[0].Port != 55639 || processes[1].Port != 4000 {
		t.Fatalf("processes = %#v", processes)
	}
	passwords := parseOpenCodeProcessPasswords("opencode --port=55639 OPENCODE_PASSWORD=first OPENCODE_SERVER_PASSWORD=second OPENCODE_PASSWORD=first")
	if len(passwords) != 2 || passwords[0] != "first" || passwords[1] != "second" {
		t.Fatalf("passwords = %#v", passwords)
	}
	if port := parseOpenCodeListeningPort("p54228\nf6\nn127.0.0.1:55639\n"); port != 55639 {
		t.Fatalf("listening port = %d", port)
	}
}

func TestFetchOpenCodeUsageFromLocalService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "opencode" || password != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/api/experimental/usage/limits" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"data":{"go":{"rolling":{"percent":8,"limited":false,"resetsAt":1797663148000},"weekly":{"percent":3,"limited":false,"resetsAt":1797811200000},"monthly":{"percent":1,"limited":false,"resetsAt":1800323067000}},"budgets":[]}}`)
	}))
	defer server.Close()
	statePath := filepath.Join(t.TempDir(), "service.json")
	if err := os.WriteFile(statePath, []byte(`{"url":"`+server.URL+`","password":"secret"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTWATCH_OPENCODE_SERVICE_FILE", statePath)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	usage := fetchOpenCodeUsage(ctx)
	if usage.Provider != "OpenCode" || usage.Error != "" || len(usage.Windows) != 3 {
		t.Fatalf("usage = %#v", usage)
	}
	if usage.Windows[0].Label != "Rolling limit" || usage.Windows[0].UsedPercent != 8 {
		t.Fatalf("windows = %#v", usage.Windows)
	}
}

func TestOpenCodeWatcherStreamsLifecycleEvents(t *testing.T) {
	sessionID := "ses_test"
	events := []string{
		`{"type":"session.created","data":{"sessionID":"ses_test","slug":"test"}}`,
		`{"type":"session.execution.started","data":{"sessionID":"ses_test"}}`,
		`{"type":"session.tool.input.started","data":{"sessionID":"ses_test","id":"call_1","name":"write"}}`,
		`{"type":"session.tool.called","data":{"sessionID":"ses_test","id":"call_1","input":{"path":"secret.txt"}}}`,
		`{"type":"permission.asked","data":{"sessionID":"ses_test","action":"write","resources":["secret.txt"]}}`,
		`{"type":"form.created","data":{"form":{"id":"form_1","sessionID":"ses_test","title":"Choose"}}}`,
		`{"type":"form.replied","data":{"id":"form_1","sessionID":"ses_test","answer":{"x":"y"}}}`,
		`{"type":"session.tool.success","data":{"sessionID":"ses_test","id":"call_1","content":[{"type":"text","text":"secret output"}]}}`,
		`{"type":"session.text.delta","data":{"sessionID":"ses_test","delta":"secret answer"}}`,
		`{"type":"session.execution.succeeded","data":{"sessionID":"ses_test"}}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "opencode" || password != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/info":
			fmt.Fprint(w, `{}`)
		case "/api/session/active":
			fmt.Fprint(w, `{"data":{}}`)
		case "/api/permission/request":
			fmt.Fprint(w, `{"data":[]}`)
		case "/api/event":
			flusher, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "streaming unsupported", 500)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			for _, event := range events {
				fmt.Fprintf(w, "data: %s\n\n", event)
			}
			flusher.Flush()
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	d := NewDaemon()
	watcher := newOpenCodeWatcher(d, openCodeService{URL: server.URL, Password: "secret"})
	done := make(chan struct{})
	go func() {
		watcher.run()
		close(done)
	}()
	defer func() {
		watcher.cancel()
		<-done
	}()

	deadline := time.Now().Add(4 * time.Second)
	for {
		d.mu.Lock()
		session, exists := d.sessions["opencode:"+sessionID]
		d.mu.Unlock()
		if exists && session.State == ipc.StateIdle && session.Summary == "Turn complete" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session = %#v (exists %v)", session, exists)
		}
		time.Sleep(20 * time.Millisecond)
	}

	d.mu.Lock()
	history := append([]ipc.AgentEvent(nil), d.history...)
	d.mu.Unlock()
	var states []ipc.AgentState
	for _, event := range history {
		if event.SessionID == "opencode:"+sessionID {
			states = append(states, event.State)
			if event.State == ipc.StateExecutingTool && event.Tool != "write" {
				t.Fatalf("tool = %q, want write", event.Tool)
			}
			if strings.Contains(fmt.Sprint(event), "secret") {
				t.Fatalf("event forwarded content: %#v", event)
			}
		}
	}
	want := []ipc.AgentState{ipc.StateIdle, ipc.StateRunning, ipc.StateExecutingTool, ipc.StatePermissionRequired, ipc.StateInputRequired, ipc.StateRunning, ipc.StateRunning, ipc.StateIdle}
	if fmt.Sprint(states) != fmt.Sprint(want) {
		t.Fatalf("states = %v, want %v", states, want)
	}

	watcher.cancel()
	<-done
	d.mu.Lock()
	final := d.sessions["opencode:"+sessionID]
	d.mu.Unlock()
	if final.State != ipc.StateIdle {
		t.Fatalf("finished session was changed on shutdown: %#v", final)
	}
}

func TestOpenCodeWatcherOrphansActiveSessionOnStop(t *testing.T) {
	d := NewDaemon()
	watcher := newOpenCodeWatcher(d, openCodeService{URL: "http://127.0.0.1:1", Password: "secret"})
	tracked := make(map[string]bool)
	dat, _ := json.Marshal(openCodeEventData{SessionID: "ses_live"})
	watcher.consume([]byte(`data: {"type":"session.execution.started","data":`+string(dat)+`}`), tracked, make(map[string]string))
	if d.sessions["opencode:ses_live"].State != ipc.StateRunning {
		t.Fatalf("session = %#v", d.sessions["opencode:ses_live"])
	}
	watcher.orphanTracked(tracked)
	got := d.sessions["opencode:ses_live"]
	if got.State != ipc.StateOrphaned || got.Summary != "OpenCode stopped" {
		t.Fatalf("orphaned session = %#v", got)
	}
}
