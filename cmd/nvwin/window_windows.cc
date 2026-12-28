//go:build windows && cgo && native_decode

#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <windowsx.h>
#include <shellapi.h>
#include <initguid.h>
#include <d2d1_1.h>
#include <new>
#include <algorithm>
#include <cmath>
#include "window.h"

// Older rsrc builds used ID 2 for the icon group alongside the manifest.
static LPCWSTR icon_id() {
    return MAKEINTRESOURCEW(FindResourceW(GetModuleHandleW(nullptr), MAKEINTRESOURCEW(2),
                                          MAKEINTRESOURCEW(14)) ? 2 : 1);
}

constexpr UINT notify = WM_APP + 1;
static int window_dpi(HWND hwnd);
#include "settings_windows.h"
#include "pointer_windows.h"

struct tile {
    ID2D1Bitmap *bitmap{};
    D2D1_RECT_F source{};
    D2D1_RECT_F dest{};
    ~tile() {
        if (bitmap)
            bitmap->Release();
    }
};

template <class T> static void release(T *&p) {
    if (p)
        p->Release();
    p = nullptr;
}

// Separable low-pass filter for modest reductions. The symmetric kernels
// preserve DC and cancel the alternating one-pixel signal. The two sharpest
// have unit gain at a four-pixel period. Direct2D's cubic sampler then
// interpolates the filtered samples at the requested fractional positions.
struct kernel {
    UINT32 taps;
    float weights[11];
};

static const kernel &filter_for(float ratio, bool reduced) {
    static constexpr kernel soft{9, {2, -2, -6, 18, 40, 18, -6, -2, 2}};
    static constexpr kernel mild{7, {1, -6, 15, 44, 15, -6, 1}};
    static constexpr kernel crisp{7, {2, -8, 14, 48, 14, -8, 2}};
    static constexpr kernel fine{11, {3, -5, 6, -8, 7, 58, 7, -8, 6, -5, 3}};
    // Near original size the 2.5-pixel detail is in band. A prior codec
    // reduction can fold higher frequencies into the same band, so keep
    // the stronger rejection on those pages.
    if (!reduced && ratio >= 0.9f)
        return fine;
    if (ratio >= 0.8f)
        return crisp;
    return ratio >= 2.f / 3.f ? mild : soft;
}

static HRESULT make_axis(ID2D1DeviceContext *context, bool horizontal, const kernel &filter,
                         ID2D1Effect **axis) {
    const auto taps = filter.taps;
    HRESULT hr = context->CreateEffect(CLSID_D2D1ConvolveMatrix, axis);
    if (FAILED(hr))
        return hr;
    auto effect = *axis;
    hr = effect->SetValue(D2D1_CONVOLVEMATRIX_PROP_KERNEL_SIZE_X, horizontal ? taps : 1u);
    if (SUCCEEDED(hr))
        hr = effect->SetValue(D2D1_CONVOLVEMATRIX_PROP_KERNEL_SIZE_Y, horizontal ? 1u : taps);
    if (SUCCEEDED(hr))
        hr = effect->SetValue(D2D1_CONVOLVEMATRIX_PROP_KERNEL_MATRIX,
                              reinterpret_cast<const BYTE *>(filter.weights), taps * sizeof(float));
    if (SUCCEEDED(hr))
        hr = effect->SetValue(D2D1_CONVOLVEMATRIX_PROP_DIVISOR, 64.f);
    if (SUCCEEDED(hr))
        hr = effect->SetValue(D2D1_CONVOLVEMATRIX_PROP_BORDER_MODE, D2D1_BORDER_MODE_HARD);
    if (SUCCEEDED(hr))
        hr = effect->SetValue(D2D1_CONVOLVEMATRIX_PROP_CLAMP_OUTPUT, TRUE);
    return hr;
}

struct page {
    tile *tiles{};
    size_t count{};
    D2D1_SIZE_U decoded{};
    D2D1_POINT_2F offset{};
    ID2D1Effect *filtered{};
    const kernel *kind{};
    bool unavailable{}, fast{};

