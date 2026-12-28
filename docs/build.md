# Build and test NV

[Using NV](../README.md) · [Architecture](architecture.md) · [Performance measurements](performance.ja.md)

Start with **Go 1.26 or newer**, GNU Make and the tools for your target
below. Clone the repository on Linux or WSL and run the build commands
from its root. The first build downloads missing Go modules and native
sources.

```sh
git clone https://github.com/nekomimist/nv.git
cd nv
```

## Windows

| Target | Cross-compiler | Command | Output |
|---|---|---|---|
| x64 | MinGW-w64 GCC and G++ | `make windows` | `nv.exe` |
| ARM64 | Zig | `make windows-arm64` | `nv-arm64.exe` |

Both targets use CGO, C++17, CMake, Bash, curl, tar and `sha256sum`.
`make deps` installs the pinned `go-winres` resource compiler. Run it once
when upgrading from an older checkout that used `rsrc`.
For **x64** on Ubuntu, install MinGW-w64 and build the GUI executable.

```sh
sudo apt install cmake curl gcc-mingw-w64-x86-64 g++-mingw-w64-x86-64
gobin=$(go env GOBIN)
export PATH="${gobin:-$(go env GOPATH)/bin}:$PATH"
make deps
make windows
```

On other distributions, look for `x86_64-w64-mingw32-gcc`,
`x86_64-w64-mingw32-g++` and `x86_64-w64-mingw32-windres`.
For **ARM64**, skip the MinGW-w64 packages, put Zig on `PATH` and use
`make windows-arm64` for the last step. The Makefile uses `zig cc` and
`zig c++` targeting `aarch64-windows-gnu`. Set `WINDOWS_ZIG` to select
a different Zig executable.

The Makefile embeds the icon, version information and DPI manifest, then
links the native codecs. [windows-deps.sh](../scripts/windows-deps.sh)
builds missing static libraries for libdeflate, libwebp and libjxl.
The two targets reuse
separate installations under `third_party/mingw` and `third_party/zig-arm64`.
The resulting viewer runs without a separate JPEG XL installation.

### Other Windows targets

| Command | Purpose |
|---|---|
| `make debug` | Build `nv-debug.exe` with a console for diagnostics |
| `make windows-ebiten` | Build the optional Ebitengine viewer as `nv-ebiten.exe` |
| `make win32` | Build the default viewer under its alternate name `nv-win32.exe` |
| `make windows-deps` | Prepare the native libraries before running Go tools directly |
| `make icon` | Regenerate resources for both Windows entry points |
| `make package-windows` | Build the native viewer, ZIP and SHA-256 file for the selected architecture |

Append `WINDOWS_ARCH=arm64` to any of these commands for ARM64.
For example, `make debug WINDOWS_ARCH=arm64` writes `nv-debug-arm64.exe`.
The default Windows entry point is [cmd/nvwin](../cmd/nvwin).
Building the module root selects the Ebitengine viewer.

## Linux

The Linux build needs a C compiler, `pkg-config`, image libraries and
X11 development headers. On Ubuntu, install the following packages in
addition to Go and Make.

```sh
sudo apt install build-essential pkg-config libpng-dev libturbojpeg0-dev \
  libwebp-dev libdeflate-dev libx11-dev libxext-dev libxcursor-dev \
  libxi-dev libxinerama-dev libxrandr-dev libxxf86vm-dev
make linux
./nv .
```

The default build uses Go for JPEG XL. For large JPEG XL images, the
optional native decoder can produce a smaller preview during decoding.
Install the libjxl development package (`libjxl-dev` on Ubuntu) and a
C++17 compiler, then use the same tags for the application and tests.

```sh
pkg-config --libs libjxl libjxl_threads
make linux BUILD_TAGS=native_decode,libjxl
make test BUILD_TAGS=native_decode,libjxl
```

## Choose a check

| Command | Coverage | Environment |
|---|---|---|
| `make test-pure` | `navlogic` and all `internal` packages with Go decoders | No display or CGO. IPC tests use local sockets. |
| `make test vet lint` | Host packages with native decoding | Linux build dependencies and a display for the root tests |
| `make test-gui` | Root tests named `TestGUI…` | Linux desktop or WSLg |
| `make check-windows` | Windows x64 vet and lint, including benchmark tools | x64 cross-compiler |
| `make check-windows WINDOWS_ARCH=arm64` | The same static checks for ARM64 | Zig |
| `make test-windows` | Run the Windows test executables, including Direct2D | WSL on a matching Windows desktop |

