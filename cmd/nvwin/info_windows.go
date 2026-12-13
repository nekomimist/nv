//go:build windows && cgo && native_decode

package main

/*
#include "window.h"
*/
import "C"

import (
	"fmt"
	"path/filepath"
	"strings"

	"nv/internal/collection"
	"nv/internal/viewer"
)

// A comparable snapshot avoids formatting, UTF-16 conversion and a second
// cgo call when a pan changes only the image's position.
type annotation struct {
	viewer.ViewInfo
	scale float64
	angle int
	flip  viewer.Flip
	size  float64
	fast  bool
}

func (a annotation) text() string {
	if a.First == 0 {
		if a.Total == 0 {
			return "No image"
		}
		return "No page to display"
	}
	var b strings.Builder
	fmt.Fprint(&b, a.First)
	if a.Pages[1].Number > 0 {
		fmt.Fprintf(&b, "–%d", a.First+1)
	}
	fmt.Fprintf(&b, " / %d    ·    %.1f%%", a.Total, a.scale*100)
	if a.Book {
		if a.RTL {
			b.WriteString("    ·    RTL")
		} else {
			b.WriteString("    ·    LTR")
		}
	}
	if a.angle != 0 {
		fmt.Fprintf(&b, "    ·    %d°", a.angle)
	}
	if a.flip&viewer.FlipHorizontal != 0 {
		b.WriteString("    ·    Flip H")
	}
	if a.flip&viewer.FlipVertical != 0 {
		b.WriteString("    ·    Flip V")
	}
	if a.Order != collection.Natural {
		fmt.Fprintf(&b, "    ·    %s", a.Order)
	}
	if a.fast {
		b.WriteString("    ·    Fast")
	}
	for _, p := range a.Pages {
		if p.Number == 0 {
			continue
		}
		b.WriteString("\n")
		if a.Pages[1].Number != 0 {
			fmt.Fprintf(&b, "%d    ", p.Number)
		}
		fmt.Fprintf(&b, "%d × %d", p.Source.X, p.Source.Y)
		if p.Source != p.Decoded && p.Decoded.X > 0 {
			fmt.Fprintf(&b, "  →  %d × %d", p.Decoded.X, p.Decoded.Y)
		}
		name := p.Path.Path
		if p.Path.EntryPath != "" {
			name = p.Path.EntryPath
		}
		b.WriteString("    ·    ")
		b.WriteString(strings.Map(func(r rune) rune {
			if r < 32 {
				return ' '
			}
			return r
		}, filepath.Base(name)))
	}
	return b.String()
}

func (w *window) toggleInfo(a *viewer.Session) {
	if w.infoSession != nil {
		w.infoSession = nil
		w.info = annotation{}
		C.nv_info(w.ptr, nil, 0)
	} else {
		w.infoSession = a
	}
	a.Redraw()
}

func (w *window) updateInfo(p viewer.Placement, angle int) {
	info := annotation{ViewInfo: w.infoSession.Info(), scale: p.Scale, angle: angle, flip: p.Flip, size: w.profile.active.FontSize, fast: w.fastScale}
	if info != w.info {
		w.info = info
		size := min(32, max(12, info.size*.625))
		C.nv_info(w.ptr, wide(info.text()), C.float(size))
	}
}
