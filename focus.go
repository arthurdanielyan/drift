package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// run runs a program without a shell. out is "missing" when the program isn't installed.
func run(env []string, timeout time.Duration, name string, args ...string) (ok bool, out string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if errors.Is(err, exec.ErrNotFound) {
		return false, "missing"
	}
	out = strings.TrimSpace(stdout.String())
	if out == "" {
		out = strings.TrimSpace(stderr.String())
	}
	if out == "" && err != nil {
		out = err.Error()
	}
	return err == nil, out
}

func runq(env []string, name string, args ...string) (bool, string) {
	return run(env, 5*time.Second, name, args...)
}

// focusTerminal brings the session's terminal to the front. Returns "ok" or a short reason.
func focusTerminal(t Term) string {
	switch t.OS {
	case "mac":
		return focusMac(t)
	case "linux":
		return focusLinux(t)
	case "windows":
		return focusWindows(t.PIDs, []string{"WindowsTerminal"}, false)
	case "wsl":
		focusTmux(t)
		return focusWindows(nil, []string{"WindowsTerminal"}, true) // WSL's process ids mean nothing to Windows
	}
	return "no terminal recorded for this session"
}

// ---------- tmux (any Unix) ----------

// focusTmux switches tmux to the session's pane and returns the tty and pid of a client showing
// tmux, which is where the real terminal is. ok is false when the session isn't in tmux.
func focusTmux(t Term) (clientTTY string, clientPID int, ok bool) {
	if t.TmuxPane == "" {
		return "", 0, false
	}
	tmux := []string{}
	if sock := strings.SplitN(t.Tmux, ",", 2)[0]; sock != "" {
		tmux = append(tmux, "-S", sock)
	}
	do := func(args ...string) (bool, string) {
		return runq(nil, "tmux", append(append([]string{}, tmux...), args...)...)
	}
	do("switch-client", "-t", t.TmuxPane) // fails harmlessly when not needed
	do("select-window", "-t", t.TmuxPane)
	do("select-pane", "-t", t.TmuxPane)
	good, out := do("list-clients", "-F", "#{client_tty} #{client_pid}")
	if !good {
		return "", 0, false
	}
	f := strings.Fields(strings.SplitN(out, "\n", 2)[0])
	if len(f) != 2 {
		return "", 0, false
	}
	pid, err := strconv.Atoi(f[1])
	return f[0], pid, err == nil
}

// ---------- macOS ----------

// The tty is passed to osascript as an argument (argv), never pasted into the script text.
const focusTerminalApp = `
on run argv
  set target to "/dev/" & item 1 of argv
  tell application "Terminal"
    repeat with w in windows
      repeat with t in tabs of w
        if tty of t is target then
          set miniaturized of w to false
          set selected of t to true
          set index of w to 1
          activate
          return "ok"
        end if
      end repeat
    end repeat
    activate
  end tell
  return "tab not found"
end run
`

const focusITerm = `
on run argv
  set target to "/dev/" & item 1 of argv
  tell application "iTerm2"
    repeat with w in windows
      repeat with t in tabs of w
        repeat with s in sessions of t
          if tty of s is target then
            select w
            select t
            select s
            activate
            return "ok"
          end if
        end repeat
      end repeat
    end repeat
    activate
  end tell
  return "tab not found"
end run
`

func focusMac(t Term) string {
	tty := t.TTY
	if clientTTY, _, ok := focusTmux(t); ok && ttyRE.MatchString(strings.TrimPrefix(clientTTY, "/dev/")) {
		tty = strings.TrimPrefix(clientTTY, "/dev/") // the tab that shows tmux
	}
	var good bool
	var out string
	switch {
	case t.Bundle == "com.apple.Terminal" && tty != "":
		good, out = runq(nil, "osascript", "-e", focusTerminalApp, tty)
	case t.Bundle == "com.googlecode.iterm2" && tty != "":
		good, out = runq(nil, "osascript", "-e", focusITerm, tty)
	case t.Bundle != "":
		good, out = runq(nil, "open", "-b", t.Bundle) // another terminal app: just bring it forward
	default:
		return "no terminal recorded for this session"
	}
	if out != "" {
		return out
	}
	if good {
		return "ok"
	}
	return "failed"
}

// ---------- Linux ----------

func focusLinux(t Term) string {
	env := os.Environ()
	for _, kv := range [][2]string{{"DISPLAY", t.Display}, {"WAYLAND_DISPLAY", t.Wayland},
		{"SWAYSOCK", t.SwaySock}, {"HYPRLAND_INSTANCE_SIGNATURE", t.Hyprland}} {
		if kv[1] != "" {
			env = append(env, kv[0]+"="+kv[1])
		}
	}
	pids := t.PIDs
	if _, clientPID, ok := focusTmux(t); ok { // the terminal is wherever the tmux client runs
		pids = pidsOf(ancestors(clientPID))
	}
	if t.KittyWindow != "" && t.KittySocket != "" {
		if ok, _ := runq(env, "kitty", "@", "--to", t.KittySocket, "focus-window", "--match", "id:"+t.KittyWindow); ok {
			return "ok"
		}
	}
	if t.WeztermPane != "" {
		runq(env, "wezterm", "cli", "activate-pane", "--pane-id", t.WeztermPane)
	}
	return raiseLinuxWindow(t, pids, env)
}

