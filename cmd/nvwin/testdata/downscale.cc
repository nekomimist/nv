// Standalone Windows regression test. Exercise the same page::draw code as
// the frontend without shipping any GPU readback code in the viewer.
#include "../window_windows.cc"
#include <d3d11.h>
#include <chrono>
#include <cmath>
#include <cstring>
#include <cstdio>
#include <vector>

#define CHECK(call)                                                                                          \
    do {                                                                                                     \
        HRESULT hr = (call);                                                                                 \
        if (FAILED(hr)) {                                                                                    \
            std::fprintf(stderr, "%s failed (0x%08x)\n", #call, unsigned(hr));                               \
            return 1;                                                                                        \
        }                                                                                                    \
    } while (0)

// An SSH session can lack a swap chain. Exercise the same uploads and
// rendering on a WARP device without touching the interactive desktop.
struct fixture {
    nv_window *w{};
    ID2D1DeviceContext *warp{};

    int open(bool software) {
        if (!software) {
            w = nv_open(1);
            return w ? 0 : 1;
        }
        w = new nv_window{};
        ID3D11Device *d3d = nullptr;
        IDXGIDevice *dxgi = nullptr;
        ID2D1Factory1 *factory = nullptr;
        ID2D1Device *device = nullptr;
        ID2D1Bitmap1 *bitmap = nullptr;
        HRESULT hr =
            D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_WARP, nullptr, D3D11_CREATE_DEVICE_BGRA_SUPPORT,
                              nullptr, 0, D3D11_SDK_VERSION, &d3d, nullptr, nullptr);
        if (SUCCEEDED(hr))
            hr = d3d->QueryInterface(IID_PPV_ARGS(&dxgi));
        if (SUCCEEDED(hr))
            hr = D2D1CreateFactory(D2D1_FACTORY_TYPE_SINGLE_THREADED, &factory);
        if (SUCCEEDED(hr))
            hr = factory->CreateDevice(dxgi, &device);
        if (SUCCEEDED(hr))
            hr = device->CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE, &warp);
        auto props = D2D1::BitmapProperties1(
            D2D1_BITMAP_OPTIONS_TARGET,
            D2D1::PixelFormat(DXGI_FORMAT_B8G8R8A8_UNORM, D2D1_ALPHA_MODE_PREMULTIPLIED));
        if (SUCCEEDED(hr))
            hr = warp->CreateBitmap(D2D1::SizeU(1024, 1024), nullptr, 0, props, &bitmap);
        if (SUCCEEDED(hr))
            warp->SetTarget(bitmap);
        release(bitmap);
        release(device);
        release(factory);
        release(dxgi);
        release(d3d);
        if (FAILED(hr))
            std::fprintf(stderr, "WARP initialization failed (0x%08x)\n", unsigned(hr));
        return FAILED(hr);
    }

    ID2D1RenderTarget *target() const {
        if (warp)
            return warp;
        return w->target;
    }

    HRESULT upload(int slot, const uint8_t *pixels, int width, int height, int stride) {
        if (warp)
            return upload_pixels(warp, w->pages[slot], pixels, width, height, stride);
        return nv_upload(w, slot, pixels, width, height, stride);
    }

    HRESULT draw_square(int n) {
        if (!warp)
            return nv_draw(w, 0, 0, 0.9f, 0, n, n, n, n, 0, 0);
        warp->BeginDraw();
        draw_content(w, warp, 0, 0, 0.9f, 0, n, n, n, n, 0, 0);
        return warp->EndDraw();
    }

    ~fixture() {
        if (w)
            nv_close(w);
        release(warp);
    }
};

struct readback {
    ID2D1BitmapRenderTarget *target{};
    ID2D1Bitmap1 *pixels{};
    ID2D1DeviceContext *context{};
    D2D1_MAPPED_RECT mapped{};

    int open(ID2D1RenderTarget *parent, D2D1_SIZE_U size, bool singlePixel = false) {
        CHECK(parent->CreateCompatibleRenderTarget(nullptr, &size, nullptr,
                                                   D2D1_COMPATIBLE_RENDER_TARGET_OPTIONS_NONE, &target));
        CHECK(target->QueryInterface(IID_PPV_ARGS(&context)));
        auto props = D2D1::BitmapProperties1(D2D1_BITMAP_OPTIONS_CPU_READ | D2D1_BITMAP_OPTIONS_CANNOT_DRAW,
                                             target->GetPixelFormat());
        CHECK(context->CreateBitmap(singlePixel ? D2D1::SizeU(1, 1) : size, nullptr, 0, props, &pixels));
        return 0;
    }

    int capture(const D2D1_RECT_U *rect = nullptr) {
        CHECK(pixels->CopyFromRenderTarget(nullptr, target, rect));
        CHECK(pixels->Map(D2D1_MAP_OPTIONS_READ, &mapped));
        return 0;
    }

    ~readback() {
        release(pixels);
        release(context);
        release(target);
    }
};

