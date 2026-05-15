# ha-power

A tiny Windows daemon that exposes the host's power state and a handful of
system sensors to Home Assistant. From HA you get six buttons —

- **Shut down**
- **Reboot**
- **Suspend** (S3)
- **Hibernate** (S4)
- **Lock workstation**
- **Turn off displays**

— and seven sensors:

| Entity | Description |
|---|---|
| `sensor.windows_uptime_<host>` | Seconds since last boot |
| `sensor.windows_last_boot_<host>` | Absolute boot timestamp |
| `sensor.windows_user_<host>` | Active console-session user |
| `sensor.windows_idle_<host>` | Seconds since last keyboard/mouse input |
| `sensor.windows_cpu_<host>` | CPU utilisation (%) |
| `sensor.windows_memory_<host>` | Memory in use (%) |
| `sensor.windows_disk_<host>` | System-drive utilisation (%) |

Authentication goes through your normal HA login page (OAuth 2.0 + PKCE,
RFC 8252 — same pattern as `gh`, `aws sso`). No password handling. No MQTT
broker required: buttons are `input_button` helpers HA creates on first
connect; sensors are pushed via the REST API.

## Install

Download `ha-power.exe` and double-click it. Windows will prompt for
admin (UAC) — the binary is manifested as `requireAdministrator` because
it both writes to `Program Files` and triggers privileged actions
(shutdown, suspend, etc.).

On first launch the executable copies itself to
`C:\Program Files\HA Power\ha-power.exe`, drops a Start-menu shortcut
("HA Power Settings"), and opens the settings page in your default
browser. Subsequent double-clicks of any `ha-power.exe` from outside the
install dir trigger an **in-place update**: the running tray (or
service) is stopped, the binary is replaced, and the new version takes
over.

```sh
# Build locally (cross-compile from Linux is fine).
make           # → bin/ha-power.exe (Windows, GUI subsystem)
make test      # tests against an in-process mock HA
make vet
```

The Makefile uses CGO-free builds, so cross-compiling needs nothing more
than Go 1.21+. The Windows UAC manifest is embedded via a generated
`.syso` (commit it; regenerate with `make manifest` after installing
[`rsrc`](https://github.com/akavel/rsrc)).

## Configure

The settings page lives at `http://127.0.0.1:<random>/` — the port is
written to `%PROGRAMDATA%\HAPower\port.txt` and the Start-menu shortcut
("HA Power Settings") opens it.

1. Enter your Home Assistant URL (e.g. `https://homeassistant.local:8123`).
2. Click **Authorise…** — a new tab opens to HA's login page; approve.
3. Done. The app provisions the `input_button` helpers and starts pushing
   sensor states. Drop any of the entity_ids onto a dashboard.

## Run mode: tray vs service

By default the app runs as an **admin-elevated tray app**, started on
sign-in via the HKCU\Run registry key (toggleable on the settings page).

Toggle **"Install as Windows service"** to switch it to a Windows service
that runs at boot as `LocalSystem`. The service survives sign-out and
fires HA buttons even when no user is logged in. It has no tray icon
(session-0 isolation), so the Start-menu shortcut becomes the way to
re-open settings.

Caveat: **Turn off displays** in service mode is a no-op. Sending
`WM_SYSCOMMAND/SC_MONITORPOWER` from session 0 doesn't reach the user's
desktop windows. The other actions all work fine from the service.

## Layout

```
cmd/ha-power/         entry, three-mode dispatch (bootstrap/tray/service)
internal/bridge/      HA WebSocket glue, button dispatch, sensor push
internal/config/      persistent state in %PROGRAMDATA%\HAPower\
internal/haclient/    OAuth PKCE + WebSocket client + REST helper
internal/installer/   self-copy into Program Files + Start-menu shortcut
internal/logx/        ring buffer + log file
internal/power/       Windows power-state actions (Win32 calls)
internal/service/     Windows-service wrapper (golang.org/x/sys/windows/svc)
internal/settings/    embedded HTML config page on 127.0.0.1
internal/startup/     HKCU\…\Run toggle (tray-mode autostart only)
internal/sysinfo/     uptime / idle / user / CPU / mem / disk readings
internal/tray/        fyne.io/systray icon + menu
```

## What's stored, where

Machine-wide under `%PROGRAMDATA%\HAPower\`:

| File | Contents |
|---|---|
| `config.json` | HA URL, refresh token, client_id, host slug, prefs. |
| `port.txt` | The current settings URL — written on start, deleted on stop. |
| `ha-power.log` | Rolling text log. |

The refresh token grants long-lived access. To revoke, open HA →
profile → **Refresh tokens** / **Long-lived access tokens**, or hit
**Disconnect / reset** in the settings page.

## Design notes

**Why `input_button` instead of MQTT discovery?** Same reasoning as the
sibling `ha-volume` project: HA-owned helpers avoid a broker dependency
and surface natively in any dashboard. `input_button/create` is
idempotent — we ensure each entity on every reconnect.

**Why REST for sensors but WS for buttons?** HA's WS API has no "set
arbitrary sensor state" message — `input_number/set_value` only applies
to helpers, and a sensor isn't a helper. `POST /api/states/<entity_id>`
does the right thing: creates the entity if missing, sets state and
attributes, persists. Buttons go the other way (HA → us) so WS event
subscription is the natural fit.

**Why one binary?** The same code is the installer, the in-place updater,
the tray app, and the service. Dispatch on `os.Args` + `svc.IsWindowsService`
+ "am I in Program Files." Less to maintain, less to download.

**Why no MSI / Inno Setup?** A self-installing single .exe is more
portable for a self-hosted tool — no extra build infrastructure, no
signed-installer overhead, and the same .exe doubles as the updater.

## Tests

`go test ./...` runs the bridge against an in-process mock HA over both
WebSocket and REST. Power and sysinfo are platform-stubbed on Linux so
the test suite is OS-agnostic.
