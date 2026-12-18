//go:build !web

// Package webui permits an API-only build without Node or generated assets.
package webui

import "net/http"

func Register(*http.ServeMux) {}
