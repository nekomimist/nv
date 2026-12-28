#!/usr/bin/env bash
set -euo pipefail

# Cross-build the Windows native image decoders. Skip each already
# installed dependency independently, including on an upgrade from the
# two-library build. See THIRD_PARTY_NOTICES.md for redistribution terms.

LIBDEFLATE_VERSION="${LIBDEFLATE_VERSION:-1.24}"
LIBWEBP_VERSION="${LIBWEBP_VERSION:-1.5.0}"
LIBJXL_VERSION=0.13.0
MINGW_TRIPLE="${MINGW_TRIPLE:-x86_64-w64-mingw32}"
WINDOWS_ARCH="${WINDOWS_ARCH:-amd64}"
WINDOWS_ZIG="${WINDOWS_ZIG:-zig}"
export WINDOWS_ZIG

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
case "$WINDOWS_ARCH" in
    amd64) prefix="$repo_root/third_party/mingw" ;;
    arm64) prefix="$repo_root/third_party/zig-arm64" ;;
    *) echo "Unsupported WINDOWS_ARCH '$WINDOWS_ARCH'; use amd64 or arm64." >&2; exit 1 ;;
esac

has_deflate() {
    [[ -f "$prefix/lib/libdeflate.a" && -f "$prefix/include/libdeflate.h" ]]
}
has_webp() {
    [[ -f "$prefix/lib/libwebpdecoder.a" && -f "$prefix/include/webp/decode.h" ]]
}
has_jxl() {
    [[ -f "$prefix/lib/libjxl_dec.a" && -f "$prefix/lib/libjxl_threads.a" &&
       -f "$prefix/lib/libhwy.a" && -f "$prefix/include/jxl/decode.h" &&
       -f "$prefix/include/jxl/resizable_parallel_runner.h" &&
       -f "$prefix/include/jxl/version.h" &&
       "$(cat "$prefix/lib/nv-libjxl-version" 2>/dev/null)" == "$LIBJXL_VERSION" ]]
}
if has_deflate && has_webp && has_jxl; then
    echo "Windows $WINDOWS_ARCH dependencies already installed in $prefix, skipping (remove that directory to force a rebuild)."
    exit 0
fi

# Upstream sources are fetched and built in a scratch directory outside the
# repo -- not under third_party/ -- so that a package manager or full source
# tree (libwebp's swig bindings, in particular, include Go files) never
# lands inside this repo's Go module tree, where `go build/vet/test ./...`
# would otherwise try to compile it. Only the cmake-installed
# include/+lib/ artifacts end up under $prefix.
src_dir="$(mktemp -d "${TMPDIR:-/tmp}/nv-windows-deps.XXXXXX")"
trap 'rm -rf "$src_dir"' EXIT

if ! command -v cmake >/dev/null 2>&1; then
    echo "cmake was not found. Install it (e.g. 'apt-get install cmake') and re-run 'make windows-deps'." >&2
    exit 1
fi
if [[ "$WINDOWS_ARCH" == arm64 ]]; then
    if ! command -v "$WINDOWS_ZIG" >/dev/null 2>&1; then
        echo "$WINDOWS_ZIG was not found. Install Zig and re-run 'make windows-deps WINDOWS_ARCH=arm64'." >&2
        exit 1
    fi
elif ! command -v "${MINGW_TRIPLE}-gcc" >/dev/null 2>&1; then
    echo "${MINGW_TRIPLE}-gcc was not found. Install gcc-mingw-w64 and re-run 'make windows-deps'." >&2
    exit 1
fi
if [[ "$WINDOWS_ARCH" == amd64 ]] && ! command -v "${MINGW_TRIPLE}-windres" >/dev/null 2>&1; then
    echo "${MINGW_TRIPLE}-windres was not found. Install gcc-mingw-w64 and re-run 'make windows-deps'." >&2
    exit 1
fi

mkdir -p "$prefix"
jobs="$(nproc 2>/dev/null || echo 4)"

fetch_and_extract() {
    local label="$1" url="$2" dir="$3" sha256="$4"
    echo "Fetching $label..."
    local tarball="$src_dir/${dir##*/}.tar.gz"
    curl -fsSL --proto '=https' --retry 2 -o "$tarball" "$url"
    printf '%s  %s\n' "$sha256" "$tarball" | sha256sum --check -
    mkdir -p "$dir"
    tar -xzf "$tarball" --strip-components=1 --no-same-owner -C "$dir"
}

