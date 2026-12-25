// Package window draws and hosts the small standalone main window of Keep
// Awake Frame. It is written in pure Go (no cgo) so the static aarch64 build
// keeps working: Wayland via go-wayland, X11/XWayland via xgb.
package window

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Window size in logical pixels.
const (
	Width  = 460
	Height = 492
)

// Model is everything the window shows.
type Model struct {
	Headline     string // big status line, e.g. "Keeping the headset awake"
	Detail       string // explanation under the headline
	Tone         Tone   // colour of the status dot
	Power        string // e.g. "AC power, battery 98% (Charging)"
	Inhibit      string // e.g. "portal: held"
	Backends     string // selected backend list
	Mode         string // "auto", "always", "off"
	StartOnLogin bool
	StartHidden  bool // saved "Start hidden in tray" preference
}

type Tone int

const (
	ToneIdle Tone = iota
	ToneActive
	TonePaused
	ToneOff
)

// Action is a user action triggered by a control in the window.
type Action int

const (
	ActionNone Action = iota
	ActionModeAuto
	ActionModeAlways
	ActionModeOff
	ActionToggleAutostart
	ActionToggleStartHidden
	ActionHide
	ActionQuit
)

type rect struct{ x, y, w, h int }

func (r rect) contains(px, py int) bool {
	return px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

type button struct {
	r      rect
	label  string
	action Action
	kind   buttonKind
	on     bool
}

type buttonKind int

const (
	kindSegment buttonKind = iota
	kindCheck
	kindNormal
	kindPrimary
)

// Layout of interactive elements.
var (
	segRect    = rect{20, 284, 420, 40}
	autoRect   = rect{20, 338, 420, 30}
	hiddenRect = rect{20, 372, 420, 30}
	hideRect   = rect{20, 430, 200, 42}
	quitRect   = rect{240, 430, 200, 42}
)

func buttons(m Model) []button {
	segW := segRect.w / 3
	return []button{
		{rect{segRect.x, segRect.y, segW, segRect.h}, "Auto (AC only)", ActionModeAuto, kindSegment, m.Mode == "auto"},
		{rect{segRect.x + segW, segRect.y, segW, segRect.h}, "Always on", ActionModeAlways, kindSegment, m.Mode == "always"},
		{rect{segRect.x + 2*segW, segRect.y, segRect.w - 2*segW, segRect.h}, "Off", ActionModeOff, kindSegment, m.Mode == "off"},
		{autoRect, "Start on login", ActionToggleAutostart, kindCheck, m.StartOnLogin},
		{hiddenRect, "Start hidden in tray (autostart / launcher)", ActionToggleStartHidden, kindCheck, m.StartHidden},
		{hideRect, "Hide to tray", ActionHide, kindNormal, false},
		{quitRect, "Quit", ActionQuit, kindPrimary, false},
	}
}

// hitTest returns the action under (x, y), or ActionNone.
func hitTest(m Model, x, y int) Action {
	for _, b := range buttons(m) {
		if b.r.contains(x, y) {
			return b.action
		}
	}
	return ActionNone
}

// Palette (KDE Breeze-like light theme).
var (
	colBG        = color.RGBA{0xfc, 0xfc, 0xfc, 0xff}
	colText      = color.RGBA{0x23, 0x26, 0x29, 0xff}
	colMuted     = color.RGBA{0x6e, 0x7a, 0x86, 0xff}
	colCard      = color.RGBA{0xef, 0xf0, 0xf1, 0xff}
	colBorder    = color.RGBA{0xb0, 0xb5, 0xba, 0xff}
	colAccent    = color.RGBA{0x3d, 0xae, 0xe9, 0xff}
	colAccentTxt = color.RGBA{0xff, 0xff, 0xff, 0xff}
	colHover     = color.RGBA{0xe3, 0xf2, 0xfb, 0xff}
	colAmber     = color.RGBA{0xf6, 0xb8, 0x2e, 0xff}
	colSlate     = color.RGBA{0x94, 0xa0, 0xaa, 0xff}
	colRed       = color.RGBA{0xda, 0x44, 0x53, 0xff}
	colDivider   = color.RGBA{0xdc, 0xde, 0xe0, 0xff}
	colWhite     = color.RGBA{0xff, 0xff, 0xff, 0xff}
)

type renderer struct {
	regular *opentype.Font
	bold    *opentype.Font
	faces   map[faceKey]font.Face
}

type faceKey struct {
	bold bool
	size int
}

func newRenderer() (*renderer, error) {
	reg, err := opentype.Parse(goregular.TTF)
	if err != nil {
		return nil, err
	}
	bold, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return nil, err
	}
	return &renderer{regular: reg, bold: bold, faces: map[faceKey]font.Face{}}, nil
}

