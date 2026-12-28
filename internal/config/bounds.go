package config

// Bound carries the shared limits for JSON settings and both settings UIs.
// Interactive edits must stay in [Min, Max]. Loading also needs a fallback
// for missing or corrupt values.
type Bound[T int | int64 | float64] struct{ Min, Max, Def T }

// Normalize resets values below the minimum and clamps excessive values.
func (b Bound[T]) Normalize(v T) T {
	if v < b.Min || v != v {
		return b.Def
	}
	return min(v, b.Max)
}

var (
	// Current window size.
	WindowWidthBound  = Bound[int]{Min: MinWidth, Max: 8192, Def: DefaultWidth}
	WindowHeightBound = Bound[int]{Min: MinHeight, Max: 8192, Def: DefaultHeight}

	// Default (fallback) window size.
	DefaultWindowWidthBound  = Bound[int]{Min: MinWidth, Max: 8192, Def: DefaultWidth}
	DefaultWindowHeightBound = Bound[int]{Min: MinHeight, Max: 8192, Def: DefaultHeight}

	// Image cache size, in images.
	CacheSizeBound = Bound[int]{Min: 1, Max: 64, Def: 16}

	// Preload queue length, in images.
	PreloadCountBound = Bound[int]{Min: 1, Max: 16, Def: 4}

	// Forced page-transition animation length, in frames.
	TransitionFramesBound = Bound[int]{Min: 0, Max: 60, Def: 0}

	// Maximum image dimension before tiling; 0 means "use the
	// built-in tiling threshold" and is both the floor and the default.
	MaxImageDimensionBound = Bound[int]{Min: 0, Max: 16383, Def: 0}

	// Aspect ratio threshold used to decide book-mode page compatibility.
	AspectRatioThresholdBound = Bound[float64]{Min: 1.0, Max: 3.0, Def: 1.5}

	// UI font size, in points.
	FontSizeBound = Bound[float64]{Min: 12.0, Max: 72.0, Def: 24.0}

	SensitivityBound   = Bound[float64]{Min: 0.1, Max: 5, Def: 1}
	DoubleClickBound   = Bound[int]{Min: 100, Max: 1000, Def: 300}
	DragThresholdBound = Bound[int]{Min: 1, Max: 20, Def: 5}
)
