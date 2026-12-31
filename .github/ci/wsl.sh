#!/bin/sh
# WSL: the Linux binary must notice it runs under WSL and reach Windows PowerShell for "Open terminal".
set -u
cd "$(dirname "$0")/../.."
fail=0
check() { if [ "$2" = "$3" ]; then echo "PASS  $1"; else echo "FAIL  $1: got '$2', want '$3'"; fail=1; fi; }

bin=$(./platform.sh) || { echo "FAIL  platform.sh has no binary for $(uname -s) $(uname -m)"; exit 1; }
where=$("$bin" --where)
echo "$where"
check "--where reports WSL" "$(printf '%s' "$where" | grep -c '"os": "wsl"')" "1"

export DRIFT_PORT=7792
"$bin" --no-open >/tmp/drift.log 2>&1 &
server=$!
sleep 1
curl -s -X POST -d '{"hook_event_name":"Stop","session_id":"wsl","cwd":"/home/me/proj","_drift_term":{"os":"wsl"}}' \
  http://127.0.0.1:$DRIFT_PORT/event
sleep 0.5
r=$(curl -s -X POST -d '{"sid":"wsl"}' http://127.0.0.1:$DRIFT_PORT/focus | sed 's/.*"result":"\([^"]*\)".*/\1/')
echo "focus from WSL: $r"
# No Windows Terminal on the test machine, so "no window found" means PowerShell ran on the Windows side.
case "$r" in
  ok|"no window found") echo "PASS  focus reaches Windows PowerShell" ;;
  *) echo "FAIL  focus should reach Windows PowerShell"; fail=1 ;;
esac
kill $server
cat /tmp/drift.log
exit $fail
