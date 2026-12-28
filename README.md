# NV

NV is an image viewer for Windows and Linux. Open a photo to browse its
neighbors, or read a folder or archive as a book with facing pages.

- **Images** — JPEG, JPEG XL, PNG, WebP, BMP and GIF
- **Archives** — ZIP, RAR and 7z, read directly without extracting them first

Download the Windows x64 (`amd64`) or ARM64 ZIP from
[GitHub Releases](https://github.com/nekomimist/nv/releases/latest).
Extract the ZIP and run **`nv.exe`** on either architecture. The executables
are unsigned. Each ZIP has a matching `.zip.sha256` file. Press **F1** to
see the version and your active shortcuts.

To build from source, use the following targets.

| Platform | Local build output | Build from Linux or WSL |
|---|---|---|
| Windows x64 | `nv.exe` | `make windows` |
| Windows ARM64 | `nv-arm64.exe` | `make windows-arm64` |
| Linux | `nv` | `make linux` |

Windows uses Win32 and Direct2D. Both Windows executables include the JPEG XL
decoder. See [Build and test](docs/build.md) for the toolchains and dependencies.

## Open images on Windows

Drop files or folders onto the executable or the open window. Press **Space**
to go forward, **Backspace** to go back and **F1** to see your shortcuts.

| What you open | What you can browse |
|---|---|
| One image | Images in the same folder, starting at the selected file |
| A folder | Images and supported archives in that folder and its subfolders |
| An archive | Images inside the archive |
| Several paths | Each input in the order supplied, sorted separately |

PowerShell accepts the same inputs. Put options before the first path.

```powershell
.\nv.exe .\photos\cover.jpg
.\nv.exe .\chapter-1.zip .\chapter-2.7z
.\nv.exe -single-instance=false .\reference.png
```

By default, opening another file reuses the window for that settings file.
Running NV without a path restores the existing window or opens an empty
one ready for a drop. Use `-single-instance=false` for a second window.
An existing window keeps its original launch options.

## Controls

These are the Windows defaults. **Saved shortcuts take priority.** If the
wheel turns pages or `0` shows actual size, check **F1** for the active
bindings. **Ctrl+C** in the Controls window copies the list.

| Task | Keyboard | Mouse |
|---|---|---|
| Next page or spread | `→`, `Space`, `N`, `Page Down` | Left click or Forward |
| Previous page or spread | `←`, `Backspace`, `P`, `Page Up` | Right click or Back |
| Move by one page | Hold `Shift` with a paging key | Hold `Shift` while scrolling or clicking left/right |
| First / last page | `Home` / `End` | |
| Go to a page | `G`, type the number, `Enter` | `Ctrl` + left click |
| Book mode | `B` | Middle click |
| Reverse reading direction | `T` or `Shift+B` | `Ctrl` + middle click |
| Mark pages as already joined | `J` | |
| Fit to window / actual size | `0` / `1` | `Shift` + middle click for actual size |
| Cycle fit, width, height and actual size | `F` | `Alt` + left click |
| Zoom in / out | `+` or `=` / `-` | Wheel at the pointer |
| Pan | `↑`, `↓`, `Ctrl+←`, `Ctrl+→` | Left drag |
| Rotate left / right | `L` / `R` | |
| Flip horizontally / vertically | `H` / `V` | |
| Fullscreen | `F11` or `Enter` | Double left click |
| Restore default window size | `Ctrl+D` | |
| Show page number, zoom and dimensions | `I` | |
| Settings / controls | `O` / `F1` or `?` | `Alt` + right click for controls |
| Quit | `Q` or `Esc` | |

### Read a book

Press **B** to pair pages with similar proportions. If a cover puts the
left and right pages out of step, press **Shift+→** once. **G** starts a
new spread at the page you choose. **T** swaps the reading direction.

Some scans already contain two pages in one image. Press **J** while those
scans are visible. NV remembers their proportions and keeps future pairs
apart when both images match. Opening a new collection clears this rule.

### Adjust the view

- **0** fits the whole image. Small images keep their original size in a
  window and can grow in fullscreen. **1** shows one source pixel per
  screen pixel. Switching fullscreen preserves manual zoom.
- **A** toggles fast downscaling. If fine lines or printed dots form
  distracting patterns, check the title bar. Press **A** if it says
  `[Fast scaling]`. Leave `-fast-jpeg` off to filter JPEGs during decoding
  as well. Use **1** to inspect the original detail.
- **Shift+S** cycles natural order (`2` before `10`), simple text order and
  entry order. **S** rescans the folder when you opened a single image.
  **F5** clears the page cache and reloads the current view.

## Configuration

Press **O** on Windows to edit reading, window, mouse and memory settings.
Use **Ctrl+Tab** to switch sections, **Ctrl+S** to save or **Esc** to
discard the draft. Set **Initial zoom** to choose the view for each new page.

| Platform | Default settings file |
|---|---|
| Windows | `%APPDATA%\nekomimist\nv\config.json` |
| Linux | `~/.config/nekomimist/nv/config.json` |

`XDG_CONFIG_HOME` takes precedence on either platform. Use `-c` with a new
filename to try the defaults without changing your usual settings.
On Windows, NV writes changes when you save in Settings or exit the viewer.
If a file contains invalid JSON, NV leaves it intact.

For example, save the following as `reading.json` and run
`.\nv.exe -c .\reading.json .\book.zip` to read right to left and turn
pages with the wheel. **Ctrl+wheel** still zooms.

```json
{
  "book_mode": true,
  "right_to_left": true,
  "initial_zoom_mode": "fit_width",
  "fit_width_align_top": true,
  "mousebindings": {
    "next": ["LeftClick", "Forward", "WheelDown"],
    "previous": ["RightClick", "Back", "WheelUp"]
  }
}
```

Edit `keybindings` and `mousebindings` in JSON with NV closed. Each list
replaces the bindings for that action on that input device. Use `[]` to
disable them or remove the entry to restore defaults. For example,
`"page_input": ["Ctrl+KeyG"]` in `keybindings` changes the page prompt key.
See the [action names](internal/actions/actions.go), [Windows shortcuts](cmd/nvwin/actions_windows.go),
[accepted inputs](internal/actions/binding.go) and [settings fields](internal/config/config.go).

### Windows launch options

Use `-h` for the full list. In PowerShell, run `.\nv.exe -version | Out-String`
to print the version, architecture and build details. Options such
as `-cache-mib` override the selected profile for that launch. To diagnose
a problem, run `.\nv.exe -single-instance=false -d -log-file .\nv.log .\book.zip`.
Debug logs can include file paths.

| Option | Default | Effect |
|---|---:|---|
| `-cache-mib` | `128` | Limit decoded pages by MiB and by `cache_size` (16 pages). Zero disables caching and preloading. |
| `-preload` | `true` | Prepare the next view while reading in a fit mode. |
| `-fast-scale` | `false` | Start with the lighter display filter. |
| `-fast-jpeg` | `false` | Favor speed over filtering when decoding smaller JPEG previews. |
| `-partial-upload` | `true` | Keep large zoomed pages in RAM and send visible regions to the GPU when possible. |
| `-max-input-mib` | `256` | Limit each input file or unpacked archive member. |
| `-max-image-mib` | `1024` | Limit the RGBA size of one page. PNG and JPEG XL count the full canvas. |

Use `-preload=false` to turn off preloading. Setting `-max-input-mib` or
`-max-image-mib` to zero removes that limit. The cache budget covers
reusable pages. Visible images, decoding workspaces and GPU resources
can use additional memory.

## Linux

Run `./nv -version` for build details, `./nv .` to browse the current
directory or `./nv ./book.zip` to open an archive. The Linux viewer uses
Ebitengine. Press **?** for help, **O** for settings and **Enter** for
fullscreen. Use **Space** and **Backspace**
or the wheel to turn pages, **Ctrl+wheel** to zoom and the arrow keys to
pan. **0** shows actual size. **F** cycles fit modes. **Shift+B** reverses
the reading direction in book mode.

## Project

- [Changelog](CHANGELOG.md) · [Build and test](docs/build.md) · [Release process](docs/build.md#windows-releases)
- [Architecture](docs/architecture.md) · [Performance and image quality (日本語)](docs/performance.ja.md)
- [MIT license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.md)