cmake_common=(
    -DCMAKE_SYSTEM_NAME=Windows
    -DCMAKE_INSTALL_PREFIX="$prefix"
    -DBUILD_SHARED_LIBS=OFF
    -DCMAKE_BUILD_TYPE=Release
)

if [[ "$WINDOWS_ARCH" == arm64 ]]; then
    # CMake accepts a compiler command list, but its archiver and ranlib
    # settings require executable paths (also during compiler link checks).
    for tool in ar ranlib; do
        cat > "$src_dir/$tool" <<'EOF'
#!/usr/bin/env bash
exec "${WINDOWS_ZIG:-zig}" "${0##*/}" "$@"
EOF
        chmod +x "$src_dir/$tool"
    done
    cmake_common+=(
        -DCMAKE_SYSTEM_PROCESSOR=ARM64
        "-DCMAKE_C_COMPILER=$WINDOWS_ZIG;cc;-target;aarch64-windows-gnu"
        "-DCMAKE_CXX_COMPILER=$WINDOWS_ZIG;c++;-target;aarch64-windows-gnu"
        -DCMAKE_AR="$src_dir/ar"
        -DCMAKE_RANLIB="$src_dir/ranlib"
    )
else
    cmake_common+=(
        -DCMAKE_SYSTEM_PROCESSOR=AMD64
        -DCMAKE_C_COMPILER="${MINGW_TRIPLE}-gcc"
        -DCMAKE_CXX_COMPILER="${MINGW_TRIPLE}-g++"
        -DCMAKE_RC_COMPILER="${MINGW_TRIPLE}-windres"
    )
fi

# libdeflate: the zlib-inflate replacement behind the PNG fast path.
# LIBDEFLATE_BUILD_SHARED_LIB=OFF is essential -- otherwise libdeflate also
# installs libdeflate.dll.a, mingw's linker prefers that import library over
# the static one, and the resulting exe fails at startup looking for
# libdeflate.dll.
if ! has_deflate; then
    libdeflate_dir="$src_dir/libdeflate-$LIBDEFLATE_VERSION"
    fetch_and_extract "libdeflate v$LIBDEFLATE_VERSION" \
        "https://codeload.github.com/ebiggers/libdeflate/tar.gz/refs/tags/v${LIBDEFLATE_VERSION}" \
        "$libdeflate_dir" ad8d3723d0065c4723ab738be9723f2ff1cb0f1571e8bfcf0301ff9661f475e8
    echo "Building libdeflate v$LIBDEFLATE_VERSION..."
    cmake -B "$libdeflate_dir/build-mingw" -S "$libdeflate_dir" "${cmake_common[@]}" \
        -DLIBDEFLATE_BUILD_SHARED_LIB=OFF -DLIBDEFLATE_BUILD_STATIC_LIB=ON \
        -DLIBDEFLATE_BUILD_GZIP=OFF -DLIBDEFLATE_BUILD_TESTS=OFF
    cmake --build "$libdeflate_dir/build-mingw" --target install -j"$jobs"
fi

# libwebp: NV links only libwebpdecoder (decode-only), which avoids pulling
# the encoder-only libsharpyuv into the executable.
if ! has_webp; then
    libwebp_dir="$src_dir/libwebp-$LIBWEBP_VERSION"
    fetch_and_extract "libwebp v$LIBWEBP_VERSION" \
        "https://codeload.github.com/webmproject/libwebp/tar.gz/refs/tags/v${LIBWEBP_VERSION}" \
        "$libwebp_dir" 668c9aba45565e24c27e17f7aaf7060a399f7f31dba6c97a044e1feacb930f37
    echo "Building libwebp v$LIBWEBP_VERSION..."
    cmake -B "$libwebp_dir/build-mingw" -S "$libwebp_dir" "${cmake_common[@]}" \
        -DWEBP_BUILD_ANIM_UTILS=OFF -DWEBP_BUILD_CWEBP=OFF -DWEBP_BUILD_DWEBP=OFF \
        -DWEBP_BUILD_GIF2WEBP=OFF -DWEBP_BUILD_IMG2WEBP=OFF -DWEBP_BUILD_VWEBP=OFF \
        -DWEBP_BUILD_WEBPINFO=OFF -DWEBP_BUILD_WEBPMUX=OFF -DWEBP_BUILD_EXTRAS=OFF \
        -DWEBP_BUILD_LIBWEBPMUX=OFF -DWEBP_BUILD_FUZZTEST=OFF
    cmake --build "$libwebp_dir/build-mingw" --target install -j"$jobs"