    bool prepare_filter(ID2D1DeviceContext *context, float ratio, bool reduced) {
        if (fast || unavailable)
            return false;
        const auto &want = filter_for(ratio, reduced);
        if (filtered && kind == &want)
            return true;
        release(filtered);
        ID2D1Effect *horizontal = nullptr;
        HRESULT hr = make_axis(context, true, want, &horizontal);
        if (SUCCEEDED(hr))
            hr = make_axis(context, false, want, &filtered);
        if (SUCCEEDED(hr)) {
            horizontal->SetInput(0, tiles[0].bitmap);
            filtered->SetInputEffect(0, horizontal);
            kind = &want;
        } else {
            release(filtered);
            unavailable = true;
        }
        release(horizontal);
        return filtered != nullptr;
    }

    void clear() {
        release(filtered);
        unavailable = false;
        delete[] tiles;
        tiles = nullptr;
        count = 0;
    }
    void draw(ID2D1RenderTarget *target, float x, float y, float width, float height, float scale) {
        if (!count)
            return;

        // Map decoded pixels directly to the page, then apply the shared
        // canvas transform. An already reduced JPEG can be at 1:1 too.
        D2D1::Matrix3x2F original;
        target->GetTransform(&original);
        auto transform = D2D1::Matrix3x2F::Scale(width / decoded.width, height / decoded.height) *
                         D2D1::Matrix3x2F::Translation(x, y) * original;
        if (offset.x != 0 || offset.y != 0)
            transform = D2D1::Matrix3x2F::Translation(offset.x, offset.y) * transform;
        const float sx = width * scale / decoded.width, sy = height * scale / decoded.height;
        if (sx == 1.f && sy == 1.f) {
            // Odd client sizes and the vertical centering of a spread can
            // land either page on a half pixel, smearing every texel.
            transform._31 = std::floor(transform._31 + 0.5f);
            transform._32 = std::floor(transform._32 + 0.5f);
        }
        target->SetTransform(transform);
        const float ratio = std::min(sx, sy);
        ID2D1DeviceContext *context = nullptr;
        if (ratio < 1.f)
            target->QueryInterface(IID_PPV_ARGS(&context));

        // The kernels need up to five neighbors. Keep the built-in path on
        // tiled images with one-pixel gutters, and on older targets.
        const bool reduced = width != decoded.width || height != decoded.height;
        if (context && count == 1 && ratio >= 0.61f &&
            std::max(decoded.width, decoded.height) <= target->GetMaximumBitmapSize() &&
            prepare_filter(context, ratio, reduced)) {
            context->DrawImage(filtered, D2D1_INTERPOLATION_MODE_CUBIC);
        } else {
            const auto filter = ratio < 0.77f ? D2D1_INTERPOLATION_MODE_HIGH_QUALITY_CUBIC
                                              : D2D1_INTERPOLATION_MODE_MULTI_SAMPLE_LINEAR;
            for (size_t i = 0; i < count; ++i) {
                const auto &t = tiles[i];
                if (context)
                    context->DrawBitmap(t.bitmap, &t.dest, 1.f, filter, &t.source, nullptr);
                else
                    target->DrawBitmap(t.bitmap, &t.dest, 1.f, D2D1_BITMAP_INTERPOLATION_MODE_LINEAR,
                                       &t.source);
            }
        }
        if (context)
            context->Release();
        target->SetTransform(original);
    }
};

#include "info_windows.h"

struct nv_window {
    info_overlay info{};
    HWND hwnd{};
    panel dialog{};
    settings_sheet settings{};
    HDROP drop{};
    ID2D1Factory *factory{};
    ID2D1HwndRenderTarget *target{};
    page pages[2]{};
    pointer_input mouse{};
    nv_repaint repaint{};
    uintptr_t session{};
    bool inSizeMove{}, repainting{};
    nv_extent normal{};
    WINDOWPLACEMENT placement{sizeof(WINDOWPLACEMENT)};
};

void nv_set_dpi_repaint(nv_window *w, nv_repaint repaint, uintptr_t session) {
    w->repaint = repaint;
    w->session = session;
}

void nv_cancel_input(nv_window *w) { w->mouse.cancel(w->hwnd); }

