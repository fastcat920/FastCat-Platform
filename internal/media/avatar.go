package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"

	"golang.org/x/image/webp"
)

// FCBoardAvatar only accepts the 256px WebP thumbnails produced by FC-Board.
// Decode from memory, then use exactly the same format as a native upload.
func FCBoardAvatar(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 524288 {
		return nil, bad
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != 256 || cfg.Height != 256 {
		return nil, bad
	}
	src, err := webp.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, bad
	}
	return avatarJPEG(src)
}

// Avatar strips metadata, crops a centered square and limits the overview
// payload. Decode dimensions before allocating a frame for an untrusted file.
func Avatar(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 524288 {
		return nil, bad
	}
	cfg, format, e := image.DecodeConfig(bytes.NewReader(raw))
	if e != nil || (format != "jpeg" && format != "png") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > 4194304 {
		return nil, bad
	}
	src, _, e := image.Decode(bytes.NewReader(raw))
	if e != nil {
		return nil, bad
	}
	return avatarJPEG(src)
}

func avatarJPEG(src image.Image) ([]byte, error) {
	bounds := src.Bounds()
	side := min(bounds.Dx(), bounds.Dy())
	n := min(side, 160)
	left, top := bounds.Min.X+(bounds.Dx()-side)/2, bounds.Min.Y+(bounds.Dy()-side)/2
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			// Box average avoids aliasing and flattens transparency on white.
			var r, g, b, count uint32
			for j := top + y*side/n; j < top+(y+1)*side/n; j++ {
				for i := left + x*side/n; i < left+(x+1)*side/n; i++ {
					cr, cg, cb, alpha := src.At(i, j).RGBA()
					r += (cr + 65535 - alpha) >> 8
					g += (cg + 65535 - alpha) >> 8
					b += (cb + 65535 - alpha) >> 8
					count++
				}
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(r / count), G: uint8(g / count), B: uint8(b / count), A: 255})
		}
	}
	var buf bytes.Buffer
	if jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 86}) != nil || buf.Len() > 65536 {
		return nil, bad
	}
	return buf.Bytes(), nil
}
