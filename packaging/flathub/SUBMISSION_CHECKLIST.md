# Flathub Submission Checklist — Keep Awake Frame (`dev.purnell.KeepAwakeFrame`)

## Pre-Push Checklist (Run After Primary Bot Confirms Accounts Are Ready)

1. **Make upstream repo public** (currently `PRIVATE`):
   - `gh repo edit purnell-dev/keep-awake-frame --visibility public --accept-visibility-change-consequences`
   - Flathub's buildbot requires public HTTPS access to clone the repo and fetch the screenshot at `https://raw.githubusercontent.com/purnell-dev/keep-awake-frame/v3.0.0/docs/screenshot-main.png`.
2. **Merge `v3-window-zero-exception` into `main` and push**:
   - `git checkout main && git merge --ff-only v3-window-zero-exception && git push origin main`
3. **Tag `v3.0.0` and push the tag**:
   - `git tag -a v3.0.0 -m "Keep Awake Frame v3.0.0" && git push origin v3.0.0`
   - Grab the exact 40-char commit SHA: `git rev-parse v3.0.0^{commit}`
4. **Update `commit:` in `packaging/flathub/dev.purnell.KeepAwakeFrame.yml`**:
   - Replace `REPLACE_WITH_V3_0_0_COMMIT_SHA` with the 40-char commit SHA from step 3.
5. **Fork `flathub/flathub` and open the submission PR against `new-pr`**:
   - Branch off `flathub/flathub`'s `new-pr` branch (e.g. `dev.purnell.KeepAwakeFrame`).
   - Add `dev.purnell.KeepAwakeFrame.yml` at the root of that branch (do **not** restrict arches in `flathub.json` so both `x86_64` and `aarch64` build automatically).
   - Open the PR targeting `flathub/flathub` branch `new-pr` using the PR description template below.
6. **Domain verification (after PR merge / in Flathub Developer Portal)**:
   - `https://purnell.dev` is served via GitHub Pages behind Cloudflare and already returns HTTP 200.
   - Publish the verification token from the Flathub Developer Portal at `https://purnell.dev/.well-known/org.flathub.VerifiedApps.txt` to verify `dev.purnell.KeepAwakeFrame`.

---

## Flathub PR Description Template

**Title:** `Add dev.purnell.KeepAwakeFrame`

**Body:**

### Description
Keep Awake Frame is a lightweight keep-awake utility for Linux-based head-mounted displays (HMDs) such as the Valve Steam Frame, as well as standard Linux desktops. It prevents automatic system sleep while plugged into AC power (with Auto, Always on, and Off modes) using standard sandbox-friendly sleep inhibition and zero Flathub policy exceptions.

- **App ID:** `dev.purnell.KeepAwakeFrame`
- **Homepage / Source:** https://github.com/purnell-dev/keep-awake-frame
- **License:** MIT
- **Architectures:** `x86_64` and `aarch64` (pure Go, `CGO_ENABLED=0`, vendored dependencies for offline builds)

### Standalone Window & Desktop Compliance
- Normal interactive launch opens a full standalone GUI main window (pure-Go Wayland client with X11/XWayland fallback) showing live status, AC/battery power, inhibitor state, mode selector, and controls. It is **not** a tray-only app.
- Optional system tray integration is provided via `org.kde.StatusNotifierWatcher`.

### Sandbox Permissions (`finish-args`) — Zero Policy Exceptions
- `--share=ipc` + `--socket=wayland` + `--socket=fallback-x11`: standard Wayland GUI with X11/XWayland fallback.
- `--talk-name=org.freedesktop.ScreenSaver`: required so the app can call `org.freedesktop.ScreenSaver.Inhibit` on sessions where Steam or the desktop environment owns `org.freedesktop.ScreenSaver` (for example, SteamOS/Steam Frame VR mode). Also uses `org.freedesktop.portal.Inhibit` by default (no extra permission needed).
- `--talk-name=org.kde.StatusNotifierWatcher`: optional system tray icon alongside the main window.
- `--system-talk-name=org.freedesktop.UPower`: read-only AC power and battery status for Auto (AC only) mode.
- Does **not** request `org.freedesktop.login1`, filesystem access, or network access.

### AI-Assisted Development Disclosure
Portions of this application and its packaging were written with AI coding assistance, reviewed and live-tested on target hardware (Valve Steam Frame running SteamOS `aarch64` and Linux `x86_64`) by the author.

### Submission Checklist
- [x] I have read the [Flathub submission requirements](https://docs.flathub.org/docs/for-app-authors/requirements).
- [x] The application builds offline (`GOPROXY=off`, vendored Go modules).
- [x] All `finish-args` require zero Flathub policy exceptions.
- [x] AppStream MetaInfo includes valid `desktop-application` metadata, `oars-1.1` content rating, license, release notes, and screenshot.
