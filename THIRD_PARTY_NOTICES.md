# Third-Party Notices

Windows builds with CGO and `native_decode` (including `make win32`) statically
link libjxl, Highway, libdeflate and libwebp, plus the architecture-specific
compiler runtimes and MinGW-w64 runtime noted at the end. The Linux
build (`make linux`) links libpng, libjpeg-turbo, libwebp, and libdeflate as
*shared* libraries.

## JPEG XL

Windows native builds include the decoder and thread runner from libjxl
v0.13.0. Linux builds with the `native_decode,libjxl` tags use the system
libjxl and libjxl_threads libraries. Other builds use github.com/gen2brain/jxl
v0.2.2. Both distributions include the following license and patent grant.

License: BSD-3-Clause

```
Copyright (c) the JPEG XL Project Authors.
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.

3. Neither the name of the copyright holder nor the names of its
   contributors may be used to endorse or promote products derived from
   this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

The implementation is also distributed with the JPEG XL project's Additional
IP Rights Grant (Patents):

```
"This implementation" means the copyrightable works distributed by
Google as part of the JPEG XL project.

Google hereby grants to You a perpetual, worldwide, non-exclusive,
no-charge, royalty-free, irrevocable (except as stated in this section)
patent license to make, have made, use, offer to sell, sell, import,
transfer and otherwise run, modify and propagate the contents of this
implementation of JPEG XL, where such license applies only to those patent
claims, both currently owned or controlled by Google and acquired in the
future, licensable by Google that are necessarily infringed by this
implementation of JPEG XL.  This grant does not include claims that would be
infringed only as a consequence of further modification of this
implementation.  If you or your agent or exclusive licensee institute or
order or agree to the institution of patent litigation against any
entity (including a cross-claim or counterclaim in a lawsuit) alleging
that this implementation of JPEG XL or any code incorporated within this
implementation of JPEG XL constitutes direct or contributory patent
infringement, or inducement of patent infringement, then any patent
rights granted to you under this License for this implementation of JPEG XL
shall terminate as of the date such litigation is filed.
```

Sources are [libjxl v0.13.0](https://github.com/libjxl/libjxl/tree/v0.13.0)
and [gen2brain/jxl v0.2.2](https://github.com/gen2brain/jxl/tree/v0.2.2)
(`LICENSE` and `PATENTS`).

## Highway

Windows native builds include Highway v1.2.0 for libjxl's SIMD dispatch.
The source distribution offers the
[BSD-3-Clause license](https://github.com/google/highway/blob/457c891775a7397bdb0376bb1031e6e027af1c48/LICENSE-BSD3).

```
Copyright (c) The Highway Project Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without modification,
are permitted provided that the following conditions are met:

1.  Redistributions of source code must retain the above copyright notice, this
    list of conditions and the following disclaimer.

2.  Redistributions in binary form must reproduce the above copyright notice,
    this list of conditions and the following disclaimer in the documentation
    and/or other materials provided with the distribution.

3.  Neither the name of the copyright holder nor the names of its
    contributors may be used to endorse or promote products derived from
    this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

## libdeflate

Statically linked on Windows only, via `third_party/mingw` (x64) or
`third_party/zig-arm64` (ARM64; see
`scripts/windows-deps.sh` and `internal/imgdecode/native_png_fastpath.go`).

License: MIT

```
Copyright 2016 Eric Biggers
Copyright 2024 Google LLC

Permission is hereby granted, free of charge, to any person
obtaining a copy of this software and associated documentation files
(the "Software"), to deal in the Software without restriction,
including without limitation the rights to use, copy, modify, merge,
publish, distribute, sublicense, and/or sell copies of the Software,
and to permit persons to whom the Software is furnished to do so,
subject to the following conditions:

The above copyright notice and this permission notice shall be
included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS
BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN
ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

Source: https://github.com/ebiggers/libdeflate (v1.24 `COPYING`)

## libwebp

Statically linked on Windows only, as `libwebpdecoder` (decode-only, no
encoder/`libsharpyuv`) via `third_party/mingw` (x64) or
`third_party/zig-arm64` (ARM64; see
`scripts/windows-deps.sh` and `internal/imgdecode/native_webp.go`).

License: BSD-3-Clause

```
Copyright (c) 2010, Google Inc. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

  * Redistributions of source code must retain the above copyright
    notice, this list of conditions and the following disclaimer.

  * Redistributions in binary form must reproduce the above copyright
    notice, this list of conditions and the following disclaimer in
    the documentation and/or other materials provided with the
    distribution.

  * Neither the name of Google nor the names of its contributors may
    be used to endorse or promote products derived from this software
    without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
HOLDER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

Source: https://github.com/webmproject/libwebp (v1.5.0 `COPYING`)

## GCC runtime libraries

The Windows x64 binary is built with the MinGW-w64 GCC toolchain and links
`libgcc` and `libstdc++` statically (`-static-libgcc -static-libstdc++`,
see `internal/imgdecode/native_windows.go`), so that it depends only on
DLLs every Windows installation already has.

License: GPL-3.0-or-later WITH GCC-exception-3.1

Both libraries are covered by the GCC Runtime Library Exception version
3.1, which grants permission to combine them with independent modules and
convey the result "under terms of your choice", provided all target code
was produced by an Eligible Compilation Process. This build qualifies: the
whole toolchain — MinGW-w64 GCC, the Go toolchain, binutils, libdeflate and
libwebp — is GCC or other GPL-compatible software. The exception draws no
distinction between static and dynamic linking, and `libgcc` is linked into
every GCC-produced binary regardless.

Exception text: https://www.gnu.org/licenses/gcc-exception-3.1.html

## Zig / LLVM runtime libraries (Windows ARM64)

The Windows ARM64 binary is built with Zig's C/C++ cross-compiler, tested
with Zig 0.16.0. Zig supplies the compiler runtime and static C++ runtimes
instead of GCC's `libgcc` and `libstdc++`.

Zig's compiler runtime is MIT-licensed. The bundled LLVM libc++, libc++abi,
and libunwind use Apache-2.0 WITH LLVM-exception; their license files also
record applicable third-party notices and legacy license terms.

Sources and license texts:

- https://codeberg.org/ziglang/zig/src/tag/0.16.0/LICENSE
- https://codeberg.org/ziglang/zig/src/tag/0.16.0/lib/libcxx/LICENSE.TXT
- https://codeberg.org/ziglang/zig/src/tag/0.16.0/lib/libcxxabi/LICENSE.TXT
- https://codeberg.org/ziglang/zig/src/tag/0.16.0/lib/libunwind/LICENSE.TXT

## MinGW-w64 runtime (Windows x64 and ARM64)

The MinGW-w64 C runtime (`libmingw32`, `libmingwex`), also statically
linked, is distributed under the Zope Public License 2.1 with a number of
permissive per-file licences; see the `mingw-w64-common` package copyright
for the full breakdown.

The ARM64 build uses the MinGW-w64 runtime bundled with Zig; its notices
are in https://codeberg.org/ziglang/zig/src/tag/0.16.0/lib/libc/mingw/COPYING.
