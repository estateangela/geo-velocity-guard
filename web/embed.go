// Package web embeds the demo page served at "/".
package web

import "embed"

//go:embed index.html static
var FS embed.FS