void nv_mouse(nv_window *w, int enabled, int pan, int threshold, int delay, uint32_t doubles) {
    nv_cancel_input(w);
    w->mouse.enabled = enabled;
    w->mouse.pan = pan;
    w->mouse.threshold = threshold;
    w->mouse.delay = delay;
    w->mouse.doubles = doubles;
}

int nv_fullscreen(nv_window *w) {
    HWND hwnd = w->hwnd;
    LONG style = GetWindowLongW(hwnd, GWL_STYLE);
    if (style & WS_OVERLAPPEDWINDOW) {
        MONITORINFO m{sizeof(MONITORINFO)};
        if (!GetWindowPlacement(hwnd, &w->placement) ||
            !GetMonitorInfoW(MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST), &m))
            return 0;
        RECT r = m.rcMonitor;
        SetWindowLongW(hwnd, GWL_STYLE, style & ~WS_OVERLAPPEDWINDOW);
        SetWindowPos(hwnd, HWND_TOP, r.left, r.top, r.right - r.left, r.bottom - r.top,
                     SWP_FRAMECHANGED);
    } else {
        SetWindowLongW(hwnd, GWL_STYLE, style | WS_OVERLAPPEDWINDOW);
        SetWindowPlacement(hwnd, &w->placement);
        SetWindowPos(hwnd, nullptr, 0, 0, 0, 0,
                     SWP_FRAMECHANGED | SWP_NOSIZE | SWP_NOMOVE | SWP_NOZORDER);
    }
    // Fit can change even if the client dimensions happen to match.
    InvalidateRect(hwnd, nullptr, FALSE);
    return !(GetWindowLongW(hwnd, GWL_STYLE) & WS_OVERLAPPEDWINDOW);
}

template <class T> static T user32_proc(const char *name) {
    auto p = GetProcAddress(GetModuleHandleW(L"user32.dll"), name);
    return reinterpret_cast<T>(reinterpret_cast<void (*)()>(p));
}

// File settings store the normal client area in 96-DPI units. Draw and
// decode requests always use physical pixels, including on mixed-DPI setups.
static int window_dpi(HWND hwnd) {
    static const auto getDpi = user32_proc<UINT(WINAPI *)(HWND)>("GetDpiForWindow");
    UINT dpi = getDpi ? getDpi(hwnd) : 96;
    return dpi ? int(dpi) : 96;
}

nv_extent nv_normal_size(nv_window *w) { return w->normal; }

void nv_resize(nv_window *w, int width, int height) {
    HWND hwnd = w->hwnd;
    if (IsZoomed(hwnd) || IsIconic(hwnd))
        ShowWindow(hwnd, SW_RESTORE);
    int dpi = window_dpi(hwnd);
    RECT r{0, 0, MulDiv(width, dpi, 96), MulDiv(height, dpi, 96)};
    DWORD style = GetWindowLongW(hwnd, GWL_STYLE), ex = GetWindowLongW(hwnd, GWL_EXSTYLE);
    static const auto adjust =
        user32_proc<BOOL(WINAPI *)(LPRECT, DWORD, BOOL, DWORD, UINT)>("AdjustWindowRectExForDpi");
    if (!adjust || !adjust(&r, style, FALSE, ex, dpi))
        AdjustWindowRectEx(&r, style, FALSE, ex);
    int cx = r.right - r.left, cy = r.bottom - r.top;
    MONITORINFO mon{sizeof(MONITORINFO)};
    RECT pos{};
    if (!GetWindowRect(hwnd, &pos) ||
        !GetMonitorInfoW(MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST), &mon))
        return;
    RECT area = mon.rcWork;
    cx = std::min(cx, int(area.right - area.left));
    cy = std::min(cy, int(area.bottom - area.top));
    int x = std::clamp(pos.left, area.left, area.right - cx);
    int y = std::clamp(pos.top, area.top, area.bottom - cy);
    SetWindowPos(hwnd, nullptr, x, y, cx, cy, SWP_NOZORDER | SWP_NOACTIVATE);
    RECT client{};
    if (GetClientRect(hwnd, &client))
        w->normal = {MulDiv(client.right, 96, dpi), MulDiv(client.bottom, 96, dpi)};
}

