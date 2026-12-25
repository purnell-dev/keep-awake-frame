# Keep Awake Frame

**Keep Awake Frame — for Linux-based HMDs.** A Caffeine / Keep Awake-style utility for Linux-based headsets, first built and tested on the **Valve Steam Frame** (SteamOS ARM64 / `aarch64`), with a small standalone main window plus a KDE system tray icon.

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

All methods below are usable from a Flatpak without a Flathub linter exception. See *Live results on the Steam Frame* below for what each one actually reached on the device.

| Name | Mechanism | Flatpak permission |
|---|---|---|
| `portal` | `org.freedesktop.portal.Inhibit`, flags=4 (Suspend) | none (portals are allowed by default) |
| `portal-idle` | Inhibit portal, flags=8 (Idle) | none |
| `portal-both` | Inhibit portal, flags=12 (Suspend+Idle) | none |
| `screensaver` (default with `portal`: `screensaver,portal`) | `org.freedesktop.ScreenSaver.Inhibit` | `--talk-name=org.freedesktop.ScreenSaver` |
| `pm-inhibit` | `org.freedesktop.PowerManagement.Inhibit` | `--talk-name=org.freedesktop.PowerManagement.Inhibit` |
| `wayland-idle` | Wayland `zwp_idle_inhibit_manager_v1` on the main window (only honoured while the window is visible) | none (`--socket=wayland`) |
| `none` | hold nothing (baseline) | none |

Combine with commas, e.g. `--inhibit portal,screensaver`. `--session-bus ADDRESS` sends the inhibit calls to another session bus (for example the outer Steam session bus at `unix:path=/run/user/1000/bus`), which is useful for testing but not something a Flatpak can rely on.

`org.freedesktop.login1` is intentionally not implemented.

## Live results on the Steam Frame (2026-12-24)

The nested KDE desktop has its own session bus (`/tmp/dbus-…`); the outer Steam session bus is `/run/user/1000/bus`.

| Method (from the nested desktop) | Result |
|---|---|
| `portal` (flags=4) | Held. Shows up in PowerDevil's inhibition list (`('', 'Keep Awake Frame')`). No logind sleep block. |
| `portal-both` (flags=12) | Held. PowerDevil also reports a screen/idle inhibition. No logind sleep block. |
| `pm-inhibit` | Held. Shows up in PowerDevil (`('Keep Awake Frame', 'Keep Awake Frame')`). No logind sleep block. |
| `screensaver` | **Fails**: nothing owns `org.freedesktop.ScreenSaver` on the nested desktop bus. |
| `screensaver` with `--session-bus unix:path=/run/user/1000/bus` | Held by the Steam client, which owns `org.freedesktop.ScreenSaver` on the outer bus. Not visible to nested PowerDevil or logind. Diagnostic only; a Flatpak cannot pick another bus. |

None of these creates a `systemd-inhibit` sleep block. PowerDevil applies new inhibitions about 5 seconds after they are requested.

The Wayland window needs the vendored, patched `go-wayland` in `third_party/go-wayland`: upstream writes the padded length into Wayland string fields, and KWin rejects `wl_registry.bind` for `wl_shm` and `zxdg_decoration_manager_v1` because of it.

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

## Flathub packaging (`dev.purnell.KeepAwakeFrame`)

Zero-exception Flatpak/Flathub packaging lives in `packaging/`:

- `packaging/flathub/dev.purnell.KeepAwakeFrame.yml` — offline Go build (`GOPROXY=off`, `-mod=vendor`) on `org.freedesktop.Platform//26.08` with `org.freedesktop.Sdk.Extension.golang`
- `packaging/dev.purnell.KeepAwakeFrame.desktop`
- `packaging/dev.purnell.KeepAwakeFrame.metainfo.xml`
- `packaging/icons/dev.purnell.KeepAwakeFrame.{svg,png}`
- `docs/screenshot-main.png`

Verified live on the Valve Steam Frame (`aarch64`): holding `org.freedesktop.ScreenSaver` on `/run/user/1000/bus` kept the headset online for 2+ hours with panels blanked (backlight 0) and zero `CSleepController` suspend events.