Install `golangci-lint` on `PATH` for linting. The host lint target skips
the check if the tool is absent. The Windows checks require it.
`make test-root-pure` still initializes the root graphics package and
requires a display. For the event-driven viewer alone, use
`go test -race ./internal/viewer` on a host with a race-enabled toolchain.

### Decode benchmarks

- `make bench-decode` and `make bench-decode-native` compare Go and native
  decoding on the host. They measure full-size and reduced output.
- From x64 WSL, run `make windows-deps` followed by `make bench-decode-windows`
  to compare the Windows paths. Both `powershell.exe` and `wslpath` must be
  on `PATH`. If WSL omits the Windows path, run
  `export PATH="$PATH:/mnt/c/Windows/System32/WindowsPowerShell/v1.0"` first.
- Benchmarks generate their own images. Set `NV_BENCH_IMAGE_DIR` to add
  local JPEG, PNG, WebP or JPEG XL files. Keep private fixtures in the
  ignored `test_images/` directory.
- `make test-jxl-large` runs a full **Go** decode of
  `test_images/jpegxltest.jxl`. Allow several GiB of free memory. See the
  [measurement guide](performance.ja.md) for native zoom and GPU tests.

Run `make help` for the full target list. Plain `make` builds both Linux
and Windows x64, so it needs both sets of dependencies.

## Windows releases

NV follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html) from
1.0.0. The documented command-line options, JSON settings and action names
are the compatibility contract. Increment the major version for incompatible
changes, the minor version for compatible features and the patch version for
compatible fixes.

Both viewers embed [VERSION](../internal/buildinfo/VERSION), including when
using `go run`. The file contains a version such as `1.0.0` or `1.1.0-rc.1`.
Make adds the source revision and UTC build time to `-version`. Explorer
shows the full version string. The fixed Windows version uses the numeric
core plus a trailing zero, so each component must fit in 16 bits.

1. Update `internal/buildinfo/VERSION`. Move the Unreleased changes in
   [CHANGELOG.md](../CHANGELOG.md) to a new `## 1.0.0 - YYYY-MM-DD` section
   using the release version and date. Keep the empty Unreleased heading.
2. Check the release notes and run the tests from the repository root.

   ```sh
   tag="v$(cat internal/buildinfo/VERSION)"
   python3 scripts/release.py check "$tag"
   python3 -B -m unittest discover -s scripts -p '*_test.py'
   make test-pure
   ```

3. After the reviewed commit reaches `master`, run **Windows release** from
   the Actions tab to build and test both packages without publishing.
   Check that the run used the intended commit.
4. Tag that commit and push the tag to publish. Keep published tags intact
   and use a new version for fixes.

   ```sh
   git tag -a "$tag" CHECKED_COMMIT_SHA -m "Release $tag"
   git push origin "refs/tags/$tag"
   ```

The [release workflow](../.github/workflows/release.yml) checks the tag
against VERSION and the changelog. It cross-compiles the native Windows
viewer on Ubuntu and tests the extracted ZIP on each matching Windows
runner. Only a tag push publishes the two ZIPs and their SHA-256 files
together. The changelog entry supplies the release notes. A version with
a prerelease suffix produces a GitHub prerelease.

### Local packaging and verification

Packaging uses Python 3.11 or newer and the Windows build tools above. For
the same runtime notices as CI, use Ubuntu 24.04's MinGW-w64 Win32 packages
for x64 and the official Zig 0.16.0 distribution for ARM64. If the Go
installation omits `LICENSE` and `PATENTS`, set `NV_GO_LICENSE_DIR` to the
matching Go source directory containing those files.

```sh
make package-windows
make package-windows WINDOWS_ARCH=arm64
python3 scripts/release.py verify v1.0.0 dist
```

Use the same verifier with the published tag and a directory containing
the four downloaded assets. Both ZIPs contain `nv.exe`, the README,
changelog, license, third-party notices and a `licenses/` directory with
the Go, module and toolchain notices.
