# How NV displays a page

[Using NV](../README.md) · [Build and test](build.md) · [Performance measurements](performance.ja.md)

The default Windows viewer runs a Win32 message loop. Workers open books
and decode images. The UI thread owns the session and Direct2D resources.
When there is no input, repaint or completed work, the window can wait for
the next message.

| Change | Start here |
|---|---|
| Windows startup, flags and lifetime | [main_windows.go](../cmd/nvwin/main_windows.go) |
| Native events, controls and drawing | [window_windows.cc](../cmd/nvwin/window_windows.cc) and [the Go adapter](../cmd/nvwin/window_windows.go) |
| Shortcuts and help | [Shared actions](../internal/actions) and [Windows bindings](../cmd/nvwin/actions_windows.go) |
| Defaults, validation and persistence | [Configuration](../internal/config) and [Windows profile](../cmd/nvwin/profile_windows.go) |
| Page selection, reading direction and pairing | [Navigation rules](../navlogic) and [session](../internal/viewer/session.go) |
| Paths, archive members and sorting | [Collections](../internal/collection) |
| Image formats and reduced decoding | [Decoders](../internal/imgdecode) |
| Requests, caching and placement | [Event-driven viewer](../internal/viewer) |

The [Linux viewer](../startup.go) and optional Windows Ebitengine build use
the root package. They share navigation rules, collections, codecs, actions
and configuration with the Windows viewer. Their `Game` loop owns the live
view, delegates navigation through [an adapter](../game_navigation.go) and
uses a separate [texture manager](../image.go).

## From a key press to a page on screen

1. The main goroutine stays on one OS thread. The native message loop
   returns an event through `nv_next`. The Go adapter resolves a key or
   mouse chord and calls [Session.HandleAction](../internal/viewer/action.go).
   The window handles commands left to the frontend, such as fullscreen,
   settings and help. Wheel zoom uses the pointer as its anchor.
2. The session chooses a target index and direction. It submits the
   current immutable listing, requested view and pairing rules to the
   [loader](../internal/viewer/loader.go). The loader keeps the newest
   pending request. A superseded codec call may finish, but its result
   must never replace a newer view.
3. The worker looks for a version-matched page with enough detail. On a
   miss, it reads the input and [plans the spread](../internal/viewer/spread.go).
   When source sizes are available, it fits the whole spread, including
   the gap, then gives each decoder its share of the viewport. A missing
   or unreadable partner leaves the primary page usable.
4. The worker publishes the result and calls `Surface.Wake`. On the UI
   thread, `Session.Receive` checks the request, reuses matching bitmap
   revisions and uploads changed pages. `Surface.Draw` receives placement
   and source dimensions. A pan can reuse the same textures. A larger
   viewport or higher zoom can request a sharper decode.
5. After a successful presentation in a fit mode, the session can ask
   [one preload worker](../internal/viewer/preload.go) for the next view.
   A foreground request can join a matching decode. A skipped prediction
   leaves the page available for a normal attempt.

### Opening or replacing a book

Command-line arguments, forwarded paths and file drops all reach
[Session.Open](../internal/viewer/open.go). Enumeration runs separately
from decoding. A newer open supersedes a pending one. If enumeration fails
or finds no images, the current book stays open.

[Collection building](../internal/collection/open.go) preserves the input
order and sorts within each input. A single image selects that file among
its siblings. Archive identity includes the physical member index so two
entries with the same name remain distinct. A sort or rescan can reselect
the same entry. Opening a new book resets the view and learned page shapes.
Replacing the listing or reloading invalidates earlier work and cache entries.

### Choosing a spread

Use the **original** page dimensions for navigation, regardless of the
preview resolution. Forward movement starts a candidate spread at the
target page. Backward movement ends it there. The session remembers
single-page boundaries so going back can retrace an uneven sequence.
A one-page move or explicit jump lets the reader realign the pair.

`J` records the proportions of visible scans. If both candidates match
learned proportions, they stay separate. Reading direction determines
which page is on the left. Flip the assembled spread before rotating it.
[Viewport calculations](../internal/viewer/viewport.go) map that result to
device pixels and align the image at actual size.

## Where the bytes live

| Data | Owner and lifetime |
|---|---|
| Encoded file or archive member | Each worker owns an [ArchiveCache](../internal/collection/archive_cache.go). Borrowed bytes are read-only until the next borrow or close. `PreserveInput` protects the first input across one more read. |
| Decoder output | A [Frame](../internal/viewer/decode.go) owns its pixels until `TakeImage` consumes it. Packed NRGBA, NRGBA64 and RGBA64 convert in place. Other layouts may need a new RGBA buffer. |
| Reusable page | The [LRU](../internal/viewer/cache.go) charges the capacity of the pixel slice. A 16-bit image compacted in place still occupies its original allocation. |
| Displayed page | The surface owns two slots. A bitmap can outlive eviction of its CPU copy. A large page can also retain immutable Go pixels for subsequent region uploads. |
| Temporary memory | Codecs, archive dictionaries, upload buffers and the graphics driver have independent lifetimes. The cache budget alone cannot predict peak process or GPU memory. |

