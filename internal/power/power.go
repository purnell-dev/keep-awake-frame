package power

import (
	"sync"

	"github.com/godbus/dbus/v5"
)

// Status is read exclusively from UPower on the system D-Bus
// (org.freedesktop.UPower), so no /sys filesystem access is needed.
type Status struct {
	OnAC            bool
	Known           bool   // false if UPower could not be queried
	BatteryCapacity int    // -1 if unknown
	BatteryStatus   string // Charging, Discharging, Fully charged, ...
}

type Reader struct {
	mu   sync.Mutex
	conn *dbus.Conn
}

func NewReader() *Reader { return &Reader{} }

func (r *Reader) bus() (*dbus.Conn, error) {
	if r.conn != nil && r.conn.Connected() {
		return r.conn, nil
	}
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	r.conn = c
	return c, nil
}

var stateNames = map[uint32]string{1: "Charging", 2: "Discharging", 3: "Empty", 4: "Fully charged", 5: "Pending charge", 6: "Pending discharge"}

func (r *Reader) Read() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := Status{BatteryCapacity: -1}
	c, err := r.bus()
	if err != nil {
		return st
	}
	v, err := c.Object("org.freedesktop.UPower", "/org/freedesktop/UPower").GetProperty("org.freedesktop.UPower.OnBattery")
	if err != nil {
		return st
	}
	onBattery, ok := v.Value().(bool)
	if !ok {
		return st
	}
	st.Known = true
	st.OnAC = !onBattery

	var dev dbus.ObjectPath
	if err := c.Object("org.freedesktop.UPower", "/org/freedesktop/UPower").Call("org.freedesktop.UPower.GetDisplayDevice", 0).Store(&dev); err == nil && dev != "/" {
		obj := c.Object("org.freedesktop.UPower", dev)
		if pv, err := obj.GetProperty("org.freedesktop.UPower.Device.Percentage"); err == nil {
			if p, ok := pv.Value().(float64); ok {
				st.BatteryCapacity = int(p + 0.5)
			}
		}
		if sv, err := obj.GetProperty("org.freedesktop.UPower.Device.State"); err == nil {
			if s, ok := sv.Value().(uint32); ok {
				st.BatteryStatus = stateNames[s]
			}
		}
	}
	return st
}

func (r *Reader) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conn != nil {
		_ = r.conn.Close()
		r.conn = nil
	}
}
