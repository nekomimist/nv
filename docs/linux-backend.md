# An event-driven frontend for Linux

## Decision

Keep `make linux` on Ebitengine. The Windows default can change independently.
A Linux port can start as `cmd/nvlinux` alongside it. The first prototype
should evaluate a GTK 4 window with a GPU-backed image area, with most of
the integration work spent on rendering, desktop events and packaging. It
should use the existing session, loader and settings editor. No additional
toolkit is required by the current builds.

The reason to try GTK first is the amount of desktop UI already present
in NV. Include file drops, keyboard focus, accessibility, display scaling
and modeless configuration in the evaluation. An SDL-based prototype is
worth comparing if the first design requires repeated full-image copies
or cannot present textures with the desired filtering. Budget for the
controls, settings and page dialogs in both prototypes. Compare total
memory, idle CPU, frame latency, distribution size and maintenance cost
with the existing Linux viewer before selecting a replacement.

## What already works without a desktop

Run `make test-pure`. It disables CGO and includes `navlogic` and all
`internal` packages. The IPC tests require local Unix sockets. The
[example surface and integration test](../internal/viewer/frontend_test.go)
live outside the viewer package and use its exported API. They open real
PNG files, inspect premultiplied pixels, switch fullscreen fit, rotate and
flip, reverse a spread, sort while keeping the same file and recover from
loss of the drawing surface. These commands exercise just that contract on Linux.

```sh
CGO_ENABLED=0 go test ./internal/viewer -run '^TestEventDrivenFrontend$'
go test -race ./internal/viewer -run '^TestEventDrivenFrontend$' -count=100
```

The race detector uses a native toolchain. The in-memory surface verifies
the handoff and the placement given to a renderer. Hardware rendering and
desktop behavior need separate interactive tests.

## Ownership and event flow

| Responsibility | Reuse | Linux adapter |
|---|---|---|
| Launch and preferences | `internal/launch`, `config.Load`, `config.Update`, `config.Sections` | Use a distinct endpoint while both builds coexist. Resolve Linux profile paths with case preserved. Keep launch overrides separate from saved options. |
| Input | `actions.Definitions`, `actions.Resolve`, `actions.Parse`, `Session.HandleAction` | Translate events to canonical chords. Resolve explicit shortcuts before building help. Handle window actions, pointer zoom, wheel deltas and drag thresholds. |
| Collections | `Session.Open`, `internal/collection`, `navlogic` | Decode dropped local paths into Go strings, release the native drop and submit a single ordered request. |
| Image loading | `internal/imgdecode`, `viewer.Loader`, `Session.SetCacheOptions` | Select the existing Linux codecs at build time. Keep the launch limits and use the worker's fit hints. |
| Display | `viewer.Surface`, `Placement`, `Session.Info` | Own two image slots, textures, clipping, filters, the information overlay and errors. |
| Dialogs | `Session.PageNumbers`, `JumpToPage`, `config.Sections` | Build native controls. Validate changes against the live profile, save, then publish. |

1. Start the toolkit on its UI thread. Load the settings and create an
   empty `viewer.NewSessionWithOptions` with the actual device-pixel client
   size. Call `Open` for arguments and later drops. Use logical units for
   the saved window size.
2. Implement `Wake` as a nonblocking notification that can be called by
   multiple workers. Coalesce pending notifications. Clear the pending
   flag before calling `Receive` on the UI thread so a concurrent completion
   can post another event. Keep all other surface calls on that thread.
3. Route each resolved action ID to `HandleAction`. If it returns false,
   handle the frontend command locally. Store book, reading direction and
   sort order from `Info` after a change. For continuous input, pass device
   pixels to `ZoomAt` or `Drag`. Use `Redraw` on exposure or size changes.
4. Upload immutable premultiplied RGBA data once per slot replacement,
   respecting stride and actual decoded size. Use original dimensions for
   layout. Retain the Go image only while needed. A native API that retains
   pixel pointers past a call needs its own lifetime management. Start with
   synchronous uploads, then measure the cost of tiling and partial uploads
   for pages larger than the texture or memory budget.
5. `Swap` exchanges all slot resources. `Clear` releases a slot. Apply the
   flip to the unrotated spread before rotating it. Return `ErrSurfaceLost`
   to request a fresh upload. Close the launch inbox and `Session` before
   tearing down native state. Drain or cancel queued UI callbacks.

## Acceptance checks

- Run both a Wayland and an X11 session. Cover mixed scaling, fullscreen
  transitions, loss of focus, restore, a HiDPI monitor change and a file
  drop during an unfinished open.
- Check 1:1 pixel alignment, alpha edges, moiré on synthetic patterns,
  reverse spreads, repeated panning without uploads and resuming after
  graphics resources have been discarded.
- Compare the same 31-page forward/backward book, idle intervals and
  10,000-turn workload with Ebitengine on the same Linux machine. Report
  CPU heap, process and GPU memory separately. Windows timings are useful
  for choosing workloads only.
- Keep the Ebitengine target runnable until the new build passes interaction
  checks and shows a measurable advantage on the target Linux hardware.
