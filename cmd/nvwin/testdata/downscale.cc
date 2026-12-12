// Standalone Windows regression test. Exercise the same page::draw code as
// the frontend without shipping any GPU readback code in the viewer.
#include "../window_windows.cc"
#include <cmath>
#include <cstdio>
#include <vector>

#define CHECK(call)                                                                                     \
    do {                                                                                                \
        HRESULT hr = (call);                                                                            \
        if (FAILED(hr)) {                                                                               \
            std::fprintf(stderr, "%s failed (0x%08x)\n", #call, unsigned(hr));                          \
            return 1;                                                                                   \
        }                                                                                               \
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
    nv_close(w);
    return failed ? 1 : 0;
}
