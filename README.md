# AgentWatch 🕶️

AgentWatch is a lightweight, real-time activity tracker for Codex CLI, Claude Code, Antigravity (`agy`), OpenCode, and Hermes Agent. It shows when an agent is working, needs permission or input, or has finished in the macOS menu bar and MacBook notch.

> [!IMPORTANT]
> AgentWatch is an early-access macOS project. There is no signed binary release or Homebrew package yet, so early adopters currently build it from source.

> [!NOTE]
> AgentWatch works on macOS 13 or newer. The notch overlay is designed for MacBooks with a physical notch, while the menu-bar interface remains available on other Macs.

## Features

- Tracks multiple concurrent agent sessions.
- Distinguishes starting, running, tool execution, permission, input, completion, failure, and orphaned states.
- Shows permission and input attention indicators in the notch.
- Recognizes Codex's terminal-title activity signal and interactive composer.
- Tracks ordinary Codex, Claude, Antigravity, Hermes, and OpenCode sessions through lifecycle hooks; OpenCode v2 progress is read directly from its local event stream.
- Preserves interactive terminal behavior through a pseudo-terminal (PTY).
- Runs locally without sending prompts or terminal output to an external AgentWatch service.

## Install for early access

### Requirements

- macOS 13 Ventura or newer
- Git
- Go 1.26.5 or the version declared in [`go.mod`](go.mod)
- Xcode Command Line Tools with Swift 5.9 or newer
- At least one supported agent already installed (`codex`, `claude`, `agy`, `opencode`, or `hermes`)

Install the Xcode Command Line Tools if needed:

```bash
xcode-select --install
```

Verify the build tools:

```bash
go version
swift --version
```

### Build and install

Clone the repository and run the installer:

```bash
git clone https://github.com/prasetyobu21/agentwatch.git
cd agentwatch
./install.sh
```

The installer:

- Builds the Go CLI and daemon.
- Builds the native SwiftUI application.
- Installs `AgentWatch.app` in `/Applications`.
- Installs the `aw` command in `/opt/homebrew/bin`, `/usr/local/bin`, or `~/bin`, depending on the machine.

If the fallback `~/bin` location is used and `aw` is not found, add it to the shell path:

```bash
echo 'export PATH="$HOME/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
```

## Start AgentWatch

Launch the installed application:

```bash
open -a AgentWatch
```

An eye icon should appear in the menu bar. Launching the app also starts its bundled local daemon; you do not need to run `agentwatchd` separately.

To start AgentWatch automatically after login:

1. Open **System Settings → General → Login Items**.
2. Add `/Applications/AgentWatch.app` under **Open at Login**.

## Install agent hooks

Hook installation is an explicit second step so AgentWatch never changes agent
configuration during `./install.sh`:

```bash
aw hooks install all
```

Install only one integration if preferred:

```bash
aw hooks install codex
aw hooks install claude
aw hooks install agy
aw hooks install opencode
aw hooks install hermes
```

The command installs these integrations:

- Codex: `~/.codex/hooks.json`
- Claude: `~/.claude/settings.json`
- Antigravity: an isolated `agentwatch` plugin through `agy plugin install`
- OpenCode: automatic on OpenCode v2, where the daemon reads the local event stream and installs no plugin; OpenCode v1 still uses `~/.config/opencode/plugins/agentwatch.ts`
- Hermes: an `agentwatch` plugin in every Hermes profile — the default home and each named profile (agent) under `~/.hermes/profiles/` — enabled through `hermes plugins enable`

Existing Codex and Claude settings are preserved. Before changing one of their
existing files, AgentWatch creates an adjacent `.agentwatch.bak` once. The
Antigravity plugin does not install `PreToolUse`, so it cannot allow, deny, or
change tool permissions. All hooks quietly continue if AgentWatch is not running.

Start a new agent session after installing. If Codex asks you to review the new
commands, open `/hooks` and trust the AgentWatch entries.
For Hermes, the installer covers every existing profile (agent), so each agent's
chats and threads report their progress. Run `aw hooks install hermes` again after
creating a new Hermes profile. It asks the running gateway to reload plugins;
restart the gateway only if it says no gateway answered. Hermes may take longer to
initialize a fresh profile. The Hermes process and AgentWatch daemon must run on the
same Mac.

## Use AgentWatch with an agent

Keep AgentWatch running and launch agents normally—no wrapper:

```bash
codex
claude
agy
opencode
hermes
```

Arguments are passed directly to each agent:

```bash
codex --model <model>
claude --continue
agy --continue
opencode --continue
```

The PTY wrapper remains available as a fallback. Wrapped Codex, Claude, and
Antigravity sessions suppress their hook events to avoid duplicate entries.
Launch Hermes directly when its plugin is installed.

Interactive Codex sessions automatically use inline display mode so AgentWatch can reliably detect when Codex is ready for the next prompt.

### Status indicators

- **Blue spinner:** The agent is starting.
- **White spinner:** The agent is thinking, generating, or executing a tool.
- **Attention message:** An agent needs permission or user input.
- **Green checkmark:** A task has completed.
- **Menu-bar dropdown:** Displays individual sessions and their current states.

### Usage limits

The menu-bar dropdown displays the available account-limit windows for Claude
Code, Codex, and OpenCode, including utilization and reset times. AgentWatch
queries Claude through its headless `/usage` command, Codex through the local
app-server rate-limit API, and OpenCode through its local service API (falling
back to `opencode api`). Results are cached for 15 minutes; use the refresh
button to request a new snapshot.

