package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Modes
const (
	ModeAuto   = "auto"   // keep awake only while on AC power (UPower)
	ModeAlways = "always" // keep awake regardless of power source
	ModeOff    = "off"    // never inhibit sleep
)

type Config struct {
	Mode         string `json:"mode"`
	StartOnLogin bool   `json:"start_on_login"`
	// StartHidden makes the login autostart entry launch with --minimized
	// (tray only). Interactive launches from the app menu always open the window.
	StartHidden bool `json:"start_hidden"`

	// Legacy v1 field, migrated on load.
	Enabled *bool `json:"enabled,omitempty"`
}

func Default() Config {
	return Config{Mode: ModeAuto, StartHidden: true}
}

func configDir() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return dir
}

func configPath() string {
	return filepath.Join(configDir(), "keep-awake-frame", "config.json")
}

func autostartPath() string {
	return filepath.Join(configDir(), "autostart", "keep-awake-frame.desktop")
}

func validMode(m string) bool {
	return m == ModeAuto || m == ModeAlways || m == ModeOff
}

func Load() Config {
	cfg := Default()
	if data, err := os.ReadFile(configPath()); err == nil {
		_ = json.Unmarshal(data, &cfg)
	}
	if !validMode(cfg.Mode) {
		cfg.Mode = ModeAuto
		if cfg.Enabled != nil && !*cfg.Enabled {
			cfg.Mode = ModeOff
		}
	}
	cfg.Enabled = nil
	cfg.StartOnLogin = IsAutostartEnabled()
	return cfg
}

func Save(cfg Config) error {
	cfg.Enabled = nil
	p := configPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(data, '\n'), 0o644)
}

func IsAutostartEnabled() bool {
	_, err := os.Stat(autostartPath())
	return err == nil
}

func SetAutostart(enable bool) error { return SetAutostartHidden(enable, false) }

// SetAutostartHidden writes or removes the login autostart entry. When hidden is
// true the entry passes --minimized so login starts in the tray only.
func SetAutostartHidden(enable bool, hidden bool) error {
	p := autostartPath()
	if !enable {
		err := os.Remove(p)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	desktop := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Keep Awake Frame\nComment=Keep Linux-based HMDs such as the Steam Frame awake while the headset panels are blanked\nGenericName=Keep-awake utility for Linux-based HMDs\nExec=%s%s\nIcon=keep-awake-frame\nTerminal=false\nCategories=Utility;System;\nX-KDE-autostart-after=panel\n", resolveLauncherExec(), minimizedArg(hidden))
	return os.WriteFile(p, []byte(desktop), 0o644)
}

func resolveLauncherExec() string {
	home, _ := os.UserHomeDir()
	launcher := filepath.Join(home, "Desktop", "run-keep-awake-frame.sh")
	if _, err := os.Stat(launcher); err == nil {
		return launcher
	}
	if appImage := os.Getenv("APPIMAGE"); appImage != "" {
		return appImage + " --appimage-extract-and-run"
	}
	if exe, err := os.Executable(); err == nil {
		return exe
	}
	return launcher
}

func minimizedArg(hidden bool) string {
	if hidden {
		return " --minimized"
	}
	return ""
}
