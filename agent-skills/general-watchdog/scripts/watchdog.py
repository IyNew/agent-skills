#!/usr/bin/env python3
"""
Watchdog - Log file monitoring with Bark push notifications.

Supports two detection modes:
  1. Rule-based: Match new lines against regex patterns + staleness detection
  2. Smart LLM: Send accumulated lines to an OpenAI-compatible LLM endpoint
     for AI-powered analysis and notification decisions.

Subcommands:
  setup-token  Save Bark token and send test notification
  create       Create a new watchdog session
  remove       Remove a watchdog session
  list         List all watchdog sessions
  start        Start daemon for a session
  stop         Stop daemon for a session
  show         Show session details
  daemon       Internal: run daemon polling loop
"""

import argparse
import hashlib
import json
import os
import re
import signal
import subprocess
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

_CONFIG_PATH: Path | None = None  # set by resolve_config()


def resolve_config(config_arg: str | None = None) -> Path:
    global _CONFIG_PATH
    if config_arg:
        _CONFIG_PATH = Path(os.path.abspath(config_arg))
    elif "WATCHDOG_CONFIG" in os.environ:
        _CONFIG_PATH = Path(os.path.abspath(os.environ["WATCHDOG_CONFIG"]))
    else:
        local = Path.cwd() / ".watchdogrc"
        _CONFIG_PATH = local if local.exists() else Path.home() / ".watchdog" / "sessions.json"
    _CONFIG_PATH.parent.mkdir(parents=True, exist_ok=True)
    return _CONFIG_PATH


def get_config_path() -> Path:
    global _CONFIG_PATH
    if _CONFIG_PATH is None:
        _CONFIG_PATH = resolve_config()
    return _CONFIG_PATH


def get_daemon_log_path() -> Path:
    return get_config_path().parent / "watchdog-daemon.log"


DEFAULT_PATTERNS = ["ERROR", "FATAL", "Exception", "Traceback", "FAILED", "CRITICAL"]
DEFAULT_FINISHED = ["finished", "completed", "SUCCESS", "DONE"]
DEFAULT_INTERVAL = 30
DEFAULT_STALENESS = 5  # minutes

# ---------------------------------------------------------------------------
# Logging
# ---------------------------------------------------------------------------


def log(msg: str) -> None:
    """Append a timestamped message to the daemon log file."""
    ts = datetime.now().strftime("%Y-%m-%d %H:%M:%S")
    try:
        with open(get_daemon_log_path(), "a") as f:
            f.write(f"[{ts}] {msg}\n")
    except OSError:
        pass  # nowhere to log the logging failure


# ---------------------------------------------------------------------------
# Config persistence
# ---------------------------------------------------------------------------


def load_config() -> dict:
    """Load config from *sessions.json*.  Returns a sensible default on error."""
    if get_config_path().exists():
        try:
            return json.loads(get_config_path().read_text())
        except (json.JSONDecodeError, OSError):
            pass
    return {"bark_token": "", "sessions": {}}


def save_config(config: dict) -> None:
    """Atomically write *config* to *sessions.json*."""
    get_config_path().parent.mkdir(parents=True, exist_ok=True)
    tmp = get_config_path().with_suffix(".tmp")
    tmp.write_text(json.dumps(config, indent=2, ensure_ascii=False))
    tmp.rename(get_config_path())


def pause_session(name: str) -> None:
    """Mark a session as inactive, keep config so user can restart."""
    config = load_config()
    if name in config.get("sessions", {}):
        s = config["sessions"][name]
        s["pid"] = None
        s["active"] = False
        config["sessions"][name] = s
        save_config(config)
        log(f"[{name}] Session paused (staleness)")
    else:
        log(f"[{name}] Session already absent: (staleness)")


# ---------------------------------------------------------------------------
# Bark push notifications
# ---------------------------------------------------------------------------


