# NV - Image Viewer

A simple image viewer built with Go and Ebiten, featuring seamless archive support and intelligent book mode for manga reading.

## Features

- Multiple Format Support: PNG, JPEG, JPEG XL, WebP, BMP, GIF
- Archive Integration: Direct ZIP, RAR, and 7Z file viewing
- Book Mode: Side-by-side image display with configurable reading direction
- Manual Zoom & Pan: Zoom in/out with mouse wheel or keyboard, pan with mouse drag or arrow keys
- Fullscreen Support: Toggle between windowed and fullscreen modes
- Page Jump: Direct navigation to specific pages
- Mouse Support: Full mouse navigation with configurable bindings and drag-to-pan
- Customizable Controls: Configure keyboard shortcuts and mouse bindings via JSON settings

The regular viewer aligns pages to device pixels at actual size. From 50%
to just below 100% of the decoded dimensions it uses a GPU filter to reduce
moiré in fine patterns. Stronger reductions use Ebitengine's mipmaps.

On Windows the regular viewer limits the image cache by both `cache_size`
(16 entries by default) and an estimated 512 MiB of base textures. Visible
pages can outlive eviction. Decoder buffers, mipmaps and other graphics
resources use additional memory.

## Usage

```bash
# View images in current directory
./nv .

# View specific images
./nv image1.png image2.jpg

# View images from archive
./nv manga.zip photos.rar collection.7z

# View images from multiple sources
./nv ./photos/ manga.zip single_image.png

# Enable debug logging and also append logs to a file
./nv -d -log-file /tmp/nv-debug.log ./photos/
```

### Command-Line Options

- `-c <path>`: Load and save config using the specified JSON file
- `-d`: Enable debug logging
- `-log-file <path>`: Append logs to the given file as well as the console
- `--version`: Print version information and exit

## Controls

### Navigation
- `Space` / `N` - Move past the current page or two-page spread
- `Backspace` / `P` - Show the previous page or two-page spread
- `Shift+Space` / `Shift+N` - Single page forward
- `Shift+Backspace` / `Shift+P` - Single page backward
- `G` - Jump to specific page
- `Home` / `<` - First page
- `End` / `>` - Last page

### Display Modes
- `B` - Toggle book mode (side-by-side view)
- `Shift+B` - Toggle reading direction (LTR ↔ RTL)
- `J` - Mark current image(s) as already-joined spreads for this session
- `H` - Flip horizontally
- `V` - Flip vertically
- `L` / `R` - Rotate left / right
- `Enter` - Toggle fullscreen

### Zoom and Pan
- `=` / `Shift+=` - Zoom in (25%-400%)
- `-` - Zoom out (25%-400%)
- `0` - Reset to 100% zoom
- `F` - Cycle zoom modes (Window/Width/Height/Manual)
- `Arrow Keys` - Pan image (width/height/manual zoom modes)

### Mouse Controls
- `Left Click` - Next image (or drag to pan in width/height/manual zoom modes)
- `Right Click` - Previous image
- `Double Left Click` - Toggle fullscreen
- `Mouse Wheel` - Navigate images (or zoom with Ctrl modifier)
- `Mouse Drag` - Pan image (width/height/manual zoom modes)

### Other
- `Shift+/` (`?`) - Show/hide help overlay
- `Escape` / `Q` - Quit

## Book Mode

Book mode displays two images side-by-side, perfect for reading manga or viewing photo spreads:

- Flexible Start: Can be enabled from any page
- Smart Pairing: Automatically handles aspect ratio compatibility
- Session Learning: If two wide images are actually pre-joined spreads, press `J` to teach NV not to pair similar images again during the current session
- Reading Direction: Supports both left-to-right and right-to-left modes
- Automatic Fallback: Falls back to single page when needed

## Installation

