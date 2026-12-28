#pragma once

#include "../window_windows.cc"
#include <d3d11.h>
#include <cmath>
#include <cstdio>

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
            return nv_draw(w, 0, 0, 0.9f, 0, n, n, n, n, 0, 0, 0);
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
