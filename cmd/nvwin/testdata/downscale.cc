// Standalone Windows regression test. Exercise the same page::draw code as
// the frontend without shipping any GPU readback code in the viewer.
#include "../window_windows.cc"
#include <cmath>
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

static int check_size(nv_window *w, int size, int original, bool horizontal) {
    ID2D1BitmapRenderTarget *rt = nullptr;
    const auto sz = D2D1::SizeU(size, size);
    CHECK(w->target->CreateCompatibleRenderTarget(nullptr, &sz, nullptr,
                                                  D2D1_COMPATIBLE_RENDER_TARGET_OPTIONS_NONE, &rt));
    ID2D1DeviceContext *ctx = nullptr;
    CHECK(rt->QueryInterface(IID_PPV_ARGS(&ctx)));
    auto props = D2D1::BitmapProperties1(D2D1_BITMAP_OPTIONS_CPU_READ | D2D1_BITMAP_OPTIONS_CANNOT_DRAW,
                                         rt->GetPixelFormat());
    ID2D1Bitmap1 *read = nullptr;
    CHECK(ctx->CreateBitmap(sz, nullptr, 0, props, &read));
    const float ratio = float(size) / original;
    rt->BeginDraw();
    rt->Clear(D2D1::ColorF(0));
    rt->SetTransform(D2D1::Matrix3x2F::Scale(ratio, ratio));
    w->pages[0].draw(rt, 0, 0, float(original), float(original), ratio);
    CHECK(rt->EndDraw());
    CHECK(read->CopyFromRenderTarget(nullptr, rt, nullptr));
    D2D1_MAPPED_RECT map{};
    CHECK(read->Map(D2D1_MAP_OPTIONS_READ, &map));
    double error = 0;
    // Exclude edge samples. Below 1:1 the alternating signal is above
    // Nyquist. At 1:1 the original black and white must be preserved.
    for (int i = 4; i < size - 4; i++) {
        const int x = horizontal ? size / 2 : i;
        const int y = horizontal ? i : size / 2;
        const double expected = size == original ? (i % 2 ? 255 : 0) : 127.5;
        double delta = map.bits[map.pitch * y + 4 * x] - expected;
        error += delta * delta;
    }
    CHECK(read->Unmap());
    read->Release();
    ctx->Release();
    rt->Release();
    const double rmse = std::sqrt(error / (size - 8));
    std::printf("%s %d -> %d RMSE %.2f\n", horizontal ? "horizontal" : "vertical", original, size, rmse);
    const double limit = size == original ? 1 : (ratio > 0.77f ? 55 : (ratio > 0.5f ? 35 : 5));
    return rmse > limit;
}

// Exercise the actual spread and rotation transforms. A window or spread
// with the opposite parity to its page centers it on a half-pixel boundary.
static int check_alignment(nv_window *w, int rotation, int zoomDivisor) {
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
        CHECK(nv_upload(w, i, reinterpret_cast<const uint8_t *>(pixels.data()), widths[i], heights[i],
                        widths[i] * 4));
    }
    ID2D1BitmapRenderTarget *rt = nullptr;
    const auto size = D2D1::SizeU(160, 160);
    CHECK(w->target->CreateCompatibleRenderTarget(nullptr, &size, nullptr,
                                                  D2D1_COMPATIBLE_RENDER_TARGET_OPTIONS_NONE, &rt));
    ID2D1DeviceContext *ctx = nullptr;
    CHECK(rt->QueryInterface(IID_PPV_ARGS(&ctx)));
    auto props = D2D1::BitmapProperties1(D2D1_BITMAP_OPTIONS_CPU_READ | D2D1_BITMAP_OPTIONS_CANNOT_DRAW,
                                         rt->GetPixelFormat());
    ID2D1Bitmap1 *read = nullptr;
    CHECK(ctx->CreateBitmap(size, nullptr, 0, props, &read));
    rt->BeginDraw();
    draw_content(w, rt, 6.5f, 9.5f, 1.f / zoomDivisor, rotation, canvasW, canvasH, widths[0] * zoomDivisor,
                 heights[0] * zoomDivisor, widths[1] * zoomDivisor, heights[1] * zoomDivisor);
    CHECK(rt->EndDraw());
    CHECK(read->CopyFromRenderTarget(nullptr, rt, nullptr));
    D2D1_MAPPED_RECT map{};
    CHECK(read->Map(D2D1_MAP_OPTIONS_READ, &map));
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
    CHECK(read->Unmap());
    release(read);
    release(ctx);
    release(rt);
    std::printf("alignment 1/%d rotation %d: %d mismatches\n", zoomDivisor, rotation, mismatches);
    return mismatches != 0;
}

int main() {
    auto w = nv_open(1);
    if (!w)
        return 1;
    constexpr int n = 1024;
    std::vector<uint32_t> pixels(n * n);
    int failed = 0;
    for (bool horizontal : {false, true}) {
        for (int y = 0; y < n; y++)
            for (int x = 0; x < n; x++)
                pixels[y * n + x] = (horizontal ? y : x) % 2 ? 0xffffffff : 0xff000000;
        CHECK(nv_upload(w, 0, reinterpret_cast<const uint8_t *>(pixels.data()), n, n, n * 4));
        for (int size : {1024, 1019, 907, 811, 777, 683, 381, 217, 97})
            failed += check_size(w, size, n, horizontal);
    }
    for (int divisor : {1, 2})
        for (int rotation : {0, 90, 180, 270})
            failed += check_alignment(w, rotation, divisor);
    nv_close(w);
    return failed ? 1 : 0;
}