```bash
# Clone the repository
git clone https://github.com/nekomimist/nv.git
cd nv

# Build for Linux (nv)
make linux

# Cross-build for Windows x64 from Linux/WSL (nv.exe)
make windows

# Cross-build for Windows ARM64 with Zig (nv-arm64.exe)
make windows-arm64

# Windows build with a console (nv-debug.exe)
make debug

# ARM64 build with a console (nv-debug-arm64.exe)
make debug WINDOWS_ARCH=arm64

# Or run directly
CGO_ENABLED=1 go run -tags native_decode . [image_files_or_directories...]
```

All application targets use CGO-backed PNG/JPEG/WebP decoding. `make` (or
`make all`) builds Linux and Windows x64 GUI binaries. The former
`linux-native` / `windows-native` targets are now `linux` / `windows`, and
the output names are `nv` / `nv.exe` instead of `nv-native` / `nv-native.exe`.

## Experimental Win32 viewer

See the [Windows performance and image quality results (Japanese)](docs/win32-results.ja.md)
for measurements, tradeoffs and reproduction steps.

The Direct2D preview builds alongside the regular Linux and Windows applications.
From Linux or WSL, use `make win32` for `nv-win32.exe` or
`make win32 WINDOWS_ARCH=arm64` for `nv-win32-arm64.exe`. Open a folder,
image, ZIP, RAR or 7z by dropping it onto the executable or an open window,
or run `./nv-win32.exe 'C:\Pictures\book.zip'` from PowerShell. With no
arguments the window waits for a drop. Opening one image also lists its
siblings in natural order. Multiple inputs keep their supplied order.

The preview builds the listing in the background. A new drop supersedes
any unfinished listing. An empty or unreadable listing leaves the previous
book open and reports the error in the title. A new book keeps the book
mode and reading direction and resets zoom, rotation, flips and learned ratios.

To reuse a preview window, start it with `-single-instance` and include
the flag on subsequent launches, for example
`./nv-win32.exe -single-instance 'C:\Pictures\book.zip'`. A launch with
the flag alone requests activation. The first process owns the window
and its options. Later processes send absolute paths and exit as soon
as the request is queued. The primary shows any listing error in its title.
Launches without the flag still open independent windows.

| Control | Action |
|---|---|
| Right, Page Down, Space, N / Left, Page Up, Backspace, P | Next / previous |
| Shift + any next / previous key | Move exactly one page to adjust the pairing in book mode |
| Home or < / End or > | First / last |
| G | Jump to a page by number. Enter confirms and Escape cancels. |
| Wheel | Zoom around the pointer, including partial wheel steps |
| + / − | Zoom around the center |
| 0 / 1 | Fit / actual size |
| Left drag | Pan |
| L / R | Rotate left / right |
| H / V | Flip horizontally / vertically |
| F11 or Enter | Toggle fullscreen |
| B / T or Shift+B | Toggle book mode / reading direction |
| J | Treat the visible pages as already joined spreads for this session |
| A | Switch between normal and fast downscaling |
| F5 | Flush cached pages and reload the current view |
| F1 or ? | Show controls |
| Escape or Q | Quit |

The controls dialog groups keyboard and mouse actions by task. On smaller
screens, scroll the list with the wheel, arrow keys, Page Up or Page Down.
Press Ctrl+C to copy the full list, or Escape to close it.

The page dialog accepts numbers from 1 to the last page. In book mode,
the selected page starts the spread in the current reading direction.
The controls and page dialogs leave the main window responsive. Opening
another collection dismisses them. In fullscreen, errors normally shown
in the title also appear in a dialog when no other dialog is open.

Fit (`0`) keeps small images at their original size in a window. In
fullscreen it enlarges the whole image or spread to fit the screen,
preserving its aspect ratio. Switching fullscreen on or off preserves
manual zoom, including actual size (`1`).

Flips apply to the whole spread before rotation. They keep the reading
direction, zoom and pan unchanged. The title shows the active flips.
Press the same key again to undo a flip.

The preview suppresses fine moiré during downscaling. Press `A` to compare
with the lighter Direct2D filters, or start with `-fast-scale`. The title
shows `[Fast scaling]` in that mode. At 1:1 both modes align each page to
physical pixels.

