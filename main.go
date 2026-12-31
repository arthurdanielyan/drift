// Drift: a game to play while Claude Code works. One self-contained binary per OS; no runtime needed.
//
//	drift            run the server on 127.0.0.1:7777 (opens the browser; --no-open to skip)
//	drift --launch   start it detached unless it is already running, and open the browser
//	drift --hook     forward one Claude Code hook event (JSON on stdin), tagged with where the session runs
//	drift --where    print what the hook would report about the terminal it runs in
//
// The server serves the game and relays hook events (POST /event) to the page over
// server-sent events (GET /events). POST /focus brings a session's terminal to the front.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var embeddedPage []byte

const host = "127.0.0.1"

var (
	port           = portFromEnv()
	baseURL        = "http://" + host + ":" + port
	allowedOrigins = map[string]bool{baseURL: true, "http://localhost:" + port: true}
	// never send localhost traffic through a proxy
	noProxy = &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
)

func portFromEnv() string {
	if p := os.Getenv("DRIFT_PORT"); regexp.MustCompile(`^\d{2,5}$`).MatchString(p) {
		return p
	}
	return "7777"
}

func main() {
	switch {
	case hasArg("--hook"):
		hookMain()
	case hasArg("--launch"):
		launch()
	case hasArg("--where"): // what the hook would report about this terminal; for tests and bug reports
		out, _ := json.MarshalIndent(terminalInfo(), "", "  ")
		fmt.Println(string(out))
	default:
		serve(!hasArg("--no-open"))
	}
}

func hasArg(a string) bool {
	for _, x := range os.Args[1:] {
		if x == a {
			return true
		}
	}
	return false
}

