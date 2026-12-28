#pragma once

// Capture a press until release or cancellation. A single click waits
// only when the same button AND modifiers have a double-click action.
// Windows sends two ordinary presses because the class omits CS_DBLCLKS.
struct pointer_input {
    static constexpr UINT_PTR timer = 3;
    int threshold = 5, delay = 300;
    bool enabled = true, pan = true, moved{}, second{};
    uint32_t doubles{};
    int down{}, mods{}, pending{}, pending_mods{};
    POINT point{}, first{};
    DWORD since{};

    void clear(HWND hwnd) {
        if (pending)
            KillTimer(hwnd, timer);
        pending = 0;
    }

    void cancel(HWND hwnd) {
        clear(hwnd);
        down = 0;
        if (GetCapture() == hwnd)
            ReleaseCapture();
    }

    void flush(HWND hwnd) {
        if (pending)
            PostMessageW(hwnd, notify, NV_CLICK, MAKELPARAM(pending, pending_mods));
        clear(hwnd);
    }

    void expire(HWND hwnd) {
        // KillTimer does not remove a WM_TIMER already in the queue.
        if (!pending)
            return;
        DWORD elapsed = GetTickCount() - since;
        if (elapsed >= DWORD(delay) || !SetTimer(hwnd, timer, DWORD(delay) - elapsed, nullptr))
            flush(hwnd);
    }

    bool distant(POINT a, POINT b) const {
        return std::abs(a.x - b.x) >= threshold || std::abs(a.y - b.y) >= threshold;
    }

    void press(HWND hwnd, int button, int flags, POINT p) {
        if (!enabled || down)
            return;
        second = pending == button && flags == pending_mods && !distant(first, p) &&
                 GetTickCount() - since <= DWORD(delay);
        if (second)
            clear(hwnd);
        else
            flush(hwnd);
        down = button;
        mods = flags;
        moved = false;
        point = p;
        SetCapture(hwnd);
    }

    void move(HWND hwnd, POINT p) {
        if (!down || (!moved && !distant(point, p)))
            return;
        moved = true;
        if (down == NV_LEFT && pan && (point.x != p.x || point.y != p.y))
            PostMessageW(hwnd, notify, NV_DRAG, MAKELPARAM(p.x - point.x, p.y - point.y));
        point = p;
    }

    void release(HWND hwnd, int button, POINT p) {
        if (down != button)
            return;
        move(hwnd, p);
        down = 0;
        if (GetCapture() == hwnd)
            ReleaseCapture();
        if (moved)
            return;
        if (second) {
            PostMessageW(hwnd, notify, NV_CLICK, MAKELPARAM(button + NV_DOUBLE_OFFSET, mods));
            return;
        }
        if (button <= NV_MIDDLE && (doubles & (1u << (8 * (button - 1) + mods)))) {
            pending = button;
            pending_mods = mods;
            first = point;
            since = GetTickCount();
            if (SetTimer(hwnd, timer, delay, nullptr))
                return;
            pending = 0;
        }
        PostMessageW(hwnd, notify, NV_CLICK, MAKELPARAM(button, mods));
    }

    void button(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp, int flags) {
        POINT p{GET_X_LPARAM(lp), GET_Y_LPARAM(lp)};
        int side = GET_XBUTTON_WPARAM(wp) == XBUTTON1 ? NV_BACK : NV_FORWARD;
        switch (msg) {
        case WM_LBUTTONDOWN: press(hwnd, NV_LEFT, flags, p); break;
        case WM_RBUTTONDOWN: press(hwnd, NV_RIGHT, flags, p); break;
        case WM_MBUTTONDOWN: press(hwnd, NV_MIDDLE, flags, p); break;
        case WM_XBUTTONDOWN: press(hwnd, side, flags, p); break;
        case WM_LBUTTONUP: release(hwnd, NV_LEFT, p); break;
        case WM_RBUTTONUP: release(hwnd, NV_RIGHT, p); break;
        case WM_MBUTTONUP: release(hwnd, NV_MIDDLE, p); break;
        case WM_XBUTTONUP: release(hwnd, side, p); break;
        }
    }
};
