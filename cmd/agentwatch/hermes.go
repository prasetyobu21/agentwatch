package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agentwatch/agentwatch/internal/ipc"
)

const hermesPluginName = "agentwatch"

//go:embed hermes_plugin/__init__.py
var hermesPluginSource string

//go:embed hermes_plugin/plugin.yaml
var hermesPluginManifest []byte

// hermesProfile is one Hermes home that can run agent sessions: the root
// (default) home and each named profile home under <root>/profiles/<name>.
type hermesProfile struct {
	Name string
	Home string
}

// hermesProfiles returns every Hermes home served by the Hermes install that
// owns activeHome. Hermes keeps named profiles (agents) under
// <root>/profiles/<name>, each with its own plugins directory and
// plugins.enabled list, so the AgentWatch plugin has to be installed and
// enabled in each home for chats on every agent to be tracked.
func hermesProfiles(activeHome string) []hermesProfile {
	root := activeHome
	if filepath.Base(filepath.Dir(activeHome)) == "profiles" {
		root = filepath.Dir(filepath.Dir(activeHome))
	}
	var profiles []hermesProfile
	seen := make(map[string]bool)
	add := func(name, home string) {
		if seen[home] || !isHermesHome(home) {
			return
		}
		seen[home] = true
		profiles = append(profiles, hermesProfile{Name: name, Home: home})
	}
	add("default", root)
	entries, _ := os.ReadDir(filepath.Join(root, "profiles"))
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		add(name, filepath.Join(root, "profiles", name))
	}
	// The active home can also sit outside the default root (custom
	// HERMES_HOME); it still deserves the plugin.
	add(filepath.Base(activeHome), activeHome)
	return profiles
}

func isHermesHome(home string) bool {
	info, err := os.Stat(home)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, marker := range []string{"config.yaml", ".env", "state.db"} {
		if _, err := os.Stat(filepath.Join(home, marker)); err == nil {
			return true
		}
	}
	return false
}

// installHermesPlugin installs and enables the AgentWatch plugin in every
// Hermes profile so each agent's chats and threads report to AgentWatch.
// It returns the names of the profiles it installed.
func installHermesPlugin() ([]string, error) {
	hermes, err := exec.LookPath("hermes")
	if err != nil {
		return nil, errors.New("hermes is not installed")
	}
	// Ask Hermes so HERMES_HOME and the active named profile resolve the same
	// way for installation and plugin enablement.
	output, err := runHermes(hermes, "config", "path")
	if err != nil {
		return nil, err
	}
	configPath := strings.TrimSpace(string(output))
	if !filepath.IsAbs(configPath) || strings.ContainsAny(configPath, "\r\n") {
		return nil, errors.New("hermes config path did not return an absolute path")
	}
	var installed []string
	var failures []error
	for _, profile := range hermesProfiles(filepath.Dir(configPath)) {
		if err := writeHermesPlugin(filepath.Join(profile.Home, "plugins")); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", profile.Name, err))
			continue
		}
		if _, err := runHermesHome(hermes, profile.Home, "plugins", "enable", hermesPluginName); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", profile.Name, err))
			continue
		}
		installed = append(installed, profile.Name)
	}
	return installed, errors.Join(failures...)
}

func runHermes(hermes string, args ...string) ([]byte, error) {
	return runHermesHome(hermes, "", args...)
}

func runHermesHome(hermes, home string, args ...string) ([]byte, error) {
	// A fresh Hermes profile may initialize its runtime on the first call.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, hermes, args...)
	if home != "" {
		cmd.Env = withHermesHome(os.Environ(), home)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		detail := strings.TrimSpace(string(output) + "\n" + stderr.String())
		if detail != "" {
			return nil, fmt.Errorf("hermes %s: %w (%s)", strings.Join(args, " "), err, detail)
		}
		return nil, fmt.Errorf("hermes %s: %w", strings.Join(args, " "), err)
	}
	return output, nil
}

// withHermesHome targets one Hermes profile by replacing any inherited
// HERMES_HOME instead of appending a second value (consumers read the first).
func withHermesHome(environ []string, home string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if strings.HasPrefix(entry, "HERMES_HOME=") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "HERMES_HOME="+home)
}

func writeHermesPlugin(pluginsDir string) error {
	files := map[string][]byte{
		"__init__.py": []byte(strings.ReplaceAll(hermesPluginSource, "{{SERVER_ADDRESS}}", ipc.ServerAddress)),
		"plugin.yaml": hermesPluginManifest,
	}
	target := filepath.Join(pluginsDir, hermesPluginName)
	if info, err := os.Lstat(target); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("refusing to replace existing plugin at %s", target)
		}
		for name, want := range files {
			got, err := os.ReadFile(filepath.Join(target, name))
			if err != nil || !bytes.Equal(got, want) {
				return fmt.Errorf("refusing to replace existing plugin at %s", target)
			}
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(pluginsDir, 0700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(pluginsDir, ".agentwatch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(staging, name), contents, 0600); err != nil {
			return err
		}
	}
	return os.Rename(staging, target)
}
