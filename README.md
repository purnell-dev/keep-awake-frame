# Keep Awake Frame

A Caffeine / Keep Awake-style utility for the **Valve Steam Frame** (SteamOS ARM64 / `aarch64`) with a small standalone main window plus a KDE system tray icon.

**v3 — main window + tray, still no `org.freedesktop.login1`.**

## Main window

- Shows the current status (keeping awake / paused on battery / off), power source and battery %, the sleep-inhibitor state per method, and the selected method.
- **Mode** selector: **Auto (AC only)** / **Always on** / **Off**.
- **Start on login** and **Start hidden in tray (autostart / launcher)** checkboxes.
- **Hide to tray** and **Quit** buttons. Closing the window (title-bar X) hides it to the tray instead of quitting.
- The window is drawn by a pure-Go Wayland client (falls back to X11/XWayland), so the binary stays static and needs no toolkit libraries.

### When the window opens

| Launch | Window |
|---|---|
| App menu / desktop icon / Discover (interactive) | **Opens** — the app is a normal standalone GUI app |
| `--minimized` (autostart entry, `run-keep-awake-frame.sh`) | Starts hidden in the tray |
| Launching again while it is already running | Opens the running instance's window (`--minimized` keeps it hidden) |

`--show` forces the window open. `--minimized` only affects startup; clicking the tray icon always opens the window.

## Tray

- **Left-click:** show/hide the main window.
- **Right-click menu:** Show/Hide Window, live status, Auto / Always on / Off, Start on Login, Start Hidden in Tray, Quit.

## Sleep-inhibit methods (`--inhibit`, or `KEEP_AWAKE_INHIBIT`)

All methods below are usable from a Flatpak without a Flathub linter exception. None of them is proven yet to stop the Steam Frame's own suspend; that needs a live test on the Frame.

| Name | Mechanism | Flatpak permission |
|---|---|---|
| `portal` (default, same as v2) | `org.freedesktop.portal.Inhibit`, flags=4 (Suspend) | none (portals are allowed by default) |
| `portal-idle` | Inhibit portal, flags=8 (Idle) | none |
| `portal-both` | Inhibit portal, flags=12 (Suspend+Idle) | none |
| `screensaver` | `org.freedesktop.ScreenSaver.Inhibit` | `--talk-name=org.freedesktop.ScreenSaver` |
| `pm-inhibit` | `org.freedesktop.PowerManagement.Inhibit` | `--talk-name=org.freedesktop.PowerManagement.Inhibit` |
| `wayland-idle` | Wayland `zwp_idle_inhibit_manager_v1` on the main window (only honoured while the window is visible) | none (`--socket=wayland`) |
| `none` | hold nothing (baseline) | none |

Combine with commas, e.g. `--inhibit portal,screensaver`. `--session-bus ADDRESS` sends the inhibit calls to another session bus (for example the outer Steam session bus at `unix:path=/run/user/1000/bus`), which is useful for testing but not something a Flatpak can rely on.

`org.freedesktop.login1` is intentionally not implemented.

## Modes

| Mode | Behavior |
|---|---|
| **Auto (keep awake only on AC)** (default) | Holds the inhibitor only while UPower reports `OnBattery = false`. |
| **Always On** | Holds the inhibitor regardless of power source. |
| **Off** | Never inhibits. |

If UPower cannot be queried, Auto mode does not inhibit.

Config: `~/.config/keep-awake-frame/config.json` (`mode`, `start_hidden`). Autostart entry: `~/.config/autostart/keep-awake-frame.desktop`.

## Building the ARM64 AppImage

```bash
./scripts/build-appimage.sh
```

Produces `release/KeepAwakeFrame-aarch64.AppImage`.

## Running on Steam Frame

SteamOS ships `fusermount3` rather than FUSE2 `fusermount`, so launch through the wrapper script, which starts hidden in the tray:

```sh
#!/bin/sh
exec "$HOME/Desktop/KeepAwakeFrame-aarch64.AppImage" --appimage-extract-and-run --minimized "$@"
```
