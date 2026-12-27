package static

import "embed"

// FS is the embedded static files
//
//go:embed *
var FS embed.FS
