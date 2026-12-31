package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"runtime"
)

// Term is where a Claude session runs, reported by the hook (which runs inside the session)
// so a toast can bring that terminal to the front later.
type Term struct {
	OS          string `json:"os"` // mac, linux, wsl, windows
	TTY         string `json:"tty,omitempty"`
	Bundle      string `json:"bundle,omitempty"`
	Tmux        string `json:"tmux,omitempty"`
	TmuxPane    string `json:"tmux_pane,omitempty"`
	KittyWindow string `json:"kitty_window,omitempty"`
	KittySocket string `json:"kitty_socket,omitempty"`
	WeztermPane string `json:"wezterm_pane,omitempty"`
	WindowID    string `json:"windowid,omitempty"`
	Display     string `json:"display,omitempty"`
	Wayland     string `json:"wayland,omitempty"`
	SwaySock    string `json:"swaysock,omitempty"`
	Hyprland    string `json:"hyprland,omitempty"`
	PIDs        []int  `json:"pids,omitempty"`
}

type proc struct {
	pid int
	tty string // only known on macOS
}

// ancestors lists pid and its parents up toward the root.
func ancestors(pid int) []proc {
	table := procTable() // nil on Linux: read /proc as we go
	var chain []proc
	seen := map[int]bool{}
	for pid > 1 && !seen[pid] && len(chain) < 16 {
		seen[pid] = true
		var info procInfo
		if table == nil {
			ppid, ok := procPPID(pid)
			if !ok {
				break
			}
			info = procInfo{ppid: ppid}
		} else if i, ok := table[pid]; ok {
			info = i
		} else {
			break
		}
		chain = append(chain, proc{pid, info.tty})
		pid = info.ppid
	}
	return chain
}

type procInfo struct {
	ppid int
	tty  string
}

func pidsOf(chain []proc) []int {
	pids := make([]int, len(chain))
	for i, p := range chain {
		pids[i] = p.pid
	}
	return pids
}

func terminalInfo() Term {
	var t Term
	switch {
	case runtime.GOOS == "windows":
		return Term{OS: "windows", PIDs: pidsOf(ancestors(os.Getppid()))}
	case runtime.GOOS == "darwin":
		t = Term{OS: "mac", Bundle: os.Getenv("__CFBundleIdentifier")}
		for _, p := range ancestors(os.Getppid()) {
			if p.tty != "" && p.tty != "??" {
				t.TTY = p.tty
				break
			}
		}
	case runtime.GOOS == "linux":
		t = Term{OS: "linux", PIDs: pidsOf(ancestors(os.Getppid()))}
		if isWSL() {
			t.OS = "wsl"
		}
	default:
		return Term{OS: "other"}
	}
	t.Tmux, t.TmuxPane = os.Getenv("TMUX"), os.Getenv("TMUX_PANE")
	t.KittyWindow, t.KittySocket = os.Getenv("KITTY_WINDOW_ID"), os.Getenv("KITTY_LISTEN_ON")
	t.WeztermPane, t.WindowID = os.Getenv("WEZTERM_PANE"), os.Getenv("WINDOWID")
	t.Display, t.Wayland = os.Getenv("DISPLAY"), os.Getenv("WAYLAND_DISPLAY")
	t.SwaySock, t.Hyprland = os.Getenv("SWAYSOCK"), os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	return t
}

// hookMain forwards one hook event to the server; silent and harmless when it isn't running.
func hookMain() {
	body, _ := io.ReadAll(io.LimitReader(os.Stdin, 16<<20))
	var h map[string]any
	if json.Unmarshal(body, &h) != nil || h == nil {
		return
	}
	h["_drift_term"] = terminalInfo()
	data, _ := json.Marshal(h)
	if resp, err := noProxy.Post(baseURL+"/event", "application/json", bytes.NewReader(data)); err == nil {
		resp.Body.Close()
	}
}

// Everything the hook reports is checked against these before it is stored, and only ever
// passed to programs as separate arguments, never through a shell.
var (
	ttyRE    = regexp.MustCompile(`^ttys\d{1,4}$`)
	bundleRE = regexp.MustCompile(`^[A-Za-z0-9.\-]{1,100}$`)
	numRE    = regexp.MustCompile(`^\d{1,9}$`)
	pathRE   = regexp.MustCompile(`^/[\w./@+-]{1,200}$`)
)

var termRules = []struct {
	key  string
	rule *regexp.Regexp
	set  func(*Term, string)
}{
	{"tty", ttyRE, func(t *Term, v string) { t.TTY = v }},
	{"bundle", bundleRE, func(t *Term, v string) { t.Bundle = v }},
	{"tmux", regexp.MustCompile(`^/[\w./@+-]{1,200},\d+,\d+$`), func(t *Term, v string) { t.Tmux = v }},
	{"tmux_pane", regexp.MustCompile(`^%\d{1,6}$`), func(t *Term, v string) { t.TmuxPane = v }},
	{"kitty_window", numRE, func(t *Term, v string) { t.KittyWindow = v }},
	{"kitty_socket", regexp.MustCompile(`^unix:[@/][\w./@+-]{1,200}$`), func(t *Term, v string) { t.KittySocket = v }},
	{"wezterm_pane", numRE, func(t *Term, v string) { t.WeztermPane = v }},
	{"windowid", regexp.MustCompile(`^\d{1,12}$`), func(t *Term, v string) { t.WindowID = v }},
	{"display", regexp.MustCompile(`^[\w.-]{0,100}:\d{1,4}(\.\d{1,3})?$`), func(t *Term, v string) { t.Display = v }},
	{"wayland", regexp.MustCompile(`^[\w./-]{1,200}$`), func(t *Term, v string) { t.Wayland = v }},
	{"swaysock", pathRE, func(t *Term, v string) { t.SwaySock = v }},
	{"hyprland", regexp.MustCompile(`^\w{1,200}$`), func(t *Term, v string) { t.Hyprland = v }},
}

// cleanTerm keeps only well-formed values from the hook's terminal report.
func cleanTerm(raw any) Term {
	m, _ := raw.(map[string]any)
	switch str(m, "os") {
	case "mac", "linux", "wsl", "windows":
	default:
		return Term{}
	}
	t := Term{OS: str(m, "os")}
	for _, r := range termRules {
		if v := str(m, r.key); v != "" && r.rule.MatchString(v) {
			r.set(&t, v)
		}
	}
	pids, _ := m["pids"].([]any)
	for _, p := range pids {
		if f, ok := p.(float64); ok && f == float64(int64(f)) && f > 1 && f < 1<<31 && len(t.PIDs) < 16 {
			t.PIDs = append(t.PIDs, int(f))
		}
	}
	return t
}
