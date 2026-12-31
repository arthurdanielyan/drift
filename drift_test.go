package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"
	"unicode/utf16"
)

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestClassify(t *testing.T) {
	cases := map[string]string{
		`{"hook_event_name":"UserPromptSubmit"}`:                                       "working",
		`{"hook_event_name":"Stop"}`:                                                   "done",
		`{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion"}`:               "question",
		`{"hook_event_name":"PreToolUse","tool_name":"Bash"}`:                          "",
		`{"hook_event_name":"Notification","notification_type":"permission_prompt"}`:   "input",
		`{"hook_event_name":"Notification","notification_type":"elicitation_dialog"}`:  "input",
		`{"hook_event_name":"Notification","notification_type":"idle_prompt"}`:         "",
		`{"hook_event_name":"Notification","message":"Claude needs your permission"}`:  "input",
		`{"hook_event_name":"Notification","notification_type":null,"message":"perm"}`: "",
		`{"hook_event_name":"PostToolUse","tool_name":"Bash"}`:                         "working",
		`{"hook_event_name":"StopFailure"}`:                                            "done",
		`{"hook_event_name":"Interrupt"}`:                                              "idle",
		`{"hook_event_name":"SessionEnd"}`:                                             "ended",
	}
	for in, want := range cases {
		if got := classify(decode(t, in)); got != want {
			t.Errorf("classify(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestEventMessage(t *testing.T) {
	h := decode(t, `{"tool_input":{"questions":[{"question":"Pick one?"},{"question":"b"},{"question":"c"}]}}`)
	if got := eventMessage("question", h); got != "Pick one? (+2 more)" {
		t.Errorf("got %q", got)
	}
	if got := eventMessage("question", decode(t, `{"tool_input":{}}`)); got != "" {
		t.Errorf("no questions: got %q", got)
	}
	if got := eventMessage("input", decode(t, `{"message":"Allow Bash?"}`)); got != "Allow Bash?" {
		t.Errorf("got %q", got)
	}
}

// The status label's count of working sessions, through the events of two sessions.
func TestWorkingCount(t *testing.T) {
	mu.Lock()
	sessions = map[string]*session{}
	ch := make(chan []byte, 64)
	clients[ch] = true
	mu.Unlock()
	defer func() { mu.Lock(); delete(clients, ch); mu.Unlock() }()

	send := func(sid, event, extra string) {
		processEvent([]byte(`{"session_id":"` + sid + `","cwd":"/w","hook_event_name":"` + event + `"` + extra + `}`))
	}
	// next returns the next event the page got, or nil when there was none.
	next := func() map[string]any {
		select {
		case b := <-ch:
			var m map[string]any
			json.Unmarshal(b, &m)
			return m
		default:
			return nil
		}
	}
	expect := func(step, kind string, working float64) {
		t.Helper()
		m := next()
		if m == nil || m["kind"] != kind || m["working"] != working {
			t.Errorf("%s: page got %v, want kind %q with working %v", step, m, kind, working)
		}
	}
	expectNothing := func(step string) {
		t.Helper()
		if m := next(); m != nil {
			t.Errorf("%s: page should get nothing, got %v", step, m)
		}
	}

	send("A", "UserPromptSubmit", "")
	expect("A starts", "working", 1)
	send("A", "Notification", `,"notification_type":"permission_prompt"`)
	expect("A asks for permission", "input", 0)
	send("B", "UserPromptSubmit", "")
	expect("B starts", "working", 1)
	send("A", "PostToolUse", `,"tool_name":"Bash"`)
	expect("A works on after the answer", "working", 2)
	send("A", "PostToolUse", `,"tool_name":"Read"`)
	expectNothing("A's next tool call changes nothing")
	send("B", "Stop", "")
	expect("B finishes while A still works", "done", 1)
	send("C", "PostToolUse", `,"tool_name":"Edit"`)
	expect("C, started before the game, shows up at its next tool call", "working", 2)
	send("C", "Interrupt", "")
	expect("C is interrupted with Esc", "idle", 1)
	send("A", "SessionEnd", "")
	expect("A's session closes", "ended", 0)
	send("B", "StopFailure", "")
	if m := next(); m == nil || m["kind"] != "done" || m["message"] != "stopped with an API error" {
		t.Errorf("API error: page got %v", m)
	}
}

func TestQuit(t *testing.T) {
	exited := make(chan int, 1)
	exit = func(code int) { exited <- code }
	defer func() { exit = os.Exit }()
	post := func(headers map[string]string) int {
		req := httptest.NewRequest(http.MethodPost, "/quit", nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec.Code
	}
	if code := post(nil); code != http.StatusForbidden {
		t.Errorf("quit without the header: %d, want 403", code)
	}
	if code := post(map[string]string{"X-Drift-Quit": "1", "Origin": "https://evil.example"}); code != http.StatusForbidden {
		t.Errorf("quit from another website: %d, want 403", code)
	}
	select {
	case <-exited:
		t.Fatal("a refused quit stopped the server")
	case <-time.After(200 * time.Millisecond):
	}
	if code := post(map[string]string{"X-Drift-Quit": "1"}); code != http.StatusNoContent {
		t.Errorf("quit from the launcher: %d, want 204", code)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Error("the launcher's quit didn't stop the server")
	}
}

func TestVersion(t *testing.T) {
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/version", nil))
	var v struct{ Build string }
	json.Unmarshal(rec.Body.Bytes(), &v)
	if len(v.Build) != 16 || v.Build != buildID() {
		t.Errorf("/version build = %q, want buildID %q", v.Build, buildID())
	}
}

func TestCleanTerm(t *testing.T) {
	raw := decode(t, `{"os":"linux","tty":"ttys001","tmux_pane":"%1; rm -rf /","tmux":"/tmp/tmux-1/default,99,0",
		"windowid":"12 34","display":":0","kitty_socket":"tcp:evil:1","hyprland":"abc_123",
		"pids":[5,"6",true,1.5,1099511627776,1,77]}`)
	want := Term{OS: "linux", TTY: "ttys001", Tmux: "/tmp/tmux-1/default,99,0", Display: ":0", Hyprland: "abc_123", PIDs: []int{5, 77}}
	if got := cleanTerm(raw); !reflect.DeepEqual(got, want) {
		t.Errorf("cleanTerm = %+v\nwant      %+v", got, want)
	}
	if got := cleanTerm(decode(t, `{"os":"plan9","tty":"ttys001"}`)); !reflect.DeepEqual(got, Term{}) {
		t.Errorf("unknown os kept: %+v", got)
	}
	if got := cleanTerm("not an object"); !reflect.DeepEqual(got, Term{}) {
		t.Errorf("non-object kept: %+v", got)
	}
}

func TestEncodedCommand(t *testing.T) {
	b, err := base64.StdEncoding.DecodeString(encodedCommand("Write-Output 'é ok'"))
	if err != nil {
		t.Fatal(err)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	if got := string(utf16.Decode(u)); got != "Write-Output 'é ok'" {
		t.Errorf("round trip = %q", got)
	}
}
