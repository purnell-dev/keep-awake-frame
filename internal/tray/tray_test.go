package tray

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// startBus launches a private dbus-daemon and points the session bus at it.
// It returns a function that kills the daemon (simulating the desktop session
// bus going away).
func startBus(t *testing.T) (kill func()) {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not installed")
	}
	cmd := exec.Command(bin, "--session", "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("read bus address: %v", err)
	}
	addr := strings.TrimSpace(line)
	old, had := os.LookupEnv("DBUS_SESSION_BUS_ADDRESS")
	os.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	killed := false
	kill = func() {
		if !killed {
			killed = true
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}
	t.Cleanup(func() {
		kill()
		if had {
			os.Setenv("DBUS_SESSION_BUS_ADDRESS", old)
		} else {
			os.Unsetenv("DBUS_SESSION_BUS_ADDRESS")
		}
	})
	return kill
}

func sample(state int) Snapshot {
	return Snapshot{Mode: "auto", OnAC: true, PowerKnown: true, Inhibiting: true, BatteryCapacity: 99}
}

// TestUpdateAfterSessionBusGone reproduces the 01:03 crash: the nested
// desktop's session bus disappears and a later UI refresh calls Tray.Update.
// Before the fix this panicked inside prop.Properties.SetMust (tray.go:145).
func TestUpdateAfterSessionBusGone(t *testing.T) {
	kill := startBus(t)
	tr, err := Start(sample(0), Callbacks{})
	if err != nil {
		t.Fatalf("tray start: %v", err)
	}
	defer tr.Close()

	tr.Update(sample(1)) // healthy bus: fine
	if tr.Disconnected() {
		t.Fatal("tray reported disconnected while bus is alive")
	}

	kill()
	// Wait until godbus notices the closed socket.
	deadline := time.Now().Add(5 * time.Second)
	for tr.conn.Connected() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Update panicked after session bus went away: %v", r)
		}
	}()
	for i := 0; i < 3; i++ {
		tr.Update(sample(i))
	}
	if !tr.Disconnected() {
		t.Fatal("tray should report disconnected after session bus went away")
	}
}

// TestUpdateAfterOwnConnectionClosed covers the tray's own D-Bus connection
// being closed underneath Update.
func TestUpdateAfterOwnConnectionClosed(t *testing.T) {
	startBus(t)
	tr, err := Start(sample(0), Callbacks{})
	if err != nil {
		t.Fatalf("tray start: %v", err)
	}
	_ = tr.conn.Close()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Update panicked on closed connection: %v", r)
		}
	}()
	tr.Update(sample(1))
	if !tr.Disconnected() {
		t.Fatal("tray should report disconnected after its connection closed")
	}
}

// TestUpdateAfterCloseAndNilTray covers Update racing with Close, and a nil
// tray handle.
func TestUpdateAfterCloseAndNilTray(t *testing.T) {
	startBus(t)
	tr, err := Start(sample(0), Callbacks{})
	if err != nil {
		t.Fatalf("tray start: %v", err)
	}
	tr.Close()
	tr.Close()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Update panicked after Close: %v", r)
		}
	}()
	tr.Update(sample(1))
	if !tr.Disconnected() {
		t.Fatal("closed tray should report disconnected")
	}
	var nilTray *Tray
	nilTray.Update(sample(2))
	if !nilTray.Disconnected() {
		t.Fatal("nil tray should report disconnected")
	}
	nilTray.Close()
}
