package icons

import "embed"

// FS embeds all vector SVG icons (svg/*.svg) and migrated Astrorder raster
// brand/project/UI icons (raster/*.webp, raster/*.png).
//
//go:embed all:svg all:raster
var FS embed.FS
