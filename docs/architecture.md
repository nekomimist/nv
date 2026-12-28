# Architecture Notes

## Summary

The Windows executable starts in `cmd/nvwin/main_windows.go`. Its UI
thread dispatches Win32 messages, presents Direct2D bitmaps and owns the
native dialogs. The event-driven session in `internal/viewer` owns the
collection, navigation and decoding schedule. On Linux, and in the optional
Windows Ebitengine build, the root package runs an Ebitengine game loop.
Both use the same settings file, action names, collection readers, codecs
and book-mode decisions.

| Build | Entry point | Display state | Graphics |
|---|---|---|---|
| `make windows` or `make windows-arm64` | `./cmd/nvwin` | `viewer.Session` | Direct2D, DirectWrite |
| `make linux` or `make windows-ebiten` | `.` | `Game` | Ebitengine, EbitenUI |

The [Linux backend plan](linux-backend.md) identifies what a new frontend
can reuse and how to test its behavior independently of Win32.

## Current Layout

- `startup.go`
  - Ebitengine entry point
  - Flag parsing
  - Config load and launch wiring
- `game_state.go`
  - Main state container (`Game`)
  - Shared display metadata types
  - Interface implementations that expose state/actions
- `game_navigation.go`
  - Navigation/display adaptation around `navlogic`
- `game_runtime.go`
  - Settings application, fullscreen/window state, shutdown
- `game_viewport.go`
  - Zoom/pan state and viewport calculations
- `game_loop.go`
  - Ebiten `Update`, `Draw`, and `Layout`
- `renderer.go`
  - Rendering implementation
  - Image canvas and lightweight info/page-input/transient overlays
  - Draws from `RenderState`
- `ui_controller.go`
  - Retained EbitenUI tree, theme, Help and Settings panels
  - Help uses one scrollable three-column action/binding/description grid
  - Page-local image-load error cards
- `input.go`
  - Frame-by-frame input coordination
  - Keyboard and mouse mode switching
  - Drag/click conflict handling
- `internal/actions/`
  - Action catalog, key and mouse chord parsing, validation and explicit overrides
- `internal/config/`
  - Shared JSON model, defaults, bounds, draft editor fields and conflict-aware updates
- `actions.go` and `config.go`
  - Root-package adapters for Ebitengine dispatch, logging and persistence
- `image.go`
  - Ebiten textures, async loading, preload queue, resolution-tiered LRU cache
- `internal/collection/`
  - Enumeration and natural sorting of files, directories and archive entries
  - Shared ZIP/RAR/7z read abstraction (`archiveHandle`)
  - Bounded archive-handle cache owned by the async load worker
- `internal/launch/`
  - Local process ownership, path forwarding and acknowledgement
- `internal/viewer/`
  - Shared file and archive decoding, device-pixel placement and pan limits
  - Event-driven session, action dispatch, latest-request loader and decoded page cache
- `cmd/nvwin/`
  - Win32 messages, input bindings, profile selection, Direct2D and native dialogs
- `sort_strategy.go`
  - Sort strategy abstraction and implementations

## Event-driven frontends

The Win32 command has no Ebitengine dependency. The Ebitengine application
uses `viewer.Decode` and `viewer.Place` but retains its own navigation state,
event loop and texture cache. Both use `internal/collection`, `navlogic` and
`internal/imgdecode`.

An additional event-driven frontend can implement `viewer.Surface` and map
its own input events to `viewer.Session` methods. Keep window handles, key
codes, device textures and message dispatch in the frontend. Report client
sizes in device pixels. Only `Wake` runs on the worker. It must signal the
event loop without waiting for the UI thread. Call `Session.Receive` there
to consume the latest result and `Session.Redraw` on resize or exposure.
Close the session before destroying the window so the last wakeup is safe.
`internal/viewer/frontend_test.go` implements this contract from outside
the package and handles device loss through `viewer.ErrSurfaceLost`.

Win32 normally posts a redraw request from `WM_PAINT`. During a title-bar
drag or border resize, Windows runs a nested message loop that can consume
that request. On `WM_DPICHANGED` the viewer discards the old client pixels
and invalidates the whole window, including its frame. Inside the move
loop it calls `Session.Redraw` synchronously on the UI thread, using a
`cgo.Handle` scoped to `window.run`. This updates placement, visible image
regions and the overlay together. Ordinary moves add no drawing work.

Pass resolved action IDs to `Session.HandleAction`. Navigation, transforms,
spreads, sorting, reload, fit and keyboard zoom are portable. A false return
leaves the action to the frontend. Use `ZoomAt` for pointer-centered wheel
zoom and `Drag` for relative movement in device pixels. `Session.Info`
reports the active book preferences and page metadata independently of the
underlying graphics resources.

`Surface.AllowFitUpscale` controls whether a small canvas can grow to
fill the viewport. Win32 uses the resulting window style after each
fullscreen toggle. Both viewers cap windowed fit at 1:1 and allow
enlargement in fullscreen. Manual zoom persists across a toggle. The
session extends the manual range to include the current and fit scales
so a zoom step never moves in the opposite direction.

`Surface.ReportError` lets each frontend present failures even when its
title bar is hidden. Win32 uses modeless dialogs for page input, controls
and fullscreen errors. The main message loop handles controls shortcuts,
passes other dialog keys to `IsDialogMessageW` and continues to accept
loader notifications. `Session.PageNumbers` reports one-based page numbers
and returns zeros for an empty or changing listing. `Session.JumpToPage`
checks the number again before resetting the pairing history and selecting
the new anchor.

