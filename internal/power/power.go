package power

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const sysPowerSupply = "/sys/class/power_supply"

type Status struct {
	OnAC            bool
	BatteryCapacity int    // -1 if unknown
	BatteryStatus   string // Charging, Discharging, Full, etc.
	ACSource        string
}

func Read() Status {
	st := Status{
		BatteryCapacity: -1,
	}

	entries, err := os.ReadDir(sysPowerSupply)
	if err != nil {
		return st
	}

	for _, e := range entries {
		dir := filepath.Join(sysPowerSupply, e.Name())
		typ := readTrim(filepath.Join(dir, "type"))

		if strings.EqualFold(typ, "Battery") {
			if capStr := readTrim(filepath.Join(dir, "capacity")); capStr != "" {
				if v, err := strconv.Atoi(capStr); err == nil {
					st.BatteryCapacity = v
				}
			}
			if bStat := readTrim(filepath.Join(dir, "status")); bStat != "" {
				st.BatteryStatus = bStat
			}
			continue
		}

		// Non-battery power supply (USB, Mains, Unknown like pm8550b-charger)
		if readTrim(filepath.Join(dir, "online")) == "1" {
			st.OnAC = true
			if st.ACSource == "" {
				st.ACSource = e.Name()
			}
		}
	}

	return st
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
