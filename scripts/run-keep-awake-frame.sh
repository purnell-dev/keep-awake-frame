#!/bin/sh
# Launcher for Linux-based HMD desktops (e.g. the Steam Frame): starts Keep Awake Frame hidden in the
# tray. Left-click the tray icon (or run this script again) to open the window.
# Pass --show to open the window right away.
exec "$HOME/Desktop/KeepAwakeFrame-aarch64.AppImage" --appimage-extract-and-run --minimized "$@"
