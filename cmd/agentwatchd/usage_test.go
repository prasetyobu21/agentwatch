package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseClaudeUsage(t *testing.T) {
	text := `You are currently using your subscription to power your Claude Code usage

Current session: 16% used · resets Aug 6 at 4:40pm (Asia/Jakarta)
Current week (all models): 90% used · day 6 of 7 · resets Aug 10 at 9am (Asia/Jakarta)
Current week (Fable): 57% used · resets Aug 10 at 9am (Asia/Jakarta)
+50% weekly limits promo through Aug 19`
	windows, message := parseClaudeUsage(text)
	if len(windows) != 3 {
		t.Fatalf("windows = %#v", windows)
	}
	if windows[0].Label != "Current session" || windows[0].UsedPercent != 16 || windows[0].ResetText != "Aug 6 at 4:40pm (Asia/Jakarta)" {
		t.Fatalf("session window = %#v", windows[0])
	}
	if windows[1].Label != "Current week (all models)" || windows[1].UsedPercent != 90 || windows[1].ResetText != "Aug 10 at 9am (Asia/Jakarta)" {
		t.Fatalf("all-models window = %#v", windows[1])
	}
	if windows[2].Label != "Current week (Fable)" || windows[2].UsedPercent != 57 {
		t.Fatalf("model window = %#v", windows[2])
	}
	if message != "+50% weekly limits promo through Aug 19" {
		t.Fatalf("message = %q", message)
	}
}

func TestParseCodexUsage(t *testing.T) {
	result := json.RawMessage(`{
  "rateLimits": {
    "primary": {"usedPercent": 24, "windowDurationMins": 300, "resetsAt": 1786000000},
    "secondary": {"usedPercent": 42, "windowDurationMins": 10080, "resetsAt": 1786500000}
  }
}`)
	windows, err := parseCodexUsage(result)
	if err != nil || len(windows) != 2 {
		t.Fatalf("parseCodexUsage() = (%#v, %v)", windows, err)
	}
	if windows[0].Label != "5-hour limit" || windows[0].UsedPercent != 24 || windows[0].ResetsAt != 1786000000 {
		t.Fatalf("primary window = %#v", windows[0])
	}
	if windows[1].Label != "Current week" || windows[1].WindowMinutes != 10080 {
		t.Fatalf("secondary window = %#v", windows[1])
	}
}

func TestInstalledUsageProviders(t *testing.T) {
	if os.Getenv("AGENTWATCH_INTEGRATION") == "" {
		t.Skip("set AGENTWATCH_INTEGRATION=1 to query installed CLIs")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, usage := range []ProviderUsage{fetchClaudeUsage(ctx), fetchCodexUsage(ctx), fetchOpenCodeUsage(ctx)} {
		if usage.Error != "" || len(usage.Windows) == 0 {
			t.Fatalf("%s usage = %#v", usage.Provider, usage)
		}
	}
}

func TestUsageWorkingDirectory(t *testing.T) {
	path := usageWorkingDirectory()
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		t.Fatalf("usage working directory = %q: %v", path, err)
	}
	if filepath.Base(path) != "usage" {
		t.Fatalf("usage working directory = %q", path)
	}
}

func TestUsageHandlerReturnsFreshCache(t *testing.T) {
	d := NewDaemon()
	d.usageCache = UsageSnapshot{
		Providers: []ProviderUsage{{Provider: "Claude", Windows: []UsageWindow{{Label: "Current session", UsedPercent: 25}}}},
		UpdatedAt: time.Now(),
	}
	request := httptest.NewRequest("GET", "/v1/usage", nil)
	response := httptest.NewRecorder()
	d.handleUsage(response, request)
	var snapshot UsageSnapshot
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || len(snapshot.Providers) != 1 || snapshot.Providers[0].Windows[0].UsedPercent != 25 {
		t.Fatalf("response = %d %#v", response.Code, snapshot)
	}
}

func TestUsageCacheFreshRejectsTransientErrors(t *testing.T) {
	snapshot := UsageSnapshot{
		Providers: []ProviderUsage{{Provider: "Claude", Error: "Claude usage timed out"}},
		UpdatedAt: time.Now(),
	}
	if usageCacheFresh(snapshot) {
		t.Fatal("transient provider errors must remain retryable")
	}
	snapshot.Providers[0].Error = "Claude CLI was not found"
	if !usageCacheFresh(snapshot) {
		t.Fatal("missing CLIs should be cached")
	}
}

func TestMergeUsageProvidersMarksCachedDataStale(t *testing.T) {
	current := []ProviderUsage{{Provider: "Claude", Error: "Claude usage timed out"}}
	previous := []ProviderUsage{{Provider: "Claude", Windows: []UsageWindow{{Label: "Current week", UsedPercent: 40}}}}
	merged := mergeUsageProviders(current, previous)
	if len(merged[0].Windows) != 1 || !merged[0].Stale || merged[0].Error == "" {
		t.Fatalf("merged provider = %#v", merged[0])
	}
}

func TestUsageHandlerDoesNotRefreshWithoutHeader(t *testing.T) {
	d := NewDaemon()
	request := httptest.NewRequest("GET", "/v1/usage?refresh=1", nil)
	response := httptest.NewRecorder()
	d.handleUsage(response, request)
	var snapshot UsageSnapshot
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Providers == nil || len(snapshot.Providers) != 0 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}