// raiseLinuxWindow brings the window of the first process in pids that owns one to the front.
func raiseLinuxWindow(t Term, pids []int, env []string) string {
	if t.Hyprland != "" {
		for _, p := range pids {
			ok, out := runq(env, "hyprctl", "dispatch", "focuswindow", "pid:"+strconv.Itoa(p))
			if out == "missing" {
				return "hyprctl not found"
			}
			if ok && out == "ok" {
				return "ok"
			}
		}
		return "no window found"
	}
	if t.SwaySock != "" {
		for _, p := range pids {
			ok, out := runq(env, "swaymsg", fmt.Sprintf("[pid=%d]", p), "focus")
			if out == "missing" {
				return "swaymsg not found"
			}
			if ok {
				return "ok"
			}
		}
		return "no window found"
	}
	if t.Display != "" { // X11, or an X11 app under XWayland
		haveTool := false
		if t.WindowID != "" {
			ok, out := runq(env, "xdotool", "windowactivate", t.WindowID)
			haveTool = haveTool || out != "missing"
			if ok {
				return "ok"
			}
			n, _ := strconv.ParseUint(t.WindowID, 10, 64)
			ok, out = runq(env, "wmctrl", "-i", "-a", fmt.Sprintf("0x%x", n))
			haveTool = haveTool || out != "missing"
			if ok {
				return "ok"
			}
		}
		for _, p := range pids {
			ok, out := runq(env, "xdotool", "search", "--onlyvisible", "--pid", strconv.Itoa(p))
			if out == "missing" {
				break
			}
			haveTool = true
			if f := strings.Fields(out); ok && len(f) > 0 {
				if ok, _ := runq(env, "xdotool", "windowactivate", f[len(f)-1]); ok {
					return "ok"
				}
			}
		}
		ok, out := runq(env, "wmctrl", "-lp")
		if out != "missing" {
			haveTool = true
			for _, p := range pids {
				for _, line := range strings.Split(out, "\n") {
					f := strings.Fields(line)
					if ok && len(f) > 2 && f[2] == strconv.Itoa(p) {
						if good, _ := runq(env, "wmctrl", "-i", "-a", f[0]); good {
							return "ok"
						}
					}
				}
			}
		}
		if !haveTool {
			return "install xdotool or wmctrl so Drift can bring the terminal forward"
		}
	}
	if t.Wayland != "" {
		return "this Wayland desktop doesn't let apps bring windows forward"
	}
	if t.Display != "" {
		return "no window found"
	}
	return "no desktop session recorded"
}

// ---------- Windows and WSL ----------

// Raises the first window owned by the session's ancestors (Windows Terminal, a console,
// VS Code...), then by process name. Values come in through environment variables, not the script.
const focusWindowsPS = `
$ErrorActionPreference = 'SilentlyContinue'
Add-Type -Namespace Drift -Name Win -MemberDefinition @'
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
[DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int n);
[DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
[DllImport("user32.dll")] public static extern void keybd_event(byte vk, byte scan, uint flags, UIntPtr extra);
'@
$procs = @()
foreach ($id in ("$env:DRIFT_PIDS" -split ',')) { if ($id) { $procs += Get-Process -Id ([int]$id) } }
foreach ($n in ("$env:DRIFT_NAMES" -split ',')) { if ($n) { $procs += Get-Process -Name $n } }
foreach ($p in $procs) {
  $h = $p.MainWindowHandle
  if ($h -ne [IntPtr]::Zero -and $p.ProcessName -ne 'explorer') {
    if ([Drift.Win]::IsIconic($h)) { [void][Drift.Win]::ShowWindow($h, 9) }
    [Drift.Win]::keybd_event(0x12, 0, 0, [UIntPtr]::Zero)   # tapping Alt lets a background app take the foreground
    [Drift.Win]::keybd_event(0x12, 0, 2, [UIntPtr]::Zero)
    [void][Drift.Win]::SetForegroundWindow($h)
    'ok'; exit
  }
}
'no window found'
`

// encodedCommand is a script in the form powershell -EncodedCommand takes: base64 of UTF-16LE.
func encodedCommand(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func focusWindows(pids []int, names []string, wsl bool) string {
	ids := make([]string, len(pids))
	for i, p := range pids {
		ids[i] = strconv.Itoa(p)
	}
	env := append(os.Environ(), "DRIFT_PIDS="+strings.Join(ids, ","), "DRIFT_NAMES="+strings.Join(names, ","))
	if wsl { // pass the two variables across to the Windows side
		list := "DRIFT_PIDS:DRIFT_NAMES"
		if w := os.Getenv("WSLENV"); w != "" {
			list = w + ":" + list
		}
		env = append(env, "WSLENV="+list)
	}
	ok, out := run(env, 15*time.Second, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodedCommand(focusWindowsPS))
	if out == "missing" {
		return "PowerShell not found"
	}
	if out != "" {
		lines := strings.Split(out, "\n")
		return strings.TrimSpace(lines[len(lines)-1])
	}
	if ok {
		return "ok"
	}
	return "failed"
}