Win32 applies the native aliases to `internal/actions` defaults, then
`actions.Resolve` gives authored bindings priority, including empty lists.
The resulting chord map in `cmd/nvwin/actions_windows.go` handles key repeat
and mouse actions. The help dialog uses the same effective lists. Opening
the dialog copies the rows into native storage.
`cmd/nvwin/help_windows.h` measures the keys and descriptions
with the dialog font, then draws the rows in two native list boxes or one
scrolling list when space is limited. The list boxes retain the text for
accessibility. DPI and display settings changes trigger a new layout.
Closing the dialog releases its rows, icon and fonts. The shared viewer
and image renderer have no dependency on these controls.

The native settings window renders `config.Sections` using common controls.
On Save, only fields changed since opening the dialog are applied to a
fresh snapshot of the live settings. This preserves keyboard changes and
resizes while the dialog is open. Validation errors select the affected
field. Disk errors leave the draft open. A successful write updates the
view, mouse, sort order, cache and window on the UI thread. The information
overlay compares the current page metadata, scale, angle, flip and font
before rebuilding its DirectWrite layout. Moving an unchanged view can
reuse the same layout.

To open asynchronously, create the session with an empty listing and
call `Session.Open` on the UI thread. Launch arguments and file drops
use the same path. One worker coalesces pending opens and checks for
cancellation between directory or archive entries, or between batches
of up to 1,024 entries when scanning for siblings. A filesystem call,
sort or codec already running can finish. The UI installs the listing
and initial page together. A failed listing preserves the current book.
Requests carry an immutable listing. Replacing it advances the generation,
flushes both workers' archive handles and invalidates old pixels, including
when the first request for the new book is superseded before it runs.
The workers stay alive across books. The Win32 adapter owns each pending
`HDROP`, copies variable-length UTF-16 names into Go strings and calls
`DragFinish` on consumption, replacement or close.

In book mode a forward load starts at the requested page. A backward load
ends immediately before the current view, including after an End jump.
The worker decodes the required page first, then tries the neighbor. The
result is in reading order. The UI applies the current reading direction
when presenting it. An incompatible or unreadable neighbor leaves the
required page visible. Only single-page boundaries need navigation history.
Shift with a navigation key changes the anchor by one page and resets that
history. The resolved single-page action determines the step, including
with custom bindings.
The worker gets an immutable snapshot of the session's learned spread
ratios. Both the optional decoder and the cache-hit path use the same rule.
On a miss, `imgdecode.DecodeBytesIf` gives the worker the neighbor's source
dimensions before allocating its output pixels. Rejection returns only the
dimensions. The file read or archive extraction still takes place. A GIF
needs the actual first frame because its canvas can be larger than that frame.
Leaving book mode or marking a spread keeps the first page in reading
order on the surface. It may need more detail at the new fit scale.
The session distinguishes spread fit, single-page fit and manual zoom
even when the numeric decode hints coincide. Refinement and device
recovery preserve an existing single page. A zoom-out or resize that
returns within the resident resolution retires a pending refinement,
including a completed result still waiting for the next UI event.

Dragging starts at the visible position, including while waiting for
a higher resolution. The session discards motion past a page edge, so
reversing direction takes effect immediately. Fit mode and drags that
leave both axes unchanged skip the draw. Paint events still force one.

Each loader worker owns its archive handles. The loader coalesces pending
work and checks demand again between reading and decoding. A running
codec can finish after navigation, but only the latest request can present
pixels. If the user returns to the same page during a read or decode, the
worker can retain its pixels in the LRU when the generation and decode
hint still match. This includes a spread partner that became the required
page. The new request verifies the file version before reuse.

Native RGBA pixels pass directly to the upload callback. For other
formats, the worker converts the pixels. `Frame.TakeImage` consumes the frame
once and converts dense NRGBA, NRGBA64 and RGBA64 in place for both frontends.
The 16-bit path retains the original capacity, which counts towards the LRU
budget. Display decodes of native JPEG XL bypass that conversion.
Strided sources retain the existing separate conversion path.
Direct2D copies pixels synchronously with the supplied stride. Bitmaps
larger than the device limit use overlapping views of that same buffer.
For ordinary pages the window keeps only Direct2D resources after upload.
The worker returns pages in reading order. The session assigns them to
left and right slots using the current direction. An immutable revision per
decode lets it reuse a slot across book-mode changes without retaining the
extra pixel buffers in the session. Reversing a spread swaps both the
textures and any retained source references on the UI thread.

`Placement.Flip` reflects the entire canvas about its center before the
quarter turn. Both axes refer to the unrotated spread. This changes only
the transform, so it preserves reading order and reuses resident bitmaps.
For a partial upload, `VisiblePixels` undoes rotation and reflection before
applying the slot offset. A newly exposed region may need another upload.

For pages of at least 128 MiB of decoded RGBA, the Windows surface can
retain the immutable pixels in Go until a complete upload, replacement
or clear. In this case `Upload` accepts the buffer and `Draw` transfers
the visible region plus a 12-pixel filter margin and 256–1024 pixels
for small pans. `Placement.VisiblePixels` inverts the canvas transform
and maps each page to its own decoded grid. Native code borrows the
original pointer for one call and draws the bitmap at its decoded offset.
When at least half the image would be transferred, or either axis falls
below 0.78 screen pixels per decoded pixel, use a full bitmap. The scale
cutoff avoids changing Direct2D's high-quality cubic sampling phase as
the visible region moves. `-partial-upload=false` bypasses this path.

