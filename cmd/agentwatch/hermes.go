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
	"strings"
	"time"

	"github.com/agentwatch/agentwatch/internal/ipc"
)

const hermesPluginName = "agentwatch"

//go:embed hermes_plugin/__init__.py
var hermesPluginSource string

//go:embed hermes_plugin/plugin.yaml
var hermesPluginManifest []byte

func installHermesPlugin() error {
	hermes, err := exec.LookPath("hermes")
	if err != nil {
		return errors.New("hermes is not installed")
	}
	// Ask Hermes so HERMES_HOME and the active named profile resolve the same
	// way for installation and plugin enablement.
	output, err := runHermes(hermes, "config", "path")
	if err != nil {
		return err
	}
	configPath := strings.TrimSpace(string(output))
	if !filepath.IsAbs(configPath) || strings.ContainsAny(configPath, "\r\n") {
		return errors.New("hermes config path did not return an absolute path")
	}
	if err := writeHermesPlugin(filepath.Join(filepath.Dir(configPath), "plugins")); err != nil {
		return err
	}
	_, err = runHermes(hermes, "plugins", "enable", hermesPluginName)
	return err
}

func runHermes(hermes string, args ...string) ([]byte, error) {
	// A fresh Hermes profile may initialize its runtime on the first call.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, hermes, args...)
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
