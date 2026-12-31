#!/bin/sh
# "Open terminal" on a real X11 desktop: xterm windows under a window manager on a virtual screen.
# Needs xvfb, openbox, xterm, xdotool, wmctrl and tmux.
set -u
cd "$(dirname "$0")/../.."
R=$PWD
fail=0
check() { if [ "$2" = "$3" ]; then echo "PASS  $1"; else echo "FAIL  $1: got '$2', want '$3'"; fail=1; fi; }

export DISPLAY=:99
Xvfb :99 -screen 0 1280x800x24 >/dev/null 2>&1 &
sleep 1
openbox >/dev/null 2>&1 &
sleep 1
bin=$("$R/platform.sh")
"$bin" --no-open >/tmp/drift.log 2>&1 &
sleep 1

focus() { curl -s -X POST -d "{\"sid\":\"$1\"}" http://127.0.0.1:7777/focus | sed 's/.*"result":"\([^"]*\)".*/\1/'; }
active() { xdotool getactivewindow getwindowpid 2>/dev/null; }
post() { curl -s -X POST -d "$1" http://127.0.0.1:7777/event; }

# A Claude session stand-in: report a Stop event through the plugin's hook, then stay open.
cat > /tmp/session.sh <<EOF
#!/bin/sh
printf '{"hook_event_name":"Stop","session_id":"%s","cwd":"/w"}' "\$1" | "$R/hook.sh"
sleep 600
EOF
chmod +x /tmp/session.sh

xterm -title A -e /tmp/session.sh A &
A=$!
sleep 1.5
xterm -title B -e sh -c 'unset WINDOWID; exec /tmp/session.sh B' &   # B: found through the process tree
B=$!
sleep 1.5

check "xterm B is in front before the test" "$(active)" "$B"
check "focus A (window id) answers" "$(focus A)" "ok"
check "  and A is in front" "$(active)" "$A"
check "focus B (process tree) answers" "$(focus B)" "ok"
check "  and B is in front" "$(active)" "$B"

sudo mv /usr/bin/xdotool /usr/bin/xdotool.off
check "focus A with wmctrl only" "$(focus A)" "ok"
sudo mv /usr/bin/xdotool.off /usr/bin/xdotool
check "  and A is in front" "$(active)" "$A"
sudo mv /usr/bin/xdotool /usr/bin/xdotool.off
check "focus B with wmctrl only" "$(focus B)" "ok"
sudo mv /usr/bin/xdotool.off /usr/bin/xdotool
check "  and B is in front" "$(active)" "$B"

sudo mv /usr/bin/xdotool /usr/bin/xdotool.off
sudo mv /usr/bin/wmctrl /usr/bin/wmctrl.off
check "focus with neither tool explains why" "$(focus A)" "install xdotool or wmctrl so Drift can bring the terminal forward"
sudo mv /usr/bin/xdotool.off /usr/bin/xdotool
sudo mv /usr/bin/wmctrl.off /usr/bin/wmctrl

# tmux: session T runs in a tmux pane inside xterm C; tmux then moves to another window and B is raised
xterm -title C -e tmux new-session -s s1 /tmp/session.sh T &
C=$!
sleep 2
tmux new-window -t s1 "sleep 600"
focus B >/dev/null
check "tmux shows the other window before the test" "$(tmux display -p -t s1 '#{window_index}')" "1"
check "focus T (inside tmux) answers" "$(focus T)" "ok"
check "  and tmux switched back to T's window" "$(tmux display -p -t s1 '#{window_index}')" "0"
check "  and xterm C is in front" "$(active)" "$C"

post '{"hook_event_name":"Stop","session_id":"W","cwd":"/w","_drift_term":{"os":"linux","wayland":"wayland-0","pids":[1234]}}'
post '{"hook_event_name":"Stop","session_id":"N","cwd":"/w","_drift_term":{"os":"linux","pids":[1234]}}'
post '{"hook_event_name":"Stop","session_id":"X","cwd":"/w","_drift_term":{"os":"linux","tmux_pane":"%1; touch /tmp/pwned","windowid":"12 34","display":":99","pids":[5]}}'
sleep 0.5
check "GNOME/KDE on Wayland explains why" "$(focus W)" "this Wayland desktop doesn't let apps bring windows forward"
check "no desktop explains why" "$(focus N)" "no desktop session recorded"
focus X >/dev/null
check "a command hidden in the hook's report never runs" "$([ -e /tmp/pwned ] && echo ran || echo not run)" "not run"

echo "--- server log"; cat /tmp/drift.log
exit $fail