When a matching smaller bitmap was cached, a refinement can also pass
those pixels as `Page.Overview`. Reuse requires matching index, file
version and source dimensions. The surface accepts an overview of up to
32 MiB and uses it if both axes cover the entire display target. This
can avoid uploading the full bitmap when returning to fit. The cache
never retains the overview through another entry. The surface may keep
it after eviction until it releases the large page.

The event-driven loader keeps an LRU of immutable RGBA pages. Win32
starts with `cache_mib` (128) and `cache_size` (16) from the shared
profile. A zero MiB budget disables both retention and preloading. Each
index belongs to the current listing. File identity, size and modification
time identify the backing file or archive. F5 drops the cache and reopens
archives even when those fields match. A higher resolution can satisfy a smaller request.
The reverse requires another decode. When opening a spread, the worker
looks up its partner before caching the required page. It can then reuse
the partner even if inserting the first page evicts it. The budget charges
the capacity of the pixel slice, with a separate count limit for small images.
Temporary buffers, uncached results and Direct2D resources are additional.

For fit requests, the foreground worker can plan both page sizes together
for JPEG, PNG and WebP files on disk or in ZIP archives. It takes dimensions
from version-checked cache entries or probes the same bytes it will decode.
The combined width includes the page gap. The taller page sets the height.
Each page gets its proportional share of each axis, rounded up. The worker
checks both cached resolutions against these targets. A small first page
or an initial read over 8 MiB skips the second probe. If an apparently
compatible partner fails to decode, the first page can be refined to the
single-page target. Manual zoom already specifies per-page requirements.

The foreground worker can decode a compatible pair concurrently when
both inputs are already staged, no preload is in flight and GOMAXPROCS
is at least two. Each page must have at least one million pixels and
fit in 32 MiB of full-resolution RGBA. Two JPEG inputs can each use up to
8 MiB. Other pairs must fit in 8 MiB combined. Both signatures and source
dimensions are checked. PNG filtered rows for the pair must fit the 32 MiB scratch
budget, including one filter byte per row. The extra goroutine receives
only its own borrowed bytes. No archive handle is shared between codecs.
Even on cancellation or failure, the foreground worker joins both decodes
before reusing the buffers, closing handles or publishing a result.

After a fit-mode presentation, the session can schedule one view in the
direction of travel. One extra worker owns the latest plan and decodes at
most one page at a time. It checks input length, file signatures and source
dimensions before decoding. The second prediction requires an eligible
first page and uses the same spread rules as the foreground, including
learned ratios and known single-page boundaries. After a spread, the
worker estimates half the window width per page for a predicted pair.
The foreground worker verifies the actual layout before accepting it.
Keeping the first bitmap after B or J replaces the plan. The LRU reserves
space by index for cached visible pages and the first prediction, even
when a rejected neighbor was accessed more recently.
RAR and 7z reads stay on the foreground worker. A matching request
can take over a prediction in progress. A jump, reload or change of resolution
releases that wait. Speculative completion never posts a window message.
Neither worker holds the shared lock across file reads, codecs or UI callbacks.
Shrinking the budget evicts excess pages immediately. Pausing preloads
withdraws the current prediction and queues a release of idle handles.
A worker first enabled from Settings inherits the launch-time JPEG mode and
input and output limits. A preload count of 1 omits the speculative partner.

Win32 checks the encoded length of ordinary files and the unpacked
length of ZIP, 7z and RAR entries before allocating. Unknown-size entries
use a bounded stream. The decode limit uses the reduced resolution for
native JPEG and WebP and the full canvas for PNG and JPEG XL. Registered
decoders must pass a full-size header check before
fallback. These checks do not account for codec scratch space, high bit
depth intermediates, archive dictionaries, multiple frames or the GPU.
The Ebitengine viewer keeps its existing per-file size policy.

Run `make test-pure` to exercise the portable packages. On Windows with the
native dependencies installed, run `go test -tags native_decode ./cmd/nvwin`
for hidden-window tests. Add `-bench BenchmarkDirect2DUpload -benchmem` to
measure CPU-side bitmap creation, excluding GPU completion and presentation.
`BenchmarkWindowRevisit` includes the worker handoff and EndDraw on a hidden
window. `BenchmarkRevisit`, `BenchmarkBookFit` and `BenchmarkSpreadCache`
in `internal/viewer` stop before upload. `BenchmarkBookFit` measures both
decoded pixel buffers on a cache miss. `BenchmarkSpreadCache` varies the
cache budget across two spreads with 30 MiB of full-resolution RGBA per
page or 1.875 MiB per fitted native preview. Run the Windows-only
`BenchmarkSpreadWorkingSet` with one format per process to measure peak
working set and commit for cache misses.

`testdata/viewperf` measures both applications on an interactive Windows
desktop. Pass Ebitengine via `-regular` and Win32 via `-preview`.
The test copies each to a temporary directory with a private profile and
synthetic ZIP. It checks the center
pixel of its child window after launch and on every page change. Keep the
center visible. Use `-pages 31 -turns 1` for 30 forward turns and 30 back,
or the default two pages for warm revisits. The measurement includes message
dispatch, composition and sampling. It does not measure display scanout.
Use `-check-restore` to verify forwarding to a minimized window. See
[Windows measurements](windows-default.ja.md) for longer runs and the
scope of process, graphics and cache counters.

