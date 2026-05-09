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

## Building

From the `scripts/` directory:
```
cd scripts && go build -o watchdog .
```
Requires Go 1.21+. The binary is a single static executable with no dependencies.

## Quick Start

```
./watchdog setup-token <bark-token>
./watchdog create <name> <logfile> [options]
```

## Modes

### Rule-Based (default)

Match new log lines against regex patterns. Detects error keywords, log
staleness, and finished-job markers.

```
./watchdog create build /var/log/build.log --interval 15 --staleness 10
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
./watchdog create training /var/log/training.log 
  --llm-url http://localhost:11434/v1/chat/completions 
  --llm-model llama3.2 
  --llm-instruction "Notify me when accuracy drops below 90% or an error occurs"
```

## Session Management

```
./watchdog list              # Table of sessions (name, status, PID, mode)
./watchdog show <name>       # Full session details
./watchdog start <name>      # Start daemon
./watchdog stop <name>       # Stop daemon (keep config)
./watchdog remove <name>     # Stop + delete session
```

## Detection Details

**Rule-based** — matches lines against `--patterns` (regex, case-insensitive).
Log staleness triggers if the file hasn't been modified for `--staleness`
minutes. When the first staleness is detected, the daemon sends a push
notification with "⏸️ Paused:", marks the session as inactive, and stop the watch daemon.
The session config is preserved — use `./watchdog start <name>` to resume.
Finished markers (`finished`, `completed`, `SUCCESS`, `DONE`) are always
active.

**Smart LLM** — sends the last 50 log lines to `--llm-url` with
`--llm-instruction`. The LLM responds with `{"decision": "notify"|"ignore",
"reason": "...", "title": "..."}`. Only Bark-notifies when the LLM says
"notify". Fails safe on LLM errors.

## Config File

All config is stored in a single `.watchdogrc` file (JSON format) in the
project directory. You can override with `--config <path>` or the
`WATCHDOG_CONFIG` environment variable.

Config location precedence:
1. `--config <path>` CLI flag
2. `WATCHDOG_CONFIG` env variable
3. `./.watchdogrc` (project root)
4. `~/.watchdog/sessions.json` (fallback)

The daemon log (`watchdog-daemon.log`) is written alongside the config file.

## Agent Prompting

If the user says "watch this log" or "monitor this file" without specifying
settings, prompt them for the required information:

- **Session name** — a short identifier (e.g. "build", "training")
- **Log file path** — absolute or relative path to the file
- **Detection mode** — rule-based (regex) or smart LLM
- **Bark token** — if not already configured

Ask one question at a time rather than dumping all questions at once.

## Reference

- [LLM Mode Configuration](references/llm-mode.md)
- [Bark App Setup](references/bark-setup.md)
