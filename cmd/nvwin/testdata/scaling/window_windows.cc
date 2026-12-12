//go:build windows && cgo && native_decode

#include "../readback.h"
#include <psapi.h>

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
