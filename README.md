# NV - Image Viewer

NV reads images, folders and ZIP, RAR or 7z archives. It supports PNG, JPEG,
JPEG XL, WebP, BMP and GIF. Book mode pairs compatible pages and remembers
whether a pair should be shown separately.

**Windows x64 and ARM64 use Win32 and Direct2D by default.** Linux keeps
the Ebitengine viewer. A separate Ebitengine build is available on Windows.
See the [Windows measurements](docs/windows-default.ja.md) and the
[image quality and performance study](docs/win32-results.ja.md) in Japanese.

## Usage

Drop images, folders or archives onto `nv.exe` or its window. You can also
run these commands from PowerShell, with options before the paths.

```powershell
.\nv.exe
.\nv.exe 'C:\Pictures\book.zip'
.\nv.exe .\photos .\collection.7z .\cover.png
.\nv.exe -single-instance=false -cache-mib 64 .\book.rar
.\nv.exe -c .\reading.json -d -log-file .\nv.log .\book.zip
```

The first Windows launch without paths waits for a drop. Opening a single
image also lists its siblings. Multiple inputs retain their argument order.
A new drop supersedes a pending listing. If the new listing is empty or
unreadable, the old book stays open. A successful open keeps book mode and
reading direction and resets zoom to the configured starting mode, clears
flips and rotation, and forgets learned page ratios.

By default, launching NV again with the same configuration activates the
existing window and opens any new paths there. With no paths it restores
the current view, including a minimized window. The first process keeps
its options. A second process exits after the request is queued. Profiles,
Windows users, sessions and elevation levels are separate. Use
`-single-instance=false` for an independent window.

On Linux use `./nv .`, `./nv image.png` or `./nv folder book.zip`.
Both viewers accept `-c <file>` for a JSON profile, `-d` for debug logging,
`-log-file <file>` for an append-only log and `-version` for build details.
Win32 sends diagnostics to the specified file or to standard error.
The console build is convenient for command-line use.

## Controls

### Windows

These are the defaults for a fresh Win32 profile. **Existing JSON bindings
take priority**, including wheel paging, arrow-key panning or `0` for actual
size. Check the Controls dialog for the active shortcuts.

| Control | Action |
|---|---|
| Right, Page Down, Space, N / Left, Page Up, Backspace, P | Next / previous page or spread |
| Shift + any of those keys | Move by one page to adjust a spread |
| Home or `<` / End or `>` | First / last page |
| G | Go to a page. Enter confirms and Escape cancels. |
| S / Shift+S | Rescan the folder of a single opened image / cycle natural, simple and entry order |
| B / T or Shift+B | Toggle book mode / reverse the reading direction |
| J | Remember the visible proportions as already joined spreads |
| F | Cycle fit to window, fit width, fit height and actual size |
| 0 / 1 | Fit to window / actual size |
| + or = / − | Zoom in / out around the center |
| Up, Down, Ctrl+Left, Ctrl+Right | Pan |
| L / R | Rotate left / right |
| H / V | Flip horizontally / vertically |
| A | Toggle fast downscaling |
| F5 | Clear cached pages and reload the current view |
| F11 or Enter / Ctrl+D | Toggle fullscreen / restore the default window size |
| I | Toggle page information, zoom, original and decoded dimensions |
| O | Edit and save settings |
| F1 or ? | Show controls |
| Escape or Q | Quit from the main window |
| Left / right click, forward / back button | Next / previous |
| Left drag | Pan |
| Double left click | Toggle fullscreen |
| Wheel or Ctrl+wheel | Zoom around the pointer, including partial wheel steps |
| Shift+wheel or Shift+left / right click | Move by one page |
| Middle click / Ctrl+middle click | Toggle book mode / reverse the reading direction |

