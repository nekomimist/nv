#pragma once
#include "help_windows.h"

struct alignas(4) dialog_template {
    DLGTEMPLATE dlg{};
    WORD menu{}, window_class{}, title{}, points{10};
    wchar_t font[9]{L"Segoe UI"};

    dialog_template(short width, short height) {
        dlg.style = WS_POPUP | WS_CAPTION | WS_SYSMENU | DS_MODALFRAME | DS_CENTER | DS_SETFONT;
        dlg.cx = width;
        dlg.cy = height;
    }
};

// Owned modeless dialogs share the main message loop. The template only
// specifies the font and client size. Controls use the resulting dialog
// units, including on a per-monitor DPI aware thread.
struct panel {
    HWND hwnd{};
    int kind{}, count{}, requested{};
    std::unique_ptr<help_sheet> help;
    static constexpr int label = 100, field = 101;
    static constexpr UINT relayout = WM_APP + 2;

    struct init {
        panel *self;
        const wchar_t *text;
        int current;
        const wchar_t *title;
    };

    static HWND control(HWND dlg, int id, const wchar_t *type, DWORD style, const wchar_t *text,
                        int x, int y, int width, int height, DWORD ex = 0) {
        RECT r{x, y, x + width, y + height};
        MapDialogRect(dlg, &r);
        HWND child = CreateWindowExW(ex, type, text, WS_CHILD | WS_VISIBLE | style, r.left, r.top,
                                     r.right - r.left, r.bottom - r.top, dlg, reinterpret_cast<HMENU>(INT_PTR(id)),
                                     GetModuleHandleW(nullptr), nullptr);
        if (child)
            SendMessageW(child, WM_SETFONT, SendMessageW(dlg, WM_GETFONT, 0, 0), FALSE);
        return child;
    }

    bool create_controls(HWND dlg, const init &args) {
        if (kind == NV_HELP) {
            SetWindowTextW(dlg, args.title);
            help.reset(new (std::nothrow) help_sheet{});
            return help && help->create(dlg, args.text);
        } else if (kind == NV_PAGE) {
            SetWindowTextW(dlg, L"NV - Go to page");
            if (!control(dlg, label, L"STATIC", 0, args.text, 10, 9, 184, 12) ||
                !control(dlg, field, L"EDIT", WS_TABSTOP | ES_AUTOHSCROLL | ES_NUMBER, L"", 10, 23, 184, 16, WS_EX_CLIENTEDGE) ||
                !control(dlg, IDOK, L"BUTTON", WS_TABSTOP | BS_DEFPUSHBUTTON, L"&Go", 84, 50, 52, 16) ||
                !control(dlg, IDCANCEL, L"BUTTON", WS_TABSTOP, L"Cancel", 142, 50, 52, 16))
                return false;
            SetDlgItemInt(dlg, field, args.current, FALSE);
            SendDlgItemMessageW(dlg, field, EM_SETSEL, 0, -1);
        } else {
            SetWindowTextW(dlg, kind == NV_WARNING ? L"NV - Configuration" : L"NV - Error");
            if (!control(dlg, field, L"EDIT", WS_TABSTOP | ES_READONLY | ES_MULTILINE | WS_VSCROLL,
                         args.text, 10, 9, 284, 80, WS_EX_CLIENTEDGE) ||
                !control(dlg, IDOK, L"BUTTON", WS_TABSTOP | BS_DEFPUSHBUTTON, L"Close", 242, 98, 52, 16))
                return false;
        }
        SendMessageW(dlg, DM_SETDEFID, IDOK, 0);
        return true;
    }

    int number() const {
        // ES_NUMBER restricts typing. Also validate pasted text in full.
        HWND edit = GetDlgItem(hwnd, field);
        wchar_t text[12]{};
        int n = GetWindowTextLengthW(edit);
        if (n < 1 || n > 10 || GetWindowTextW(edit, text, 12) != n)
            return 0;
        int64_t page = 0;
        for (int i = 0; i < n; ++i) {
            if (text[i] < L'0' || text[i] > L'9')
                return 0;
            page = page * 10 + (text[i] - L'0');
        }
        return page <= count ? int(page) : 0;
    }

