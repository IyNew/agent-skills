# Smart LLM Mode — Reference

When `--llm-url` is configured, regex pattern matching is replaced by AI-powered
analysis. The daemon sends accumulated log lines plus a natural-language
instruction to an LLM endpoint, which decides whether to notify. Staleness
timeout handling still runs locally; the first staleness timeout pauses the
session (marks it inactive) and exits the daemon. Use `watchdog.py start <name>` to resume.

## Configuration Flags

| Flag | Description |
|------|-------------|
| `--llm-url` | OpenAI-compatible chat completions endpoint (e.g. `http://localhost:11434/v1/chat/completions` for ollama, `https://api.openai.com/v1/chat/completions` for OpenAI) |
| `--llm-model` | Model name (e.g. `llama3.2`, `gpt-4o-mini`, `deepseek-chat`) |
| `--llm-key` | API key for the endpoint (omit for local ollama; added as `Authorization: Bearer` header) |
| `--llm-instruction` | Natural-language description of what events should trigger a notification |

## How It Works

1. Daemon reads new log lines on each poll cycle
2. Accumulates last 50 lines as context
3. Sends to LLM as a chat completion:
   - **System**: "You are a log monitoring assistant. The user requested: {instruction}. Decide if notification is needed. Respond ONLY with JSON: {\"decision\": \"notify\"|\"ignore\", \"reason\": \"...\", \"title\": \"...\"}."
   - **User**: "Recent log lines:\n{context}"
4. Parses LLM response; if `decision == "notify"`, sends Bark push
5. Fails safe on LLM errors — no notification, logs the failure

## Examples

**Local ollama (no API key needed):**
```
watchdog.py create training /var/log/training.log \
  --llm-url http://localhost:11434/v1/chat/completions \
  --llm-model llama3.2 \
  --llm-instruction "Notify me when training finishes, loss diverges, or an error occurs"
```

**OpenAI:**
```
watchdog.py create deploy /var/log/deploy.log \
  --llm-url https://api.openai.com/v1/chat/completions \
  --llm-model gpt-4o-mini \
  --llm-key sk-xxxxxxxx \
  --llm-instruction "Notify if deployment fails, rolls back, or any error appears"
```

**Anthropic (via compatible proxy):**
```
watchdog.py create server /var/log/server.log \
  --llm-url https://your-proxy/v1/chat/completions \
  --llm-model claude-3-5-sonnet \
  --llm-key sk-ant-xxxxxxxx \
  --llm-instruction "Alert on 5xx errors, crash dumps, or out-of-memory kills"
```