enum class pattern { stripes, detail, screen };
static int check_size(fixture &scene, int size, int original, bool horizontal,
                      pattern signal = pattern::stripes) {
    readback surface;
    if (surface.open(scene.target(), D2D1::SizeU(size, size)))
        return 1;
    auto rt = surface.target;
    const float ratio = float(size) / original;
    rt->BeginDraw();
    rt->Clear(D2D1::ColorF(0));
    rt->SetTransform(D2D1::Matrix3x2F::Scale(ratio, ratio));
    scene.w->pages[0].draw(rt, 0, 0, float(original), float(original), ratio);
    CHECK(rt->EndDraw());
    if (surface.capture())
        return 1;
    auto &map = surface.mapped;
    double error = 0;
    // Exclude edge samples. Below 1:1 the alternating signal is above
    // Nyquist. At 1:1 the original black and white must be preserved.
    for (int i = 4; i < size - 4; i++) {
        const int x = horizontal ? size / 2 : i;
        const int y = horizontal ? i : size / 2;
        double expected = size == original ? (i % 2 ? 255 : 0) : 127.5;
        if (signal == pattern::screen)
            expected = 128;
        if (signal == pattern::detail) {
            // Four pixels per cycle remains below Nyquist at these scales.
            const double xSource = (i + 0.5) / ratio - 0.5;
            expected = 128 + 100 * std::cos(xSource * 1.5707963267948966);
        }
        double delta = map.bits[map.pitch * y + 4 * x] - expected;
        error += delta * delta;
    }
    CHECK(surface.pixels->Unmap());
    const double rmse = std::sqrt(error / (size - 8));
    const char *name =
        signal == pattern::detail ? "detail" : (signal == pattern::screen ? "screen" : "stripes");
    std::printf("%s %s %d -> %d RMSE %.2f\n", name, horizontal ? "horizontal" : "vertical", original, size,
                rmse);
    const double limit = signal == pattern::detail ? 16 : (size == original ? 1 : 5);
    return rmse > limit;
}

// Exercise the actual spread and rotation transforms. A window or spread
// with the opposite parity to its page centers it on a half-pixel boundary.
static int check_alignment(fixture &scene, int rotation, int zoomDivisor) {
    const int widths[2] = {61, 64}, heights[2] = {62, 65};
    const int canvasW = (widths[0] + widths[1]) * zoomDivisor + 10;
    const int canvasH = heights[1] * zoomDivisor;
    const int width = canvasW / zoomDivisor, height = canvasH / zoomDivisor;
    const auto shade = [](int slot, int x, int y) { return (slot * 97 + x * 87 + y * 29) & 255; };
    for (int i = 0; i < 2; i++) {
        std::vector<unsigned> pixels(widths[i] * heights[i]);
        for (int y = 0; y < heights[i]; y++)
            for (int x = 0; x < widths[i]; x++)
                pixels[y * widths[i] + x] = 0xff000000 | (0x10101 * shade(i, x, y));
        CHECK(scene.upload(1 - i, reinterpret_cast<const uint8_t *>(pixels.data()), widths[i], heights[i],
                           widths[i] * 4));
    }
    // Change reading direction without uploading either image again.
    nv_swap_pages(scene.w);
    readback surface;
    if (surface.open(scene.target(), D2D1::SizeU(160, 160)))
        return 1;
    auto rt = surface.target;
    rt->BeginDraw();
    draw_content(scene.w, rt, 6.5f, 9.5f, 1.f / zoomDivisor, rotation, canvasW, canvasH,
                 widths[0] * zoomDivisor, heights[0] * zoomDivisor, widths[1] * zoomDivisor,
                 heights[1] * zoomDivisor);
    CHECK(rt->EndDraw());
    if (surface.capture())
        return 1;
    auto &map = surface.mapped;
    int mismatches = 0;
    for (int i = 0; i < 2; i++) {
        for (int y = 0; y < heights[i]; y++) {
            for (int x = 0; x < widths[i]; x++) {
                const float u = float(x + (i ? width - widths[i] : 0));
                const float v = y + (height - heights[i]) / 2.f;
                float a = u, b = v;
                if (rotation == 90) {
                    a = height - 1 - v;
                    b = u;
                }
                if (rotation == 180) {
                    a = width - 1 - u;
                    b = height - 1 - v;
                }
                if (rotation == 270) {
                    a = v;
                    b = width - 1 - u;
                }
                const int dx = int(std::floor(a + 7)), dy = int(std::floor(b + 10));
                if (map.bits[dy * map.pitch + dx * 4] != shade(i, x, y))
                    mismatches++;
            }
        }
    }
    CHECK(surface.pixels->Unmap());
    std::printf("alignment 1/%d rotation %d: %d mismatches\n", zoomDivisor, rotation, mismatches);
    return mismatches != 0;
}

