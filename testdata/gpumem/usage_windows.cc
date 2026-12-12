// Compile the viewer's exact Direct2D upload path into this test only.
#include "../../cmd/nvwin/window_windows.cc"
#include <dxgi1_4.h>

extern "C" int nv_gpu_usage(uint64_t *local, uint64_t *nonlocal) {
    IDXGIFactory1 *factory = nullptr;
    if (FAILED(CreateDXGIFactory1(IID_PPV_ARGS(&factory))))
        return 0;
    int count = 0;
    for (UINT index = 0;; ++index) {
        IDXGIAdapter1 *base = nullptr;
        if (FAILED(factory->EnumAdapters1(index, &base)))
            break;
        IDXGIAdapter3 *adapter = nullptr;
        if (SUCCEEDED(base->QueryInterface(IID_PPV_ARGS(&adapter)))) {
            DXGI_QUERY_VIDEO_MEMORY_INFO a{}, b{};
            if (SUCCEEDED(adapter->QueryVideoMemoryInfo(0, DXGI_MEMORY_SEGMENT_GROUP_LOCAL, &a)) &&
                SUCCEEDED(adapter->QueryVideoMemoryInfo(0, DXGI_MEMORY_SEGMENT_GROUP_NON_LOCAL, &b))) {
                *local += a.CurrentUsage;
                *nonlocal += b.CurrentUsage;
                ++count;
            }
            release(adapter);
        }
        release(base);
    }
    release(factory);
    return count;
}