### Direct2D downscaling

Win32 chooses the sampling filter per page using the ratio of displayed
pixels to decoded pixels. This accounts for decoders that already
reduced the image. At 1:1 the translation of each page is snapped to device
pixels after rotation and centering. At 61% to just below 100% a single
bitmap is filtered horizontally and vertically with two Direct2D convolution
effects before cubic interpolation. All kernels cancel a one-pixel alternating
signal. Below two thirds, nine samples also attenuate two cycles per five
pixels. Higher ratios use seven samples, except for images decoded at
original resolution displayed from 90% to just below 100%. Their eleven
samples retain more detail at 2.5 pixels per cycle. Reduced decodes keep
the stronger rejection to avoid emphasizing aliasing from the codec.
The effect graph is reused until the kernel or page changes.

Fast mode (`A` or `-fast-scale`), tiled images and targets without the effects
use multisample linear down to 77% and high-quality cubic below that.
Stronger reductions always use high-quality cubic. A target without an
ID2D1DeviceContext falls back to linear sampling. The thresholds were chosen
using synthetic patterns. The filters increase GPU work on modest reductions.

The standalone Windows test renders alternating black and white rows and
columns into a Direct2D bitmap, reads it back and measures residual contrast.
It checks a lower-frequency signal and pixel alignment across four rotations
of an odd-sized spread. Pass `--bench` for offscreen draw timings with a
synchronous one-pixel readback. On a non-interactive Windows session, pass
`--warp` to use a software D3D11 device without creating a window. This
checks the same bitmap uploads, effects and transforms. It does not measure
GPU performance, swap chain creation or presentation.

```sh
x86_64-w64-mingw32-g++ -std=c++17 -O2 cmd/nvwin/testdata/downscale.cc \
  -ld2d1 -ld3d11 -luser32 -lshell32 -lgdi32 -static -o /tmp/nv-resample.test.exe
/tmp/nv-resample.test.exe
/tmp/nv-resample.test.exe --warp
```

The Windows-only package `cmd/nvwin/testdata/scaling` feeds synthetic JPEG
waves and two-color dot screens through the native decoder, the production
draw function and the same readback fixture. Build it explicitly with
`go test -a -c -tags native_decode ./cmd/nvwin/testdata/scaling` using the
Windows toolchain. A forced rebuild picks up changes to C++ sources included
from the parent directories. Run the binary with `-warp` for software rendering.
`-test.v` prints individual measurements. To compare process peaks, run
`-test.run TestPeak -div 2` with and without `-fast-jpeg` in fresh processes.
The test also accepts divisors 1, 4 and 8.

## Startup Flow

Win32 parses the command line and loads the profile before opening any
window. The first instance creates the native window, restores its saved
client size in logical pixels, then constructs an empty `viewer.Session`.
Opening arguments is asynchronous. Shutdown detaches the inbox and closes
the listener before persisting changed preferences. The session drains its
workers before native resources are destroyed.

The Ebitengine startup sequence in `startup.go` follows these steps.

1. Parse flags and configure log output.
2. Load config from the default path or `-c`.
3. Acquire the single-instance endpoint for that config path. If another
   instance owns it, forward the open request to that instance and exit.
4. In the primary instance, collect image paths from files, directories, or archives.
5. Create `ImageManager` with cache and preload settings, then create `Game`.
6. Set up keyboard and mouse bindings, `InputHandler` and `Renderer`.
7. Apply the initial display state, connect the single-instance bridge to
   the game, and configure the window.
8. Run `ebiten.RunGame`.

### Forwarding launches to Ebitengine

On Windows a local, overlapped named pipe keeps a pending instance open
across handoffs. Shutdown cancels a pending connect, waits until Windows has
finished with its state, and closes any active exchange. On Unix the socket
listener owns removal on close. A second process only tries to reclaim a
refused socket after checking its identity.

The exchange uses JSON directly on the connection. The shared
`internal/launch` reader limits each request and response to 8 MiB.
Dialing, reading the request and writing a message each have a 3-second
timeout. After dialing, the forwarding process allows 30 seconds for the
exchange including file enumeration. A new client includes the expiration
time. The primary checks
it before enumeration and again before queuing the result. Old clients can
still omit this field. An acknowledgement means the request is queued.
Enumeration remains serial and a blocked filesystem operation can run
past the deadline.

### Forwarding launches to Win32

Win32 uses a separate endpoint by default. Its key includes the application
identity, user SID, Windows session ID, elevation state and lowercased
absolute configuration path. `-single-instance=false` skips the endpoint.
A secondary process forwards its absolute paths or requests activation
before creating any window or Direct2D resources. Only the primary's
options apply. Activation restores a minimized window without reopening
the current collection.

`launch.Inbox` accepts the latest selection even during window creation.
An activation request preserves any queued paths. Acknowledgement means
the selection was accepted for asynchronous opening. The same wakeup as
a decode completion brings the UI thread back to `Session.Open`. Errors
appear in the primary's title. The inbox detaches its nonblocking wake
callback under a lock before the session and window shut down.

## Ebitengine design boundaries and shared image loading

### `Game` is still the orchestration hub

`Game` owns most runtime state, including:

- current index and display mode
- zoom/pan state
- overlay state
- page input state
- settings UI state
- persisted config state
- references to renderer, input handler, and image manager

