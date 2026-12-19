package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type UsageWindow struct {
	Label         string  `json:"label"`
	UsedPercent   float64 `json:"usedPercent"`
	ResetsAt      int64   `json:"resetsAt,omitempty"`
	ResetText     string  `json:"resetText,omitempty"`
	WindowMinutes int     `json:"windowMinutes,omitempty"`
}

type ProviderUsage struct {
	Provider  string        `json:"provider"`
	Windows   []UsageWindow `json:"windows,omitempty"`
	Message   string        `json:"message,omitempty"`
	Error     string        `json:"error,omitempty"`
	Stale     bool          `json:"stale,omitempty"`
	UpdatedAt time.Time     `json:"updatedAt"`
}

type UsageSnapshot struct {
	Providers []ProviderUsage `json:"providers"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

var (
	claudeUsageRow   = regexp.MustCompile(`^(.+?):\s*([0-9]+(?:\.[0-9]+)?)%\s+used(?:\s*·\s*(.*))?$`)
	claudeResetField = regexp.MustCompile(`(?i)^resets\s+(.+)$`)
)

func (d *Daemon) handleUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	refresh := r.Header.Get("X-AgentWatch-Refresh")
	cache := d.cachedUsage()
	if refresh == "" || (refresh != "force" && usageCacheFresh(cache)) {
		writeUsage(w, cache)
		return
	}
	if !d.usageRefresh.TryLock() {
		writeUsage(w, cache)
		return
	}
	defer d.usageRefresh.Unlock()
	cache = d.cachedUsage()
	if refresh != "force" && usageCacheFresh(cache) {
		writeUsage(w, cache)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	type result struct {
		index int
		usage ProviderUsage
	}
	results := make(chan result, 3)
	go func() { results <- result{0, fetchClaudeUsage(ctx)} }()
	go func() { results <- result{1, fetchCodexUsage(ctx)} }()
	go func() { results <- result{2, fetchOpenCodeUsage(ctx)} }()
	providers := make([]ProviderUsage, 3)
	for range providers {
		result := <-results
		providers[result.index] = result.usage
	}
	providers = mergeUsageProviders(providers, cache.Providers)
	snapshot := UsageSnapshot{Providers: providers, UpdatedAt: time.Now()}
	d.usageMu.Lock()
	d.usageCache = snapshot
	d.usageMu.Unlock()
	writeUsage(w, snapshot)
}

func (d *Daemon) cachedUsage() UsageSnapshot {
	d.usageMu.RLock()
	defer d.usageMu.RUnlock()
	snapshot := d.usageCache
	if snapshot.Providers == nil {
		snapshot.Providers = []ProviderUsage{}
	}
	return snapshot
}

func writeUsage(w http.ResponseWriter, snapshot UsageSnapshot) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(snapshot)
}

func mergeUsageProviders(current, previous []ProviderUsage) []ProviderUsage {
	for index, provider := range current {
		if provider.Error == "" {
			continue
		}
		for _, cached := range previous {
			if cached.Provider == provider.Provider && len(cached.Windows) > 0 {
				cached.Error = provider.Error
				cached.Stale = true
				current[index] = cached
				break
			}
		}
	}
	return current
}

func fetchClaudeUsage(ctx context.Context) ProviderUsage {
	usage := ProviderUsage{Provider: "Claude", UpdatedAt: time.Now()}
	path, err := findCLI("claude")
	if err != nil {
		usage.Error = err.Error()
		return usage
	}
	providerCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(providerCtx, path, "--safe-mode", "-p", "/usage", "--output-format", "json", "--no-session-persistence")
	cmd.Env = append(os.Environ(), "AGENTWATCH_WRAPPED=1")
	cmd.Dir = usageWorkingDirectory()
	output, err := cmd.Output()
	if err != nil {
		usage.Error = commandError(providerCtx, "Claude usage", err)
		return usage
	}
	var response struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(output, &response); err != nil || response.Result == "" {
		usage.Error = "Claude returned an invalid usage response"
		return usage
	}
	usage.Windows, usage.Message = parseClaudeUsage(response.Result)
	if len(usage.Windows) == 0 {
		usage.Error = "Claude usage rows were not available"
	}
	return usage
}

func parseClaudeUsage(result string) ([]UsageWindow, string) {
	var windows []UsageWindow
	var messages []string
	for _, line := range strings.Split(result, "\n") {
		line = strings.TrimSpace(line)
		matches := claudeUsageRow.FindStringSubmatch(line)
		if len(matches) == 4 {
			percent, err := strconv.ParseFloat(matches[2], 64)
			if err == nil {
				windows = append(windows, UsageWindow{Label: matches[1], UsedPercent: percent, ResetText: claudeResetText(matches[3])})
				continue
			}
		}
		if strings.HasPrefix(line, "+") && strings.Contains(strings.ToLower(line), "limit") {
			messages = append(messages, line)
		}
	}
	return windows, strings.Join(messages, "\n")
}

// claudeResetText pulls the reset time out of the fields after the percentage.
// Claude can put extra fields before it (for example "day 6 of 7"), so look
// for the "resets …" field instead of expecting it first.
func claudeResetText(fields string) string {
	for _, field := range strings.Split(fields, "·") {
		if match := claudeResetField.FindStringSubmatch(strings.TrimSpace(field)); len(match) == 2 {
			return strings.TrimSpace(match[1])
		}
	}
	return ""
}

type codexRateLimitWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins int     `json:"windowDurationMins"`
	ResetsAt           int64   `json:"resetsAt"`
}

type codexRateLimits struct {
	Primary   *codexRateLimitWindow `json:"primary"`
	Secondary *codexRateLimitWindow `json:"secondary"`
}

func fetchCodexUsage(ctx context.Context) ProviderUsage {
	usage := ProviderUsage{Provider: "Codex", UpdatedAt: time.Now()}
	path, err := findCLI("codex")
	if err != nil {
		usage.Error = err.Error()
		return usage
	}
	providerCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(providerCtx, path, "app-server")
	cmd.Dir = usageWorkingDirectory()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		usage.Error = err.Error()
		return usage
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		usage.Error = err.Error()
		return usage
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		usage.Error = err.Error()
		return usage
	}
	defer func() {
		stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()
	encoder := json.NewEncoder(stdin)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	if err := encoder.Encode(map[string]any{
		"method": "initialize",
		"id":     0,
		"params": map[string]any{"clientInfo": map[string]string{"name": "agentwatch", "title": "AgentWatch", "version": "1.0.0"}},
	}); err != nil {
		usage.Error = err.Error()
		return usage
	}
	if _, err := waitForRPCResult(scanner, "0"); err != nil {
		usage.Error = codexRPCError(providerCtx, err)
		return usage
	}
	if err := encoder.Encode(map[string]any{"method": "initialized", "params": map[string]any{}}); err != nil {
		usage.Error = err.Error()
		return usage
	}
	if err := encoder.Encode(map[string]any{"method": "account/rateLimits/read", "id": 1}); err != nil {
		usage.Error = err.Error()
		return usage
	}
	result, err := waitForRPCResult(scanner, "1")
	if err != nil {
		usage.Error = codexRPCError(providerCtx, err)
		return usage
	}
	usage.Windows, err = parseCodexUsage(result)
	if err != nil {
		usage.Error = "Codex returned an invalid rate-limit response"
		return usage
	}
	if len(usage.Windows) == 0 {
		usage.Error = "Codex rate limits were not available"
	}
	return usage
}

func parseCodexUsage(result json.RawMessage) ([]UsageWindow, error) {
	var response struct {
		RateLimits codexRateLimits `json:"rateLimits"`
	}
	if err := json.Unmarshal(result, &response); err != nil {
		return nil, err
	}
	var windows []UsageWindow
	for _, window := range []*codexRateLimitWindow{response.RateLimits.Primary, response.RateLimits.Secondary} {
		if window == nil {
			continue
		}
		windows = append(windows, UsageWindow{
			Label:         codexWindowLabel(window.WindowDurationMins),
			UsedPercent:   window.UsedPercent,
			ResetsAt:      window.ResetsAt,
			WindowMinutes: window.WindowDurationMins,
		})
	}
	return windows, nil
}

func waitForRPCResult(scanner *bufio.Scanner, id string) (json.RawMessage, error) {
	for scanner.Scan() {
		var message struct {
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &message) != nil || strings.TrimSpace(string(message.ID)) != id {
			continue
		}
		if len(message.Error) > 0 && string(message.Error) != "null" {
			return nil, fmt.Errorf("rpc error: %s", message.Error)
		}
		return message.Result, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("app-server closed before responding")
}

func codexWindowLabel(minutes int) string {
	switch minutes {
	case 300:
		return "5-hour limit"
	case 10080:
		return "Current week"
	case 0:
		return "Usage limit"
	default:
		if minutes%1440 == 0 {
			return fmt.Sprintf("%d-day limit", minutes/1440)
		}
		if minutes%60 == 0 {
			return fmt.Sprintf("%d-hour limit", minutes/60)
		}
		return fmt.Sprintf("%d-minute limit", minutes)
	}
}

func findCLI(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	home, _ := os.UserHomeDir()
	for _, path := range []string{
		filepath.Join(home, ".local", "bin", name),
		filepath.Join(home, "bin", name),
		filepath.Join("/opt/homebrew/bin", name),
		filepath.Join("/usr/local/bin", name),
	} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s CLI was not found", name)
}

func usageWorkingDirectory() string {
	root, err := os.UserCacheDir()
	if err != nil {
		root = os.TempDir()
	}
	path := filepath.Join(root, "AgentWatch", "usage")
	if err := os.MkdirAll(path, 0700); err != nil {
		return os.TempDir()
	}
	return path
}

func commandError(ctx context.Context, label string, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return label + " timed out"
	}
	return label + " failed"
}

func usageCacheFresh(snapshot UsageSnapshot) bool {
	if snapshot.UpdatedAt.IsZero() || time.Since(snapshot.UpdatedAt) >= 15*time.Minute || len(snapshot.Providers) == 0 {
		return false
	}
	for _, provider := range snapshot.Providers {
		if provider.Error != "" && !strings.Contains(provider.Error, "was not found") {
			return false
		}
	}
	return true
}

func codexRPCError(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "Codex usage timed out"
	}
	return "Codex usage failed"
}
