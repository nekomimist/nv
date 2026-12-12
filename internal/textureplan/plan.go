// Package textureplan selects storage for pages in the Ebitengine viewer.
// The Direct2D backend has its own device limits and exact-size bitmaps.
package textureplan

import "math/bits"

const (
	DefaultLimit = 8192
	TileSize     = 2048
	// Cover the resampling kernel and align the first three mip levels
	// with those of the corresponding untiled image.
	Gutter = 8
	Core   = TileSize - 2*Gutter
)

type Mode uint8

const (
	Atlas Mode = iota
	Dedicated
	Tiled
)

// Choose uses the Ebitengine 2.8 DirectX allocation model on Windows.
// A positive user limit overrides automatic splitting for memory savings.
// Atlas padding still has to fit at an exact texture-size boundary.
func Choose(width, height, limit int, windows bool) Mode {
	auto := limit <= 0
	if auto {
		limit = DefaultLimit
	}
	if width > limit || height > limit {
		return Tiled
	}
	if !windows || width <= 0 || height <= 0 {
		return Atlas
	}
	area := rounded(width) * rounded(height)
	// Split only when the single base texture would be at least 128 MiB
	// and tiling saves at least half. Copies and tile draws have a cost.
	if auto && area >= 32<<20 && tiledAxis(width)*tiledAxis(height) <= area/2 {
		return Tiled
	}
	// A regular atlas needs a padding texel on both axes. A nearly full
	// texture can also displace the small atlas that was already in use.
	if paddingDoubles(width) || paddingDoubles(height) || (area >= 8<<20 && width*height >= area*3/4) {
		return Dedicated
	}
	return Atlas
}

func paddingDoubles(n int) bool { return n >= 1024 && n&(n-1) == 0 }

// BaseBytes estimates the DirectX base level of one RGBA texture. Callers
// include any sampling gutters. Shared atlas space and mipmaps are excluded.
func BaseBytes(width, height int) int64 {
	if width <= 0 || height <= 0 {
		return 0
	}
	return 4 * int64(rounded(width)) * int64(rounded(height))
}

// Ebitengine's DirectX driver rounds each dimension up to a power of two.
func rounded(n int) int { return max(16, 1<<bits.Len(uint(n-1))) }

func tiledAxis(n int) int {
	pixels := n / Core * TileSize
	if rest := n % Core; rest != 0 {
		pixels += rounded(rest + 2*Gutter)
	}
	return pixels
}