Usage checks use the already-installed CLIs with their existing authentication.
AgentWatch does not copy or store provider credentials. For OpenCode it reads
the local service password in memory to authenticate requests to the loopback
server only. The checks run from a dedicated AgentWatch cache directory, and
Claude runs in safe mode so usage refreshes do not load project plugins, hooks,
or MCP servers.

Quit AgentWatch from its menu-bar dropdown when you no longer need it. Quitting the app also stops the daemon it started.

Enable **Turn off Bluetooth when Mac sleeps** in the menu-bar dropdown to switch Bluetooth off before sleep. Allow Bluetooth access when macOS asks. AgentWatch must remain running; closing the dropdown is fine, but quitting the app stops sleep handling. Bluetooth stays off after waking until you turn it on again.

## Update an early-access installation

Quit the currently running AgentWatch app from its menu-bar dropdown. Then, from the cloned repository:

```bash
git pull
./install.sh
aw hooks install all
open -a AgentWatch
```

## Run from the repository without installing

For development or evaluation without copying files into `/Applications`:

```bash
./build_app_bundle.sh
./start_all.sh
```

Install hooks that point to the development binary, then launch an agent normally:

```bash
./bin/aw hooks install all
codex
```

Press `Ctrl+C` in the `start_all.sh` terminal to stop the development app and daemon.

## Troubleshooting

### `aw: command not found`

Locate the installed wrapper:

```bash
ls -l /opt/homebrew/bin/aw /usr/local/bin/aw "$HOME/bin/aw" 2>/dev/null
```

If it was installed in `~/bin`, add that directory to `PATH` using the instructions above.

### The menu-bar icon does not appear

Confirm that the application is installed and launch it explicitly:

```bash
ls -ld /Applications/AgentWatch.app
open /Applications/AgentWatch.app
```

If macOS blocks the locally built app, open **System Settings → Privacy & Security** and review the displayed security message. Only allow an app that you built from a repository and commit you trust.

### The app opens but no session appears

Make sure:

1. The eye icon is visible in the menu bar.
2. Hooks were installed with `aw hooks install all` and the agent was restarted.
3. Codex, Claude, Antigravity, OpenCode, or Hermes was launched directly after hook installation (OpenCode v2 sessions are detected automatically while AgentWatch is running).
4. Port `127.0.0.1:8765` is not already occupied by another program.

Check the daemon snapshot:

```bash
curl http://127.0.0.1:8765/v1/status
```

## Privacy and local data handling

AgentWatch does not send prompts, typed input, terminal output, or state data to
an external AgentWatch API. Hooks forward only normalized lifecycle metadata,
such as session ID, state, and tool name. Prompt text, tool arguments, responses,
and transcript contents are ignored.

Because Codex and Claude do not emit a hook when the user interrupts a turn, the
daemon watches only newly appended records in their local session logs while a
turn is active. It checks for Codex's structured `turn_aborted` event and
Claude's interruption marker. Record contents are not retained, exposed through
the API, or transmitted elsewhere. Hermes reports successful, interrupted, and
failed turns through its own lifecycle hooks.

For OpenCode v2, the daemon subscribes to the local OpenCode server's event
stream and reads only session IDs, state markers, and tool names. Prompts, tool
arguments, and outputs are ignored. It reads the local service address and
password in memory to connect to that loopback server.

The fallback wrapper temporarily examines a small recent-output buffer and
terminal-screen model in memory to classify activity. It records only
short-lived input categories such as `text`, `enter`, or `escape`, not the
characters typed.

The daemon receives normalized state metadata and retains current sessions plus a limited event history in memory. It listens only on `127.0.0.1:8765`, so it is not exposed to other devices on the network. The local HTTP API is currently unauthenticated, which means another process already running on the same Mac could read or spoof state metadata. Raw prompts and terminal output are not available through this API.

The terminal application may independently retain visible content in its scrollback or logs; that behavior is outside AgentWatch.

## Architecture

```mermaid
graph TD
    A["Codex, Claude, Antigravity, Hermes, and OpenCode v1 hooks"] -- "structured lifecycle events" --> B["Local Daemon (agentwatchd)"]
    O["OpenCode v2 local event stream"] -- "session lifecycle events" --> B
    F["Codex and Claude local session logs"] -- "cancellation records" --> B
    E["CLI Wrapper (aw fallback)"] -- "state events" --> B
    C["macOS App (AgentWatch)"] -- "local status stream" --> B
    C -- "renders" --> D["Notch and Menu Bar"]
```

1. **Hooks** use the local `aw hook` relay for Codex, Claude, and Antigravity and local plugins for OpenCode v1 and Hermes. OpenCode v2 is read directly from its local server event stream; no plugin is installed. They emit normalized state metadata without participating in tool permission decisions.
2. **CLI wrapper (`aw`):** Provides PTY-based tracking as a fallback.
3. **Daemon (`agentwatchd`):** Coordinates sessions on `127.0.0.1:8765` and publishes snapshots and server-sent events.
4. **macOS app (`AgentWatch`):** Starts the bundled daemon, consumes its local state stream, and renders the menu-bar and notch interfaces.

## Build components manually

Build the Go binaries:

```bash
go build -o bin/aw ./cmd/agentwatch
go build -o bin/agentwatchd ./cmd/agentwatchd
```

Build the Swift application executable:

```bash
swift build --package-path apps -c release
```

Or build the complete `.app` bundle:

```bash
./build_app_bundle.sh
```
