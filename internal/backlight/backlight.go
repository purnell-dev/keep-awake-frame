package backlight

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	sysBacklight      = "/sys/class/backlight"
	preferredDevice   = "ae94000.dsi.0"
	defaultRestorePct = 50
)

type Controller struct {
	mu              sync.Mutex
	deviceName      string
	brightnessPath  string
	actualPath      string
	maxBrightness   int
	savedBrightness int
	blanked         bool
	available       bool
}

func New() *Controller {
	c := &Controller{}
	c.discover()
	return c
}

func (c *Controller) discover() {
	candidates := []string{preferredDevice}
	if entries, err := os.ReadDir(sysBacklight); err == nil {
		for _, e := range entries {
			if e.Name() != preferredDevice {
				candidates = append(candidates, e.Name())
			}
		}
	}

	for _, name := range candidates {
		dir := filepath.Join(sysBacklight, name)
		bPath := filepath.Join(dir, "brightness")
		mPath := filepath.Join(dir, "max_brightness")
		aPath := filepath.Join(dir, "actual_brightness")

		f, err := os.OpenFile(bPath, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		_ = f.Close()

		maxB := readInt(mPath, 459)
		if maxB <= 0 {
			maxB = 459
		}
		curB := readInt(bPath, 0)

		c.deviceName = name
		c.brightnessPath = bPath
		c.actualPath = aPath
		c.maxBrightness = maxB
		if curB > 0 {
			c.savedBrightness = curB
		} else {
			c.savedBrightness = (maxB * defaultRestorePct) / 100
		}
		c.available = true
		return
	}
}

func (c *Controller) Available() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.available
}

func (c *Controller) DeviceName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deviceName
}

func (c *Controller) MaxBrightness() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.maxBrightness
}

func (c *Controller) CurrentBrightness() int {
	c.mu.Lock()
	path := c.brightnessPath
	avail := c.available
	c.mu.Unlock()
	if !avail {
		return -1
	}
	return readInt(path, -1)
}

func (c *Controller) IsBlanked() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.blanked
}

// ObserveUnblanked records the current nonzero brightness so we can restore it on wake.
func (c *Controller) ObserveUnblanked() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.available || c.blanked {
		return
	}
	if cur := readInt(c.brightnessPath, 0); cur > 0 {
		c.savedBrightness = cur
	}
}

// Blank powers off the HMD backlight by writing 0 to sysfs brightness.
func (c *Controller) Blank() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.available {
		return fmt.Errorf("no writable backlight device found")
	}
	if cur := readInt(c.brightnessPath, 0); cur > 0 {
		c.savedBrightness = cur
	}
	c.blanked = true
	return os.WriteFile(c.brightnessPath, []byte("0\n"), 0o644)
}

// EnforceBlank ensures brightness stays 0 while blanked (guards against stray proximity triggers).
func (c *Controller) EnforceBlank() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.available || !c.blanked {
		return
	}
	if cur := readInt(c.brightnessPath, 0); cur > 0 {
		_ = os.WriteFile(c.brightnessPath, []byte("0\n"), 0o644)
	}
}

// Wake restores the saved backlight brightness.
func (c *Controller) Wake() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.available {
		c.blanked = false
		return nil
	}
	wasBlanked := c.blanked
	c.blanked = false
	if !wasBlanked {
		return nil
	}
	restore := c.savedBrightness
	if restore <= 0 {
		restore = (c.maxBrightness * defaultRestorePct) / 100
	}
	return os.WriteFile(c.brightnessPath, []byte(strconv.Itoa(restore)+"\n"), 0o644)
}

// ReleaseBlankWithoutRestore drops blank enforcement (e.g. when unplugged so SteamOS can sleep).
func (c *Controller) ReleaseBlankWithoutRestore() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.blanked = false
}

func readInt(path string, fallback int) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return fallback
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return fallback
	}
	return v
}
