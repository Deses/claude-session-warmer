# Claude Session Warmer

[![CI](https://github.com/Deses/claude-session-warmer/actions/workflows/ci.yml/badge.svg)](https://github.com/Deses/claude-session-warmer/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Deses/claude-session-warmer)](https://github.com/Deses/claude-session-warmer/releases/latest)

A [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) plugin that starts your Claude five-hour sessions on a daily schedule, and only pings when nothing else would start them.

<img width="1200" height="1250" alt="image" src="https://github.com/user-attachments/assets/fe787971-4a7c-4245-906a-1eddd1b9239e" />

## Why

A Claude subscription's usage window starts with the first message and resets five hours later. If the window is already running when you sit down to work, it resets sooner, and you get more usable sessions out of your day.

[claude-keep-rolling](https://github.com/265866/claude-keep-rolling) does this by pinging every account right after every reset, around the clock. This plugin pings less:

- **You choose when the day starts and how many sessions it has.** For example, 08:00 with 4 sessions, so it doesn't ping if you are asleep.
- **Real traffic counts.** If you're working through the proxy when a window ends, your own request opens the next one and the plugin stays quiet. It only pings when the window ended and nothing real happened within a grace period.

## How it works

For each account, every day:

1. **At the start time** it pings to open the first session (unless one is already running).
2. **When a session ends** it waits for the grace period (10 minutes by default).
   - If a real request through the proxy opened a new session in that time, it does nothing.
   - Otherwise it pings.
3. **After the planned number of sessions** it stops until the next day's start time.

The plan ends at start + sessions x 5h, for example 08:00 + 4 x 5h = 04:00 the next day. Each grace period that passes before a ping can push the end a little later.

Real traffic comes from CLIProxyAPI's usage records, so each account is tracked on its own. Session end times come from the rate-limit headers in Claude's replies when present, and are estimated as five hours after the first request when not.

## Status page

The plugin adds **Claude Session Warmer** to the Management Center sidebar. From there you can:

- Set the default plan for every account: on/off, first session time, number of sessions, grace period.
- Override any of those per account, or switch an account off. Blank fields use the default.
- See each account's current session, when it will ping next and why, its weekly usage and the result of its last ping.
- Ping an account right away.
- Choose the model, prompt and time zone used for pings.

The page reuses the management key the Management Center remembers. If you logged in without **Remember password**, it asks for the key and keeps it for the current tab only.

## Install

Requires CLIProxyAPI v8 with plugins enabled.

1. Download `claude-session-warmer_<version>_<os>_<arch>.zip` for your platform from the releases page. Builds exist for Linux, macOS and Windows, each on amd64 and arm64.
2. Unzip the library (`.so`, `.dylib` or `.dll`) into `plugins/<os>/<arch>/` in the CLIProxyAPI working directory, for example `plugins/linux/amd64/`.
3. Enable it in `config.yaml`:

   ```yaml
   plugins:
     enabled: true
     configs:
       claude-session-warmer:
         enabled: true
         timezone: Europe/Madrid   # blank: the host's time zone
   ```

4. Restart CLIProxyAPI.

## Configuration

Everything can be set from the status page. The same settings in `config.yaml`:

```yaml
claude-session-warmer:
  enabled: true
  model: claude-haiku-5-5            # model used for pings
  prompt: hi                         # message sent with each ping
  timezone: Europe/Madrid            # time zone for start times; blank: the host's
  defaults:                          # every account, including ones added later
    enabled: true
    start: "09:00"                   # HH:MM, 24-hour
    sessions: 4                      # 1 to 4
    grace_minutes: 10                # 0 to 120
  accounts:                          # per-account overrides, keyed by account ID
    <account-id>:
      start: "07:30"
      sessions: 3
    <other-account-id>:
      enabled: false
```

A field missing from an account's block uses the default. Pings ask for a normal short reply and declare no tools. Each one logs the five-hour reset Anthropic reported.

## Details

- **No pings at night.** No session is opened after the plan's latest start: start + (sessions - 1) x 5h + sessions x grace. With 08:00, 4 sessions and 10 minutes of grace, that's 23:40. Sessions lost to a failed ping or a restart are not made up later.
- **Restarts.** State is kept in memory only. After a restart the plugin watches for real traffic for one grace period before pinging.
- **Weekly limit.** If an account's weekly limit is used up, it isn't pinged again until just after the weekly reset.
- **Failed pings.** Retried after 15 minutes, or after CLIProxyAPI's cooldown for that account if that's later.
- **Disabled accounts and API keys.** Accounts disabled in CLIProxyAPI are skipped, and so are Claude API keys. Only subscription logins are warmed.

## Build

Needs Go 1.26 or later and [zig](https://ziglang.org/), used as the cgo cross-compiler. From Linux or Git Bash:

```sh
.tools/build.sh 0.1.1
```

This runs the tests and writes `dist/claude-session-warmer-v0.1.1.so` for linux/amd64.

## Caveat

Anthropic restricts using subscription logins through third-party tools, and automated pings may put your accounts at risk. Use at your own discretion.

## Credits

Built on the plugin structure of [claude-keep-rolling](https://github.com/265866/claude-keep-rolling) by 265866: the C ABI shim, the host glue and the rate-limit header parsing. MIT licensed, like the original.
