package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type Config struct {
	Enabled            bool `json:"enabled"`
	IdleTimeoutMinutes int  `json:"idle_timeout_minutes"` // 0 means Never
	StartOnLogin       bool `json:"start_on_login"`
}

func Default() Config {
	return Config{
		Enabled:            true,
		IdleTimeoutMinutes: 5,
		StartOnLogin:       false,
	}
}

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "keep-awake-frame", "config.json")
}

func autostartPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "autostart", "keep-awake-frame.desktop")
}

func Load() Config {
	cfg := Default()
	data, err := os.ReadFile(configPath())
	if err == nil {
		_ = json.Unmarshal(data, &cfg)
	}
	cfg.StartOnLogin = IsAutostartEnabled()
	return cfg
}

func Save(cfg Config) error {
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

func SetAutostart(enable bool) error {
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

	execCmd := resolveLauncherExec()
	desktop := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Keep Awake Frame\nComment=Keep Steam Frame KDE desktop awake on AC power with HMD panels off\nExec=%s\nIcon=keep-awake-frame\nTerminal=false\nCategories=Utility;System;\nX-KDE-autostart-after=panel\n", execCmd)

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
