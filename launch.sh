#!/bin/sh
# Start Drift detached unless it is already running, then open it in the browser.
bin=$("$(dirname "$0")/platform.sh") || { echo "Drift has no build for $(uname -s) $(uname -m)."; exit 1; }
exec "$bin" --launch
