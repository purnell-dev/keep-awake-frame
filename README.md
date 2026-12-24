# Keep Awake Frame

A Caffeine / Keep Awake-style KDE Plasma system tray applet for the **Valve Steam Frame** (SteamOS ARM64 / `aarch64`).

**v2 — Flathub-clean, portal-only design.**

## What It Does

- **Sleep lock through the sandboxed Inhibit portal:** Calls `org.freedesktop.portal.Inhibit.Inhibit("", 4, {"reason": "Keep Awake Frame"})` on the session bus. Flag `4` is **Suspend only**; the Idle flag (`8`) is deliberately *not* requested, so SteamVR's own idle / off-head standby is free to turn the HMD panels off while the system itself stays awake.
- **AC detection through UPower:** Reads the `OnBattery` property of `org.freedesktop.UPower` on the system bus (plus battery percentage/state from UPower's DisplayDevice). No `/sys` reads.
- **No hardware poking:** v2 removes all `org.freedesktop.login1` calls, all `/sys/class/backlight` writes, and all `/dev/input/event*` reading. Panel blanking and wake are left entirely to SteamVR / SteamOS.
- **100% Stock SteamOS User-Space:** Single static `aarch64` Go binary packaged as an AppImage—no `sudo`, no `pacman`, no `steamos-readonly` unlock.

## Modes

| Mode | Behavior |
|---|---|
| **Auto (keep awake only on AC)** (default) | Holds the portal suspend inhibitor only while UPower reports `OnBattery = false`. Unplugging releases it so SteamOS sleeps normally on battery. |
| **Always On** | Holds the inhibitor regardless of power source. |
| **Off** | Never inhibits. |

If UPower cannot be queried, Auto mode does not inhibit (fails safe toward normal sleep).

## Tray Controls

- **Left-click:** Toggle between Off and Auto.
- **Right-click menu:**
  - Live status (mode, whether sleep is blocked, battery %)
  - **Auto (keep awake only on AC)** / **Always On** / **Off**
  - **Start on Login** (manages `~/.config/autostart/keep-awake-frame.desktop`)
  - **Quit Keep Awake Frame** (closes the portal request, releasing the inhibitor)

Config lives in `~/.config/keep-awake-frame/config.json` (`{"mode": "auto"|"always"|"off"}`). A v1 config with `"enabled": false` is migrated to `off`.

## Flatpak / Flathub Permissions (planned manifest)

```
--socket=wayland
--socket=fallback-x11
--system-talk-name=org.freedesktop.UPower
```

- The Inhibit portal (`org.freedesktop.portal.Desktop`) is reachable by default inside the sandbox; no `--talk-name` for portals is needed (and Flathub's linter rejects explicit portal talk-names).
- `--system-talk-name=org.freedesktop.UPower` is not flagged by `flatpak-builder-lint`.
- No `--system-talk-name=org.freedesktop.login1`, no `/sys` or `/dev/input` filesystem access, no `--device=all`.

## Building the ARM64 AppImage

```bash
./scripts/build-appimage.sh
```

Produces `release/KeepAwakeFrame-aarch64.AppImage`.

## Running on Steam Frame

SteamOS ships `fusermount3` rather than FUSE2 `fusermount`, so launch the AppImage via the included wrapper script (`scripts/run-keep-awake-frame.sh`):

```sh
#!/bin/sh
exec "$HOME/Desktop/KeepAwakeFrame-aarch64.AppImage" --appimage-extract-and-run "$@"
```

The app uses `DBUS_SESSION_BUS_ADDRESS` from its environment. On the Frame's nested KDE desktop that is the nested Plasma session bus (`unix:path=/tmp/dbus-…`), which is where the KDE `xdg-desktop-portal` and the tray watcher live, so launch it from the desktop session (the wrapper / autostart entry does this).

## Checking the inhibitor

The portal inhibitor is brokered by `xdg-desktop-portal-kde` → PowerDevil, so it shows up in PowerDevil's PolicyAgent rather than in `systemd-inhibit --list`:

```sh
busctl --user get-property org.kde.Solid.PowerManagement /org/kde/Solid/PowerManagement/PolicyAgent org.kde.Solid.PowerManagement.PolicyAgent ActiveInhibitions
```

An active entry looks like `"sleep" "" "Keep Awake Frame" "block"`.