int nv_show(nv_window *w, int fullscreen) {
    int active = fullscreen && nv_fullscreen(w);
    if (active)
        w->placement.showCmd = SW_SHOWNORMAL;
    ShowWindow(w->hwnd, SW_SHOW);
    return active;
}

// Snapshot the input state before posting an event, including while
// the UI thread is busy uploading a page. Bits match actions_windows.go.
static int modifiers() {
    return (GetKeyState(VK_SHIFT) < 0 ? 1 : 0) | (GetKeyState(VK_CONTROL) < 0 ? 2 : 0) |
           (GetKeyState(VK_MENU) < 0 ? 4 : 0);
}

static int mouse_modifiers(WPARAM wp) {
    return (wp & MK_SHIFT ? 1 : 0) | (wp & MK_CONTROL ? 2 : 0) | (GetKeyState(VK_MENU) < 0 ? 4 : 0);
}

static LRESULT CALLBACK window_proc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_NCCREATE) {
        auto w = static_cast<nv_window *>(reinterpret_cast<CREATESTRUCTW *>(lp)->lpCreateParams);
        w->hwnd = hwnd;
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(w));
    }
    auto w = reinterpret_cast<nv_window *>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
    if (!w)
        return DefWindowProcW(hwnd, msg, wp, lp);
    switch (msg) {
    case WM_ENTERSIZEMOVE:
        w->inSizeMove = true;
        return 0;
    case WM_EXITSIZEMOVE:
        w->inSizeMove = false;
        [[fallthrough]];
    case WM_EXITMENULOOP:
        // A modal system loop may have consumed a completion notification.
        if (w->drop)
            PostMessageW(hwnd, notify, NV_DROP, 0);
        PostMessageW(hwnd, notify, NV_READY, 0);
        InvalidateRect(hwnd, nullptr, FALSE);
        return 0;
    case WM_CLOSE:
        PostMessageW(hwnd, notify, NV_QUIT, 0);
        return 0;
    case WM_DROPFILES:
        nv_cancel_input(w);
        // Only the most recent pending drop can change the collection.
        // Notifications carry no native pointer and can safely go stale.
        nv_drop_finish(w);
        w->drop = reinterpret_cast<HDROP>(wp);
        if (!PostMessageW(hwnd, notify, NV_DROP, 0))
            nv_drop_finish(w);
        return 0;
    case WM_PAINT: {
        PAINTSTRUCT ps;
        BeginPaint(hwnd, &ps);
        EndPaint(hwnd, &ps);
        PostMessageW(hwnd, notify, NV_REDRAW, 0);
        return 0;
    }
    case WM_ERASEBKGND:
        return 1;
    case WM_SIZE:
        if (wp == SIZE_RESTORED && (GetWindowLongW(hwnd, GWL_STYLE) & WS_OVERLAPPEDWINDOW)) {
            int dpi = window_dpi(hwnd);
            w->normal = {MulDiv(LOWORD(lp), 96, dpi), MulDiv(HIWORD(lp), 96, dpi)};
        }
        if (wp != SIZE_MINIMIZED)
            InvalidateRect(hwnd, nullptr, FALSE);
        return 0;
    case WM_DPICHANGED: {
        RECT r = *reinterpret_cast<RECT *>(lp);
        if (!(GetWindowLongW(hwnd, GWL_STYLE) & WS_OVERLAPPEDWINDOW)) {
            MONITORINFO m{sizeof(MONITORINFO)};
            if (GetMonitorInfoW(MonitorFromRect(&r, MONITOR_DEFAULTTONEAREST), &m))
                r = m.rcMonitor;
        }
        SetWindowPos(hwnd, nullptr, r.left, r.top, r.right - r.left, r.bottom - r.top,
                     SWP_NOZORDER | SWP_NOACTIVATE | SWP_NOCOPYBITS);
        // Update the frame and invalidate the whole client even if its size
        // did not change. Direct2D clears the background with the image.
        RedrawWindow(hwnd, nullptr, nullptr, RDW_INVALIDATE | RDW_FRAME | RDW_NOERASE | RDW_ERASENOW);
        if (w->inSizeMove && w->repaint && !w->repainting) {
            // The system move loop can consume NV_REDRAW before nv_next sees
            // it. Take over this paint, leaving any later damage pending.
            ValidateRect(hwnd, nullptr);
            w->repainting = true;
            w->repaint(w->session);
            w->repainting = false;
        }
        return 0;
    }
    case WM_SYSKEYDOWN:
        if (wp == VK_F4 || wp == VK_SPACE || wp == VK_MENU)
            return DefWindowProcW(hwnd, msg, wp, lp);
        [[fallthrough]];
    case WM_KEYDOWN: {
        int flags = modifiers() | (lp & (1L << 30) ? 8 : 0);
        int key = wp == VK_RETURN && (lp & (1L << 24)) ? 0x10d : int(wp);
        PostMessageW(hwnd, notify, NV_KEY, MAKELPARAM(key, flags));
        return 0;
    }
    case WM_SYSCHAR:
        if (wp == VK_SPACE)
            return DefWindowProcW(hwnd, msg, wp, lp);
        return 0;
    case WM_KILLFOCUS:
    case WM_CANCELMODE:
        nv_cancel_input(w);
        break;
    case WM_CAPTURECHANGED:
        w->mouse.down = 0;
        break;
    case WM_TIMER:
        if (wp == pointer_input::timer)
            w->mouse.expire(hwnd);
        return 0;
    case WM_MOUSEHWHEEL:
    case WM_MOUSEWHEEL: {
        POINT p{GET_X_LPARAM(lp), GET_Y_LPARAM(lp)};
        if (!ScreenToClient(hwnd, &p))
            p = {-1, -1};
        if (w->mouse.enabled && GET_WHEEL_DELTA_WPARAM(wp)) {
            int kind = msg == WM_MOUSEWHEEL ? NV_WHEEL : NV_HWHEEL;
            auto data = MAKEWPARAM(MAKEWORD(kind, mouse_modifiers(wp)), HIWORD(wp));
            PostMessageW(hwnd, notify, data, MAKELPARAM(p.x, p.y));
        }
        return 0;
    }
    case WM_LBUTTONDOWN:
    case WM_LBUTTONUP:
    case WM_RBUTTONDOWN:
    case WM_RBUTTONUP:
    case WM_MBUTTONDOWN:
    case WM_MBUTTONUP:
    case WM_XBUTTONDOWN:
    case WM_XBUTTONUP:
        w->mouse.button(hwnd, msg, wp, lp, mouse_modifiers(wp));
        return msg == WM_XBUTTONDOWN || msg == WM_XBUTTONUP;
    case WM_MOUSEMOVE:
        if (GetCapture() == hwnd)
            w->mouse.move(hwnd, {GET_X_LPARAM(lp), GET_Y_LPARAM(lp)});
        return 0;
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}

