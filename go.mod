module github.com/purnell-dev/keep-awake-frame

go 1.27.3

require (
	github.com/godbus/dbus/v5 v5.2.4
	github.com/jezek/xgb v1.3.1
	github.com/rajveermalviya/go-wayland/wayland v0.0.0-20230130181619-0ad78d1310b2
	golang.org/x/image v0.49.0
	golang.org/x/sys v0.51.0
)

require golang.org/x/text v0.45.0 // indirect

replace github.com/rajveermalviya/go-wayland/wayland => ./third_party/go-wayland