Both Windows builds ask WIC to filter reduced JPEGs before the pixels reach
the renderer. On slower CPUs the preview's `-fast-jpeg` option trades some
moiré suppression for faster JPEG decoding. This applies to foreground and
preloaded pages throughout the session. The `A` key controls only the
Direct2D filter, so switching it never requires reloading a page.

The preview keeps up to 128 MiB of decoded pixels and 32 pages by default.
To change the budget, put `-cache-mib 64` before the paths. Use `-cache-mib 0`
to disable it. The current view, decoder scratch space and in-flight images
use additional memory. A page larger than the cache budget can still be
displayed.

In book mode, fit uses the space each page occupies in the spread. The
preview can check both headers before decoding JPEG, PNG or WebP files
on disk or in ZIP archives. It can decode two pages concurrently when
each needs at most 32 MiB of full-size RGBA. The input limit for this
optimization is 8 MiB per page for a JPEG pair and 8 MiB combined for
other pairs. Leaving book mode keeps the first page visible
while a higher-resolution copy loads if needed.

For decoded pages of 128 MiB or more, the preview can keep the current
pixels in RAM and transfer only the visible area to Direct2D while zoomed
in. This reduces GPU memory and UI stalls. The window may retain one
full decoded buffer per visible page, even with the cache disabled. Use
`-partial-upload=false` to always upload whole pages and leave CPU pixel
retention to the cache.

Each image worker can keep up to 8 MiB for encoded input, separate from
the pixel cache. Two pages share this input budget in book mode. An
extra buffer of up to 8 MiB can be reused until garbage collection.
The regular viewer has one worker. The preview can use
two with preloading enabled. Both viewers use libdeflate to check stored
ZIP entries and expand DEFLATE entries when the output is at least 64 KiB
and the working buffer fits in 8 MiB. Larger entries use the standard ZIP
reader.

In fit mode, the preview prepares the next view in the direction of travel.
It considers JPEG, PNG and WebP files on disk and in ZIP archives, up to
8 MiB of input and 32 MiB of full-size RGBA per page, subject to available
cache space. Use `-preload=false` to skip this work. Disabling the cache
also disables preloading. Other formats and archives load on demand.

Two independent limits apply to foreground loads in the preview. Both are
per page. Set either flag to zero to remove that specific limit for trusted
files. These limits do not bound total process memory.

| Flag | Default | Applies to |
|---|---:|---|
| `-max-input-mib` | 256 | An image file or one extracted archive entry |
| `-max-image-mib` | 1024 | Width × height × 4, after supported JPEG or WebP reduction. PNG and JPEG XL always use the full canvas for this check. |

When two images are already scans of entire spreads, press `J` to separate
them. Both viewers remember their original proportions for the current
collection. Future pairs stay separate if both images match learned
proportions. Turning book mode off and on preserves the rule.

This preview uses fixed controls and a separate event loop. It does not read or
write the regular viewer's settings.

## Requirements

- Go 1.26 or later
- Platform support: Windows, Linux (macOS untested)

Application builds require CGO and the following decode dependencies:

- Linux: `libpng-dev`, `libturbojpeg0-dev`, `libwebp-dev`, `libdeflate-dev`, and a C compiler
- Windows x64 cross-build from Linux/WSL: `gcc-mingw-w64`, `g++-mingw-w64`, `rsrc`, and `cmake`
- Windows ARM64 cross-build from Linux/WSL: Zig (`zig` on `PATH`, tested with Nix-installed Zig 0.16.0), `rsrc`, and `cmake`. Override `WINDOWS_ZIG` to use a specific Zig executable.

Windows application builds automatically run `make windows-deps` for their architecture.
It fetches and cross-builds static libdeflate, libwebp and libjxl libraries into
`third_party/mingw` for x64 and `third_party/zig-arm64` for ARM64, reusing
existing installations. ARM64 uses `zig cc` / `zig c++` with
`-target aarch64-windows-gnu`; `make windows WINDOWS_ARCH=arm64` is equivalent
to `make windows-arm64`. Windows icon resources are also architecture-specific.
Builds remove the legacy generated `nv.syso` to prevent duplicate or mismatched
resources when switching architectures.