nv_window *nv_open(int hidden) {
    // A dedicated UI thread uses physical client pixels throughout.
    auto setDPI = user32_proc<HANDLE(WINAPI *)(HANDLE)>("SetThreadDpiAwarenessContext");
    if (setDPI)
        setDPI(reinterpret_cast<HANDLE>(-4));
    WNDCLASSW wc{};
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.lpfnWndProc = window_proc;
    // Builds without generated resources can use the system default.
    wc.hIcon = LoadIconW(wc.hInstance, icon_id());
    wc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32512));
    wc.lpszClassName = L"NV.Direct2D";
    if (!RegisterClassW(&wc) && GetLastError() != ERROR_CLASS_ALREADY_EXISTS)
        return nullptr;
    auto w = new (std::nothrow) nv_window{};
    if (!w)
        return nullptr;
    if (FAILED(D2D1CreateFactory(D2D1_FACTORY_TYPE_SINGLE_THREADED, &w->factory)) ||
        !CreateWindowExW(WS_EX_ACCEPTFILES, wc.lpszClassName, L"NV", WS_OVERLAPPEDWINDOW, CW_USEDEFAULT, CW_USEDEFAULT,
                         1100, 800, nullptr, nullptr, wc.hInstance, w)) {
        nv_close(w);
        return nullptr;
    }
    if (!hidden)
        ShowWindow(w->hwnd, SW_SHOW);
    return w;
}

