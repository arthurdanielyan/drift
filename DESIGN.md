# Drift: a game to play while Claude works

**Why:** something to do while Claude Code implements a change, with an in-game alert the moment Claude finishes or needs input, so the terminal doesn't need watching.

**Approaches considered**
- Local server and a browser game (picked): it looks good and server-sent events give instant alerts.
- Terminal game that watches a file: no server needed, but uglier, and it takes over a terminal pane.
- claude.ai artifact: it can't easily receive signals from local hooks.

**Server: Go, not Python.** It started as a Python script. To publish it with nothing to install, it was ported to Go: one ~6 MB binary per OS and CPU, standard library only, starting in milliseconds (the hook runs on every prompt). Bundling Python (~40 MB per platform) or freezing it with PyInstaller (slow start, antivirus false positives) were the alternatives.

**Design**
- `main.go`: the server on 127.0.0.1:7777. It serves `index.html` (from the folder when present, else the copy built into the binary), takes `POST /event` with the raw hook JSON, and pushes the result to the page over `GET /events` (server-sent events). It keeps per-session state, so several Claude sessions work at once. `--launch` starts it detached and opens the browser on any OS.
- Hooks (`hooks/hooks.json`, shipped with the plugin, run in the background): `UserPromptSubmit` means working, `Stop` means done, and `Notification` (permission_prompt or elicitation_dialog) means needs input. Each runs `hook.sh`, which picks the binary for this OS and CPU (`platform.sh`) and runs it with `--hook`; it is silent when the game isn't running.
- Platforms (`hook.go`, `focus.go`): macOS, Linux, Windows (Git Bash) and WSL. The hook records where the session runs (macOS tty and terminal app; Linux process tree, X11 window, tmux/kitty/WezTerm pane, Sway/Hyprland; Windows process tree). "Open terminal ↗" uses it: AppleScript for Terminal/iTerm2, xdotool or wmctrl on X11, swaymsg/hyprctl, PowerShell on Windows and WSL. GNOME and KDE on Wayland don't allow it; the page says so.
- Game: an original dodge-and-collect arcade game. It pauses automatically when the tab is hidden and saves the best score in localStorage.
- Alerts: a corner status dot while working. Done or needs-input pauses the game, shows a toast with the project name, plays a chime, and flashes the tab title.

**Build:** `./build.sh` writes all six binaries to `dist/` (local Go, or Go in Docker). Tests: `go test ./...`.

**Play:** `/drift:drift` in Claude Code, or run `launch.sh`.
