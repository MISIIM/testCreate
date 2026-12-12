// Package web دارایی‌های استاتیک و قالب‌های HTML را درون باینری بسته‌بندی می‌کند.
// نتیجه: استقرار = یک فایل. بدون Node، بدون build step، بدون CDN.
package web

import (
	"embed"
	"io/fs"
)

//go:embed templates static
var assets embed.FS

// Templates ریشه قالب‌ها.
func Templates() fs.FS { return assets }

// Static ریشه فایل‌های استاتیک.
func Static() fs.FS {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