void nv_fast_scale(nv_window *w, int enabled) {
    for (auto &p : w->pages) {
        p.fast = enabled != 0;
        if (p.fast)
            release(p.filtered);
    }
}

void nv_clear(nv_window *w) {
    for (auto &page : w->pages)
        page.clear();
}

void nv_clear_slot(nv_window *w, int slot) {
    if (slot == 0 || slot == 1)
        w->pages[slot].clear();
}

void nv_swap_pages(nv_window *w) { std::swap(w->pages[0], w->pages[1]); }

void nv_close(nv_window *w) {
    if (w->hwnd)
        nv_cancel_input(w);
    w->dialog.dismiss();
    w->settings.dismiss();
    nv_drop_finish(w);
    nv_clear(w);
    release(w->target);
    release(w->factory);
    if (w->hwnd)
        DestroyWindow(w->hwnd);
    delete w;
}

void nv_title(nv_window *w, const uint16_t *text) {
    if (w->dialog.kind == NV_ERROR)
        w->dialog.dismiss();
    SetWindowTextW(w->hwnd, reinterpret_cast<const wchar_t *>(text));
}

int nv_show_panel(nv_window *w, int kind, const uint16_t *text, int current, int total) {
    if (kind == NV_ERROR && (w->dialog.hwnd || (GetWindowLongW(w->hwnd, GWL_STYLE) & WS_OVERLAPPEDWINDOW)))
        return 1;
    return w->dialog.show(w->hwnd, kind, reinterpret_cast<const wchar_t *>(text), current, total);
}

int nv_show_help(nv_window *w, const uint16_t *title, const uint16_t *rows) {
    return w->dialog.show(w->hwnd, NV_HELP, reinterpret_cast<const wchar_t *>(rows), 0, 0,
                          reinterpret_cast<const wchar_t *>(title));
}

void nv_dismiss_panel(nv_window *w) { w->dialog.dismiss(); }

int nv_settings_begin(nv_window *w) { return w->settings.begin(w->hwnd); }

int nv_settings_section(nv_window *w, const uint16_t *title, const uint16_t *hint) {
    return w->settings.section(reinterpret_cast<const wchar_t *>(title), reinterpret_cast<const wchar_t *>(hint));
}

int nv_settings_field(nv_window *w, int kind, const uint16_t *label, const uint16_t *text, int index) {
    return w->settings.add(kind, reinterpret_cast<const wchar_t *>(label), reinterpret_cast<const wchar_t *>(text), index);
}

int nv_settings_show(nv_window *w) { return w->settings.show(); }
void nv_settings_close(nv_window *w) { w->settings.dismiss(); }

int nv_settings_read(nv_window *w, int id, uint16_t *text, int capacity) {
    return w->settings.read(id, reinterpret_cast<wchar_t *>(text), capacity);
}

void nv_settings_error(nv_window *w, int id, const uint16_t *message) {
    w->settings.fail(id, reinterpret_cast<const wchar_t *>(message));
}

void nv_info(nv_window *w, const uint16_t *text, float size) {
    w->info.set(reinterpret_cast<const wchar_t *>(text), size);
}

void nv_error(const uint16_t *text) {
    MessageBoxW(nullptr, reinterpret_cast<const wchar_t *>(text), L"NV", MB_ICONERROR);
}

void nv_wake(nv_window *w) { PostMessageW(w->hwnd, notify, NV_READY, 0); }

void nv_activate(nv_window *w) {
    if (!IsWindowVisible(w->hwnd))
        return;
    if (IsIconic(w->hwnd))
        ShowWindow(w->hwnd, SW_RESTORE);
    if (!SetForegroundWindow(w->hwnd)) {
        FLASHWINFO flash{sizeof(FLASHWINFO), w->hwnd, FLASHW_TRAY, 2, 0};
        FlashWindowEx(&flash);
    }
}

uint32_t nv_drop_query(nv_window *w, uint32_t index, uint16_t *text, uint32_t capacity) {
    if (!w->drop)
        return 0;
    return DragQueryFileW(w->drop, index, reinterpret_cast<wchar_t *>(text), capacity);
}