Use the wheel, arrow keys or Page Up and Page Down to scroll the grouped
Controls list. Ctrl+C copies it. In Settings, Ctrl+Tab or Ctrl+Shift+Tab
changes section, Ctrl+S saves and Escape discards the draft. Reading,
Window, Mouse and Memory settings apply after a successful save. Keyboard
and mouse assignments remain editable in [JSON](#configuration).

In fit-to-window mode, small images stay at original size in a window
and enlarge to fill the available space in fullscreen. Aspect ratio is
preserved. Manual zoom, including actual size, survives a fullscreen toggle.
Flips apply to the whole spread before rotation and preserve the reading
direction. Sorting keeps the same file or numbered archive member selected
when it is still present.

### Ebitengine on Linux and Windows

Use N or Space and P or Backspace for paging, Shift for one page, G for
page input, B for book mode, Shift+B for direction and J for spreads.
Enter toggles fullscreen, F cycles zoom modes, `0` selects actual size and
the arrow keys pan. The wheel turns pages and Ctrl+wheel zooms. Left drag
pans. Use `?` for Help, O for Settings, I for information and Q or Escape
to quit. The root application has its own UI and rendering loop.

## Book mode

Start on any page. NV checks the original aspect ratios when deciding
whether to pair two pages. In book mode the page chosen with G starts
the spread. If two images are already scans of entire spreads, press J.
Future pairs stay separate when both images match learned proportions.
Turning book mode off and on preserves this rule for the current collection.

## Installation

Install the [requirements](#requirements) on Linux or WSL. For a fresh
checkout, run the following commands.

```bash
git clone https://github.com/nekomimist/nv.git
cd nv
```

| Command | Output | Viewer |
|---|---|---|
| `make linux` | `nv` | Linux Ebitengine |
| `make windows` | `nv.exe` | Win32 x64 |
| `make windows-arm64` | `nv-arm64.exe` | Win32 ARM64 |
| `make debug` | `nv-debug.exe` | Win32 with console |
| `make windows-ebiten` | `nv-ebiten.exe` | Windows Ebitengine |
| `make win32` | `nv-win32.exe` | Same Win32 viewer with the previous filename |

`make` builds Linux and Windows x64. Append `WINDOWS_ARCH=arm64` to any
Windows target to build the corresponding `-arm64.exe`. The Windows
entry point is `./cmd/nvwin`. Running `CGO_ENABLED=1 go run -tags native_decode .`
from the repository root starts Ebitengine.

## Windows image quality and memory

Both Windows viewers ask WIC to filter reduced JPEGs before upload. Win32
also filters fine patterns at display time. Press A to compare the lighter
Direct2D filters without decoding again. The title shows `[Fast scaling]`
when active. At 1:1 both settings align pages to physical pixels. Some
patterns can still produce moiré.

The following switches apply to Win32. Memory values are in MiB.

| Switch | Default for a fresh profile | Effect |
|---|---:|---|
| `-cache-mib` | 128 | Retain decoded pages up to this budget and `cache_size` (16 pages). Zero disables caching and preloading. |
| `-preload` | true | Prepare the next view in fit mode. |
| `-fast-scale` | false | Use lighter Direct2D filters. |
| `-fast-jpeg` | false | Use faster, less filtered WIC reduction for foreground and preloaded JPEGs. |
| `-partial-upload` | true | Keep very large zoomed pages in RAM and transfer only the visible region when possible. |
| `-max-input-mib` | 256 | Limit each encoded file or unpacked archive member. |
| `-max-image-mib` | 1024 | Limit width × height × 4 per page after supported JPEG or WebP reduction. PNG and JPEG XL use the full canvas for this check. |

Use `-preload=false` or `-partial-upload=false` to turn either feature off.
Setting a per-page limit to zero removes that limit. Large pages can be
displayed even when they exceed the cache budget. The visible view, in-flight
results, decoder workspace and GPU allocations add to the process footprint.
A decoded page of 128 MiB or more can stay in RAM for partial uploads even
with the cache off. Whole uploads can increase GPU use substantially.

For spreads, the fit calculation uses the area each page will occupy.
Win32 can inspect both headers before decoding JPEG, PNG or WebP files on
disk or in ZIP archives. Two pages can decode concurrently when each needs
at most 32 MiB of full-size RGBA. The encoded input allowance for this
optimization is 8 MiB per page for a JPEG pair and 8 MiB combined for
other pairs. Leaving book mode keeps the first page visible while a
higher-resolution copy loads if needed.

Preloading considers JPEG, PNG and WebP files on disk and in ZIP archives,
up to 8 MiB of input and 32 MiB of full-size RGBA per page, subject to cache
space and the launch limits. Win32 predicts at most the next view in the
direction of travel. A `preload_count` of 1 permits a single page. A higher
value also permits a compatible partner in book mode.

Each worker retains up to 8 MiB of encoded input. The two sides of a spread
share the budget. A spare buffer can be reused until garbage collection.
Reading backwards in a solid archive can reuse up to eight earlier images
from the same budget. A jump may still require extracting an entire prefix.
Win32 can run a foreground and a preload worker. Ebitengine uses one worker.
Both use libdeflate for supported stored and DEFLATE ZIP entries of at least
64 KiB when the working buffer fits in 8 MiB.

On Windows, Ebitengine limits the image cache by `cache_size` and an estimated
512 MiB of base textures. Visible pages, mipmaps and other graphics resources
can use more. Its GPU filter handles reductions from 50% to just below 100%
of decoded dimensions. Stronger reductions use mipmaps.

## Requirements

- Go 1.26 or later
- Platform support: Windows, Linux (macOS untested)

Application builds require CGO and platform dependencies.

- Linux: `libpng-dev`, `libturbojpeg0-dev`, `libwebp-dev`, `libdeflate-dev`, and a C compiler
- Windows x64 cross-build from Linux/WSL: `gcc-mingw-w64`, `g++-mingw-w64`, `rsrc`, and `cmake`
- Windows ARM64 cross-build from Linux/WSL: Zig (`zig` on `PATH`, tested with Nix-installed Zig 0.16.0), `rsrc`, and `cmake`. Override `WINDOWS_ZIG` to use a specific Zig executable.

Windows application builds automatically run `make windows-deps` for their architecture.
It fetches and cross-builds static libdeflate, libwebp and libjxl libraries into
`third_party/mingw` for x64 and `third_party/zig-arm64` for ARM64, reusing
existing installations. ARM64 uses `zig cc` / `zig c++` with
`-target aarch64-windows-gnu`. Running `make windows WINDOWS_ARCH=arm64` is equivalent
to `make windows-arm64`. Windows icon resources are also architecture-specific.
Builds remove the legacy generated `nv.syso` to prevent duplicate or mismatched
resources when switching architectures.

ARM64 builds have been checked for PE architecture, GUI/console subsystem
and DLL imports. Native decoder, loader and software Direct2D tests have run
on a Windows ARM64 PC. Manual checks on ARM64 covered local GPU rendering,
Remote Desktop, controls and settings. The
[Windows validation notes](docs/windows-default.ja.md) describe the test
conditions and limits.

On Windows, both applications use the same statically linked libjxl decoder.
There is no separate JPEG XL codec to install on the target PC. The first
build downloads checksum-pinned sources and needs a C++17 compiler with
thread support. Run `make windows-deps` for the target architecture before
invoking `go` directly on an existing checkout.

Linux uses `github.com/gen2brain/jxl` by default. To use the same JPEG XL
decoder as Windows, install the libjxl development files and a C++17
compiler, check `pkg-config --libs libjxl libjxl_threads`, and run
`make linux BUILD_TAGS=native_decode,libjxl`. Use the same `BUILD_TAGS`
with `make test`. Untagged builds keep the Go decoder on both platforms.

Both decoders stop at the first displayed frame. For large images, libjxl
can deliver pixels directly to a reduced preview. Zooming in can request
another decode. Full-size samples still have to be reconstructed, and
very large JPEG XL files can require significant working memory,
particularly with the Go decoder.

The Makefile enables `native_decode` and CGO for application builds.
JPEG and WebP use the native decoders by default. Both platforms use
libwebp. PNG uses the native decoder from one megapixel up. The libdeflate
path can average blocks of 2×2 through 16×16 samples for a smaller display.
This reduces retained pixels and upload size. The original rows still need
workspace during decoding. Indexed, 16-bit, interlaced and `tRNS` images
use libpng on Linux or WIC on Windows at full size.

JPEG, PNG and WebP have Go fallbacks. JPEG XL uses a single decoder per
build to avoid a second large allocation after a failure.
See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for redistributed
dependencies' licence terms.

## Tests and benchmarks

```bash
# Shared packages, no desktop or C toolchain required
make test-pure

# Linux, with a display for Ebitengine
make test vet lint

# Windows vet and golangci-lint from Linux or WSL
make check-windows
make check-windows WINDOWS_ARCH=arm64

# Execute the Windows tests under WSL on a matching desktop
make test-windows
```

`make test`, `make test-gui`, `make vet` and `make lint` use native decode.
Untagged Go commands use the Go decoders. The [architecture notes](docs/architecture.md)
cover the [frontend contract](docs/architecture.md#event-driven-frontends).
The [Linux backend plan](docs/linux-backend.md) describes the proposed port.

### Decode benchmarks

```bash
make bench-decode
make bench-decode-native

# Requires a local copy of test_images/jpegxltest.jxl
make test-jxl-large

# From WSL, prepare the x64 libraries, then build and run the Windows benchmarks
make windows-deps WINDOWS_ARCH=amd64
make bench-decode-windows
```

## Configuration

The default file on Windows is `%APPDATA%\nekomimist\nv\config.json`.
On Linux it is `~/.config/nekomimist/nv/config.json`. If set, `XDG_CONFIG_HOME`
takes priority on both platforms. Pass `-c <path>` to use a different file.
Use a new filename to try the Win32 defaults without touching an older profile.

Win32 saves changed settings on exit and when saving the Settings dialog.
An unchanged new profile may have no file yet. Unknown properties and
unrelated changes from other NV windows survive saves. A conflicting edit
to the same setting can stop a save. Close and reopen NV to pick up external
edits. A malformed file is left intact. The `-cache-mib`, `-preload` and
`-fast-scale` switches override the profile for one launch. Changing the
corresponding setting inside the viewer can persist the new value.

A partial file is sufficient. For example, this profile starts in book mode,
aligns fit-width pages to the top and binds plain wheel steps to paging.

```json
{
  "book_mode": true,
  "right_to_left": true,
  "initial_zoom_mode": "fit_width",
  "fit_width_align_top": true,
  "cache_mib": 128,
  "cache_size": 16,
  "preload_enabled": true,
  "preload_count": 4,
  "keybindings": {
    "help": ["F1", "Shift+Slash"],
    "page_input": ["KeyG"]
  },
  "mousebindings": {
    "next": ["LeftClick", "WheelDown"],
    "previous": ["RightClick", "WheelUp"]
  },
  "mouse_settings": {
    "enable_drag_pan": true,
    "drag_sensitivity": 1.0,
    "drag_threshold": 5
  }
}
```

- `initial_zoom_mode` accepts `fit_window`, `fit_width`, `fit_height` or
  `actual_size`. Use `fit_width_align_top` and `fit_height_align_left` to
  start at an edge.
- `sort_method` selects natural (0), simple (1) or input entry order (2).
  `aspect_ratio_threshold` controls book-mode compatibility (default 1.5).
- Window and default sizes are in logical pixels. `font_size` controls the
  Win32 information overlay and Ebitengine UI. `fast_scale` and `cache_mib`
  apply to Win32. `transition_frames` and `max_image_dimension` apply to Ebitengine.
- `cache_size` accepts 1–64 pages. `preload_count` accepts 1–16.
- An explicit list replaces that action's bindings. Use `[]` to disable
  them or remove the property to restore defaults. Explicit assignments
  override implicit shortcuts. For example, a saved `"zoom_reset": ["Key0"]`
  takes the Win32 fit shortcut. Use `"fit_window": ["Key0"]` and
  `"zoom_reset": ["Key1"]` to select both explicitly.
- See the [shared action names](internal/actions/actions.go), [binding syntax](internal/actions/binding.go)
  and [Win32 additions](cmd/nvwin/actions_windows.go) for available mappings.
  The [settings schema](internal/config/config.go) lists all JSON names.

## License

MIT License - see LICENSE file for details

Third-party licence notices for statically-linked dependencies in the
Windows native-decode build are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
