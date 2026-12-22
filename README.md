# Keep Awake Frame

An AC-only, Caffeine / Keep Awake-style KDE Plasma system tray applet built specifically for the **Valve Steam Frame** (SteamOS ARM64 / `aarch64`).

## What It Does

- **AC-Power Only Sleep Lock:** Acquires a `systemd-logind` `sleep`-only block inhibitor (`org.freedesktop.login1.Manager.Inhibit`) **only while USB-C AC power is connected** (`/sys/class/power_supply/pm8550b-charger` / `tcpm-source-psy-*`). Unplugging immediately releases the sleep lock so SteamOS sleeps normally on battery and never overheats in a case.
- **True Hardware HMD Backlight Power-Off:** Writes `0` directly to the Steam Frame's physical DSI backlight sysfs node (`/sys/class/backlight/ae94000.dsi.0/brightness`, writable by the `video` group via Valve's stock `99-backlight.rules`). While blanked, a 200 ms guard loop keeps the backlight at `0` even if a strap or cloth accidentally trips the proximity sensor—eliminating LCD image retention, heat, and backlight wear.
- **On-Head Plugged-In Safe:** AC power alone never forces the panels off while you're using the headset. Panels blank only after your chosen idle timeout (1, 5, 10, 15 min, or Never) or when you click **Blank Panels Now**.
- **Intentional Wake Only:** While panels are blanked, **only a keyboard key press or controller/gamepad button press** wakes the panels (via `/dev/input/event*`, readable by the `input` group). Pointer movement, scroll wheel, mouse clicks, and stray proximity triggers are ignored while blanked.
- **100% Stock SteamOS User-Space:** Single static `aarch64` Go binary packaged as an AppImage—no `sudo`, no `pacman`, no `steamos-readonly` unlock, zero external runtime dependencies.

## Tray Controls

- **Left-click:** Toggle Keep Awake on/off.
- **Middle-click:** Blank / Wake HMD panels immediately.
- **Right-click menu:**
  - Live status (AC/Battery, battery %, current backlight level)
  - **Keep Awake on AC** toggle
  - **Blank Panels Now** / **Wake Panels Now**
  - **Panel Idle Timeout** (1m, 5m, 10m, 15m, Never)
  - **Start on Login** (manages `~/.config/autostart/keep-awake-frame.desktop`)
  - **Quit** (cleanly releases the sleep lock and restores panels)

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
