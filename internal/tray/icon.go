package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
)

// buildIcon returns ICO-format bytes containing a single 32×32 PNG-encoded
// image of a power-button glyph in `fg` on a transparent background.
// withSlash adds a red diagonal slash for the "disconnected" state.
//
// Windows accepts PNG-embedded ICOs since Vista, so the systray library
// can hand these straight to LoadIconFromBytes.
func buildIcon(fg color.RGBA, withSlash bool) []byte {
	const size = 32
	img := image.NewRGBA(image.Rect(0, 0, size, size))

	// Glyph: a power-symbol — open arc + vertical bar at the top. The
	// arc is a circle with a wedge cut out of the top; the vertical line
	// runs from the center upward into the wedge.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if inPowerGlyph(x, y) {
				img.SetRGBA(x, y, fg)
			}
		}
	}
	if withSlash {
		slash := color.RGBA{R: 0xff, G: 0x44, B: 0x44, A: 0xff}
		for i := 0; i < size; i++ {
			for d := -2; d <= 2; d++ {
				x, y := i+d, size-1-i
				if x >= 0 && x < size && y >= 0 && y < size {
					img.SetRGBA(x, y, slash)
				}
			}
		}
	}

	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)

	var ico bytes.Buffer
	binary.Write(&ico, binary.LittleEndian, uint16(0))
	binary.Write(&ico, binary.LittleEndian, uint16(1))
	binary.Write(&ico, binary.LittleEndian, uint16(1))
	binary.Write(&ico, binary.LittleEndian, uint8(size))
	binary.Write(&ico, binary.LittleEndian, uint8(size))
	binary.Write(&ico, binary.LittleEndian, uint8(0))
	binary.Write(&ico, binary.LittleEndian, uint8(0))
	binary.Write(&ico, binary.LittleEndian, uint16(1))
	binary.Write(&ico, binary.LittleEndian, uint16(32))
	binary.Write(&ico, binary.LittleEndian, uint32(pngBuf.Len()))
	binary.Write(&ico, binary.LittleEndian, uint32(22))
	ico.Write(pngBuf.Bytes())
	return ico.Bytes()
}

// inPowerGlyph: arc of an annulus centred at (16,17), outer radius 12,
// inner radius 9 (= 3px ring thickness). A wedge ±20° from straight up is
// cut out. A vertical bar from y=4 to y=15 fills the wedge.
func inPowerGlyph(x, y int) bool {
	cx, cy := 16, 17
	dx, dy := x-cx, y-cy
	r2 := dx*dx + dy*dy
	// Ring: thickness around radius 11.
	if r2 >= 9*9 && r2 <= 12*12 {
		// Cut out the top wedge: angle within ±20° of straight up.
		// Using dy < 0 (up) and |dx| narrow enough relative to |dy|.
		if dy < 0 && abs(dx)*100 < abs(dy)*38 {
			// inside wedge — skip
			return false
		}
		return true
	}
	// Vertical bar through the wedge, 3px wide, top half.
	if y >= 4 && y <= 15 && abs(x-cx) <= 1 {
		return true
	}
	return false
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}