func logf(format string, args ...any) {
	fmt.Printf("[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

// ---------- hook events ----------

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// classify maps a raw hook payload to what the session is doing, or "" to ignore it:
// done / input / question (the page shows a toast), working / idle (status only), ended (forget it).
func classify(h map[string]any) string {
	switch str(h, "hook_event_name") {
	case "UserPromptSubmit":
		return "working"
	case "PostToolUse": // Claude is still at it, e.g. after you answered it, or it started before the game
		return "working"
	case "Stop", "StopFailure":
		return "done"
	case "Interrupt": // Esc: the turn ended without a Stop
		return "idle"
	case "SessionEnd":
		return "ended"
	case "PreToolUse":
		if str(h, "tool_name") == "AskUserQuestion" {
			return "question"
		}
	case "Notification":
		nt, present := h["notification_type"]
		if nt == "permission_prompt" || nt == "elicitation_dialog" {
			return "input"
		}
		if !present && strings.Contains(strings.ToLower(str(h, "message")), "permission") {
			return "input"
		}
	}
	return ""
}

// eventMessage is the text under the toast title: the question asked, or the notification's message.
func eventMessage(kind string, h map[string]any) string {
	if str(h, "hook_event_name") == "StopFailure" {
		return "stopped with an API error"
	}
	if kind != "question" {
		return str(h, "message")
	}
	input, _ := h["tool_input"].(map[string]any)
	qs, _ := input["questions"].([]any)
	if len(qs) == 0 {
		return ""
	}
	first, _ := qs[0].(map[string]any)
	msg := str(first, "question")
	if len(qs) > 1 {
		msg += fmt.Sprintf(" (+%d more)", len(qs)-1)
	}
	return msg
}

var projectsDir = func() string {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".claude", "projects")
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}()

// sessionName is the session's /rename title if set, else Claude's generated title, else "".
// Only transcripts under ~/.claude/projects are read.
func sessionName(h map[string]any) string {
	if t := str(h, "session_title"); t != "" {
		return t
	}
	path, err := filepath.EvalSymlinks(str(h, "transcript_path"))
	if err != nil || !strings.HasPrefix(path, projectsDir+string(filepath.Separator)) || !strings.HasSuffix(path, ".jsonl") {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	custom, ai := "", ""
	r := bufio.NewReaderSize(f, 1<<16)
	for {
		line, err := r.ReadBytes('\n') // transcript lines can be very long; no length limit here
		if bytes.Contains(line, []byte(`-title"`)) {
			var e map[string]any
			if json.Unmarshal(line, &e) == nil {
				switch str(e, "type") {
				case "custom-title":
					if v := str(e, "customTitle"); v != "" {
						custom = v
					}
				case "ai-title":
					if v := str(e, "aiTitle"); v != "" {
						ai = v
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	if custom != "" {
		return custom
	}
	return ai
}

// ---------- server state ----------

type session struct {
	state, project string
	term           Term
}

var (
	mu       sync.Mutex
	sessions = map[string]*session{}
	clients  = map[chan []byte]bool{}
)

func workingCount() int {
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for _, s := range sessions {
		if s.state == "working" {
			n++
		}
	}
	return n
}

func broadcast(payload map[string]any) {
	data, _ := json.Marshal(payload)
	mu.Lock()
	defer mu.Unlock()
	for ch := range clients {
		select {
		case ch <- data:
		default: // a page that stopped reading just misses this one
		}
	}
}

// ---------- HTTP ----------

// page serves index.html from next to the binary when it is there (so edits need no rebuild),
// else the copy built into the binary.
func page() []byte {
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			dir := filepath.Dir(real)
			for _, p := range []string{filepath.Join(dir, "index.html"), filepath.Join(dir, "..", "index.html")} {
				if b, err := os.ReadFile(p); err == nil {
					return b
				}
			}
		}
	}
	return embeddedPage
}

func handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/index.html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page())
	case r.Method == http.MethodGet && r.URL.Path == "/events":
		streamEvents(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/focus":
		handleFocus(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/event":
		handleEvent(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/version":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"build": buildID()})
	case r.Method == http.MethodPost && r.URL.Path == "/quit":
		handleQuit(w, r)
	default:
		http.NotFound(w, r)
	}
}

// buildID fingerprints this server: its binary and the game page it serves. A newer plugin
// version, or an edited page, gives a different one, which is how the launcher spots an old server.
var buildID = sync.OnceValue(func() string {
	h := sha256.New()
	if exe, err := os.Executable(); err == nil {
		if f, err := os.Open(exe); err == nil {
			io.Copy(h, f)
			f.Close()
		}
	}
	h.Write(page())
	return hex.EncodeToString(h.Sum(nil))[:16]
})

var exit = os.Exit // replaced in tests

// handleQuit stops the server so a newer one can take its place. Only the launcher asks: the custom
// header can't be sent by another website without a CORS preflight, which this server never allows.
func handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Drift-Quit") != "1" || (r.Header.Get("Origin") != "" && !allowedOrigins[r.Header.Get("Origin")]) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
	logf("quitting: a newer Drift is starting")
	go func() { time.Sleep(100 * time.Millisecond); exit(0) }()
}

func handleFocus(w http.ResponseWriter, r *http.Request) {
	// Only the game page itself may ask; a browser always sends Origin on cross-site POSTs.
	if o := r.Header.Get("Origin"); o != "" && !allowedOrigins[o] {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		Sid string `json:"sid"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
	mu.Lock()
	s, ok := sessions[req.Sid]
	var term Term
	project := "?"
	if ok {
		term, project = s.term, s.project
	}
	mu.Unlock()
	result := "unknown session"
	if ok {
		result = focusTerminal(term)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"result": result})
	logf("focus %s: %s", project, result)
}

func handleEvent(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	w.WriteHeader(http.StatusNoContent)
	go processEvent(body) // answer the hook at once; reading the transcript can take a moment
}

func processEvent(body []byte) {
	var h map[string]any
	if json.Unmarshal(body, &h) != nil || h == nil {
		return
	}
	term := cleanTerm(h["_drift_term"])
	delete(h, "_drift_term")
	kind := classify(h)
	if kind == "" {
		return
	}
	project := filepath.Base(strings.TrimRight(strings.ReplaceAll(str(h, "cwd"), `\`, "/"), "/"))
	if project == "." || project == "/" || project == "" {
		project = "Claude"
	}
	sid := str(h, "session_id")
	if sid == "" {
		sid = "unknown"
	}
	mu.Lock()
	s, known := sessions[sid]
	wasWorking := known && s.state == "working"
	if kind == "ended" {
		delete(sessions, sid)
	} else {
		sessions[sid] = &session{state: kind, project: project, term: term}
	}
	mu.Unlock()

	if kind == "working" || kind == "idle" || kind == "ended" {
		// Status only. Tool calls come often, so tell the page only when this session's working state changed.
		if (kind == "working") == wasWorking {
			return
		}
		broadcast(map[string]any{"kind": kind, "sid": sid, "project": project, "working": workingCount()})
	} else {
		broadcast(map[string]any{
			"kind": kind, "sid": sid, "project": project, "session": sessionName(h),
			"message": eventMessage(kind, h), "working": workingCount(),
		})
	}
	logf("%s: %s", project, kind)
}

func streamEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := make(chan []byte, 64)
	mu.Lock()
	clients[ch] = true
	mu.Unlock()
	defer func() {
		mu.Lock()
		delete(clients, ch)
		mu.Unlock()
	}()
	hello, _ := json.Marshal(map[string]any{"kind": "hello", "working": workingCount(), "build": buildID()})
	fmt.Fprintf(w, "data: %s\n\n", hello)
	flusher.Flush()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case data := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", data)
		case <-ping.C:
			io.WriteString(w, ": ping\n\n")
		}
		flusher.Flush()
	}
}

func serve(openBrowser bool) {
	ln, err := net.Listen("tcp", host+":"+port)
	if err != nil {
		fmt.Printf("Port %s is busy; Drift is probably already running at %s\n", port, baseURL)
		openURL(baseURL)
		os.Exit(0)
	}
	fmt.Printf("Drift running at %s  (Ctrl+C to stop)\n", baseURL)
	if openBrowser && !openURL(baseURL) {
		fmt.Printf("Open %s in your browser\n", baseURL)
	}
	http.Serve(ln, http.HandlerFunc(handler))
}

// ---------- launching ----------

func serverRunning() bool {
	resp, err := noProxy.Get(baseURL + "/")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// launch starts the server detached (it outlives the Claude session) unless it is running, then opens it.
func launch() {
	restarted := false
	if serverRunning() {
		if runningBuild() == buildID() {
			if openURL(baseURL) {
				fmt.Printf("Drift was already running; opened %s\n", baseURL)
			} else {
				fmt.Printf("Drift is running at %s\n", baseURL)
			}
			return
		}
		if !stopServer() {
			fmt.Printf("An older Drift is running at %s and wouldn't stop; quit it (or log out) and run this again\n", baseURL)
			return
		}
		restarted = true
	}
	exe, err := os.Executable()
	if err == nil {
		cmd := exec.Command(exe) // stdin/stdout/stderr default to the null device
		cmd.SysProcAttr = detachAttr()
		if err = cmd.Start(); err == nil {
			cmd.Process.Release()
		}
	}
	for i := 0; i < 30 && err == nil; i++ {
		time.Sleep(100 * time.Millisecond)
		if serverRunning() {
			if restarted {
				fmt.Printf("Drift was updated; restarted it at %s\n", baseURL)
			} else {
				fmt.Printf("Drift started at %s\n", baseURL)
			}
			return
		}
	}
	fmt.Printf("Drift failed to start; try running %s directly\n", exe)
}

// runningBuild is the build of the server already running, or "" for one too old to say.
func runningBuild() string {
	resp, err := noProxy.Get(baseURL + "/version")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var v struct {
		Build string `json:"build"`
	}
	json.NewDecoder(resp.Body).Decode(&v)
	return v.Build
}

// stopServer asks the running server to quit and waits until the port is free.
func stopServer() bool {
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/quit", nil)
	req.Header.Set("X-Drift-Quit", "1")
	if resp, err := noProxy.Do(req); err == nil {
		resp.Body.Close()
	}
	for i := 0; i < 30; i++ {
		time.Sleep(100 * time.Millisecond)
		if ln, err := net.Listen("tcp", host+":"+port); err == nil {
			ln.Close()
			return true
		}
	}
	return false
}

func isWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.Contains(strings.ToLower(string(b)), "microsoft")
}

// start launches a program without waiting for it. False when it can't be started.
func start(name string, args ...string) bool {
	cmd := exec.Command(name, args...)
	if cmd.Start() != nil {
		return false
	}
	go cmd.Wait()
	return true
}

// openURL opens u in the default browser on any OS. False when there is no browser to open.
func openURL(u string) bool {
	if b := os.Getenv("BROWSER"); b != "" { // the usual override, a list of commands
		for _, c := range filepath.SplitList(b) {
			if f := strings.Fields(c); len(f) > 0 && start(f[0], append(f[1:], u)...) {
				return true
			}
		}
		return false
	}
	switch {
	case runtime.GOOS == "darwin":
		return start("open", u)
	case runtime.GOOS == "windows":
		return start("rundll32", "url.dll,FileProtocolHandler", u)
	case isWSL(): // the browser lives on the Windows side
		return start("wslview", u) || start("explorer.exe", u)
	case os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "":
		return false // no desktop
	default:
		return start("xdg-open", u) || start("gio", "open", u)
	}
}