void nv_drop_finish(nv_window *w) {
    if (w->drop) {
        DragFinish(w->drop);
        w->drop = nullptr;
    }
}

nv_event nv_next(nv_window *w) {
    MSG m;
    for (;;) {
        if (w->settings.pending) {
            w->settings.pending = false;
            return {NV_SAVE, 0, 0, 0};
        }
        // Page numbers can exceed the signed 16-bit range of mouse coordinates.
        if (int page = w->dialog.requested) {
            w->dialog.requested = 0;
            return {NV_JUMP, page, 0, 0};
        }
        if (GetMessageW(&m, nullptr, 0, 0) <= 0)
            return {NV_QUIT, 0, 0, 0};
        if (m.hwnd == w->hwnd && m.message == notify)
            return {LOBYTE(LOWORD(m.wParam)), GET_X_LPARAM(m.lParam), GET_Y_LPARAM(m.lParam),
                    GET_WHEEL_DELTA_WPARAM(m.wParam), HIBYTE(LOWORD(m.wParam))};
        if (w->settings.translate(m) || w->dialog.translate(m))
            continue;
        TranslateMessage(&m);
        DispatchMessageW(&m);
    }
}

nv_extent nv_size(nv_window *w) {
    RECT r{};
    GetClientRect(w->hwnd, &r);
    return {int(r.right), int(r.bottom)};
}

static HRESULT ensure_target(nv_window *w) {
    auto client = nv_size(w);
    auto size = D2D1::SizeU(std::max(1, client.width), std::max(1, client.height));
    if (!w->target) {
        auto props = D2D1::RenderTargetProperties();
        props.dpiX = props.dpiY = 96;
        return w->factory->CreateHwndRenderTarget(props, D2D1::HwndRenderTargetProperties(w->hwnd, size),
                                                  &w->target);
    }
    auto old = w->target->GetPixelSize();
    if (old.width == size.width && old.height == size.height)
        return S_OK;
    return w->target->Resize(size);
}

static HRESULT upload_pixels(ID2D1RenderTarget *target, page &page, const uint8_t *pixels, int width,
                             int height, int stride) {
    page.clear();
    page.decoded = D2D1::SizeU(width, height);
    page.offset = {};
    const int limit = int(target->GetMaximumBitmapSize());
    if (limit <= 2 || width <= 0 || height <= 0)
        return E_INVALIDARG;
    // Keep ordinary images in one bitmap. Split oversized images into
    // overlapping source views, preserving the original byte pitch.
    const int step = (width <= limit && height <= limit) ? limit : std::min(limit - 2, 4094);
    const size_t count = size_t(1 + (width - 1) / step) * (1 + (height - 1) / step);
    page.tiles = new (std::nothrow) tile[count];
    if (!page.tiles)
        return E_OUTOFMEMORY;
    auto props =
        D2D1::BitmapProperties(D2D1::PixelFormat(DXGI_FORMAT_R8G8B8A8_UNORM, D2D1_ALPHA_MODE_PREMULTIPLIED));
    for (int y = 0; y < height; y += step) {
        for (int x = 0; x < width; x += step) {
            int x1 = std::min(width, x + step), y1 = std::min(height, y + step);
            int left = std::max(x - 1, 0), top = std::max(y - 1, 0);
            int right = std::min(x1 + 1, width), bottom = std::min(y1 + 1, height);
            auto &t = page.tiles[page.count++];
            auto base = pixels + size_t(top) * stride + size_t(left) * 4;
            HRESULT hr =
                target->CreateBitmap(D2D1::SizeU(right - left, bottom - top), base, stride, props, &t.bitmap);
            if (FAILED(hr)) {
                page.clear();
                return hr;
            }
            t.source = D2D1::RectF(float(x - left), float(y - top), float(x1 - left), float(y1 - top));
            t.dest = D2D1::RectF(float(x), float(y), float(x1), float(y1));
        }
    }
    return S_OK;
}