`Game` also implements multiple interfaces used internally:

- `InputActions`
- `InputState`
- `RenderState`

This keeps wiring simple, but it also leaves ownership concentrated in
one type even after the `main.go` split.

### Rendering is read-only

`Renderer` depends on `RenderState` and mostly avoids making display
decisions itself. The decision about whether to show one image or two
images is computed in `Game.calculateDisplayContent()`, then rendered from
the resulting `DisplayContent`.

This is one of the cleaner boundaries in the current codebase.

### Input is action-driven with special modes

The root action adapter in `actions.go` uses `actions.Definitions()`.

- key strings are interpreted by `KeybindingManager`
- mouse strings are interpreted by `MousebindingManager`
- `InputHandler` coordinates per-frame processing
- actual behavior dispatch goes through the shared `ActionExecutor`

Three modes bypass or gate the generic action flow for practical reasons:

- help UI mode
- page number input mode
- settings screen input mode

Help and Settings block viewer input while their retained UI is active.
Page-error cards are non-modal and hold no interactive widgets, so keyboard
and mouse navigation keep working while the pointer is over a card.

### Image loading is the main subsystem boundary

`ImageManager` is the main functional abstraction outside `Game`.
`DefaultImageManager` currently provides:

- image path storage
- archive entry discovery
- async cache-miss loading
- preload queue management
- LRU cache eviction
- large-image tiling before Ebiten image creation when dimensions exceed the
  configured threshold
- bounded reuse of open archive handles (via `archive_cache.go`) so
  sequential reads through solid RAR/7z archives do not re-decompress
  preceding entries on every load

The natural sort skips the group's common prefix up to a number boundary.
It compares runs of ASCII digits by significant length and then by value
without parsing fixed-width integers. Padding differences break ties
only after all other components compare equal. Both frontends match an
opened file to its siblings by cleaned name, then check file identity
before accepting a case variant. Sibling enumeration filters files before
sorting. The Ebitengine viewer keeps lexical directory order in entry mode.

An archive entry's `EntryPath` shares storage with the suffix of its
display path. Each collected archive page carries its one-based position in
`ImagePath.EntryNumber`. The position counts directories and non-image
members too. ZIP and 7z reuse the reader's directory slice and check the
name at that position. RAR advances to the position and reopens for a
backward read. A name-only request (number zero) scans for the first
match. This keeps duplicate names distinct through sorting, preloading
and caching. The Win32 session indexes its immutable list directly.

Each `ArchiveCache` holds up to 8 MiB of reusable input buffers strongly.
If a second buffer of at most 8 MiB would exceed the limit, the worker
keeps only a weak reference to its storage for the next spread. This
spare never satisfies a request without a fresh read.
A decoder using `BorrowImage` or `BorrowAhead` must consume the bytes before
the next borrow or `CloseAll`. The foreground worker can call `PreserveInput`
to keep the first page valid through one more borrow when planning a spread.
The cache clears its reuse key before overwriting the
buffer, even if the read fails. An identical foreground archive request can
reuse the last entry after checking the file version and current size limit.
This avoids reopening a solid RAR after checking a prospective partner.
An input that outgrows its buffer can reserve up to 12.5% over the previous
capacity, capped at the 8 MiB worker budget. The previous bytes are discarded.

A 7z handle retains at most one useful position in an unfinished solid
stream. On a rewind or a switch away from that stream it rebuilds the
directory on the open file. This discards decoder dictionaries retained
by the upstream reader at unusable offsets. Sequential reads continue to
reuse the current dictionary.

When moving backwards by a short distance, `solid.go` can save up to
eight earlier image members from a prefix that must be decoded anyway.
This uses the remaining input budget, including any spare for a spread.
7z requires the same stream. RAR checks a short main-header hint only
on a rewind. Unknown header layouts use the ordinary read. The archive
library still validates the data. A hit requires the same file version,
member number and name and rechecks the current input limit. No page
beyond the requested member is read speculatively.

Ordinary files are reread. `ReadImage` returns independent bytes. The Ebitengine
viewer's `read_ms` now includes buffered file reads and archive extraction.
When a Go decoder streams a file, its decode time includes file I/O.

With `native_decode`, Linux and Windows share libdeflate for ZIP entries
of at least 64 KiB. Stored entries read directly into the output. DEFLATE
uses the tail of the same allocation for compressed input. The combined
space must fit the 8 MiB cap. The reader checks the local data offset,
the descriptor CRC when present, the exact output length and the payload
CRC against the central directory. Unsupported flags, missing checksums,
other methods and out-of-range sizes use `archive/zip`. A corrupt payload
returns an error. The native path uses the same input limits as the standard
reader.

On Windows, cached ZIP, 7z and RAR handles allow delete sharing so that
Explorer can rename or replace a book. Each worker checks the opened
handle's volume, file index, size and write time against the current path
before reusing it. Other platforms use `os.SameFile` for identity. A change
invalidates the handle. Already uploaded pages in the Ebitengine viewer are
refreshed on an explicit open. Directory listings remain snapshots.