def send_bark(token: str, title: str, body: str) -> bool:
    """Send a push notification through the Bark API.

    Returns ``True`` when the server accepts the request.
    """
    url = f"https://api.day.app/{token}/"
    payload = json.dumps(
        {"title": title, "body": body, "sound": "minuet"}, ensure_ascii=False
    ).encode("utf-8")
    req = urllib.request.Request(
        url,
        data=payload,
        headers={"Content-Type": "application/json; charset=utf-8"},
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            return resp.status == 200
    except (urllib.error.URLError, urllib.error.HTTPError, OSError) as exc:
        log(f"Bark notification failed: {exc}")
        return False


# ---------------------------------------------------------------------------
# Process helpers
# ---------------------------------------------------------------------------


def is_alive(pid: int) -> bool:
    """Check whether *pid* refers to a running process."""
    if pid is None or pid <= 0:
        return False
    try:
        os.kill(pid, 0)
        return True
    except (OSError, ProcessLookupError):
        return False


def kill_process(pid: int) -> bool:
    """Terminate *pid* gracefully (SIGTERM), then forcefully (SIGKILL).

    Returns ``True`` if the process is no longer running when the function
    returns.
    """
    if not is_alive(pid):
        return True
    try:
        os.kill(pid, signal.SIGTERM)
        # give it up to 5&nbsp;s to exit
        for _ in range(50):
            time.sleep(0.1)
            if not is_alive(pid):
                return True
        os.kill(pid, signal.SIGKILL)
        return True
    except OSError:
        return False


# ---------------------------------------------------------------------------
# Daemon — Rule-based mode
# ---------------------------------------------------------------------------


def _daemon_rule_based(name: str, session: dict, token: str) -> None:
    """Run the rule-based monitoring loop forever (until killed)."""
    logfile = session["logfile"]
    interval = session.get("interval", DEFAULT_INTERVAL)
    staleness = session.get("staleness_minutes", DEFAULT_STALENESS)
    patterns = session.get("patterns", list(DEFAULT_PATTERNS))

    regexes = [re.compile(p, re.IGNORECASE) for p in patterns]
    finished_regexes = [re.compile(p, re.IGNORECASE) for p in DEFAULT_FINISHED]

    file_pos: int = 0
    notified_hashes: set[str] = set()
    staleness_notified = False
    finished_notified = False

    log(f"[{name}] Daemon started (rule-based) — interval={interval}s  "
        f"staleness={staleness}min  patterns={patterns}")
    send_bark(token, f"\U0001f7e2 Watchdog started: {name}", f"Monitoring {logfile} every {interval}s")
    log(f"[{name}] Startup notification sent")

    while True:
        try:
            # --- staleness check ------------------------------------------------
            try:
                mtime = os.path.getmtime(logfile)
                age_minutes = (time.time() - mtime) / 60.0
                if age_minutes > staleness and not staleness_notified:
                    title = f"\u23f8\ufe0f Paused: {name}"
                    body = (
                        f"Log file not modified in {age_minutes:.1f} minutes "
                        f"(threshold: {staleness} min)"
                    )
                    send_bark(token, title, body)
                    log(f"[{name}] Staleness pause triggered: {body}")
                    pause_session(name)
                    return
                elif age_minutes <= staleness:
                    staleness_notified = False
            except OSError as exc:
                log(f"[{name}] Cannot stat logfile: {exc}")

            # --- read new lines -------------------------------------------------
            new_lines: list[str] = []
            try:
                with open(logfile, "r") as f:
                    # detect truncation / log rotation
                    if f.tell() > 0 and f.tell() < file_pos:
                        log(f"[{name}] Log truncated/rotated, resetting position")
                        file_pos = 0
                    f.seek(file_pos)
                    new_lines = f.readlines()
                    file_pos = f.tell()
            except (OSError, FileNotFoundError) as exc:
                log(f"[{name}] Cannot read logfile: {exc}")

            # --- match lines ----------------------------------------------------
            for line in new_lines:
                raw = line.rstrip("\n\r")
                h = hashlib.md5(raw.encode()).hexdigest()
                if h in notified_hashes:
                    continue

                # finished patterns
                for fr in finished_regexes:
                    if fr.search(raw):
                        if not finished_notified:
                            title = f"\u2705 Finished: {name}"
                            send_bark(token, title, raw[:200])
                            log(f"[{name}] Finished notification: {raw[:200]}")
                            finished_notified = True
                        notified_hashes.add(h)
                        break

                # error patterns
                for r in regexes:
                    if r.search(raw):
                        title = f"\u26a0\ufe0f Alert: {name}"
                        send_bark(token, title, raw[:200])
                        log(f"[{name}] Alert: {raw[:200]}")
                        notified_hashes.add(h)
                        break

            # limit size of the dedup set
            if len(notified_hashes) > 10_000:
                notified_hashes = set(list(notified_hashes)[-5_000:])

            time.sleep(interval)

        except Exception as exc:
            log(f"[{name}] Daemon error: {exc}")
            time.sleep(interval)


# ---------------------------------------------------------------------------
# Daemon — LLM-powered mode
# ---------------------------------------------------------------------------


def _daemon_llm(name: str, session: dict, token: str) -> None:
    """Run the LLM-powered monitoring loop forever (until killed)."""
    logfile = session["logfile"]
    interval = session.get("interval", DEFAULT_INTERVAL)
    staleness = session.get("staleness_minutes", DEFAULT_STALENESS)
    llm_url = session["llm_url"]
    llm_model = session.get("llm_model", "")
    llm_key = session.get("llm_key", "")
    llm_instruction = session.get(
        "llm_instruction", "Notify me of any issues in the logs."
    )

    file_pos: int = 0
    staleness_notified = False

    log(f"[{name}] Daemon started (LLM mode) — interval={interval}s  "
        f"staleness={staleness}min  model={llm_model or '(not set)'}")
    send_bark(token, f"\U0001f7e2 Watchdog started: {name}", f"Monitoring {logfile} every {interval}s")
    log(f"[{name}] Startup notification sent")

    while True:
        try:
            # --- staleness check (same as rule-based) ---------------------------
            try:
                mtime = os.path.getmtime(logfile)
                age_minutes = (time.time() - mtime) / 60.0
                if age_minutes > staleness and not staleness_notified:
                    title = f"\u23f8\ufe0f Paused: {name}"
                    body = (
                        f"Log file not modified in {age_minutes:.1f} minutes "
                        f"(threshold: {staleness} min)"
                    )
                    send_bark(token, title, body)
                    log(f"[{name}] Staleness pause triggered: {body}")
                    pause_session(name)
                    return
                elif age_minutes <= staleness:
                    staleness_notified = False
            except OSError as exc:
                log(f"[{name}] Cannot stat logfile: {exc}")

            # --- read new lines -------------------------------------------------
            new_lines: list[str] = []
            try:
                with open(logfile, "r") as f:
                    if f.tell() > 0 and f.tell() < file_pos:
                        log(f"[{name}] Log truncated/rotated, resetting position")
                        file_pos = 0
                    f.seek(file_pos)
                    new_lines = f.readlines()
                    file_pos = f.tell()
            except (OSError, FileNotFoundError) as exc:
                log(f"[{name}] Cannot read logfile: {exc}")

            if new_lines:
                context = "".join(new_lines[-50:]).strip()
                if context:
                    system_prompt = (
                        f"You are a log monitoring assistant. "
                        f"The user has requested: {llm_instruction}. "
                        f"Analyze the log lines below and decide if the user "
                        f"needs to be notified. "
                        f'Respond ONLY with JSON: '
                        f'{{"decision": "notify"|"ignore", '
                        f'"reason": "...", "title": "..."}}. '
                        f"No other text."
                    )
                    payload = {
                        "model": llm_model,
                        "messages": [
                            {"role": "system", "content": system_prompt},
                            {"role": "user", "content": f"Recent log lines:\n{context}"},
                        ],
                    }
                    body_bytes = json.dumps(
                        payload, ensure_ascii=False
                    ).encode("utf-8")
                    headers = {"Content-Type": "application/json; charset=utf-8"}
                    if llm_key:
                        headers["Authorization"] = f"Bearer {llm_key}"

                    req = urllib.request.Request(
                        llm_url,
                        data=body_bytes,
                        headers=headers,
                        method="POST",
                    )

                    try:
                        with urllib.request.urlopen(req, timeout=30) as resp:
                            raw = resp.read().decode("utf-8")
                            response_data = json.loads(raw)
                            content = (
                                response_data.get("choices", [{}])[0]
                                .get("message", {})
                                .get("content", "{}")
                            )
                        # handle potential markdown code fences
                        content = content.strip()
                        if content.startswith("```"):
                            lines = content.splitlines()
                            content = "\n".join(
                                l for l in lines if not l.strip().startswith("```")
                            ).strip()

                        decision = json.loads(content)
                        if decision.get("decision") == "notify":
                            llm_title = decision.get(
                                "title", f"LLM Alert: {name}"
                            )
                            llm_reason = decision.get("reason", context[:200])
                            send_bark(token, llm_title, llm_reason)
                            log(
                                f"[{name}] LLM notified: "
                                f"{llm_title} \u2014 {llm_reason[:150]}"
                            )
                        else:
                            log(
                                f"[{name}] LLM ignored: "
                                f"{decision.get('reason', 'no reason')[:100]}"
                            )

                    except (
                        urllib.error.URLError,
                        urllib.error.HTTPError,
                        OSError,
                        json.JSONDecodeError,
                        KeyError,
                    ) as exc:
                        log(f"[{name}] LLM call failed: {exc}")
                        # fail safe — do not notify

            time.sleep(interval)

        except Exception as exc:
            log(f"[{name}] Daemon error: {exc}")
            time.sleep(interval)


# ---------------------------------------------------------------------------
# CLI commands
# ---------------------------------------------------------------------------


def cmd_setup_token(token: str) -> None:
    """Persist the Bark token and send a test notification."""
    config = load_config()
    config["bark_token"] = token
    save_config(config)
    print(f"\u2713 Bark token saved to {str(get_config_path())}")
    print("  Sending test notification\u2026")

    ok = send_bark(
        token,
        "\U0001f514 Watchdog Test",
        "Your Bark token is working! Watchdog is ready to monitor.",
    )
    if ok:
        print("  \u2713 Test notification sent successfully!")
    else:
        print("  \u2717 Failed to send test notification \u2014 check your token.")
        sys.exit(1)


def cmd_create(
    name: str,
    logfile: str,
    interval: int,
    staleness: int,
    patterns: str | None,
    llm_url: str | None,
    llm_model: str | None,
    llm_key: str | None,
    llm_instruction: str | None,
) -> None:
    """Create a new watchdog session and spawn its daemon."""
    config = load_config()

    if name in config["sessions"]:
        print(
            f"\u2717 Session {name!r} already exists. "
            f"Use 'remove' first or pick a different name."
        )
        sys.exit(1)

    resolved = os.path.abspath(logfile)
    if not os.path.isfile(resolved):
        print(f"\u2717 Log file does not exist: {resolved}")
        sys.exit(1)

    session: dict = {
        "logfile": resolved,
        "interval": interval,
        "staleness_minutes": staleness,
        "pid": None,
        "active": False,
        "created_at": datetime.now(timezone.utc).isoformat(),
    }

    if llm_url:
        if not llm_instruction:
            print("\u2717 --llm-instruction is required when --llm-url is set")
            sys.exit(1)
        session["llm_url"] = llm_url
        session["llm_model"] = llm_model or ""
        session["llm_key"] = llm_key or ""
        session["llm_instruction"] = llm_instruction
        session["patterns"] = []
    else:
        session["llm_url"] = ""
        session["llm_model"] = ""
        session["llm_key"] = ""
        session["llm_instruction"] = ""
        session["patterns"] = (
            [p.strip() for p in patterns.split(",")]
            if patterns
            else list(DEFAULT_PATTERNS)
        )

    config["sessions"][name] = session
    save_config(config)

    mode = "LLM" if llm_url else "Rule-based"
    print(f"\u2713 Session {name!r} created")
    print(f"  Logfile:   {resolved}")
    print(f"  Interval:  {interval}s")
    print(f"  Staleness: {staleness} min")
    print(f"  Mode:      {mode}")

    _start_daemon(name, session, config)


def cmd_remove(name: str) -> None:
    """Remove a session and kill its daemon."""
    config = load_config()

    if name not in config["sessions"]:
        print(f"\u2717 Session {name!r} not found")
        sys.exit(1)

    session = config["sessions"][name]
    pid = session.get("pid")
    if pid and is_alive(pid):
        print(f"  Stopping daemon (PID {pid})\u2026")
        kill_process(pid)

    del config["sessions"][name]
    save_config(config)
    print(f"\u2713 Session {name!r} removed")


def cmd_list() -> None:
    """Display a table of all configured sessions."""
    config = load_config()
    sessions = config.get("sessions", {})

    if not sessions:
        print("No watchdog sessions configured.")
        return

    # column sizing
    name_w = max(len(n) for n in sessions) + 2
    name_w = max(name_w, 12)

    header = (
        f"{'Name':<{name_w}}  {'Logfile':<42}  {'Status':<6}  "
        f"{'PID':<7}  {'Interval':<9}  {'Mode':<8}"
    )
    print(header)
    print("-" * len(header))

    for sname, s in sorted(sessions.items()):
        pid = s.get("pid")
        alive = bool(pid and is_alive(pid))
        status = "\U0001f7e2" if alive else "\U0001f534"
        pid_str = str(pid) if alive else "-"
        mode = "LLM" if s.get("llm_url") else "Rule"
        lf = s.get("logfile", "?")
        lf_short = (lf[:39] + "\u2026") if len(lf) > 42 else lf
        iv = f"{s.get('interval', DEFAULT_INTERVAL)}s"

        print(
            f"{sname:<{name_w}}  {lf_short:<42}  {status:<6}  "
            f"{pid_str:<7}  {iv:<9}  {mode:<8}"
        )


def _start_daemon(name: str, session: dict, config: dict) -> None:
    """Spawn a daemon subprocess for *session* and update the config."""
    script = os.path.abspath(__file__)

    try:
        daemon_log_handle = open(str(get_daemon_log_path()), "a")
        proc = subprocess.Popen(
            [sys.executable, script, "--config", str(get_config_path()), "daemon", name],
            start_new_session=True,
            stdout=daemon_log_handle,
            stderr=subprocess.STDOUT,
        )
    except OSError as exc:
        print(f"  \u2717 Failed to start daemon: {exc}")
        sys.exit(1)

    session["pid"] = proc.pid
    session["active"] = True
    config["sessions"][name] = session
    save_config(config)
    print(f"  \u2713 Daemon started (PID {proc.pid})")


def cmd_start(name: str) -> None:
    """Start (or restart) the daemon for an existing session."""
    config = load_config()

    if name not in config["sessions"]:
        print(f"\u2717 Session {name!r} not found")
        sys.exit(1)

    session = config["sessions"][name]
    pid = session.get("pid")
    if pid and is_alive(pid):
        print(f"  Daemon already running (PID {pid})")
        return

    _start_daemon(name, session, config)


def cmd_stop(name: str) -> None:
    """Stop the daemon for a session."""
    config = load_config()

    if name not in config["sessions"]:
        print(f"\u2717 Session {name!r} not found")
        sys.exit(1)

    session = config["sessions"][name]
    pid = session.get("pid")
    if pid and is_alive(pid):
        print(f"  Stopping daemon (PID {pid})\u2026")
        kill_process(pid)
        session["pid"] = None
        session["active"] = False
        config["sessions"][name] = session
        save_config(config)
        print("  \u2713 Daemon stopped")
    else:
        print("  Daemon not running")


def cmd_show(name: str) -> None:
    """Print detailed information about a session."""
    config = load_config()

    if name not in config["sessions"]:
        print(f"\u2717 Session {name!r} not found")
        sys.exit(1)

    s = config["sessions"][name]
    pid = s.get("pid")
    alive = bool(pid and is_alive(pid))
    mode = "Smart LLM" if s.get("llm_url") else "Rule-based"

    print(f"Session:  {name}")
    print(f"  Logfile:     {s.get('logfile', '?')}")
    print(f"  Interval:    {s.get('interval', DEFAULT_INTERVAL)} s")
    print(f"  Staleness:   {s.get('staleness_minutes', DEFAULT_STALENESS)} min")
    print(f"  Mode:        {mode}")
    active_status = "\U0001f7e2 Yes" if alive else "\U0001f534 No"
    print(f"  Active:      {active_status}")
    print(f"  PID:         {pid if alive else '-'}")
    print(f"  Created:     {s.get('created_at', '?')}")

    if mode == "Rule-based":
        pats = s.get("patterns", [])
        print(f"  Patterns:    {', '.join(pats) if pats else '(none)'}")
    else:
        print(f"  LLM URL:     {s.get('llm_url', '')}")
        print(f"  LLM Model:   {s.get('llm_model', '')}")
        key_hidden = (
            s.get("llm_key", "")[:6] + "\u2026" if s.get("llm_key") else "(not set)"
        )
        print(f"  LLM Key:     {key_hidden}")
        print(f"  Instruction: {s.get('llm_instruction', '')}")


def cmd_daemon(name: str) -> None:
    """Internal entry point: run the daemon loop for *name*."""
    config = load_config()

    if name not in config["sessions"]:
        log(f"[{name}] Session not found in config")
        sys.exit(1)

    session = config["sessions"][name]
    token = config.get("bark_token", "")
    if not token:
        log(f"[{name}] No Bark token configured")
        sys.exit(1)

    if session.get("llm_url"):
        _daemon_llm(name, session, token)
    else:
        _daemon_rule_based(name, session, token)


# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------


def _build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="watchdog",
        description=(
            "Monitor log files for errors, staleness, or job completion "
            "and send push notifications via Bark."
        ),
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    parser.add_argument("--config", help="Path to watchdog config file (default: ./.watchdogrc)")
    sub = parser.add_subparsers(dest="command", help="Available subcommands")

    # setup-token
    p = sub.add_parser("setup-token", help="Save Bark token and send test notification")
    p.add_argument("token", help="Bark push notification token (from the Bark app)")

    # create
    p = sub.add_parser("create", help="Create a new watchdog session")
    p.add_argument("name", help="Unique session name")
    p.add_argument("logfile", help="Path to the log file to monitor")
    p.add_argument(
        "--interval",
        type=int,
        default=DEFAULT_INTERVAL,
        help=f"Polling interval in seconds (default: {DEFAULT_INTERVAL})",
    )
    p.add_argument(
        "--staleness",
        type=int,
        default=DEFAULT_STALENESS,
        help=f"Staleness threshold in minutes (default: {DEFAULT_STALENESS})",
    )
    p.add_argument(
        "--patterns",
        default=None,
        help=(
            "Comma-separated regex patterns for error detection "
            f"(default: {','.join(DEFAULT_PATTERNS)})"
        ),
    )
    p.add_argument("--llm-url", help="OpenAI-compatible LLM endpoint URL")
    p.add_argument(
        "--llm-model",
        help="LLM model name (e.g. llama3.2, gpt-4, claude-3-opus)",
    )
    p.add_argument("--llm-key", help="API key for the LLM endpoint")
    p.add_argument(
        "--llm-instruction",
        help=(
            "Natural-language description of what events should trigger "
            "a notification (required when --llm-url is set)"
        ),
    )

    # remove
    p = sub.add_parser("remove", help="Remove a watchdog session and kill its daemon")
    p.add_argument("name", help="Session name")

    # list
    sub.add_parser("list", help="List all watchdog sessions")

    # start
    p = sub.add_parser("start", help="Start daemon for an existing session")
    p.add_argument("name", help="Session name")

    # stop
    p = sub.add_parser("stop", help="Stop daemon for a session")
    p.add_argument("name", help="Session name")

    # show
    p = sub.add_parser("show", help="Show detailed session information")
    p.add_argument("name", help="Session name")

    # daemon (internal)
    p = sub.add_parser("daemon", help="(internal) Run daemon polling loop")
    p.add_argument("name", help="Session name")

    return parser


def main() -> None:
    parser = _build_parser()
    args = parser.parse_args()
    resolve_config(config_arg=args.config)

    if not args.command:
        parser.print_help()
        sys.exit(1)

    # dispatch ----------------------------------------------------------------
    if args.command == "setup-token":
        cmd_setup_token(args.token)
    elif args.command == "create":
        cmd_create(
            name=args.name,
            logfile=args.logfile,
            interval=args.interval,
            staleness=args.staleness,
            patterns=args.patterns,
            llm_url=args.llm_url,
            llm_model=args.llm_model,
            llm_key=args.llm_key,
            llm_instruction=args.llm_instruction,
        )
    elif args.command == "remove":
        cmd_remove(args.name)
    elif args.command == "list":
        cmd_list()
    elif args.command == "start":
        cmd_start(args.name)
    elif args.command == "stop":
        cmd_stop(args.name)
    elif args.command == "show":
        cmd_show(args.name)
    elif args.command == "daemon":
        cmd_daemon(args.name)


if __name__ == "__main__":
    main()
