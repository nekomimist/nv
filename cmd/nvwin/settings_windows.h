#pragma once
#include "dialog_windows.h"

// Native children keep tab navigation, IME, clipboard and assistive text.
// Go owns the schema and the draft. All strings are copied during creation.
struct settings_sheet {
    static constexpr int status = 105, tab = 200, field = 300;
    struct item {
        HWND label, input;
        int page, kind;
    };
    HWND hwnd{};
    std::vector<std::wstring> hints;
    std::vector<item> items;
    int active{}, row{}, step{};
    bool pending{}, error{};

    void dismiss() {
        if (hwnd)
            DestroyWindow(hwnd);
    }

    int begin(HWND owner) {
        if (hwnd) {
            // The viewer can still be used while there are unsaved changes.
            // Bring the form back without discarding those changes.
            if (IsWindowVisible(owner))
                SetForegroundWindow(hwnd);
            return 0;
        }
        // Keep Save and Cancel reachable on short or scaled displays.
        int height = 700;
        MONITORINFO monitor{sizeof(MONITORINFO)};
        if (GetMonitorInfoW(MonitorFromWindow(owner, MONITOR_DEFAULTTONEAREST), &monitor))
            height = MulDiv(monitor.rcWork.bottom - monitor.rcWork.top, 96, window_dpi(owner));
        step = height >= 660 ? 20 : 16;
        dialog_template form(280, short(94 + 8 * step));
        if (height < 580)
            form.points = height < 500 ? 8 : 9;
        HWND dlg = CreateDialogIndirectParamW(GetModuleHandleW(nullptr), &form.dlg, owner, proc,
                                              reinterpret_cast<LPARAM>(this));
        if (!hwnd && dlg)
            DestroyWindow(dlg);
        return hwnd ? 1 : -1;
    }

    bool section(const wchar_t *name, const wchar_t *hint) try {
        int page = int(hints.size());
        if (!hwnd || page >= 4 ||
            !panel::control(hwnd, tab + page, L"BUTTON", WS_TABSTOP | BS_OWNERDRAW, name, 12 + 64 * page, 7,
                            64, 22))
            return false;
        hints.emplace_back(hint);
        row = 0;
        return true;
    } catch (...) {
        return false;
    }

    bool add(int kind, const wchar_t *name, const wchar_t *value, int index) try {
        if (!hwnd || hints.empty() || row >= 8)
            return false;
        int id = field + int(items.size()), y = 38 + step * row++;
        item f{nullptr, nullptr, int(hints.size()) - 1, kind};
        if (kind == NV_CHECK) {
            f.input = panel::control(hwnd, id, L"BUTTON", WS_TABSTOP | BS_AUTOCHECKBOX, name, 15, y, 250, 12);
            if (!f.input)
                return false;
            SendMessageW(f.input, BM_SETCHECK, index ? BST_CHECKED : BST_UNCHECKED, 0);
        } else {
            f.label =
                panel::control(hwnd, id + 200, L"STATIC", SS_CENTERIMAGE | SS_NOPREFIX, name, 15, y, 128, 11);
            if (!f.label)
                return false;
            if (kind == NV_CHOICE) {
                f.input = panel::control(hwnd, id, L"COMBOBOX", WS_TABSTOP | CBS_DROPDOWNLIST | WS_VSCROLL,
                                         L"", 147, y, 118, 80);
                if (!f.input)
                    return false;
                std::wstring_view list(value);
                while (!list.empty()) {
                    auto end = list.find(L'\t');
                    std::wstring choice(list.substr(0, end));
                    if (SendMessageW(f.input, CB_ADDSTRING, 0, LPARAM(choice.c_str())) < 0)
                        return false;
                    if (end == list.npos)
                        break;
                    list.remove_prefix(end + 1);
                }
                if (SendMessageW(f.input, CB_SETCURSEL, index, 0) < 0)
                    return false;
            } else {
                f.input = panel::control(hwnd, id, L"EDIT", WS_TABSTOP | ES_AUTOHSCROLL, value, 147, y, 118,
                                         12, WS_EX_CLIENTEDGE);
                if (!f.input)
                    return false;
                // Reject overlong text on read instead of parsing a truncated prefix.
                SendMessageW(f.input, EM_SETLIMITTEXT, 128, 0);
            }
        }
        items.push_back(f);
        return true;
    } catch (...) {
        return false;
    }