The Windows defaults retain up to 16 reusable pages within 128 MiB.
Input bytes and decoded RGBA size have separate per-page limits.
Preloading covers JPEG, PNG and WebP from disk or ZIP. It caps each
input at 8 MiB and its full RGBA size at 32 MiB. A preload count of one
prepares one page. Larger counts allow its partner in the same predicted
view.

Two foreground decodes may overlap when both inputs are already staged
independently. [canOverlap](../internal/viewer/spread.go) checks processor
availability, image and input sizes, PNG row storage and any preload
already in progress. Archive reads stay serialized within a worker.

### Decode size and display quality

The decoder reports source dimensions separately from the pixels it
returns. This lets a JPEG preview fill the screen without changing the
meaning of 100% zoom. The native builds use WIC for Windows JPEG,
libjpeg-turbo on Linux and libwebp on both. Eligible PNG files can be
reduced as rows are decoded. Other PNG layouts use WIC or libpng.
Windows links libjxl, which is optional on Linux. Untagged Go tests use
the Go decoder paths. See [build tags and checks](build.md).

On Windows, [region uploads](../cmd/nvwin/region_windows.go) apply to
decoded pages of at least 128 MiB when enabled. A slot can display a
smaller overview or a padded region at full detail. Panning inside that
region reuses the bitmap. When the filter needs a wider sampling area or
the region covers most of the image, NV uploads the full bitmap and can
release the slot's extra CPU reference. This trades RAM for lower GPU
memory use during close inspection of large pages.

## Window and profile lifetime

- [Single-instance forwarding](../internal/launch) distinguishes the
  frontend, Windows user, desktop session, elevation and configuration
  path. An inbox accepts requests even before the window exists. It
  keeps the latest selection. An activation request alone preserves it.
- Resolve explicit bindings, including empty lists, before assigning
  defaults. The Controls window displays the resulting bindings.
  [Settings](../cmd/nvwin/settings_windows.go) builds a draft from
  `config.Sections`. Saving merges the edited fields with the live
  settings so actions taken while the dialog was open survive.
- The profile tracks disk values, launch overrides and live preferences.
  When saving a draft or exiting, `config.Update` merges changed fields
  into the latest file. Windows serializes saves between NV instances.
  Changes to the same field can conflict. Unknown fields survive updates,
  launch overrides expire on exit and invalid files are left intact.
- A DPI change discards the old client pixels and invalidates the whole
  window. During an interactive move or resize, redraw inside the native
  loop so the new monitor never needs a second input event to repaint.
- On exit, stop accepting launches, save preferences and close the
  session. Wait for workers before destroying the window they can wake.

## Linux and the Ebitengine frontend

The Ebitengine image worker reads, decodes and uploads each page.
[Texture selection](../internal/textureplan/plan.go) determines whether
it uses an atlas, a dedicated texture or tiles. Its cache tracks texture
allocations separately from the event-driven viewer's Go pixel cache.

The root [action dispatcher](../actions.go) and shared graphics state
are process-wide. Tests that initialize the root package need a display.
When adding a shared preference, check the [root editor](../settings_ui.go)
as well as `config.Sections`. The root editor has separate paths for
formatting, numeric input and keyboard adjustments.

### Adding an event-driven frontend

A separate frontend can implement [viewer.Surface](../internal/viewer/session.go)
alongside the current Linux application. The [in-memory example](../internal/viewer/frontend_test.go)
opens real PNGs and exercises pairing, transforms, sorting and recovery
without a desktop. Run it with `CGO_ENABLED=0 go test ./internal/viewer -run '^TestEventDrivenFrontend$'`.

1. Start the toolkit on its UI thread. Report client size in device pixels,
   save window size in logical units and use `AllowFitUpscale` to express
   fullscreen policy. Use a distinct launch endpoint with case-sensitive
   Linux paths. Send arguments and drops to the same session.
2. Make `Wake` nonblocking and safe for multiple workers. Coalesce posted
   events, clearing the pending flag **before** `Receive`. Run all other
   surface calls on the UI thread. Map exposure and resize to `Redraw`.
3. Upload immutable premultiplied RGBA with its actual stride. The
   Windows adapter retains large images in Go and passes pixel pointers
   to native code only during a synchronous upload. `Swap` exchanges all
   resources for both slots. `Clear` releases one. Return
   `viewer.ErrSurfaceLost` to request one recovery attempt.
4. Reuse the resolved actions, settings schema and session information
   for native menus, controls and dialogs. This keeps the new frontend
   independent of the root game's graphics state.

A GTK 4 prototype could test native dialogs, accessibility and GPU-backed
drawing together. If texture copies or filtering prove costly, compare
SDL including the work to supply equivalent controls. Exercise Wayland
and X11, mixed scaling, fullscreen, file drops during loading and device
loss. Compare idle CPU, page latency, process and GPU memory with the
current viewer on the same Linux machine.