The Windows Ebitengine viewer selects storage through `internal/textureplan`.
The DirectX driver in Ebitengine 2.8 rounds each texture axis to a power
of two. An atlas also needs a padding pixel. A dedicated bitmap avoids
the padding at a power-of-two edge of at least 1024 pixels and avoids
atlas growth for a base texture of at least 32 MiB that is at least
three quarters full. In automatic mode a single base texture of at least
128 MiB can be split when the estimated tiled base area is at most half
as large. The estimate includes the eight-pixel gutters and rounding of
each tile. The Ebitengine viewer still tiles above 8192 pixels by default.
A positive `max_image_dimension` selects the explicit tiling threshold.
The Windows heuristic also applies when a user overrides the graphics
driver. Other platforms keep dimension-based splitting.

On Windows the Ebitengine viewer also trims the LRU at an estimated 512 MiB
of base textures, alongside the configured entry limit. It charges each
uploaded tile once using its actual core and gutters with DirectX rounding.
Atlas sharing, mipmaps, staging and driver overhead are outside the estimate.
The manager lock covers lookups, updates and synchronous eviction callbacks.
Visible pages displaced from the LRU stay pinned until a safe handoff between
draws. A page over the entire budget bypasses the LRU. Other platforms keep
the entry limit alone. Debug logs expose the estimate as `cache_texture_bytes`
(zero when accounting is off).

`testdata/gpumem` compares the base allocations for synthetic images on
Windows. Run one process per trial to avoid reusing a previous atlas.
It sums DXGI local and nonlocal usage separately across adapters at node
zero. Readings include driver allocations, and the two backends initialize
different windows. Use the deltas for comparisons within a backend.

Actual file/byte decoding is delegated to `internal/imgdecode` so that the
decode path can be tested and benchmarked without importing Ebiten. All
Makefile application targets enable CGO and the `native_decode` tag for
PNG, JPEG and WebP. Untagged Go builds retain Go's standard and registered
image decoders for testing and benchmark comparisons.

With native decode enabled:

- Linux links libpng, libdeflate, TurboJPEG and libwebp as shared libraries.
- Windows uses libdeflate and libwebp (statically linked from
  `third_party/mingw` for x64 or `third_party/zig-arm64` for ARM64,
  fetched by `make windows-deps` with the matching `WINDOWS_ARCH`; see
  `THIRD_PARTY_NOTICES.md` for their licence terms) for PNG and WebP, and
  the Windows Imaging Component (WIC) for JPEG and as the PNG fallback.
- Each image worker in the Ebitengine viewer and the foreground worker in the
  Win32 viewer hold a COM multithreaded apartment reference during their lifetime.
  Individual WIC decodes lock their OS thread, open a single frame, resolve
  the display hint and copy directly into Go-owned RGBA. The input stays
  pinned until the WIC memory stream closes. No COM frame survives a decode.
  Inputs or outputs outside WIC's 32-bit buffer range are rejected before
  the destination allocation, including on the fallback path.
- WIC JPEG output uses the smallest of the full, half, quarter and eighth
  sizes covering the requested fit. When reducing, the scaler uses high
  quality cubic interpolation to suppress aliasing before upload. A failed
  scaler initialization or the Win32 `-fast-jpeg` switch selects Fant
  interpolation. The output dimensions and cache accounting stay the same.
- Windows x64 uses MinGW-w64 GCC; ARM64 uses Zig's C/C++ cross-compiler
  targeting `aarch64-windows-gnu`. The decode implementation is shared.
- File signatures select native codecs independently of the file name.
  JPEG and WebP always try native decode first in native builds.
- PNG only tries native decode for images of at least 1 megapixel; smaller
  PNG files stay on the standard decoder to avoid native setup overhead.
- The native PNG fast path accepts 8-bit grayscale or RGB, each with or
  without alpha, when the image is non-interlaced and has no `tRNS` chunk.
  A single IDAT can be borrowed. Multiple payloads need one contiguous buffer.
  At full size, libdeflate inflates into the end of the output buffer.
  Each row is expanded at the front after the next row has finished using
  its original samples for prediction. The allocation is the larger of the
  filtered data and dense RGBA. Only RGBA input needs one extra byte per row.
  With a smaller display target, the decoder keeps the original filtered rows
  in a separate workspace and writes only the reduced RGBA output. Indexed
  PNGs, other unsupported layouts and fast-path failures fall back to libpng
  on Linux or WIC on Windows. Filter reversal specializes by channel count.
  SSE2 and NEON routines process complete groups of pixels. Scalar code
  covers partial groups and platforms without these instructions.
- WebP decodes through a shared libwebp path
  (`internal/imgdecode/native_webp.go`) on both platforms; Windows does not
  use WIC for WebP, so there is no dependency on an installed WIC WebP
  codec. Ordinary codec failures fall back to the registered Go decoder.
- JPEG XL uses libjxl in both Windows applications. The Windows build
  links only the decoder, resizable thread runner and Highway. Go pins
  input and destination storage until the decoder is destroyed. After
  reading the oriented dimensions, NV checks the canvas limit and selects
  the output format. The runner uses at most 16 threads and respects
  `GOMAXPROCS`. Linux can share the same adapter with the
  `native_decode,libjxl` tags and system libjxl. Default Linux and
  untagged builds use the Go decoder, including its frame-area check for
  intermediate layers. Both paths stop at the first displayed frame.
  A failed JPEG XL decode is final.
- `internal/imgdecode/native_linux.go` and `native_windows.go` keep only
  what is genuinely platform-specific (libpng/TurboJPEG dispatch on Linux,
  WIC dispatch on Windows); `native_common.go` holds the small Go-only
  helpers (buffer allocation, `*image.RGBA` wrapping) both platforms share.

