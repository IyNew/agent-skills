# Bark App Setup — Reference

Bark is a free iOS app that delivers custom push notifications. The watchdog
daemon sends alerts through Bark's HTTP API.

## Setup Steps

1. Install **Bark** from the iOS App Store
2. Open the app — the home screen shows your device token (a UUID or hex string)
3. Register the token with watchdog:
   ```
   watchdog.py setup-token <token>
   ```
   This saves to the project's `.watchdogrc` file and sends a test notification.
4. If the test notification fails, check:
   - The app shows "Registered" status (not "Connecting")
   - Token was copied correctly (no extra spaces)
   - Network can reach `api.day.app`

## Self-Hosted Bark

If running your own Bark server, set the environment variable before using watchdog:

```bash
export BARK_SERVER=https://your-server.com
```

Then use the same `setup-token` command with your self-hosted token.

## Token Storage

The token is stored in `.watchdogrc` under the `bark_token` key.
It is shared across all watchdog sessions in the project.
