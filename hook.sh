#!/bin/sh
# Forward a Claude Code hook event (JSON on stdin) to the Drift game, using the binary for this
# OS and CPU (macOS, Linux, Windows via Git Bash, WSL). Silent and harmless when the game isn't running.
bin=$("$(dirname "$0")/platform.sh") || exit 0
exec "$bin" --hook
