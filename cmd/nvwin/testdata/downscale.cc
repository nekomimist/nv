// Standalone Windows regression test. Exercise the same page::draw code as
// the frontend without shipping any GPU readback code in the viewer.
#include "readback.h"
#include <chrono>
#include <cstring>
#include <vector>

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
        if (signal == pattern::screen) {
            // A period of 2.5 is representable above 80% scale. Compare
            // with the source wave there, and with its mean below 80%.
            const double xSource = (i + 0.5) / ratio - 0.5;
            expected = ratio >= 0.8 ? 128 + 100 * std::cos(xSource * 2.5132741228718345) : 128;
        }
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
    double limit = size == original ? 1 : 5;
    if (signal == pattern::detail)
        limit = 16;
    if (signal == pattern::screen && ratio >= 0.8)
        limit = 35;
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
        for (float scale : {0.99f, 0.89f, 0.72f, 0.64f, 0.5f}) {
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
        for (int size : {1019, 973, 923, 682, 674, 650, 640, 625})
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
