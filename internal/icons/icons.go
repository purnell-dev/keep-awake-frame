package icons

import "math"

// Pixmap matches the org.kde.StatusNotifierItem IconPixmap D-Bus struct (iiay):
// Width, Height, and ARGB32 big-endian (network byte order) pixel bytes.
type Pixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

type State int

const (
	StateActiveAC State = iota
	StatePanelsBlanked
	StateOnBattery
	StateDisabled
)

var cached = map[State][]Pixmap{}

func ForState(st State) []Pixmap {
	if p, ok := cached[st]; ok {
		return p
	}
	p := []Pixmap{renderIcon(48, st)}
	cached[st] = p
	return p
}

type rgba struct{ r, g, b, a float64 }

func renderIcon(size int, st State) Pixmap {
	buf := make([]byte, size*size*4)
	setPix := func(x, y int, c rgba) {
		if x < 0 || y < 0 || x >= size || y >= size || c.a <= 0 {
			return
		}
		idx := (y*size + x) * 4
		// Alpha-over blend on existing ARGB32 pixel
		dstA := float64(buf[idx]) / 255.0
		dstR := float64(buf[idx+1]) / 255.0
		dstG := float64(buf[idx+2]) / 255.0
		dstB := float64(buf[idx+3]) / 255.0

		outA := c.a + dstA*(1-c.a)
		if outA <= 0 {
			return
		}
		outR := (c.r*c.a + dstR*dstA*(1-c.a)) / outA
		outG := (c.g*c.a + dstG*dstA*(1-c.a)) / outA
		outB := (c.b*c.a + dstB*dstA*(1-c.a)) / outA

		buf[idx] = clampByte(outA * 255)
		buf[idx+1] = clampByte(outR * 255)
		buf[idx+2] = clampByte(outG * 255)
		buf[idx+3] = clampByte(outB * 255)
	}

	cx, cy := float64(size)/2.0, float64(size)/2.0
	rOuter := float64(size) * 0.44
	rInner := float64(size) * 0.36

	var bg, ring, fg rgba
	switch st {
	case StateActiveAC:
		// Warm amber/gold badge — Awake on AC
		bg = rgba{0.16, 0.12, 0.05, 0.94}
		ring = rgba{0.98, 0.72, 0.18, 1.0}
		fg = rgba{1.0, 0.85, 0.36, 1.0}
	case StatePanelsBlanked:
		// Deep midnight badge with cyan ring — Awake on AC, HMD Panels Off
		bg = rgba{0.05, 0.11, 0.18, 0.96}
		ring = rgba{0.24, 0.78, 0.96, 1.0}
		fg = rgba{0.58, 0.90, 1.0, 1.0}
	case StateOnBattery:
		// Muted slate — On Battery (normal SteamOS sleep)
		bg = rgba{0.16, 0.18, 0.21, 0.88}
		ring = rgba{0.58, 0.64, 0.70, 0.95}
		fg = rgba{0.76, 0.80, 0.84, 0.95}
	case StateDisabled:
		// Dimmed charcoal with muted red/gray slash — Disabled
		bg = rgba{0.14, 0.14, 0.15, 0.75}
		ring = rgba{0.48, 0.48, 0.50, 0.80}
		fg = rgba{0.56, 0.56, 0.58, 0.75}
	}

	// Draw anti-aliased circular badge + ring
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			d := math.Hypot(dx, dy)
			if d <= rOuter+1.0 {
				a := clamp01(rOuter + 0.5 - d)
				setPix(x, y, rgba{ring.r, ring.g, ring.b, ring.a * a})
			}
			if d <= rInner+1.0 {
				a := clamp01(rInner + 0.5 - d)
				setPix(x, y, rgba{bg.r, bg.g, bg.b, bg.a * a})
			}
		}
	}

	// Draw stylized VR headset visor silhouette in center
	// Rounded visor rectangle: x in [11..37], y in [17..31], with nose bridge cutout at bottom center
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if st == StatePanelsBlanked {
				// Crescent moon inside visor region to signify HMD panels dark/off
				d1 := math.Hypot(fx-23.5, fy-24.0)
				d2 := math.Hypot(fx-28.0, fy-21.0)
				if d1 <= 9.5 && d2 >= 7.8 {
					a1 := clamp01(9.5 - d1 + 0.5)
					a2 := clamp01(d2 - 7.8 + 0.5)
					setPix(x, y, rgba{fg.r, fg.g, fg.b, fg.a * math.Min(a1, a2)})
				}
				continue
			}

			// Visor shape for ActiveAC, OnBattery, Disabled
			inVisor := sdRoundedBox(fx-cx, fy-cy, 12.5, 6.8, 3.2)
			inNose := math.Hypot(fx-cx, fy-(cy+7.5)) - 3.6
			d := math.Max(inVisor, -inNose)
			if d <= 0.8 {
				a := clamp01(0.5 - d)
				setPix(x, y, rgba{fg.r, fg.g, fg.b, fg.a * a})
			}

			// For ActiveAC, punch two bright glowing eye dots / lightning accent
			if st == StateActiveAC {
				dL := math.Hypot(fx-(cx-5.0), fy-cy)
				dR := math.Hypot(fx-(cx+5.0), fy-cy)
				if dL <= 2.3 || dR <= 2.3 {
					setPix(x, y, rgba{0.16, 0.12, 0.05, 0.9})
				}
			}
		}
	}

	// Diagonal slash for Disabled state
	if st == StateDisabled {
		slash := rgba{0.92, 0.36, 0.36, 0.95}
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				fx, fy := float64(x)+0.5, float64(y)+0.5
				// Distance to line y = x
				dist := math.Abs(fx-fy) / math.Sqrt2
				rad := math.Hypot(fx-cx, fy-cy)
				if dist <= 2.2 && rad <= rOuter-1.0 {
					a := clamp01(2.2 - dist)
					setPix(x, y, rgba{slash.r, slash.g, slash.b, slash.a * a})
				}
			}
		}
	}

	return Pixmap{
		Width:  int32(size),
		Height: int32(size),
		Data:   buf,
	}
}

func sdRoundedBox(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - bx + r
	qy := math.Abs(py) - by + r
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampByte(v float64) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(math.Round(v))
}