Native decoders write into a caller-supplied Go buffer. Reduced JPEG XL
images, opaque 8-bit RGB JPEG XL images and the native JPEG, PNG and WebP
paths return premultiplied `*image.RGBA`. Other full-size JPEG XL images
preserve grayscale, straight alpha and 16-bit samples for conversion at
the display boundary.

This is the most explicit interface boundary in the repo.

Load failures are cached as metadata-only `DisplayImage` sentinels. They
retain fallback dimensions for stable navigation planning but allocate no
Ebiten texture. `UIController` presents their error message and source in a
card in the affected single/book-mode slot. The card is plain labels wrapped
to its size and truncated with an ellipsis; it deliberately avoids EbitenUI
scroll containers, which allocate screen-sized render buffers. A failed
full-tier refinement does not replace an already usable budget-tier image.

### Images are decoded at display size

`imgdecode.Hint` names the box an image will be displayed in, and
`imgdecode.Info` reports what was actually produced. Native JPEG and WebP
can decode smaller on both platforms. Registered Go decoders and the PNG
fallbacks return the full image. A reduced output retains the original
dimensions for navigation, zoom and resolution changes.

For native PNG and JPEG XL sources of at least one megapixel, NV chooses
the largest of 2, 4, 8 and 16 that covers the requested size on both axes.
If none fits, it requests full resolution. For PNG, NV averages each
block of premultiplied samples as soon as all its rows are unfiltered.
Partial blocks use their actual pixel counts. A reduced page retains
only its display buffer. The workspace during decode is still
`(channels × width + 1) × height` bytes, so an RGBA reduction temporarily
requires more space than full-size decoding. The pixel limit always
checks the original canvas.

The PNG decoder can reuse up to two buffers per kind across both workers.
Combined capacity is limited to 8 MiB for joined IDAT payloads and 32 MiB
for filtered rows. Each slot holds a weak pointer, so idle buffers can be
collected at the next GC. A worker takes the smallest adequate buffer and
removes its pointer while using it. A miss gets separate storage. The
compressed source and the returned pixels never enter these slots. These thresholds only
govern reuse and impose no new image size limits.

Both viewers set `Hint.DisplayRGBA` on foreground reads. For full-size
native JPEG XL this lets libjxl write opaque 8-bit pixels directly to the
upload buffer, including grayscale. For higher bit depths or transparency,
parallel callbacks premultiply each scanline segment at 16-bit precision
and write the high bytes into disjoint regions of the same packed RGBA
buffer. Callers without the hint retain full precision and straight alpha.