    void select(int page, HWND focus = nullptr) {
        if (page < 0 || page >= int(hints.size()))
            return;
        active = page;
        for (const auto &f : items) {
            int state = f.page == page ? SW_SHOWNA : SW_HIDE;
            if (f.label)
                ShowWindow(f.label, state);
            ShowWindow(f.input, state);
            if (!focus && f.page == page)
                focus = f.input;
        }
        error = false;
        SetDlgItemTextW(hwnd, status, hints[page].c_str());
        InvalidateRect(hwnd, nullptr, TRUE);
        for (int i = 0; i < int(hints.size()); ++i)
            InvalidateRect(GetDlgItem(hwnd, tab + i), nullptr, FALSE);
        if (focus && IsWindowVisible(hwnd))
            SendMessageW(hwnd, WM_NEXTDLGCTL, WPARAM(focus), TRUE);
    }

    bool show() {
        int footer = 40 + step * 8;
        if (!hwnd || items.empty() ||
            !panel::control(hwnd, status, L"STATIC", SS_NOPREFIX, L"", 15, footer, 250, 29) ||
            !panel::control(hwnd, IDOK, L"BUTTON", WS_TABSTOP | BS_DEFPUSHBUTTON, L"&Save", 147, footer + 29,
                            56, 17) ||
            !panel::control(hwnd, IDCANCEL, L"BUTTON", WS_TABSTOP, L"Cancel", 209, footer + 29, 56, 17))
            return false;
        SendMessageW(hwnd, DM_SETDEFID, IDOK, 0);
        select(0);
        if (IsWindowVisible(GetParent(hwnd))) {
            ShowWindow(hwnd, SW_SHOW);
            SendMessageW(hwnd, WM_NEXTDLGCTL, WPARAM(items.front().input), TRUE);
        }
        return true;
    }

    int read(int id, wchar_t *text, int capacity) const {
        if (id < 0 || id >= int(items.size()) || !hwnd)
            return -1;
        const auto &f = items[id];
        if (f.kind == NV_CHECK)
            return SendMessageW(f.input, BM_GETCHECK, 0, 0) == BST_CHECKED;
        if (f.kind == NV_CHOICE)
            return int(SendMessageW(f.input, CB_GETCURSEL, 0, 0));
        int n = GetWindowTextLengthW(f.input);
        return n < capacity && GetWindowTextW(f.input, text, capacity) == n ? 0 : -1;
    }

    void fail(int id, const wchar_t *message) {
        if (!hwnd)
            return;
        if (id >= 0 && id < int(items.size())) {
            const auto &f = items[id];
            select(f.page, f.input);
            if (f.kind == NV_NUMBER)
                SendMessageW(f.input, EM_SETSEL, 0, -1);
        }
        error = true;
        SetDlgItemTextW(hwnd, status, message);
    }

    void draw_tab(const DRAWITEMSTRUCT &d) const {
        HDC dc = d.hDC;
        int saved = SaveDC(dc);
        RECT r = d.rcItem;
        bool selected = int(d.CtlID) == tab + active;
        FillRect(dc, &r, GetSysColorBrush(COLOR_WINDOW));
        auto ink = GetSysColor(selected ? COLOR_HOTLIGHT : COLOR_WINDOWTEXT);
        SetBkMode(dc, TRANSPARENT);
        SelectObject(dc, HFONT(SendMessageW(hwnd, WM_GETFONT, 0, 0)));
        wchar_t name[64]{};
        GetWindowTextW(d.hwndItem, name, 64);
        help_sheet::label(dc, name, r, ink, DT_CENTER);
        int height = r.bottom - r.top;
        r.top = r.bottom - (selected ? std::max(2, height / 14) : 1);
        FillRect(dc, &r, GetSysColorBrush(selected ? COLOR_HOTLIGHT : COLOR_3DLIGHT));
        if ((d.itemState & (ODS_FOCUS | ODS_NOFOCUSRECT)) == ODS_FOCUS)
            DrawFocusRect(dc, &d.rcItem);
        RestoreDC(dc, saved);
    }