func (r *renderer) face(bold bool, size int) font.Face {
	k := faceKey{bold, size}
	if f, ok := r.faces[k]; ok {
		return f
	}
	src := r.regular
	if bold {
		src = r.bold
	}
	f, err := opentype.NewFace(src, &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		f = font.Face(nil)
	}
	r.faces[k] = f
	return f
}

func textWidth(f font.Face, s string) int {
	if f == nil {
		return 0
	}
	return font.MeasureString(f, s).Ceil()
}

func drawText(img *image.RGBA, f font.Face, x, baseline int, s string, c color.RGBA) {
	if f == nil {
		return
	}
	d := &font.Drawer{Dst: img, Src: image.NewUniform(c), Face: f, Dot: fixed.P(x, baseline)}
	d.DrawString(s)
}

func fillRect(img *image.RGBA, r rect, c color.RGBA) {
	for y := r.y; y < r.y+r.h; y++ {
		for x := r.x; x < r.x+r.w; x++ {
			setPx(img, x, y, c, 1)
		}
	}
}

func setPx(img *image.RGBA, x, y int, c color.RGBA, a float64) {
	b := img.Bounds()
	if x < b.Min.X || y < b.Min.Y || x >= b.Max.X || y >= b.Max.Y || a <= 0 {
		return
	}
	i := img.PixOffset(x, y)
	if a >= 1 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 0xff
		return
	}
	blend := func(dst, src uint8) uint8 { return uint8(float64(src)*a + float64(dst)*(1-a) + 0.5) }
	img.Pix[i] = blend(img.Pix[i], c.R)
	img.Pix[i+1] = blend(img.Pix[i+1], c.G)
	img.Pix[i+2] = blend(img.Pix[i+2], c.B)
	img.Pix[i+3] = 0xff
}

func sdRoundRect(px, py float64, r rect, radius float64) float64 {
	cx := float64(r.x) + float64(r.w)/2
	cy := float64(r.y) + float64(r.h)/2
	hx := float64(r.w)/2 - radius
	hy := float64(r.h)/2 - radius
	qx := math.Abs(px-cx) - hx
	qy := math.Abs(py-cy) - hy
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - radius
}

// roundedRect fills a rounded rectangle with anti-aliased corners.
func roundedRect(img *image.RGBA, r rect, radius float64, c color.RGBA) {
	for y := r.y - 1; y <= r.y+r.h+1; y++ {
		for x := r.x - 1; x <= r.x+r.w+1; x++ {
			d := sdRoundRect(float64(x)+0.5, float64(y)+0.5, r, radius)
			setPx(img, x, y, c, math.Min(math.Max(0.5-d, 0), 1))
		}
	}
}

// strokeRoundedRect draws a 1px rounded outline.
func strokeRoundedRect(img *image.RGBA, r rect, radius float64, c color.RGBA) {
	for y := r.y - 1; y <= r.y+r.h+1; y++ {
		for x := r.x - 1; x <= r.x+r.w+1; x++ {
			d := math.Abs(sdRoundRect(float64(x)+0.5, float64(y)+0.5, r, radius)+0.5) - 0.5
			setPx(img, x, y, c, math.Min(math.Max(0.5-d, 0), 1))
		}
	}
}

func circle(img *image.RGBA, cx, cy, rad float64, c color.RGBA) {
	for y := int(cy - rad - 1); y <= int(cy+rad+1); y++ {
		for x := int(cx - rad - 1); x <= int(cx+rad+1); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			setPx(img, x, y, c, math.Min(math.Max(rad-d+0.5, 0), 1))
		}
	}
}

func clip(f font.Face, s string, maxW int) string {
	if textWidth(f, s) <= maxW {
		return s
	}
	rs := []rune(s)
	for len(rs) > 1 && textWidth(f, string(rs)+"…") > maxW {
		rs = rs[:len(rs)-1]
	}
	return string(rs) + "…"
}

