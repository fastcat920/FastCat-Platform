package main

import (
	"encoding/json"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"fastcat.local/platform/design/icons"
)

func recordRGB(tone string, dark bool) uint32 {
	pair := func(light, night uint32) uint32 {
		if dark {
			return night
		}
		return light
	}
	switch tone {
	case "page":
		return pair(0xfafbfd, 0x121318)
	case "card":
		return pair(0xffffff, 0x1a1b20)
	case "line":
		return pair(0xeef0f4, 0x2f3036)
	case "muted":
		return pair(0x666871, 0xacacb2)
	case "amount":
		return pair(0x2a4d94, 0xffffff)
	case "accent", "selection":
		return pair(0x2a4d94, 0xb0c6ff)
	case "chevron":
		return 0xbcc3ce
	case "success":
		return pair(0x4caf50, 0x66bb6a)
	case "warning":
		return pair(0xff9800, 0xffb74d)
	case "failure":
		return pair(0xf44336, 0xef5350)
	case "blue", "refund":
		return pair(0x2196f3, 0x42a5f5)
	case "purple":
		return pair(0x9c27b0, 0xba68c8)
	case "brand":
		return 0x4566ae
	default:
		return pair(0x18191d, 0xf5f5f7)
	}
}
func blendRGB(fg, bg uint32, alpha uint32) uint32 {
	mix := func(c uint) uint32 { return (((fg>>c&255)*alpha + (bg>>c&255)*(255-alpha) + 127) / 255) << c }
	return mix(0) | mix(8) | mix(16)
}
func recordFill(tone string, dark bool) uint32 {
	if tone == "page" || tone == "card" {
		return recordRGB(tone, dark)
	}
	return blendRGB(recordRGB(tone, dark), recordRGB("card", dark), 26)
}

var iconPaths = sync.OnceValue(func() map[string]string {
	paths := map[string]string{}
	if json.Unmarshal(icons.ServicePaths, &paths) != nil {
		return nil
	}
	for id, name := range map[string]string{
		"expand": "expand_more", "complete": "check_circle", "circle": "radio_button_unchecked", "clock": "schedule", "rejected": "cancel",
		"on": "toggle_on", "off": "toggle_off", "warning": "error", "skipped": "remove_circle", "film": "movie", "play": "play_circle_filled",
		"music": "music_note", "ball": "sports_soccer", "sparkles": "auto_awesome",
	} {
		paths[id] = paths[name]
	}
	return paths
})

type glyphKey struct {
	symbol string
	width  int
}

var glyphs sync.Map

// Rasterize only the project's bundled M/L/C/Z data. One alpha mask per size
// is shared by GTK and Win32, independently of OS icon fonts or color theme.
func recordMask(icon string, size int) *image.Alpha {
	key := glyphKey{icon, size}
	if mask, ok := glyphs.Load(key); ok {
		return mask.(*image.Alpha)
	}
	if size < 1 || size > 512 || iconPaths()[icon] == "" {
		return nil
	}
	const samples = 4
	n := size * samples
	cuts := make([][]float64, n)
	var x, y, firstX, firstY float64
	line := func(a, b float64) {
		if y != b {
			lo, hi := min(y, b), max(y, b)
			for row := max(0, int(math.Ceil(lo-.5))); float64(row)+.5 < hi && row < n; row++ {
				cuts[row] = append(cuts[row], x+(float64(row)+.5-y)*(a-x)/(b-y))
			}
		}
		x, y = a, b
	}
	parts := strings.Fields(iconPaths()[icon])
	number := func() float64 {
		value, _ := strconv.ParseFloat(parts[0], 64)
		parts = parts[1:]
		return value * float64(n) / 24
	}
	for len(parts) > 0 {
		op := parts[0]
		parts = parts[1:]
		switch op {
		case "M":
			x, y = number(), number()
			firstX, firstY = x, y
		case "L":
			line(number(), number())
		case "C":
			ax, ay, bx, by, cx, cy, dx, dy := x, y, number(), number(), number(), number(), number(), number()
			for i := 1; i <= 24; i++ {
				t := float64(i) / 24
				u := 1 - t
				line(u*u*u*ax+3*u*u*t*bx+3*u*t*t*cx+t*t*t*dx, u*u*u*ay+3*u*u*t*by+3*u*t*t*cy+t*t*t*dy)
			}
		case "Z":
			line(firstX, firstY)
		default:
			return nil
		}
	}
	mask := image.NewAlpha(image.Rect(0, 0, size, size))
	for row, crossings := range cuts {
		slices.Sort(crossings)
		for i := 1; i < len(crossings); i += 2 {
			left := max(0, int(math.Ceil(crossings[i-1]-.5)))
			right := min(n, int(math.Ceil(crossings[i]-.5)))
			for j := left; j < right; j++ {
				mask.Pix[(row/samples)*mask.Stride+j/samples]++
			}
		}
	}
	for i, v := range mask.Pix {
		mask.Pix[i] = uint8((int(v)*255 + 8) / 16)
	}
	glyphs.Store(key, mask)
	return mask
}

func recordGlyph(icon string, size int, tone string, dark bool) *image.NRGBA {
	mask := recordMask(icon, size)
	if mask == nil {
		return nil
	}
	im := image.NewNRGBA(mask.Rect)
	rgb := recordRGB(tone, dark)
	for i, a := range mask.Pix {
		im.SetNRGBA(i%size, i/size, color.NRGBA{uint8(rgb >> 16), uint8(rgb >> 8), uint8(rgb), a})
	}
	return im
}