    static INT_PTR CALLBACK proc(HWND dlg, UINT msg, WPARAM wp, LPARAM lp) {
        if (msg == WM_INITDIALOG) {
            auto p = reinterpret_cast<settings_sheet *>(lp);
            SetWindowLongPtrW(dlg, DWLP_USER, reinterpret_cast<LONG_PTR>(p));
            p->hwnd = dlg;
            SetWindowTextW(dlg, L"NV - Settings");
            return FALSE;
        }
        auto p = reinterpret_cast<settings_sheet *>(GetWindowLongPtrW(dlg, DWLP_USER));
        if (!p)
            return FALSE;
        switch (msg) {
        case WM_NCDESTROY:
            p->hwnd = nullptr;
            p->pending = false;
            p->items.clear();
            p->hints.clear();
            break;
        case WM_CLOSE: p->dismiss(); return TRUE;
        case WM_CTLCOLORDLG: return reinterpret_cast<INT_PTR>(GetSysColorBrush(COLOR_WINDOW));
        case WM_CTLCOLORBTN:
        case WM_CTLCOLORSTATIC: {
            HDC dc = HDC(wp);
            COLORREF ink = GetSysColor(COLOR_WINDOWTEXT);
            if (GetDlgCtrlID(HWND(lp)) == status && GetSysColor(COLOR_WINDOW) == RGB(255, 255, 255))
                ink = p->error ? RGB(177, 35, 40) : RGB(71, 92, 116);
            SetTextColor(dc, ink);
            SetBkColor(dc, GetSysColor(COLOR_WINDOW));
            return reinterpret_cast<INT_PTR>(GetSysColorBrush(COLOR_WINDOW));
        }
        case WM_DRAWITEM: p->draw_tab(*reinterpret_cast<DRAWITEMSTRUCT *>(lp)); return TRUE;
        case WM_COMMAND: {
            int id = LOWORD(wp);
            if (id == IDCANCEL)
                p->dismiss();
            else if (id == IDOK) {
                p->pending = true;
                PostMessageW(GetParent(dlg), notify, NV_READY, 0);
            } else if (id >= tab && id < tab + int(p->hints.size()) && HIWORD(wp) == BN_CLICKED)
                p->select(id - tab);
            else
                return FALSE;
            return TRUE;
        }
        }
        return FALSE;
    }

    bool translate(MSG &m) {
        if (!hwnd || (m.hwnd != hwnd && !IsChild(hwnd, m.hwnd)))
            return false;
        if (m.message == WM_KEYDOWN) {
            bool ctrl = GetKeyState(VK_CONTROL) < 0;
            int id = GetDlgCtrlID(m.hwnd);
            if (ctrl && m.wParam == 'S') {
                SendMessageW(hwnd, WM_COMMAND, IDOK, 0);
                return true;
            }
            if (ctrl && m.wParam == 'A' && id >= field && id < field + int(items.size()) &&
                items[id - field].kind == NV_NUMBER) {
                SendMessageW(m.hwnd, EM_SETSEL, 0, -1);
                return true;
            }
            if (ctrl && m.wParam == VK_TAB && !hints.empty()) {
                int n = int(hints.size());
                select((active + (GetKeyState(VK_SHIFT) < 0 ? -1 : 1) + n) % n);
                return true;
            }
            if (m.wParam == VK_RETURN && id >= tab && id < tab + int(hints.size())) {
                select(id - tab);
                return true;
            }
        }
        return IsDialogMessageW(hwnd, &m);
    }
};