    static INT_PTR CALLBACK proc(HWND dlg, UINT msg, WPARAM wp, LPARAM lp) {
        if (msg == WM_INITDIALOG) {
            const auto &args = *reinterpret_cast<const init *>(lp);
            auto p = args.self;
            // Copy control text during creation. No Go pointer survives it.
            if (!p->create_controls(dlg, args))
                return FALSE;
            SetWindowLongPtrW(dlg, DWLP_USER, reinterpret_cast<LONG_PTR>(p));
            p->hwnd = dlg;
            return FALSE;
        }
        auto p = reinterpret_cast<panel *>(GetWindowLongPtrW(dlg, DWLP_USER));
        if (!p)
            return FALSE;
        if (msg == WM_NCDESTROY) {
            p->hwnd = nullptr;
            p->help.reset();
        } else if (msg == WM_CLOSE || (msg == WM_COMMAND && LOWORD(wp) == IDCANCEL)) {
            DestroyWindow(dlg);
            return TRUE;
        } else if (msg == WM_COMMAND && LOWORD(wp) == IDOK) {
            if (p->kind == NV_PAGE) {
                int page = p->number();
                if (!page) {
                    SetFocus(GetDlgItem(dlg, field));
                    SendDlgItemMessageW(dlg, field, EM_SETSEL, 0, -1);
                    return TRUE;
                }
                p->requested = page;
                PostMessageW(GetParent(dlg), notify, NV_READY, 0);
            }
            DestroyWindow(dlg);
            return TRUE;
        } else if (p->help) {
            switch (msg) {
            case WM_CTLCOLORDLG:
                return reinterpret_cast<INT_PTR>(GetSysColorBrush(COLOR_WINDOW));
            case WM_DRAWITEM:
                p->help->draw(*reinterpret_cast<DRAWITEMSTRUCT *>(lp));
                return TRUE;
            case WM_COMMAND:
                if (LOWORD(wp) == help_sheet::copy) {
                    bool ok = p->help->copy_text(dlg);
                    if (SetTimer(dlg, help_sheet::copied_timer, 1500, nullptr))
                        SetWindowTextW(p->help->copy_all, ok ? L"Copied" : L"Copy failed");
                    else if (!ok)
                        MessageBeep(MB_ICONWARNING);
                    return TRUE;
                }
                break;
            case WM_TIMER:
                if (wp == help_sheet::copied_timer) {
                    KillTimer(dlg, wp);
                    p->help->restore_caption();
                    return TRUE;
                }
                break;
            case WM_DPICHANGED:
            case WM_DISPLAYCHANGE:
            case WM_SETTINGCHANGE:
                // Let the dialog manager install the new font first.
                PostMessageW(dlg, relayout, 0, 0);
                break;
            case relayout:
                p->help->layout(dlg);
                return TRUE;
            }
        }
        return FALSE;
    }

    bool translate(MSG &m) {
        if (!hwnd)
            return false;
        if (help && (m.hwnd == hwnd || IsChild(hwnd, m.hwnd))) {
            if (m.message == WM_MOUSEWHEEL) {
                if (!help->wide)
                    SendMessageW(help->lists[0], m.message, m.wParam, m.lParam);
                return true;
            }
            if (m.message == WM_KEYDOWN) {
                if (help->scroll(m.wParam))
                    return true;
                // Owner-drawn buttons do not advertise a default push
                // button. Honor Enter on Copy before IsDialogMessage.
                if ((m.wParam == VK_RETURN && m.hwnd == help->copy_all) ||
                    (m.wParam == 'C' && GetKeyState(VK_CONTROL) < 0)) {
                    if (!(m.lParam & (1L << 30)))
                        SendMessageW(hwnd, WM_COMMAND, help_sheet::copy, 0);
                    return true;
                }
                if (m.wParam == VK_F1 || (m.wParam == VK_OEM_2 && GetKeyState(VK_SHIFT) < 0)) {
                    if (!(m.lParam & (1L << 30)))
                        dismiss();
                    return true;
                }
            }
        }
        return IsDialogMessageW(hwnd, &m);
    }

    void dismiss() {
        requested = 0;
        if (hwnd)
            DestroyWindow(hwnd);
    }

    bool show(HWND owner, int mode, const wchar_t *text, int current, int total, const wchar_t *title = nullptr) {
        dismiss();
        kind = mode;
        count = total;
        dialog_template form(mode == NV_PAGE ? 204 : 304, mode == NV_PAGE ? 76 : mode == NV_HELP ? 224 : 124);
        init args{this, text, current, title};
        HWND dlg = CreateDialogIndirectParamW(GetModuleHandleW(nullptr), &form.dlg, owner, proc,
                                              reinterpret_cast<LPARAM>(&args));
        if (!hwnd) {
            if (dlg)
                DestroyWindow(dlg);
            help.reset();
            return false;
        }
        if (IsWindowVisible(owner)) {
            ShowWindow(hwnd, SW_SHOW);
            SendMessageW(hwnd, WM_NEXTDLGCTL, WPARAM(GetDlgItem(hwnd, mode == NV_PAGE ? field : IDOK)), TRUE);
        }
        return true;
    }
};
