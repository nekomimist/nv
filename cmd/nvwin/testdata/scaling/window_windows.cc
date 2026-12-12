//go:build windows && cgo && native_decode

#include "../readback.h"
#include <psapi.h>
#include <cstring>

extern "C" fixture *measure_open(int warp) {
    auto scene = new fixture{};
    if (scene->open(warp)) {
        delete scene;
        return nullptr;
    }
    return scene;
}

extern "C" void measure_close(fixture *scene) { delete scene; }

extern "C" int measure_scale(fixture *scene, const uint8_t *input, int decoded,
                             int original, uint8_t *output, int size) {
    CHECK(scene->upload(0, input, decoded, decoded, 4 * decoded));
    readback surface;
    if (surface.open(scene->target(), D2D1::SizeU(size, size)))
        return 1;
    auto rt = surface.target;
    rt->BeginDraw();
    draw_content(scene->w, rt, 0, 0, float(size) / original, 0, original, original, original, original, 0, 0);
    CHECK(rt->EndDraw());
    if (surface.capture())
        return 1;
    auto &map = surface.mapped;
    for (int y = 0; y < size; y++)
        for (int x = 0; x < size; x++)
            output[size * y + x] = map.bits[y * map.pitch + 4 * x + 1];
    CHECK(surface.pixels->Unmap());
    return 0;
}

extern "C" size_t measure_peak() {
    PROCESS_MEMORY_COUNTERS info{};
    if (!GetProcessMemoryInfo(GetCurrentProcess(), &info, sizeof(info)))
        return 0;
    return info.PeakWorkingSetSize;
}

// Compare a region and a full bitmap through the production draw path.
extern "C" int measure_region(fixture *scene, const uint8_t *input, int w, int h, int pitch,
                              int l, int t, int r, int b, int slot, float x, float y, float scale,
                              int rotation, int cw, int ch, int pw, int ph, uint8_t *out, int sw, int sh,
                              int fast, int flips) {
    nv_clear(scene->w);
    nv_fast_scale(scene->w, fast);
    if (!scene->warp)
        CHECK(ensure_target(scene->w));
    CHECK(upload_region(scene->target(), scene->w->pages[slot], input, w, h, pitch, l, t, r, b));
    readback surface;
    if (surface.open(scene->target(), D2D1::SizeU(sw, sh)))
        return 1;
    auto rt = surface.target;
    rt->BeginDraw();
    draw_content(scene->w, rt, x, y, scale, rotation, cw, ch,
                 slot ? 0 : pw, slot ? 0 : ph, slot ? pw : 0, slot ? ph : 0, flips);
    CHECK(rt->EndDraw());
    if (surface.capture())
        return 1;
    const auto &map = surface.mapped;
    for (int row = 0; row < sh; ++row)
        std::memcpy(out + row * sw * 4, map.bits + row * map.pitch, sw * 4);
    CHECK(surface.pixels->Unmap());
    return 0;
}
