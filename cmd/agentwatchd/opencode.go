package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentwatch/agentwatch/internal/ipc"
)

// OpenCode v2 runs a local server for every session (the managed background
// service or a standalone `opencode serve`). The daemon reads its SSE event
// stream and usage-limits endpoint locally; no plugin or forwarded content is
// needed.

type openCodeService struct {
	URL      string
	Password string
}

type openCodeCandidate struct {
	URL       string
	Passwords []string
}

var openCodeShortClient = &http.Client{Timeout: 5 * time.Second}

func openCodeStatePath() string {
	if path := os.Getenv("AGENTWATCH_OPENCODE_SERVICE_FILE"); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state", "opencode", "service.json")
}

func readOpenCodeStateService() (openCodeService, error) {
	path := openCodeStatePath()
	if path == "" {
		return openCodeService{}, errors.New("home directory was not found")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return openCodeService{}, err
	}
	var raw struct {
		URL      string `json:"url"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return openCodeService{}, err
	}
	if strings.TrimSpace(raw.URL) == "" || raw.Password == "" {
		return openCodeService{}, errors.New("OpenCode service address was not found")
	}
	return openCodeService{URL: strings.TrimRight(raw.URL, "/"), Password: raw.Password}, nil
}

func openCodeGetJSON(ctx context.Context, svc openCodeService, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, svc.URL+path, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("opencode", svc.Password)
	resp, err := openCodeShortClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("OpenCode %s returned status %d", path, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

func openCodeServiceReachable(ctx context.Context, svc openCodeService) bool {
	checkCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	_, err := openCodeGetJSON(checkCtx, svc, "/api/info")
	return err == nil
}

// Usage limits

type openCodeMeter struct {
	Percent  float64 `json:"percent"`
	Limited  bool    `json:"limited"`
	ResetsAt float64 `json:"resetsAt"`
}

type openCodeBudget struct {
	ID       string  `json:"id"`
	Limit    float64 `json:"limit"`
	Spent    float64 `json:"spent"`
	ResetsAt float64 `json:"resetsAt"`
}

type openCodeLimitsResponse struct {
	Data *struct {
		Workspace struct {
			Name string `json:"name"`
		} `json:"workspace"`
		Go *struct {
			Rolling *openCodeMeter `json:"rolling"`
			Weekly  *openCodeMeter `json:"weekly"`
			Monthly *openCodeMeter `json:"monthly"`
		} `json:"go"`
		Budgets []openCodeBudget `json:"budgets"`
	} `json:"data"`
}

func fetchOpenCodeUsage(ctx context.Context) ProviderUsage {
	usage := ProviderUsage{Provider: "OpenCode", UpdatedAt: time.Now()}
	providerCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := openCodeLimitsJSON(providerCtx)
	if err != nil {
		usage.Error = err.Error()
		return usage
	}
	windows, message, err := parseOpenCodeUsage(body)
	if err != nil {
		usage.Error = err.Error()
		return usage
	}
	usage.Windows, usage.Message = windows, message
	return usage
}

func openCodeLimitsJSON(ctx context.Context) ([]byte, error) {
	if svc, err := readOpenCodeStateService(); err == nil {
		if body, err := openCodeGetJSON(ctx, svc, "/api/experimental/usage/limits"); err == nil {
			return body, nil
		}
	}
	path, err := findCLI("opencode")
	if err != nil {
		return nil, errors.New("OpenCode CLI was not found")
	}
	commandCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(commandCtx, path, "api", "GET", "/api/experimental/usage/limits")
	cmd.Dir = usageWorkingDirectory()
	output, err := cmd.Output()
	if err != nil {
		return nil, errors.New(commandError(commandCtx, "OpenCode usage", err))
	}
	return output, nil
}

func parseOpenCodeUsage(body []byte) ([]UsageWindow, string, error) {
	var response openCodeLimitsResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, "", errors.New("OpenCode returned an invalid usage response")
	}
	if response.Data == nil {
		return nil, "", errors.New("OpenCode is not signed in")
	}
	var windows []UsageWindow
	limited := false
	addMeter := func(label string, meter *openCodeMeter) {
		if meter == nil {
			return
		}
		window := UsageWindow{Label: label, UsedPercent: meter.Percent}
		if meter.ResetsAt > 0 {
			window.ResetsAt = int64(meter.ResetsAt) / 1000
		}
		if meter.Limited {
			limited = true
		}
		windows = append(windows, window)
	}
	if response.Data.Go != nil {
		addMeter("Rolling limit", response.Data.Go.Rolling)
		addMeter("Current week", response.Data.Go.Weekly)
		addMeter("Current month", response.Data.Go.Monthly)
	}
	for index, budget := range response.Data.Budgets {
		if budget.Limit <= 0 {
			continue
		}
		label := "Console budget"
		if len(response.Data.Budgets) > 1 {
			label = fmt.Sprintf("Console budget %d", index+1)
		}
		window := UsageWindow{Label: label, UsedPercent: budget.Spent / budget.Limit * 100}
		if budget.ResetsAt > 0 {
			window.ResetsAt = int64(budget.ResetsAt) / 1000
		}
		windows = append(windows, window)
	}
	if len(windows) == 0 {
		return nil, "", errors.New("OpenCode usage limits were not available")
	}
	message := ""
	if limited {
		message = "Usage limit reached"
	}
	return windows, message, nil
}

// Service discovery

var (
	openCodePortFlag         = regexp.MustCompile(`--port(?:=|\s+)(\d+)`)
	openCodeEnvPassword      = regexp.MustCompile(`(?:^|\s)OPENCODE_PASSWORD=(\S+)`)
	openCodeEnvServerPass    = regexp.MustCompile(`(?:^|\s)OPENCODE_SERVER_PASSWORD=(\S+)`)
	openCodeListeningAddress = regexp.MustCompile(`^n.+:(\d+)$`)
)

type openCodeServeProcess struct {
	PID  int
	Port int
}

func parseOpenCodeServeProcesses(output string) []openCodeServeProcess {
	var processes []openCodeServeProcess
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		separator := strings.IndexAny(line, " \t")
		if separator < 0 {
			continue
		}
		pid, err := strconv.Atoi(line[:separator])
		if err != nil || pid <= 0 {
			continue
		}
		rest := strings.TrimSpace(line[separator:])
		fields := strings.Fields(rest)
		if len(fields) < 2 || filepath.Base(fields[0]) != "opencode" || fields[1] != "serve" {
			continue
		}
		if strings.Contains(" "+rest+" ", " --service ") {
			// The managed service is discovered from its registration file.
			continue
		}
		process := openCodeServeProcess{PID: pid}
		if match := openCodePortFlag.FindStringSubmatch(rest); len(match) == 2 {
			process.Port, _ = strconv.Atoi(match[1])
		}
		processes = append(processes, process)
	}
	return processes
}

func parseOpenCodeProcessPasswords(output string) []string {
	var passwords []string
	for _, pattern := range []*regexp.Regexp{openCodeEnvPassword, openCodeEnvServerPass} {
		if match := pattern.FindStringSubmatch(output); len(match) == 2 {
			password := strings.TrimSpace(match[1])
			if password != "" && !containsString(password, passwords) {
				passwords = append(passwords, password)
			}
		}
	}
	return passwords
}

func parseOpenCodeListeningPort(output string) int {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if match := openCodeListeningAddress.FindStringSubmatch(line); len(match) == 2 {
			if port, err := strconv.Atoi(match[1]); err == nil && port > 0 {
				return port
			}
		}
	}
	return 0
}

func containsString(needle string, values []string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func discoverOpenCodeCandidates(ctx context.Context) ([]openCodeCandidate, error) {
	var candidates []openCodeCandidate
	if svc, err := readOpenCodeStateService(); err == nil {
		candidates = append(candidates, openCodeCandidate{URL: svc.URL, Passwords: []string{svc.Password}})
	}
	output, err := exec.CommandContext(ctx, "ps", "-ww", "-axo", "pid=,command=").Output()
	if err != nil {
		return candidates, err
	}
	for _, process := range parseOpenCodeServeProcesses(string(output)) {
		port := process.Port
		if port == 0 {
			listenOutput, err := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-p", strconv.Itoa(process.PID), "-iTCP", "-sTCP:LISTEN", "-Fn").Output()
			if err != nil {
				continue
			}
			port = parseOpenCodeListeningPort(string(listenOutput))
		}
		if port == 0 {
			continue
		}
		envOutput, err := exec.CommandContext(ctx, "ps", "eww", "-ww", "-p", strconv.Itoa(process.PID), "-o", "command=").Output()
		if err != nil {
			continue
		}
		passwords := parseOpenCodeProcessPasswords(string(envOutput))
		if len(passwords) == 0 {
			continue
		}
		candidates = append(candidates, openCodeCandidate{
			URL:       fmt.Sprintf("http://127.0.0.1:%d", port),
			Passwords: passwords,
		})
	}
	return candidates, nil
}

// Event stream monitor

type openCodeMonitor struct {
	daemon   *Daemon
	mu       sync.Mutex
	watchers map[string]*openCodeWatcher
}

func newOpenCodeMonitor(d *Daemon) *openCodeMonitor {
	return &openCodeMonitor{daemon: d, watchers: make(map[string]*openCodeWatcher)}
}

func (m *openCodeMonitor) run(ctx context.Context) {
	m.reconcile(ctx)
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			watchers := m.watchers
			m.watchers = make(map[string]*openCodeWatcher)
			m.mu.Unlock()
			for _, watcher := range watchers {
				watcher.cancel()
			}
			for _, watcher := range watchers {
				watcher.wait()
			}
			return
		case <-ticker.C:
			m.reconcile(ctx)
		}
	}
}

func (m *openCodeMonitor) reconcile(ctx context.Context) {
	candidates, err := discoverOpenCodeCandidates(ctx)
	if err != nil && len(candidates) == 0 {
		return
	}
	byURL := make(map[string][]string)
	var order []string
	for _, candidate := range candidates {
		if _, exists := byURL[candidate.URL]; !exists {
			order = append(order, candidate.URL)
		}
		for _, password := range candidate.Passwords {
			if password != "" && !containsString(password, byURL[candidate.URL]) {
				byURL[candidate.URL] = append(byURL[candidate.URL], password)
			}
		}
	}

	m.mu.Lock()
	var stale []*openCodeWatcher
	for url, watcher := range m.watchers {
		passwords, ok := byURL[url]
		if ok && containsString(watcher.service.Password, passwords) {
			continue
		}
		stale = append(stale, watcher)
		delete(m.watchers, url)
	}
	m.mu.Unlock()
	for _, watcher := range stale {
		watcher.cancel()
		watcher.wait()
	}

	for _, url := range order {
		m.mu.Lock()
		existing := m.watchers[url]
		m.mu.Unlock()
		if existing != nil {
			continue
		}
		for _, password := range byURL[url] {
			svc := openCodeService{URL: url, Password: password}
			if !openCodeServiceReachable(ctx, svc) {
				continue
			}
			watcher := newOpenCodeWatcher(m.daemon, svc)
			m.mu.Lock()
			if m.watchers[url] != nil {
				m.mu.Unlock()
				watcher.cancel()
				break
			}
			m.watchers[url] = watcher
			m.mu.Unlock()
			go watcher.run()
			break
		}
	}
}

type openCodeWatcher struct {
	daemon  *Daemon
	service openCodeService
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
}

func newOpenCodeWatcher(d *Daemon, svc openCodeService) *openCodeWatcher {
	ctx, cancel := context.WithCancel(context.Background())
	return &openCodeWatcher{
		daemon:  d,
		service: svc,
		ctx:     ctx,
		cancel:  cancel,
		done:    make(chan struct{}),
	}
}

func (w *openCodeWatcher) wait() {
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
	}
}

func (w *openCodeWatcher) run() {
	defer close(w.done)
	defer w.cancel()
	tracked := make(map[string]bool)
	tools := make(map[string]string)
	backoff := 500 * time.Millisecond
	for w.ctx.Err() == nil {
		connected, err := w.stream(tracked, tools)
		if w.ctx.Err() != nil {
			break
		}
		if connected {
			backoff = 500 * time.Millisecond
		} else {
			backoff *= 2
			if backoff > 5*time.Second {
				backoff = 5 * time.Second
			}
		}
		_ = err
		select {
		case <-w.ctx.Done():
		case <-time.After(backoff):
		}
	}
	w.orphanTracked(tracked)
}

func (w *openCodeWatcher) stream(tracked map[string]bool, tools map[string]string) (bool, error) {
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
			ResponseHeaderTimeout: 4 * time.Second,
			DisableKeepAlives:     true,
		},
	}
	req, err := http.NewRequestWithContext(w.ctx, http.MethodGet, w.service.URL+"/api/event", nil)
	if err != nil {
		return false, err
	}
	req.SetBasicAuth("opencode", w.service.Password)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return false, fmt.Errorf("OpenCode event stream returned status %d", resp.StatusCode)
	}
	for key := range tools {
		delete(tools, key)
	}
	w.seed(tracked, tools)
	reader := bufio.NewReaderSize(resp.Body, 64*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			w.consume(line, tracked, tools)
		}
		if readErr != nil {
			if w.ctx.Err() != nil {
				return true, w.ctx.Err()
			}
			return true, readErr
		}
	}
}

func (w *openCodeWatcher) seed(tracked map[string]bool, tools map[string]string) {
	ctx, cancel := context.WithTimeout(w.ctx, 4*time.Second)
	defer cancel()
	active, activeErr := fetchOpenCodeActiveSessions(ctx, w.service)
	pending, pendingErr := fetchOpenCodePendingPermissions(ctx, w.service)
	waiting := make(map[string]bool)
	for _, permission := range pending {
		if permission.SessionID != "" {
			waiting[permission.SessionID] = true
		}
	}
	// If a stream reconnect missed the end of a turn, do not leave the row
	// stuck in a working state. Waiting states are kept because a pending form
	// is not listed by the active-session endpoint.
	if activeErr == nil || pendingErr == nil {
		for sessionID := range tracked {
			if _, ok := active[sessionID]; ok || waiting[sessionID] {
				continue
			}
			id := "opencode:" + sessionID
			w.daemon.mu.Lock()
			state := w.daemon.sessions[id].State
			w.daemon.mu.Unlock()
			if state == ipc.StateRunning || state == ipc.StateExecutingTool || state == ipc.StateStarting || state == ipc.StatePermissionResolving {
				w.publish(ipc.AgentEvent{
					Version:    1,
					SessionID:  id,
					Agent:      "opencode",
					State:      ipc.StateOrphaned,
					Confidence: 1,
					Summary:    "OpenCode state unavailable",
					Source:     "opencode-events",
					Metadata:   map[string]string{"opencodeEvent": "session.reconcile"},
				}, tracked)
			}
		}
	}
	for sessionID := range active {
		w.publish(ipc.AgentEvent{
			Version:    1,
			SessionID:  "opencode:" + sessionID,
			Agent:      "opencode",
			State:      ipc.StateRunning,
			Confidence: 1,
			Summary:    "Running",
			Source:     "opencode-events",
			Metadata:   map[string]string{"opencodeEvent": "session.active"},
		}, tracked)
	}
	for _, permission := range pending {
		if permission.SessionID == "" {
			continue
		}
		w.publish(ipc.AgentEvent{
			Version:    1,
			SessionID:  "opencode:" + permission.SessionID,
			Agent:      "opencode",
			State:      ipc.StatePermissionRequired,
			Confidence: 1,
			Summary:    "Permission required",
			Tool:       permission.Action,
			Source:     "opencode-events",
			Metadata:   map[string]string{"opencodeEvent": "permission.asked"},
		}, tracked)
	}
}

func (w *openCodeWatcher) consume(line []byte, tracked map[string]bool, tools map[string]string) {
	line = bytes.TrimSpace(line)
	if !bytes.HasPrefix(line, []byte("data:")) {
		return
	}
	payload := bytes.TrimSpace(line[len("data:"):])
	if len(payload) == 0 || payload[0] != '{' {
		return
	}
	var envelope struct {
		Type string            `json:"type"`
		Data openCodeEventData `json:"data"`
	}
	if json.Unmarshal(payload, &envelope) != nil || !openCodeTrackedEvents[envelope.Type] {
		return
	}
	event, ok := openCodeAgentEvent(envelope.Type, envelope.Data, tools)
	if !ok {
		return
	}
	w.publish(event, tracked)
}

func (w *openCodeWatcher) publish(event ipc.AgentEvent, tracked map[string]bool) {
	sessionID := strings.TrimPrefix(event.SessionID, "opencode:")
	switch event.State {
	case ipc.StateIdle, ipc.StateCompleted, ipc.StateFailed, ipc.StateOrphaned:
		delete(tracked, sessionID)
	default:
		if sessionID != "" {
			tracked[sessionID] = true
		}
	}
	w.daemon.publish(event)
}

func (w *openCodeWatcher) orphanTracked(tracked map[string]bool) {
	for sessionID := range tracked {
		id := "opencode:" + sessionID
		w.daemon.mu.Lock()
		state := w.daemon.sessions[id].State
		w.daemon.mu.Unlock()
		if !isActiveState(state) {
			continue
		}
		w.daemon.publish(ipc.AgentEvent{
			Version:    1,
			SessionID:  id,
			Agent:      "opencode",
			State:      ipc.StateOrphaned,
			Confidence: 1,
			Summary:    "OpenCode stopped",
			Source:     "opencode-events",
		})
	}
}

type openCodePermission struct {
	SessionID string `json:"sessionID"`
	Action    string `json:"action"`
}

func fetchOpenCodeActiveSessions(ctx context.Context, svc openCodeService) (map[string]struct{}, error) {
	body, err := openCodeGetJSON(ctx, svc, "/api/session/active")
	if err != nil {
		return nil, err
	}
	var response struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	active := make(map[string]struct{}, len(response.Data))
	for sessionID := range response.Data {
		active[sessionID] = struct{}{}
	}
	return active, nil
}

func fetchOpenCodePendingPermissions(ctx context.Context, svc openCodeService) ([]openCodePermission, error) {
	body, err := openCodeGetJSON(ctx, svc, "/api/permission/request")
	if err != nil {
		return nil, err
	}
	var response struct {
		Data []openCodePermission `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	return response.Data, nil
}

type openCodeForm struct {
	SessionID string `json:"sessionID"`
}

type openCodeEventData struct {
	SessionID string `json:"sessionID"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Action    string `json:"action"`
	Status    *struct {
		Type string `json:"type"`
	} `json:"status"`
	Form openCodeForm `json:"form"`
}

var openCodeTrackedEvents = map[string]bool{
	"session.created":               true,
	"session.deleted":               true,
	"session.execution.started":     true,
	"session.execution.succeeded":   true,
	"session.execution.failed":      true,
	"session.execution.interrupted": true,
	"session.status":                true,
	"session.idle":                  true,
	"session.step.started":          true,
	"session.retry.scheduled":       true,
	"session.compaction.started":    true,
	"session.tool.input.started":    true,
	"session.tool.called":           true,
	"session.tool.success":          true,
	"session.tool.failed":           true,
	"permission.asked":              true,
	"permission.replied":            true,
	"form.created":                  true,
	"form.replied":                  true,
	"form.cancelled":                true,
}

// openCodeAgentEvent maps an OpenCode server event to normalized AgentWatch
// lifecycle state. It reads only IDs, state markers, and tool names; prompts,
// arguments, and outputs are never forwarded.
func openCodeAgentEvent(eventType string, data openCodeEventData, tools map[string]string) (ipc.AgentEvent, bool) {
	sessionID := data.SessionID
	if eventType == "form.created" && sessionID == "" {
		sessionID = data.Form.SessionID
	}
	if sessionID == "" {
		return ipc.AgentEvent{}, false
	}
	event := ipc.AgentEvent{
		Version:    1,
		SessionID:  "opencode:" + sessionID,
		Agent:      "opencode",
		Confidence: 1,
		Source:     "opencode-events",
		Metadata:   map[string]string{"opencodeEvent": eventType},
	}
	switch eventType {
	case "session.created":
		event.State, event.Summary = ipc.StateIdle, "Ready"
	case "session.deleted":
		event.State, event.Summary = ipc.StateCompleted, "Session ended"
	case "session.execution.started", "session.step.started":
		event.State, event.Summary = ipc.StateRunning, "Running"
	case "session.execution.succeeded", "session.idle":
		event.State, event.Summary = ipc.StateIdle, "Turn complete"
	case "session.execution.failed":
		event.State, event.Summary = ipc.StateFailed, "Turn failed"
	case "session.execution.interrupted":
		event.State, event.Summary = ipc.StateIdle, "Turn cancelled"
		event.Source = "opencode-events-unfinished"
	case "session.retry.scheduled":
		event.State, event.Summary = ipc.StateRunning, "Retrying"
	case "session.compaction.started":
		event.State, event.Summary = ipc.StateRunning, "Compacting"
	case "session.status":
		if data.Status == nil {
			return ipc.AgentEvent{}, false
		}
		switch data.Status.Type {
		case "idle":
			event.State, event.Summary = ipc.StateIdle, "Turn complete"
		case "retry":
			event.State, event.Summary = ipc.StateRunning, "Retrying"
		default:
			event.State, event.Summary = ipc.StateRunning, "Running"
		}
	case "session.tool.input.started":
		if data.ID != "" && data.Name != "" {
			tools[data.ID] = data.Name
		}
		return ipc.AgentEvent{}, false
	case "session.tool.called":
		toolName := tools[data.ID]
		if toolName == "" {
			toolName = "Tool"
		}
		event.State, event.Summary, event.Tool = ipc.StateExecutingTool, toolName, toolName
	case "session.tool.success", "session.tool.failed":
		delete(tools, data.ID)
		event.State, event.Summary = ipc.StateRunning, "Running"
	case "permission.asked":
		event.State, event.Summary, event.Tool = ipc.StatePermissionRequired, "Permission required", data.Action
	case "permission.replied":
		event.State, event.Summary = ipc.StateRunning, "Running"
	case "form.created":
		event.State, event.Summary = ipc.StateInputRequired, "Input required"
	case "form.replied", "form.cancelled":
		event.State, event.Summary = ipc.StateRunning, "Running"
	default:
		return ipc.AgentEvent{}, false
	}
	return event, true
}