// Render draws the whole window into a Width x Height RGBA image.
func (r *renderer) Render(m Model, hover Action) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	fillRect(img, rect{0, 0, Width, Height}, colBG)

	// Header: small amber badge + title.
	circle(img, 36, 40, 14, colAmber)
	circle(img, 36, 40, 9, color.RGBA{0x29, 0x1f, 0x0d, 0xff})
	circle(img, 32, 40, 2.2, colAmber)
	circle(img, 40, 40, 2.2, colAmber)
	drawText(img, r.face(true, 20), 60, 44, "Keep Awake Frame", colText)
	drawText(img, r.face(false, 12), 60, 63, "for Linux-based HMDs", colMuted)
	fillRect(img, rect{20, 76, Width - 40, 1}, colDivider)

	// Status card.
	roundedRect(img, rect{20, 86, Width - 40, 86}, 8, colCard)
	dot := colSlate
	switch m.Tone {
	case ToneActive:
		dot = colAmber
	case TonePaused:
		dot = colSlate
	case ToneOff:
		dot = colRed
	}
	circle(img, 42, 114, 8, dot)
	drawText(img, r.face(true, 16), 60, 120, clip(r.face(true, 16), m.Headline, Width-90), colText)
	drawText(img, r.face(false, 13), 60, 148, clip(r.face(false, 13), m.Detail, Width-90), colMuted)

	// Info rows.
	label := r.face(false, 13)
	rows := [][2]string{
		{"Power", m.Power},
		{"Sleep inhibitor", m.Inhibit},
		{"Method", m.Backends},
	}
	y := 198
	for _, row := range rows {
		drawText(img, label, 24, y, row[0], colMuted)
		drawText(img, label, 140, y, clip(label, row[1], Width-164), colText)
		y += 22
	}

	// Section label for the mode selector.
	drawText(img, r.face(true, 12), 22, 274, "MODE", colMuted)

	// Controls.
	bs := buttons(m)
	// Segmented control background.
	roundedRect(img, segRect, 6, colCard)
	strokeRoundedRect(img, segRect, 6, colBorder)
	for _, b := range bs {
		switch b.kind {
		case kindSegment:
			inner := rect{b.r.x + 3, b.r.y + 3, b.r.w - 6, b.r.h - 6}
			txt := colText
			f := r.face(false, 14)
			if b.on {
				roundedRect(img, inner, 5, colAccent)
				txt = colAccentTxt
				f = r.face(true, 14)
			} else if hover == b.action {
				roundedRect(img, inner, 5, colHover)
			}
			tw := textWidth(f, b.label)
			drawText(img, f, b.r.x+(b.r.w-tw)/2, b.r.y+b.r.h/2+5, b.label, txt)
		case kindCheck:
			box := rect{b.r.x + 2, b.r.y + (b.r.h-18)/2, 18, 18}
			if b.on {
				roundedRect(img, box, 3, colAccent)
				drawCheck(img, box)
			} else {
				roundedRect(img, box, 3, colWhite)
				strokeRoundedRect(img, box, 3, colBorder)
			}
			if hover == b.action {
				strokeRoundedRect(img, box, 3, colAccent)
			}
			drawText(img, r.face(false, 14), b.r.x+30, b.r.y+b.r.h/2+5, b.label, colText)
		case kindNormal, kindPrimary:
			if b.kind == kindPrimary {
				c := colAccent
				roundedRect(img, b.r, 6, c)
				f := r.face(true, 14)
				tw := textWidth(f, b.label)
				drawText(img, f, b.r.x+(b.r.w-tw)/2, b.r.y+b.r.h/2+5, b.label, colAccentTxt)
			} else {
				bg := colCard
				if hover == b.action {
					bg = colHover
				}
				roundedRect(img, b.r, 6, bg)
				strokeRoundedRect(img, b.r, 6, colBorder)
				f := r.face(false, 14)
				tw := textWidth(f, b.label)
				drawText(img, f, b.r.x+(b.r.w-tw)/2, b.r.y+b.r.h/2+5, b.label, colText)
			}
		}
	}
	return img
}

func drawCheck(img *image.RGBA, box rect) {
	// Simple tick made of two thick line segments.
	pts := [][2]float64{
		{float64(box.x) + 4, float64(box.y) + 9.5},
		{float64(box.x) + 7.5, float64(box.y) + 13},
		{float64(box.x) + 14, float64(box.y) + 5.5},
	}
	for i := 0; i < len(pts)-1; i++ {
		x0, y0 := pts[i][0], pts[i][1]
		x1, y1 := pts[i+1][0], pts[i+1][1]
		steps := int(math.Hypot(x1-x0, y1-y0) * 3)
		for s := 0; s <= steps; s++ {
			t := float64(s) / float64(steps)
			circle(img, x0+(x1-x0)*t, y0+(y1-y0)*t, 1.2, colWhite)
		}
	}
}

// RenderImage renders the main window for the given model into an RGBA image.
func RenderImage(m Model) (*image.RGBA, error) {
	r, err := newRenderer()
	if err != nil {
		return nil, err
	}
	return r.Render(m, ActionNone), nil
}
