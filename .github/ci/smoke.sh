#!/bin/sh
# Smoke test of the shipped binary for this OS and CPU, run through the same scripts the plugin runs.
# Runs on macOS, Linux and Windows (Git Bash).
set -u
cd "$(dirname "$0")/../.."
fail=0
ok() { echo "PASS  $1"; }
bad() { echo "FAIL  $1"; fail=1; }
has() { printf '%s' "$1" | grep -q -- "$2"; }

export DRIFT_PORT=7790
URL="http://127.0.0.1:$DRIFT_PORT"
case "$(uname -s)" in
  Darwin) want=mac; export BROWSER=true ;;
  Linux) want=linux; export BROWSER=true ;;
  *) want=windows; export BROWSER="cmd /c exit" ;;   # a browser command that does nothing
esac

bin=$(./platform.sh) || { bad "platform.sh has no binary for $(uname -s) $(uname -m)"; exit 1; }
ok "platform.sh picked $bin"

where=$("$bin" --where)
echo "$where"
if has "$where" "\"os\": \"$want\""; then ok "--where reports os $want"; else bad "--where should report os $want"; fi
if [ "$want" = windows ]; then
  me=$(cat /proc/$$/winpid)                      # this shell's Windows process id
  if printf '%s\n' "$where" | grep -Eq "^ +$me,?\$"; then ok "Windows process tree reaches this shell ($me)"
  else bad "Windows process tree should contain this shell ($me)"; fi
elif [ "$want" = linux ]; then
  if printf '%s\n' "$where" | grep -Eq "^ +$$,?\$"; then ok "Linux process tree reaches this shell ($$)"
  else bad "Linux process tree should contain this shell ($$)"; fi
fi

out=$(./launch.sh); echo "$out"
if has "$out" "Drift started"; then ok "launch.sh starts the server"; else bad "launch.sh should start the server"; fi
out=$(./launch.sh); echo "$out"
if has "$out" "already running"; then ok "launch.sh sees it already running"; else bad "launch.sh should see it running"; fi
if curl -s "$URL/" | grep -q "<canvas"; then ok "the game page is served"; else bad "the game page should be served"; fi

# An update: the same binary with a changed page is a newer build, and its launcher replaces the running server.
upd=$(mktemp -d)
mkdir "$upd/dist" && cp "$bin" "$upd/dist/" && cp platform.sh launch.sh "$upd/"
{ cat index.html; echo '<!-- ci update -->'; } > "$upd/index.html"
before=$(curl -s "$URL/version")
out=$("$upd/launch.sh"); echo "$out"
if has "$out" "was updated"; then ok "an update restarts the running server"; else bad "an update should restart the running server"; fi
after=$(curl -s "$URL/version")
if has "$after" '"build"' && [ "$after" != "$before" ]; then ok "the new build is now serving"; else bad "the new build should serve: $before -> $after"; fi
if curl -s "$URL/" | grep -q "ci update"; then ok "with the updated page"; else bad "the updated page should be served"; fi

events=$(mktemp)
curl -s -N -m 5 "$URL/events" > "$events" &
reader=$!
sleep 1
printf '{"hook_event_name":"Stop","session_id":"ci-done","cwd":"/work/proj"}' | ./hook.sh \
  && ok "hook.sh exits 0" || bad "hook.sh should exit 0"
printf '{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","session_id":"ci-q","cwd":"/w","tool_input":{"questions":[{"question":"Pick one?"},{"question":"b"}]}}' | ./hook.sh
printf '{"hook_event_name":"Notification","notification_type":"idle_prompt","session_id":"ci-idle","cwd":"/w"}' | ./hook.sh
sleep 1

r=$(curl -s -X POST -d '{"sid":"ci-done"}' "$URL/focus")
echo "focus on a CI session (no real terminal here): $r"
if has "$r" '"result"'; then ok "focus answers"; else bad "focus should answer"; fi
r=$(curl -s -X POST -d '{"sid":"nope"}' "$URL/focus")
if has "$r" "unknown session"; then ok "focus on an unknown session"; else bad "unknown session: got $r"; fi
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Origin: https://evil.example' -d '{"sid":"ci-done"}' "$URL/focus")
if [ "$code" = 403 ]; then ok "other websites get 403"; else bad "other websites should get 403, got $code"; fi

wait $reader
cat "$events"
grep -q '"sid":"ci-done"' "$events" && ok "the page got the done event" || bad "the page should get the done event"
grep -q 'Pick one? (+1 more)' "$events" && ok "the page got the question" || bad "the page should get the question"
grep -q 'ci-idle' "$events" && bad "idle notifications should be ignored" || ok "idle notifications are ignored"
rm -f "$events"

# stop only the server this test started: the one listening on its port
if [ "$want" = windows ]; then
  pid=$(netstat -ano | awk -v p=":$DRIFT_PORT" '$2 ~ p"$" && $4 == "LISTENING" { print $5; exit }')
  [ -n "$pid" ] && taskkill //F //PID "$pid" >/dev/null
elif command -v lsof >/dev/null; then
  kill $(lsof -ti "tcp:$DRIFT_PORT" -sTCP:LISTEN)
else
  fuser -k "$DRIFT_PORT/tcp" >/dev/null 2>&1
fi
sleep 1
rm -rf "$upd"
start=$(date +%s)
printf '{"hook_event_name":"Stop","session_id":"x","cwd":"/w"}' | ./hook.sh && ok "hook.sh exits 0 with the game closed" || bad "hook.sh should exit 0 with the game closed"
[ $(( $(date +%s) - start )) -le 3 ] && ok "and returns quickly" || bad "hook.sh took too long with the game closed"

exit $fail