On reduction, libjxl still reconstructs source pixels, so the pixel
limit uses the original canvas.
NV consumes [partial scanlines](https://github.com/libjxl/libjxl/blob/v0.13.0/lib/include/jxl/decode.h#L1094-L1107)
without progressive flushing. Each sample contributes once to a block,
even when rows arrive out of order from several workers. Four 16-bit
sums fit in one atomic 64-bit word per output pixel. NV premultiplies
before averaging and counts only real samples at partial edges. The
temporary sums cost eight bytes per output pixel during decoding. The
retained RGBA buffer costs four. libjxl's own working memory is additional.

The Ebitengine viewer uses `imgCacheKey{pageID, tier}`. The page ID combines
the display path and archive entry number. Separate budget and full tiers
prevent a late budget result from overwriting a full-resolution one.
`GetImage` prefers the full tier and otherwise
returns the budget image. A refinement requests full resolution when the
current decode falls short of the aspect-preserving display target.
An arriving full image frees its smaller cache slot before insertion and
cancels any queued smaller decode for that path. A visible request covered
by this cancellation still receives a refresh.
Visible pages keep their textures across LRU eviction, including both
pages of a spread when the configured cache size is one.

The Ebitengine viewer enqueues the visible pages before computing a bounded
set of nearby indices. The worker wakes on a coalesced signal and selects
visible misses, then visible refinements, then predictions. Moving to a new
view retires queued and running foreground requests for pages that left
the screen. The worker checks the request ID and generation after reading
encoded input and again before converting and uploading pixels. An active
codec or GPU call can finish. Promoting a queued prediction issues a
foreground request with a new ID. A running prediction can instead satisfy
the foreground request or wake the display to retry if the speculative
limits are too low.
Offscreen results do not normally trigger a redraw.

Both viewers restrict speculative reads to JPEG, PNG and WebP in regular
files and ZIP archives with at most 8 MiB of input and 32 MiB of full-size
RGBA per image. File extensions reject ineligible candidates early and the
decoder checks the signature and dimensions again. RAR, 7z and JPEG XL
are loaded on demand. Speculative failures never populate an error card.

Page planning reads source dimensions recorded during decode. An aspect
ratio outside 0.4–2.5 rules out a spread by itself. Once the required
page is known, neither frontend needs a foreground read of its neighbor
to decide this case. Bounded background preloading remains independent.
Sorting reuses those dimensions and cached images. An explicit open starts a
new collection generation so replaced files and archives are read again
and outstanding loads from the previous collection cannot publish stale pixels.

Zoom and layout use original pixels (`DisplayImage.SourceBounds`). Both
frontends share canvas dimensions, rotation and placement. The Ebitengine
viewer computes fit and decode budgets from the physical backbuffer size,
including when only the monitor DPI changes. Known page dimensions determine
the share of a spread allocated to each page. Initial edge alignment waits
for the actual content. The renderer maps the decoded width and height
independently to handle codec rounding. Adjacent tiles use the same matrix
and integer corners, so they agree exactly on their shared edges.

## Behavior Notes

### Book mode

Book mode uses the source aspect ratios. Any of these conditions rules
out a pair.

- either image is missing
- either image is extremely tall or wide
- the aspect ratios differ by more than the configured factor (1.5 by default)
- both pages match learned proportions within a factor of 1.12

`navlogic.LearnSpread` records each distinct ratio from the current view.
It suppresses duplicates within a factor of 1.02. Learning belongs to the
open collection and is never written to settings.

When a pair is not suitable, the app falls back to single-image display.

Book mode navigation is now heuristic rather than perfectly symmetric.

- On a page draw the game records the page numbers of a complete spread.
  `NavigateNextFrom` advances by two only when that spread starts at the
  current anchor. A loading placeholder does not complete a spread. An
  error card counts as a displayed page. A worker completion between draw
  and input cannot change the step.
- `NavigatePrevious` prioritizes the nearest not-yet-shown prior page, then
  tries to pair it with the adjacent page if both source sizes are known
  and compatible
- this intentionally prioritizes "no skipped pages" and "no duplicate pages"
  over perfectly matching forward/backward grouping in odd-length runs
- even-length runs of compatible pages between incompatible boundaries still
  tend to produce the same grouping in both directions

`TempSingleMode` is not just an end-of-book special case anymore. It is also
used as a forced-single marker when book mode needs to show exactly one page
to preserve navigation continuity.

### Config application

`internal/config.Load` decodes into a private copy of the defaults. A
bad read or malformed JSON leaves the fallback clean. Invalid bindings
can fall back by device. Shared bounds apply to loaded values and to the
two editors. The Win32 profile distinguishes saved values, initial values
after flag processing and live values. Unchanged command-line overrides
stay out of the file.

`config.Update` merges only changed fields with the current JSON object.
It retains unknown fields and sparse bindings and rejects conflicting
edits visible at the time of the read. When creating a file, Ebitengine
uses `UpdateOrCreate` for its editable template. Windows writers in the
same session use a named mutex keyed by the resolved write path across
the read, merge and replacement. They wait up to 1.5 seconds. Other
systems serialize writes within the process. External editors do not
participate in this lock and can still race after the read.

The EbitenUI settings panel is generated from its own `settingSpec`
catalog as a scrollable two-column setting/editor grid. Numeric editors
support both step buttons and direct text entry; text is committed on
Enter, focus change, or Save and clamped through the same bounds used by
keyboard adjustment. The panel edits `pendingConfig`, then saves and
reloads config to reuse the same validation path before applying runtime
changes. Existing arrow, Enter, Ctrl+S and Escape controls remain available
alongside mouse and Tab focus.

`FontSize` also drives Help, Settings and image-error text through a sized
variant of the EbitenUI theme. Settings previews its pending value before
Save; Cancel restores the configured size. Retained UI text is clamped to
16–32 points so extreme overlay font sizes cannot make the controls
unusable.

### Rendering optimization

The Ebitengine viewer selects its filter after mapping decoded pixels to device
pixels. It snaps each page to the pixel grid at 1:1. Between half size
(inclusive) and 1:1 (exclusive), `downscale.kage` evaluates a separable
six-tap filter in one draw without an intermediate image. The coefficients
cancel one-pixel stripes at any phase. They retain progressively more
four-pixel detail toward 80%. Samples are clamped to the texture bounds and
the result to valid premultiplied color. Below half size the Ebitengine viewer
uses Ebitengine's built-in linear filter with mipmaps. The tile gutters
cover the shader footprint and keep the first three mip levels aligned with
an untiled image. The extra pixels also count toward the texture plan.

For a GPU readback check, run
`go test -tags 'native_decode sampling' -count=1 -v . -args -readback`
on a desktop, or cross-compile the root tests with the same tags and run
the test executable with `-readback`. Add `-time-sampling` to compare the
shader with linear filtering. This opt-in mode owns the main thread for
one Ebitengine game loop, so run the regular tests separately.

`Game.updateUI` runs after processing completed loads. It creates the
`UIController` on the first Help, Settings or image-error screen. Closing
a panel still processes focus and pending input. Once hidden, the retained
widgets skip EbitenUI's per-tick keyboard polling. The renderer loads its
own font on first use of a text overlay.

The app skips redraws when no relevant state changed. Retained UI requests
frames for pointer, wheel, keyboard and state changes; numeric text editing
also redraws continuously for caret blinking. Idle Help, Settings and error
cards therefore do not force the underlying image to be rendered every
frame.
`RenderStateSnapshot` is used to detect changes that happen without key
input, such as overlay expiration or window resizing.

## Design Risks

### `Game` remains a broad ownership boundary

The old `main.go` hotspot is gone, but `Game` still owns a wide slice of
runtime state and still serves as the main interface hub between input,
navigation, rendering, and runtime settings.

### Runtime logic is only partially isolated from Ebiten

Some logic is cleanly isolated in `navlogic`, sorting, and config/binding
validation, but the root package still imports Ebiten broadly enough that
even logic-oriented root tests need a graphics-capable package startup
path. The [repository guide](../AGENTS.md#choosing-checks) lists the
test targets and their display requirements.

### Some tests mirror logic instead of calling production paths

The higher-risk cases that used to mirror logic have already been reduced,
but test categorization is still important so the repo does not drift back
toward mixed-purpose test files.
