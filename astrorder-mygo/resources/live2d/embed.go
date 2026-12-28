package live2d

import "embed"

// FS embeds the layered transparent RGBA WebP assets for all 5 articulated
// Live2D mascot characters (stella, stella_classic, kuro, sora, mochi).
//
//go:embed stella/*.webp stella_classic/*.webp kuro/*.webp sora/*.webp mochi/*.webp
var FS embed.FS