fi

if ! has_jxl; then
    # Keep hashes and revisions in sync with this release's deps.sh.
    # CMake configures Brotli and skcms, but the decoder without box
    # extraction or JPEG reconstruction only needs Highway at link time.
    jxl_dir="$src_dir/libjxl-$LIBJXL_VERSION"
    fetch_and_extract "libjxl v$LIBJXL_VERSION" \
        "https://codeload.github.com/libjxl/libjxl/tar.gz/refs/tags/v${LIBJXL_VERSION}" \
        "$jxl_dir" 24d18c9af2d1f5a17730b3f8d3f70a5c16e5ac303f5d9d5fe9dc00cf7ca82af2
    fetch_and_extract Highway \
        "https://codeload.github.com/google/highway/tar.gz/457c891775a7397bdb0376bb1031e6e027af1c48" \
        "$jxl_dir/third_party/highway" 5124b0501c98d9930dbb065bfa1a5bbbd59ce0f12facb7e1e33aaef01a5f1f1a
    fetch_and_extract Brotli \
        "https://codeload.github.com/google/brotli/tar.gz/db24a98aed38a16de78cc05ca15cdd8dc2a0d92d" \
        "$jxl_dir/third_party/brotli" 113b9685dfc14dd2f3360d077283266eec2fbdfb0fe3e5600f11be151da0d68e
    fetch_and_extract skcms \
        "https://codeload.github.com/google/skcms/tar.gz/96d9171c94b937a1b5f0293de7309ac16311b722" \
        "$jxl_dir/third_party/skcms" 9bb4b5bba0b7c04f6c2bce9ff713d61e23c9a20c4945161ae16290498ad74627

    build="$jxl_dir/build-mingw"
    cmake -B "$build" -S "$jxl_dir" "${cmake_common[@]}" \
        -DBUILD_TESTING=OFF -DJPEGXL_ENABLE_TOOLS=OFF -DJPEGXL_ENABLE_FUZZERS=OFF \
        -DJPEGXL_ENABLE_EXAMPLES=OFF -DJPEGXL_ENABLE_BENCHMARK=OFF -DJPEGXL_ENABLE_JNI=OFF \
        -DJPEGXL_ENABLE_OPENEXR=OFF -DJPEGXL_ENABLE_SJPEG=OFF -DJPEGXL_ENABLE_SKCMS=ON \
        -DJPEGXL_ENABLE_DOXYGEN=OFF -DJPEGXL_ENABLE_MANPAGES=OFF -DJPEGXL_ENABLE_HWY_AVX3_DL=OFF \
        -DJPEGXL_ENABLE_TRANSCODE_JPEG=OFF -DJPEGXL_ENABLE_BOXES=OFF \
        -DCMAKE_DISABLE_FIND_PACKAGE_PNG=ON -DCMAKE_DISABLE_FIND_PACKAGE_JPEG=ON \
        -DCMAKE_DISABLE_FIND_PACKAGE_GIF=ON
    # SIMD translation units are large. Keep parallel builds bounded.
    cmake --build "$build" --target jxl_dec jxl_threads hwy -j"$((jobs < 8 ? jobs : 8))"
    # Upstream 'install' also builds the encoder and omits jxl_dec.
    install -d "$prefix/include/jxl" "$prefix/lib"
    install -m 644 "$build/lib/include/jxl/"*.h "$prefix/include/jxl/"
    install -m 644 "$build/lib/libjxl_dec.a" "$build/lib/libjxl_threads.a" \
        "$build/third_party/highway/libhwy.a" "$prefix/lib/"
    printf '%s\n' "$LIBJXL_VERSION" > "$prefix/lib/nv-libjxl-version"
fi

echo "Windows $WINDOWS_ARCH dependencies installed into $prefix"
