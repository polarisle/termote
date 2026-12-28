<div align="center">

# Termote

**Vibe code from anywhere** — open your Mac's iTerm2 sessions in a browser.
You can watch and control them live from any device on your local network.

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[中文](README.md) | English

</div>

> **Security notice**: Termote has no authentication and listens on all network
> interfaces by default — any device on the LAN can fully operate your
> terminal just by opening the page. Use it only on trusted networks, or
> restrict it with `--addr 127.0.0.1:7746` (see [Security](#security)).

<!-- Screenshot slot: more screenshots welcome (chat view, permission buttons) -->

<p align="center">
  <img src="docs/screenshots/sessions.jpg" width="400" alt="Termote on a phone: the Claude Code chat view with messages, tool calls, the key toolbar and composer" title="Termote chat view on a phone">
</p>

## Features

- **Claude Code chat view.** Reads the transcript from `~/.claude` and renders
  it as a message stream: Markdown, syntax highlighting, collapsible tool-call
  summaries; pushes the moment the transcript file changes (fsnotify). The
  status line shows context usage (dir / git branch / model) and, while
  working, elapsed time and token consumption.
- **Permission menus become buttons.** Numbered menus on the screen turn into
  large buttons — tap to pick and confirm. AskUserQuestion's multi-step forms
  (tabs / multi-select / free input) have a full key-driven state machine.
- **Attention states.** The session list is grouped by window; status dots mark
  "needs you" (permission menu, with the question text) and "done" (turn
  finished, cleared on open), with a needs-attention filter.
- **Background task panel.** Background shells and subagents started by
  Claude: running / completed / error status, live output, counts in the
  status line.
- **rewind.** Double-tap esc to open a history picker and jump back: restore
  the conversation and code, or the conversation only.
- **Session management.** New window / new tab / close whole tab / rename
  (JXA), multi-tab switching.
- **Composer.** Multi-line input, ↑/↓ history (works for both CC and shell),
  clear button, `/` suggestions (personal + project + plugin
  skills/commands), file attachments (7-day retention).
- **Shell fallback.** Non-Claude sessions get a colored terminal view
  (per-cell style restoration), screen directory linkify (tap a directory
  name in `ls` output to cd), full-disk directory browser, scrollback browser
  (paged), common keys.
- **Custom commands.** A pinned panel of frequently used commands; tap to
  write it into the command line (no enter).

## Getting Started

Requirements: macOS + [iTerm2](https://iterm2.com) with the Python API
enabled: Settings → General → Magic → Enable Python API.

Download the archive for your architecture from
[Releases](../../releases) (Apple Silicon: `arm64`) and unpack — the frontend
is embedded in the binary:

```sh
tar -xzf termote_<version>_darwin_arm64.tar.gz
cd termote_<version>_darwin_arm64
./termote           # listens on :7746, LAN-accessible
```

Open `http://<your-mac-ip>:7746` on your phone or any other device. On first
run macOS asks for Automation permission (osascript controlling iTerm2) —
allow it.

> If Gatekeeper blocks the downloaded binary on first run ("Apple could not
> verify termote…"), run `xattr -d com.apple.quarantine ./termote` once —
> or use System Settings → Privacy & Security → Allow Anyway.

Start and stop in the background:

```sh
./termote start           # run in the background
./termote stop            # stop
```

Autostart (launchd LaunchAgent, KeepAlive relaunches on crash):

```sh
./termote autostart on    # install: autostart at boot and start now
./termote autostart off   # remove: stop and uninstall
```

Options: `--addr` (default `:7746`, all interfaces), `--web-dist` (serve
frontend assets from a directory instead of the embedded build — for frontend
development).

## How It Works

```
browser ──HTTP/WS──► Termote (Go, :7746)
                       ├─► iTerm2 API (WebSocket over a unix socket + protobuf, no Python)
                       ├─► osascript/JXA (api-auth, window management)
                       └─► session plugins (plugin package)
```

Key point: iTerm2's "Python API" is actually a WebSocket (subprotocol
`api.iterm2.com`) over a unix socket + protobuf — Go can talk to it directly,
no Python components required. Protocol details live in the comments of
`internal/itermapi/proto.go` and `client.go` (single-use cookies,
`x-iterm2-library-version` must be a two-part "name version" string, etc.).

### Plugin Model

A plugin is an interaction enhancement for a class of terminal sessions
(`internal/plugin`). The frontend has exactly two extension points:

1. **Presentation** (`views`: `terminal` / `chat`, switchable)
2. **Buttons** (the toolbar row and the inline composer row share one
   `ToolbarItem` contract, optionally with submenus; the server-side plugin
   computes visibility and placement, the frontend just renders)

Buttons embed an `Action` and share the same execution pipeline with the
composer. The detection chain matches in registration order; the first plugin
to Claim a session takes it. Two built-ins:

- **claude-code**: chat view, permission buttons, mode switch/stop, context
  usage (dir / git branch / model), rewind, AskUserQuestion state machine.
  Detection: iTerm jobName + batched ps fallback (covers wrappers like
  caffeinate)
- **shell** (always claims): terminal view, directory linkify, directory
  browser, common keys

Claude input protocol: bracketed paste + a separately sent Enter (arriving in
the same batch would count as part of the paste); option buttons = number key
to select + Enter only after on-screen confirmation.

## Security

- **No authentication**: by default it listens on all interfaces (`:7746`);
  any device on the LAN can view sessions and type commands with no
  credentials — use only on trusted networks. To tighten, pass
  `--addr 127.0.0.1:7746`; for cross-network access, put Tailscale /
  WireGuard or similar in front
- Termote can type into your terminal — it is effectively a remote shell;
  judge accordingly
- Directory browsing and cd can reach the whole disk (it is already equivalent
  to a remote shell, so no cosmetic restrictions)
- On first listen, the macOS firewall may prompt about incoming connections

## Limitations

- The terminal view is a colored text snapshot, not a terminal emulator:
  full-screen apps (vim/htop) have limited interactivity
- Permission menus and the "working" state are read from the screen; a Claude
  Code UI update can break them briefly (chat content comes from the
  transcript and is unaffected)
- macOS + iTerm2 only

## Development

```sh
go run ./cmd/termote                     # backend on :7746
cd web && npm install && npm run dev     # second terminal: vite dev proxying to :7746
make typecheck                           # go vet + gofmt check + vue-tsc
go test ./...                            # unit tests (parsers/state machines/route sync)
```

## Status

The core loop is fully usable: two built-in plugins (shell + claude-code),
attention aggregation, rewind, attachments, custom commands, launchd
autostart, single binary (frontend embedded via go:embed — download from
Releases and run), colored terminal view with scrollback. Key parsers and
state machines have unit tests (question/mode/workstatus/transcript/attention/
proto style alignment/termstyle/route sync).

## Acknowledgments

Heavily inspired by [afkterm](https://github.com/bborn/afkterm) (MIT): the
core ideas — transcript chat view, permission menus as buttons, bracketed
paste + separate Enter input protocol — all come from it. Termote is an
independent implementation (Go + Vue3) and shares no code with it.

## License

[MIT](LICENSE)
