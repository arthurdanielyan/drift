---
name: drift
description: Launch the Drift game to play while Claude works
disable-model-invocation: true
allowed-tools: Bash(${CLAUDE_PLUGIN_ROOT}/launch.sh)
---

!`${CLAUDE_PLUGIN_ROOT}/launch.sh`

Tell the user the result above in one short line. Do nothing else.
