package viewer

import "nv/internal/collection"

// HandleAction executes a resolved action ID on the UI thread. It returns
// false for window commands and unknown IDs. Frontends own bindings,
// pointer-centered zoom, dialogs and persistence of changed preferences.
func (a *Session) HandleAction(id string) bool {
	switch id {
	case "next":
		a.Move(1)
	case "previous":
		a.Move(-1)
	case "next_single":
		a.MoveOne(1)
	case "previous_single":
		a.MoveOne(-1)
	case "jump_first":
		a.First()
	case "jump_last":
		a.Last()
	case "zoom_in":
		a.ZoomBy(1.25)
	case "zoom_out":
		a.ZoomBy(.8)
	case "fit_window":
		a.Fit()
	case "zoom_reset":
		a.ActualSize()
	case "zoom_fit":
		a.CycleZoom()
	case "pan_left":
		a.Pan(-1, 0)
	case "pan_right":
		a.Pan(1, 0)
	case "pan_up":
		a.Pan(0, -1)
	case "pan_down":
		a.Pan(0, 1)
	case "reload":
		a.Reload()
	case "rotate_left":
		a.RotateLeft()
	case "rotate_right":
		a.Rotate()
	case "flip_horizontal":
		a.Flip(FlipHorizontal)
	case "flip_vertical":
		a.Flip(FlipVertical)
	case "toggle_book_mode":
		a.ToggleBook()
	case "mark_prejoined_spread":
		a.MarkSpread()
	case "toggle_reading_direction":
		a.ToggleDirection()
	case "cycle_sort":
		order := a.order + 1
		if order > collection.Entry {
			order = collection.Natural
		}
		a.SetOrder(order)
	case "expand_directory":
		a.RefreshDirectory()
	default:
		return false
	}
	return true
}
