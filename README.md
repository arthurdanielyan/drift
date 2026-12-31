# Drift

A small space arcade game to play while Claude Code works. When Claude finishes, asks you a question or needs permission, the game pauses and tells you, with a link that brings that session's terminal to the front.

Steer a little ship, collect sparks for combos and dodge meteorites, comets, hunter drones and black holes. Press **G** in the game for the field guide.

## Install

In Claude Code:

```
/plugin marketplace add arthurdanielyan/drift
/plugin install drift@drift
```

Then run `/drift:drift` to open the game in your browser. Nothing else to install: the plugin ships a small binary for each OS.

## Platforms

| | Game and alerts | "Open terminal ↗" |
|---|---|---|
| macOS | yes | the exact Terminal or iTerm2 tab (also inside tmux) |
| Linux (X11) | yes | the terminal window; needs `xdotool` or `wmctrl` |
| Linux (Sway, Hyprland) | yes | the terminal window |
| Linux (GNOME or KDE on Wayland) | yes | not possible: these desktops don't let apps raise windows |
| tmux, kitty, WezTerm | yes | the exact pane (kitty needs `allow_remote_control`) |
| Windows | yes | the window the session runs in (Windows Terminal, console, VS Code) |
| WSL | yes | Windows Terminal |

On Windows, Claude Code runs the plugin's hooks with Git Bash, which Claude Code itself needs.

Windows, WSL and Linux support is new. It is tested on every push on GitHub's virtual machines (see the CI workflow), but not yet on many real desktops. If something doesn't work, especially "Open terminal ↗", please [open an issue](https://github.com/arthurdanielyan/drift/issues) with your OS, your terminal and the message the game showed.

## Privacy

The game server listens only on your own machine (`127.0.0.1:7777`; set `DRIFT_PORT` to change it). It receives Claude Code's hook events and reads session titles from transcripts under `~/.claude/projects`. Nothing is sent anywhere else. Requests from other websites are refused.

## Structure

- `index.html`: the game
- `main.go`, `hook.go`, `focus.go`, `proc_*.go`: the server, the hook and terminal focusing (Go, standard library only)
- `dist/`: prebuilt binaries for macOS, Linux and Windows on Intel and ARM
- `hook.sh`, `launch.sh`, `platform.sh`: pick the binary for this OS and CPU
- `hooks/hooks.json`, `SKILL.md`, `.claude-plugin/`: the Claude Code plugin

Build the binaries with `./build.sh` (uses Go, or Go in Docker). Run the tests with `go test ./...`.

## License

MIT
