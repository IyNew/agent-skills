---
name: general-watchdog
description: >
  Monitor log files in the background with push notifications. Deploy watchdog
  daemons that tail log files, detect unusual events (errors, stuck, paused,
  finished jobs), and send alerts via the Bark iOS app. Supports rule-based
  pattern matching and LLM-powered smart detection. Use when the user asks to
  "watch a log file", "monitor logs", "notify me when errors appear in X",
  "set up a watchdog for Y", "alert me when a job finishes or fails",
  "tail this log and push me alerts", or any request involving background
  log monitoring with push notifications.
---

# General Watchdog

Monitor log files in the background. Get push notifications on your phone when
errors, timeouts, or job completions happen. Two detection modes:
**rule-based** (regex patterns) and **smart LLM** (AI decides what matters).

## Quick Start

```
watchdog.py setup-token <bark-token>
watchdog.py create <name> <logfile> [options]
```

## Modes

### Rule-Based (default)

Match new log lines against regex patterns. Detects error keywords, log
staleness, and finished-job markers.

```
watchdog.py create build /var/log/build.log --interval 15 --staleness 10
```

| Flag | Default | Description |
|------|---------|-------------|
| `--interval` | 30 | Poll interval in seconds |
| `--staleness` | 5 | Minutes of inactivity before "stuck" alert |
| `--patterns` | ERROR,FATAL,Exception,Traceback,FAILED,CRITICAL | Comma-separated regex |

### Smart LLM Mode

Define in plain language what warrants a notification. The daemon sends log
snippets to an LLM which decides whether to notify. See
[references/llm-mode.md](references/llm-mode.md).

```
watchdog.py create training /var/log/training.log \
  --llm-url http://localhost:11434/v1/chat/completions \
  --llm-model llama3.2 \
  --llm-instruction "Notify me when accuracy drops below 90% or an error occurs"
```

## Session Management

```
watchdog.py list              # Table of sessions (name, status, PID, mode)
watchdog.py show <name>       # Full session details
watchdog.py start <name>      # Start daemon
watchdog.py stop <name>       # Stop daemon (keep config)
watchdog.py remove <name>     # Stop + delete session
```

## Detection Details

**Rule-based** — matches lines against `--patterns` (regex, case-insensitive).
Log staleness triggers if the file hasn't been modified for `--staleness`
minutes. Finished markers (`finished`, `completed`, `SUCCESS`, `DONE`) are
always active.

**Smart LLM** — sends the last 50 log lines to `--llm-url` with
`--llm-instruction`. The LLM responds with `{"decision": "notify"|"ignore",
"reason": "...", "title": "..."}`. Only Bark-notifies when the LLM says
"notify". Fails safe on LLM errors.

## Files

All data under `~/.watchdog/`:
- `sessions.json` — Bark token and all session configs
- `daemon.log` — Daemon activity log

## Reference

- [LLM Mode Configuration](references/llm-mode.md)
- [Bark App Setup](references/bark-setup.md)
