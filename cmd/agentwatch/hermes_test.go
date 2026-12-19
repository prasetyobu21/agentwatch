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
			root := filepath.Join(home, ".hermes")
			profilesDir := filepath.Join(root, "profiles")
			alpha := filepath.Join(profilesDir, "alpha")
			beta := filepath.Join(profilesDir, "beta")
			gamma := filepath.Join(profilesDir, "gamma")
			notAProfile := filepath.Join(profilesDir, "not-a-profile")
			for _, dir := range []string{root, alpha, beta, gamma, notAProfile} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for path, marker := range map[string]string{
				filepath.Join(root, "config.yaml"):  "model: default\n",
				filepath.Join(alpha, "config.yaml"): "model: alpha\n",
				filepath.Join(beta, ".env"):         "BETA=1\n",
				filepath.Join(gamma, "state.db"):    "",
			} {
				if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
					t.Fatal(err)
				}
			}
			log := filepath.Join(home, "enable.log")
			t.Setenv("HOME", home)
			t.Setenv("PATH", bin)
			t.Setenv("HERMES_TEST_PROFILE", alpha)
			t.Setenv("HERMES_TEST_LOG", log)
			// Inherited HERMES_HOME must be replaced, not appended to.
			t.Setenv("HERMES_HOME", filepath.Join(home, "stale-hermes-home"))
			stub := `#!/bin/sh
case "$*" in
  'config path') printf '%s\n' "$HERMES_TEST_PROFILE/config.yaml" ;;
  'plugins enable agentwatch')
    test -f "$HERMES_HOME/plugins/agentwatch/__init__.py" || exit 3
    test -f "$HERMES_HOME/plugins/agentwatch/plugin.yaml" || exit 4
    printf '%s\n' "$HERMES_HOME" >> "$HERMES_TEST_LOG" ;;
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
			homes := []string{root, alpha, beta, gamma}
			for _, profileHome := range homes {
				source, err := os.ReadFile(filepath.Join(profileHome, "plugins", "agentwatch", "__init__.py"))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Contains(source, []byte(ipc.ServerAddress)) || bytes.Contains(source, []byte("{{SERVER_ADDRESS}}")) {
					t.Fatalf("%s: installed plugin has the wrong daemon address", profileHome)
				}
			}
			if _, err := os.Stat(filepath.Join(notAProfile, "plugins")); !os.IsNotExist(err) {
				t.Fatalf("installed plugin into a directory that is not a Hermes profile: %v", err)
			}
			calls, err := os.ReadFile(log)
			if err != nil || string(calls) != strings.Repeat(strings.Join(homes, "\n")+"\n", 2) {
				t.Fatalf("Hermes enable calls = %q, %v", calls, err)
			}
		})
	}
}

func TestHermesProfiles(t *testing.T) {
	root := t.TempDir()
	profilesDir := filepath.Join(root, "profiles")
	for _, dir := range []string{root, filepath.Join(profilesDir, "one"), filepath.Join(profilesDir, "two"), filepath.Join(profilesDir, "empty")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte("model: default\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profilesDir, "one", "config.yaml"), []byte("model: one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profilesDir, "two", "state.db"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, active := range []string{root, filepath.Join(profilesDir, "one")} {
		got := hermesProfiles(active)
		want := []hermesProfile{
			{Name: "default", Home: root},
			{Name: "one", Home: filepath.Join(profilesDir, "one")},
			{Name: "two", Home: filepath.Join(profilesDir, "two")},
		}
		if len(got) != len(want) {
			t.Fatalf("hermesProfiles(%q) = %#v, want %#v", active, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("hermesProfiles(%q) = %#v, want %#v", active, got, want)
			}
		}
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