// pixels points at the start of the full image. Direct2D copies just
// the selected rows and columns with their original pitch.
static HRESULT upload_region(ID2D1RenderTarget *target, page &p, const uint8_t *pixels, int width,
                             int height, int stride, int left, int top, int right, int bottom) {
    if (!pixels || width <= 0 || height <= 0 || width > stride / 4 ||
        left < 0 || top < 0 || right > width || bottom > height || left >= right || top >= bottom)
        return E_INVALIDARG;
    const auto base = pixels + size_t(top) * stride + size_t(left) * 4;
    HRESULT hr = upload_pixels(target, p, base, right - left, bottom - top, stride);
    if (SUCCEEDED(hr)) {
        p.decoded = D2D1::SizeU(width, height);
        p.offset = D2D1::Point2F(float(left), float(top));
    }
    return hr;
}

static uint32_t check_target(nv_window *w, HRESULT hr) {
    if (hr == static_cast<HRESULT>(D2DERR_RECREATE_TARGET)) {
        nv_clear(w);
        release(w->info.brush);
        release(w->target);
    }
    return hr;
}

uint32_t nv_upload(nv_window *w, int slot, const uint8_t *pixels, int width, int height, int stride) {
    return nv_upload_region(w, slot, pixels, width, height, stride, 0, 0, width, height);
}

uint32_t nv_upload_region(nv_window *w, int slot, const uint8_t *pixels, int width, int height, int stride,
                          int left, int top, int right, int bottom) {
    if (slot < 0 || slot > 1)
        return E_INVALIDARG;
    HRESULT hr = ensure_target(w);
    if (SUCCEEDED(hr))
        hr = upload_region(w->target, w->pages[slot], pixels, width, height, stride, left, top, right, bottom);
    return check_target(w, hr);
}

static void draw_content(nv_window *w, ID2D1RenderTarget *t, float x, float y, float scale, int rotation,
                         int width, int height, int leftWidth, int leftHeight, int rightWidth,
                         int rightHeight, int flips = 0) {
    t->Clear(D2D1::ColorF(0x141414));
    const bool odd = rotation % 180 != 0;
    auto centered = D2D1::Matrix3x2F::Translation(-width / 2.f, -height / 2.f);
    if (flips)
        centered = centered * D2D1::Matrix3x2F::Scale((flips & NV_FLIP_HORIZONTAL) ? -1.f : 1.f,
                                                    (flips & NV_FLIP_VERTICAL) ? -1.f : 1.f);
    auto transform = centered * D2D1::Matrix3x2F::Rotation(float(rotation)) *
                     D2D1::Matrix3x2F::Scale(scale, scale) *
                     D2D1::Matrix3x2F::Translation(x + scale * (odd ? height : width) / 2.f,
                                                  y + scale * (odd ? width : height) / 2.f);
    t->SetTransform(transform);
    w->pages[0].draw(t, 0, (height - leftHeight) / 2.f, float(leftWidth), float(leftHeight), scale);
    w->pages[1].draw(t, float(width - rightWidth), (height - rightHeight) / 2.f, float(rightWidth),
                     float(rightHeight), scale);
}

uint32_t nv_draw(nv_window *w, float x, float y, float scale, int rotation, int width, int height,
                 int leftWidth, int leftHeight, int rightWidth, int rightHeight, int flips) {
    HRESULT hr = ensure_target(w);
    if (SUCCEEDED(hr)) {
        auto draw = [&]() {
            auto t = w->target;
            t->BeginDraw();
            draw_content(w, t, x, y, scale, rotation, width, height, leftWidth, leftHeight, rightWidth,
                         rightHeight, flips);
            if (!w->info.text.empty())
                w->info.draw(t, window_dpi(w->hwnd));
            return t->EndDraw();
        };
        hr = draw();
        // Drivers can report a deferred effect failure only at EndDraw.
        // Retry once with the original bitmaps before giving up this view.
        if (FAILED(hr) && hr != static_cast<HRESULT>(D2DERR_RECREATE_TARGET) &&
            (w->pages[0].filtered || w->pages[1].filtered)) {
            for (auto &p : w->pages) {
                release(p.filtered);
                p.unavailable = true;
            }
            hr = draw();
        }
    }
    return check_target(w, hr);
}
