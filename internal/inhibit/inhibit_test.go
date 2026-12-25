package inhibit

import (
	"errors"
	"reflect"
	"testing"
)

type fakeLock struct {
	name string
	err  error
	held bool
}

func (f *fakeLock) Name() string { return f.name }
func (f *fakeLock) Acquire(string) error {
	if f.err != nil {
		return f.err
	}
	f.held = true
	return nil
}
func (f *fakeLock) Release()   { f.held = false }
func (f *fakeLock) Held() bool { return f.held }
func (f *fakeLock) Close()     { f.held = false }

func TestDefaultBackends(t *testing.T) {
	got, err := ParseBackends("")
	if err != nil {
		t.Fatalf("ParseBackends('') error: %v", err)
	}
	want := []string{BackendScreenSaver, BackendPortal}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseBackends('') = %v, want %v", got, want)
	}
}

func TestGroupPartialSuccess(t *testing.T) {
	// Simulate Steam/VR outer bus (screensaver succeeds, portal unavailable)
	ss := &fakeLock{name: BackendScreenSaver}
	portal := &fakeLock{name: BackendPortal, err: errors.New("no portal on outer bus")}
	g := NewGroup([]Lock{ss, portal})

	g.SetWanted(true, "Keep Awake Frame")
	if !g.Held() {
		t.Fatalf("expected Group.Held() == true when screensaver holds and portal fails")
	}
	if !ss.Held() || portal.Held() {
		t.Fatalf("unexpected lock states: ss=%v portal=%v", ss.Held(), portal.Held())
	}

	g.SetWanted(false, "")
	if g.Held() {
		t.Fatalf("expected Group.Held() == false after SetWanted(false)")
	}

	// Simulate standard/nested KDE desktop (screensaver absent, portal succeeds)
	ss2 := &fakeLock{name: BackendScreenSaver, err: errors.New("ServiceUnknown")}
	portal2 := &fakeLock{name: BackendPortal}
	g2 := NewGroup([]Lock{ss2, portal2})

	g2.SetWanted(true, "Keep Awake Frame")
	if !g2.Held() {
		t.Fatalf("expected Group.Held() == true when portal holds and screensaver fails")
	}
	g2.Close()
	if g2.Held() {
		t.Fatalf("expected Group.Held() == false after Close")
	}
}