// Include one synchronous pixel read to wait for the draw. No swap chain
// presentation is involved. Report steady-state samples separately.
static int benchmark(fixture &scene) {
    nv_clear(scene.w);
    for (int n : {1024, 2048, 4096}) {
        int h = n * 9 / 16;
        std::vector<uint32_t> pixels(n * h);
        for (int y = 0; y < h; ++y)
            for (int x = 0; x < n; ++x)
                pixels[y * n + x] = 0xff000000 | ((x * 13 + y * 31) & 255) * 0x10101;
        CHECK(scene.upload(0, reinterpret_cast<const uint8_t *>(pixels.data()), n, h, n * 4));
        readback surface;
        if (surface.open(scene.target(), D2D1::SizeU(n, h), true))
            return 1;
        auto rt = surface.target;
        auto sample = D2D1::RectU(n / 2, h / 2, n / 2 + 1, h / 2 + 1);
        for (float scale : {0.89f, 0.72f, 0.64f, 0.5f}) {
            for (bool fast : {true, false}) {
                nv_fast_scale(scene.w, fast);
                std::vector<double> times;
                for (int i = 0; i < 26; ++i) {
                    auto start = std::chrono::steady_clock::now();
                    rt->BeginDraw();
                    draw_content(scene.w, rt, (n - n * scale) / 2, (h - h * scale) / 2, scale, 0, n, h, n, h,
                                 0, 0);
                    CHECK(rt->EndDraw());
                    if (surface.capture(&sample))
                        return 1;
                    CHECK(surface.pixels->Unmap());
                    auto elapsed = std::chrono::steady_clock::now() - start;
                    times.push_back(std::chrono::duration<double, std::milli>(elapsed).count());
                }
                std::sort(times.begin() + 1, times.end());
                std::printf("%dx%d %.2f %s first %.3f median %.3f p95 %.3f ms\n", n, h, scale,
                            fast ? "fast" : "auto", times[0], times[13], times[24]);
            }
        }
    }
    return 0;
}

int main(int argc, char **argv) {
    bool warp = false, bench = false;
    for (int i = 1; i < argc; i++) {
        if (std::strcmp(argv[i], "--warp") == 0)
            warp = true;
        else if (std::strcmp(argv[i], "--bench") == 0)
            bench = true;
        else
            return 2;
    }
    fixture scene;
    if (scene.open(warp))
        return 1;
    std::printf("Target: %s\n", warp ? "WARP" : "window");
    constexpr int n = 1024;
    std::vector<uint32_t> pixels(n * n);
    int failed = 0;
    for (bool horizontal : {false, true}) {
        for (int y = 0; y < n; y++)
            for (int x = 0; x < n; x++)
                pixels[y * n + x] = (horizontal ? y : x) % 2 ? 0xffffffff : 0xff000000;
        CHECK(scene.upload(0, reinterpret_cast<const uint8_t *>(pixels.data()), n, n, n * 4));
        for (int size : {1024, 1019, 907, 811, 777, 717, 716, 683, 682, 674, 650, 640, 639,
                         633,  625,  624, 610, 552, 513, 512, 511, 417, 381, 217, 97})
            failed += check_size(scene, size, n, horizontal);

        // Two cycles in five source pixels. A filter designed only to
        // cancel exactly alternating samples can still alias this pattern.
        constexpr int screen[] = {228, 47, 159, 159, 47};
        for (int y = 0; y < n; y++)
            for (int x = 0; x < n; x++)
                pixels[y * n + x] = 0xff000000 | screen[(horizontal ? y : x) % 5] * 0x10101;
        CHECK(scene.upload(0, reinterpret_cast<const uint8_t *>(pixels.data()), n, n, n * 4));
        for (int size : {682, 674, 650, 640, 625})
            failed += check_size(scene, size, n, horizontal, pattern::screen);

        constexpr int shades[] = {228, 128, 28, 128};
        for (int y = 0; y < n; y++)
            for (int x = 0; x < n; x++)
                pixels[y * n + x] = 0xff000000 | shades[(horizontal ? y : x) % 4] * 0x10101;
        CHECK(scene.upload(0, reinterpret_cast<const uint8_t *>(pixels.data()), n, n, n * 4));
        for (int size : {1019, 907, 811, 777, 717, 716, 683, 682, 674, 650, 640, 625})
            failed += check_size(scene, size, n, horizontal, pattern::detail);
        if (!scene.w->pages[0].filtered)
            failed++;
        nv_fast_scale(scene.w, 1);
        CHECK(scene.draw_square(n));
        if (scene.w->pages[0].filtered)
            failed++;
        nv_fast_scale(scene.w, 0);
        CHECK(scene.draw_square(n));
        if (!scene.w->pages[0].filtered)
            failed++;
    }
    for (int divisor : {1, 2})
        for (int rotation : {0, 90, 180, 270})
            failed += check_alignment(scene, rotation, divisor);
    if (!warp) {
        // Inject a device-loss result at the common upload/draw boundary.
        check_target(scene.w, D2DERR_RECREATE_TARGET);
        if (scene.w->target || scene.w->pages[0].count || scene.w->pages[1].count)
            failed++;
        failed += check_alignment(scene, 0, 1);
    }
    if (bench)
        failed += benchmark(scene);
    return failed ? 1 : 0;
}