ARM64 builds have been cross-compiled and their PE architecture, GUI/console
subsystem and DLL imports checked. Native decoder, loader and software
Direct2D rendering tests have run on a Windows ARM64 PC. Interactive window
behavior and GPU performance on ARM64 still need verification.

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

`make test`, `make test-gui`, `make vet`, and `make lint` also enable native
decode. Untagged Go commands still select the Go decoders for testing and
benchmark comparisons; the `native_decode` build tag remains available for
direct Go commands.

Decode benchmarks:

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

Settings are automatically saved to OS-standard configuration directories:
- Linux: `~/.config/nekomimist/nv/config.json` (or `$XDG_CONFIG_HOME/nekomimist/nv/config.json`)
- Windows: `%APPDATA%/nekomimist/nv/config.json`

```json
{
  "window_width": 800,
  "window_height": 600,
  "aspect_ratio_threshold": 1.5,
  "right_to_left": false,
  "font_size": 24.0,
  "transition_frames": 0,
  "preload_enabled": true,
  "preload_count": 4,
  "initial_zoom_mode": "fit_window",
  "fit_width_align_top": false,
  "fit_height_align_left": false,
  "keybindings": {
    "exit": ["Escape", "KeyQ"],
    "help": ["Shift+Slash"],
    "next": ["Space", "KeyN"],
    "previous": ["Backspace", "KeyP"],
    "fullscreen": ["Enter"],
    "page_input": ["KeyG"]
  },
  "mousebindings": {
    "next": ["LeftClick", "WheelDown"],
    "previous": ["RightClick", "WheelUp"],
    "fullscreen": ["DoubleLeftClick"]
  },
  "mouse_settings": {
    "enable_drag_pan": true,
    "drag_sensitivity": 1.0,
    "drag_threshold": 5,
    "drag_pan_inverted": false
  }
}
```

- `aspect_ratio_threshold`: Controls book mode compatibility (default: 1.5)
- `right_to_left`: Reading direction for book mode (default: false)
- `font_size`: UI/help overlay font size (default: 24.0)
- `initial_zoom_mode`: `"fit_window"` (default), `"fit_width"`, `"fit_height"`, or `"actual_size"`
- `fit_width_align_top`: When `true`, FitWidth shows the image's top edge (align top) instead of center
- `fit_height_align_left`: When `true`, FitHeight shows the image's left edge (align left) instead of center
- `transition_frames`: Force redraw frames after fullscreen transitions (default: 0)
- `preload_enabled`: Enable automatic image preloading (default: true)
- `preload_count`: Number of nearby pages to consider for preloading (1–16, default: 4)
- `keybindings`: Custom keyboard shortcuts for actions. Use `"KeyA"`, `"Space"`, `"Shift+KeyB"` format
- `mousebindings`: Custom mouse bindings. Use `"LeftClick"`, `"WheelUp"`, `"Ctrl+MiddleClick"`
- `mouse_settings`: Mouse behavior (drag-to-pan, sensitivity, thresholds)
  - `enable_drag_pan`: Enable drag-to-pan (default: true)
  - `drag_sensitivity`: Drag movement sensitivity multiplier (default: 1.0)
  - `drag_threshold`: Minimum pixel movement to start drag (default: 5)
  - `drag_pan_inverted`: Invert drag pan direction (default: false). `false` = mouse/trackball、`true` = natural scrolling

The regular viewer preloads JPEG, PNG and WebP files from disk and ZIP
archives, up to 8 MiB of input and 32 MiB of full-size RGBA per page.
Other pages load on demand. In particular, a large JPEG XL image may need
several GiB during decoding even when its final pixel buffer is smaller.

Notes:
- Default config location can be overridden with `-c <path>`.
- Use `-d` together with `-log-file <path>` when you want verbose debug logs preserved for later analysis.

## License

MIT License - see LICENSE file for details

Third-party licence notices for statically-linked dependencies in the
Windows native-decode build are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
