package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentwatch/agentwatch/internal/ipc"
)

func TestInstallHermesHooks(t *testing.T) {
	for _, agent := range []string{"hermes", "all"} {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			bin := t.TempDir()
			profile := filepath.Join(home, "profile with spaces")
			log := filepath.Join(home, "enable.log")
			t.Setenv("HOME", home)
			t.Setenv("PATH", bin)
			t.Setenv("HERMES_TEST_PROFILE", profile)
			t.Setenv("HERMES_TEST_LOG", log)
			stub := `#!/bin/sh
case "$*" in
  'config path') printf '%s\n' "$HERMES_TEST_PROFILE/config.yaml" ;;
  'plugins enable agentwatch')
    test -f "$HERMES_TEST_PROFILE/plugins/agentwatch/__init__.py" || exit 3
    test -f "$HERMES_TEST_PROFILE/plugins/agentwatch/plugin.yaml" || exit 4
    printf '%s\n' "$*" >> "$HERMES_TEST_LOG" ;;
  *) exit 2 ;;
esac
`
			if err := os.WriteFile(filepath.Join(bin, "hermes"), []byte(stub), 0700); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := runHooksCommand([]string{"install", agent}); err != nil {
					t.Fatal(err)
				}
			}
			source, err := os.ReadFile(filepath.Join(profile, "plugins", "agentwatch", "__init__.py"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(source, []byte(ipc.ServerAddress)) || bytes.Contains(source, []byte("{{SERVER_ADDRESS}}")) {
				t.Fatal("installed plugin has the wrong daemon address")
			}
			calls, err := os.ReadFile(log)
			if err != nil || string(calls) != strings.Repeat("plugins enable agentwatch\n", 2) {
				t.Fatalf("Hermes enable calls = %q, %v", calls, err)
			}
		})
	}
}

func TestWriteHermesPluginPreservesExistingPlugin(t *testing.T) {
	plugins := t.TempDir()
	path := filepath.Join(plugins, hermesPluginName)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(path, "plugin.yaml")
	existing := []byte("name: my-existing-plugin\n")
	if err := os.WriteFile(manifest, existing, 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeHermesPlugin(plugins); err == nil {
		t.Fatal("installer replaced an existing plugin")
	}
	got, err := os.ReadFile(manifest)
	if err != nil || !bytes.Equal(got, existing) {
		t.Fatalf("existing manifest = %q, %v", got, err)
	}
}
