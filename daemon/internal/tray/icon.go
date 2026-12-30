package tray

// Pixmap matches the org.kde.StatusNotifierItem a(iiay) icon format (big-endian ARGB32).
type Pixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

type State int

const (
	StateStandby State = iota
	StateConnected
	StateOff
)

// RenderIcon draws a crisp 32x32 DeskPulse telemetry icon with a status indicator.
func RenderIcon(state State) []Pixmap {
	const size = 32
	buf := make([]byte, size*size*4)

	setPx := func(x, y int, a, r, g, b byte) {
		if x < 0 || x >= size || y < 0 || y >= size {
			return
		}
		off := (y*size + x) * 4
		buf[off] = a
		buf[off+1] = r
		buf[off+2] = g
		buf[off+3] = b
	}
	fillRect := func(x0, y0, w, h int, a, r, g, b byte) {
		for y := y0; y < y0+h; y++ {
			for x := x0; x < x0+w; x++ {
				setPx(x, y, a, r, g, b)
			}
		}
	}

	// Outer bezel (landscape phone/panel silhouette)
	fillRect(2, 6, 28, 20, 0xFF, 0x1E, 0x20, 0x1E)
	// Border highlight
	var br, bg, bb byte = 0xE1, 0xD5, 0xC1
	if state == StateConnected {
		br, bg, bb = 0x62, 0xDF, 0xBF
	} else if state == StateOff {
		br, bg, bb = 0x7A, 0x7A, 0x7A
	}
	fillRect(2, 6, 28, 2, 0xFF, br, bg, bb)
	fillRect(2, 24, 28, 2, 0xFF, br, bg, bb)
	fillRect(2, 6, 2, 20, 0xFF, br, bg, bb)
	fillRect(28, 6, 2, 20, 0xFF, br, bg, bb)

	// Left orange accent bars (clock motif)
	var ar, ag, ab byte = 0xF6, 0xAD, 0x62
	if state == StateOff {
		ar, ag, ab = 0x88, 0x88, 0x88
	}
	fillRect(6, 10, 3, 12, 0xFF, ar, ag, ab)
	fillRect(11, 10, 3, 12, 0xFF, ar, ag, ab)

	// Right rising telemetry bars
	var tr, tg, tb byte = 0xB5, 0xDA, 0xA6
	if state == StateConnected {
		tr, tg, tb = 0x62, 0xDF, 0xBF
	} else if state == StateOff {
		tr, tg, tb = 0x70, 0x70, 0x70
	}
	fillRect(17, 17, 2, 5, 0xFF, tr, tg, tb)
	fillRect(20, 14, 2, 8, 0xFF, tr, tg, tb)
	fillRect(23, 10, 2, 12, 0xFF, tr, tg, tb)

	// Status dot in bottom-right corner
	var dr, dg, db byte = 0xFF, 0xA7, 0x26 // standby amber
	if state == StateConnected {
		dr, dg, db = 0x4C, 0xAF, 0x50 // online green
	} else if state == StateOff {
		dr, dg, db = 0x9E, 0x9E, 0x9E // off grey
	}
	for dy := -3; dy <= 3; dy++ {
		for dx := -3; dx <= 3; dx++ {
			if dx*dx+dy*dy <= 10 {
				setPx(26+dx, 25+dy, 0xFF, dr, dg, db)
			}
		}
	}

	return []Pixmap{{Width: size, Height: size, Data: buf}}
}
