// Package media validates and normalizes support attachments at ingestion.
package media

import (
	"bytes"
	"fastcat.local/platform/api"
	"image"
	"image/jpeg"
	"image/png"
)

var bad = api.Error{Code: "invalid_input"}

func Photo(b []byte) (api.ChatPhoto, error) {
	if len(b) == 0 || len(b) > 524288 {
		return api.ChatPhoto{}, bad
	}
	cfg, format, e := image.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 3072 || cfg.Height > 3072 || cfg.Width*cfg.Height > 4_194_304 {
		return api.ChatPhoto{}, bad
	}
	decoded, _, e := image.Decode(bytes.NewReader(b))
	if e != nil {
		return api.ChatPhoto{}, bad
	}
	var buf bytes.Buffer
	switch format {
	case "jpeg":
		e = jpeg.Encode(&buf, decoded, &jpeg.Options{Quality: 85})
	case "png":
		e = png.Encode(&buf, decoded)
	default:
		return api.ChatPhoto{}, bad
	}
	if e != nil || buf.Len() > 524288 {
		return api.ChatPhoto{}, bad
	}
	return api.ChatPhoto{Type: "image/" + format, Image: buf.Bytes()}, nil
}
