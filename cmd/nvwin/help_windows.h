#pragma once

#include <memory>
#include <string>
#include <string_view>
#include <vector>

// The list boxes keep real text for accessibility and provide native
// scrolling. Only the presentation of their items belongs to this sheet.
struct help_sheet {
    using text = std::wstring_view;
    static constexpr int first = 101, second = 102, heading = 103, copy = 104;
    static constexpr UINT_PTR copied_timer = 1;
    HWND lists[2]{}, title{}, close{}, copy_all{};
    HFONT body{}, strong{}, large{};
    HICON icon{};
    std::vector<std::wstring> rows;
    size_t split{};
    int unit{}, indent[2]{}, visible{};
    bool wide{}, stacked{}, compact{}, contrast{};

    ~help_sheet() {
        if (icon)
            DestroyIcon(icon);
        DeleteObject(strong);
        DeleteObject(large);
    }

    int px(int value) const { return MulDiv(value, unit, 20); }

    void restore_caption() const { SetWindowTextW(copy_all, compact ? L"Copy" : L"Copy shortcuts"); }

    static int width(HDC dc, text s) {
        SIZE size{};
        GetTextExtentPoint32W(dc, s.data(), int(s.size()), &size);
        return size.cx;
    }

    static void label(HDC dc, text s, RECT r, COLORREF color, UINT align = DT_LEFT) {
        SetTextColor(dc, color);
        DrawTextW(dc, s.data(), int(s.size()), &r,
                  DT_NOPREFIX | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS | align);
    }

    static void box(HDC dc, RECT r, COLORREF fill, COLORREF edge, int diameter) {
        SelectObject(dc, GetStockObject(DC_PEN));
        SelectObject(dc, GetStockObject(DC_BRUSH));
        SetDCPenColor(dc, edge);
        SetDCBrushColor(dc, fill);
        RoundRect(dc, r.left, r.top, r.right, r.bottom, diameter, diameter);
    }

    // Measure and paint with the same font and spacing. A comma separates
    // alternatives. Keys that are pressed together share a plus sign.
    int keys(HDC dc, text input, const RECT *row = nullptr) const {
        int x = 0;
        bool modifiers = input.find(L" + ") != text::npos;
        while (!input.empty()) {
            auto alt = input.find(L", ");
            auto chord = input.find(L" + ");
            auto group = input.find(L" / ");
            auto end = std::min({alt, chord, group});
            auto key = input.substr(0, end);
            int w = std::max(px(24), width(dc, key) + px(14));
            if (row) {
                int y = (row->top + row->bottom - px(23)) / 2;
                RECT r{x, y, x + w, y + px(23)};
                auto ink = contrast ? GetSysColor(COLOR_WINDOWTEXT) : RGB(35, 54, 77);
                box(dc, r, contrast ? GetSysColor(COLOR_WINDOW) : RGB(244, 247, 251),
                    contrast ? ink : RGB(204, 214, 225), px(8));
                label(dc, key, r, ink, DT_CENTER);
            }
            x += w;
            if (end == text::npos)
                break;
            if (modifiers) {
                const int space = end == alt ? px(30) : px(20);
                if (row)
                    label(dc, end == chord ? L"+" : end == group ? L"/" : L"or",
                          {x, row->top, x + space, row->bottom},
                          contrast ? GetSysColor(COLOR_WINDOWTEXT) : RGB(87, 101, 118), DT_CENTER);
                x += space;
            } else {
                x += px(5);
            }
            input.remove_prefix(end + (end == alt ? 2 : 3));
        }
        return x;
    }

    bool create(HWND dlg, const wchar_t *source) try {
        size_t groups = 0;
        text remaining(source);
        while (!remaining.empty()) {
            auto end = remaining.find(L"\r\n");
            if (end == text::npos)
                return false;
            auto line = remaining.substr(0, end);
            rows.emplace_back(line);
            groups += line.find(L'\t') == text::npos;
            remaining.remove_prefix(end + 2);
        }
        if (rows.empty())
            return false;
        size_t seen = 0;
        for (const auto &line : rows) {
            if (line.find(L'\t') == text::npos && ++seen > (groups + 1) / 2)
                break;
            ++split;
        }

        auto child = [&](int id, const wchar_t *type, DWORD style, const wchar_t *name) {
            return CreateWindowExW(0, type, name, WS_CHILD | WS_VISIBLE | style, 0, 0, 0, 0, dlg,
                                   reinterpret_cast<HMENU>(INT_PTR(id)), GetModuleHandleW(nullptr), nullptr);
        };
        constexpr auto list =
            WS_VSCROLL | LBS_NOSEL | LBS_OWNERDRAWFIXED | LBS_HASSTRINGS | LBS_NOINTEGRALHEIGHT;
        // Only the 256-pixel entry has an alpha channel.
        icon = static_cast<HICON>(
            LoadImageW(GetModuleHandleW(nullptr), MAKEINTRESOURCEW(1), IMAGE_ICON, 256, 256, 0));
        title = child(heading, L"STATIC", SS_OWNERDRAW, L"");
        lists[0] = child(first, L"LISTBOX", list, L"");
        lists[1] = child(second, L"LISTBOX", list, L"");
        copy_all = child(copy, L"BUTTON", WS_TABSTOP | BS_OWNERDRAW, L"");
        close = child(IDOK, L"BUTTON", WS_TABSTOP | BS_OWNERDRAW, L"Close");
        if (!title || !lists[0] || !lists[1] || !copy_all || !close)
            return false;
        return layout(dlg);
    } catch (...) {
        return false;
    }

    bool layout(HWND dlg) {
        HIGHCONTRASTW hc{sizeof(HIGHCONTRASTW)};
        contrast = SystemParametersInfoW(SPI_GETHIGHCONTRAST, sizeof(hc), &hc, 0) &&
                   (hc.dwFlags & HCF_HIGHCONTRASTON);
        body = reinterpret_cast<HFONT>(SendMessageW(dlg, WM_GETFONT, 0, 0));
        LOGFONTW font{};
        if (!GetObjectW(body, sizeof(font), &font))
            return false;
        // Base dimensions on the dialog's actual 10 point font. One
        // unit is the nominal size of a 15 point heading.
        unit = MulDiv(std::abs(int(font.lfHeight)), 3, 2);
        DeleteObject(strong);
        DeleteObject(large);
        font.lfWeight = FW_SEMIBOLD;
        strong = CreateFontIndirectW(&font);
        font.lfHeight = -unit;
        large = CreateFontIndirectW(&font);
        if (!strong || !large)
            return false;

        RECT outer{}, inner{};
        MONITORINFO monitor{sizeof(MONITORINFO)};
        if (!GetWindowRect(dlg, &outer) || !GetClientRect(dlg, &inner) ||
            !GetMonitorInfoW(MonitorFromWindow(dlg, MONITOR_DEFAULTTONEAREST), &monitor))
            return false;
        RECT work = monitor.rcWork;
        int frame_x = outer.right - outer.left - inner.right;
        int frame_y = outer.bottom - outer.top - inner.bottom;
        int max_w = work.right - work.left - frame_x - px(24);
        int max_h = work.bottom - work.top - frame_y - px(24);

        HDC dc = GetDC(dlg);
        if (!dc)
            return false;
        int key[2]{}, action[2]{};
        auto saved = SelectObject(dc, strong);
        for (size_t i = 0; i < rows.size(); ++i) {
            text line(rows[i]);
            auto tab = line.find(L'\t');
            if (tab == text::npos)
                continue;
            int col = i >= split;
            key[col] = std::max(key[col], keys(dc, line.substr(0, tab)));
            action[col] = std::max(action[col], width(dc, line.substr(tab + 1)));
        }
        SelectObject(dc, saved);
        ReleaseDC(dlg, dc);

        compact = max_w < px(314);
        const int margin = compact ? px(10) : px(24), gap = px(40), header = px(58), footer = px(64);
        const int pad = px(18);
        const int left = key[0] + pad + action[0] + px(4);
        const int right = key[1] + pad + action[1] + px(4);
        const int pair = 2 * margin + left + gap + right;
        const int available = max_h - header - footer;
        const int longest = int(std::max(split, rows.size() - split));
        const int top = int(SendMessageW(lists[0], LB_GETTOPINDEX, 0, 0));
        // Keep the two panes aligned and fully visible. If there is too
        // little room, use one list with one native vertical scrollbar.
        wide = split < rows.size() && max_w >= pair && available >= longest * px(27);
        const int single = std::max(key[0], key[1]) + pad + std::max(action[0], action[1]);
        const int w = wide ? pair : std::min(max_w, std::max(px(488), 2 * margin + single + px(24)));
        stacked = !wide && w < 2 * margin + single + px(20);
        const int lines = wide ? longest : int(rows.size());
        const int row = stacked ? px(54) : std::clamp(available / lines, px(27), px(33));
        visible = std::clamp(available / row, 1, lines);
        int list_h = visible * row;
        int h = header + list_h + footer;
        indent[0] = (wide ? key[0] : std::max(key[0], key[1])) + pad;
        indent[1] = key[1] + pad;

        int x = std::clamp(int(outer.left + outer.right - w - frame_x) / 2, int(work.left),
                           std::max(int(work.left), int(work.right) - w - frame_x));
        int y = std::clamp(int(outer.top + outer.bottom - h - frame_y) / 2, int(work.top),
                           std::max(int(work.top), int(work.bottom) - h - frame_y));
        SetWindowPos(dlg, nullptr, x, y, w + frame_x, h + frame_y, SWP_NOACTIVATE | SWP_NOZORDER);
        SetWindowTextW(title, compact ? L"Controls" : L"Keyboard & mouse");
        MoveWindow(title, margin, 0, w - 2 * margin, header, FALSE);
        MoveWindow(lists[0], margin, header, wide ? left : w - 2 * margin, list_h, FALSE);
        ShowWindow(lists[1], wide ? SW_SHOWNA : SW_HIDE);
        if (wide)
            MoveWindow(lists[1], margin + left + gap, header, right, list_h, FALSE);
        restore_caption();
        int button = std::min(px(90), (w - 2 * margin - px(12)) / 2);
        MoveWindow(copy_all, margin, h - px(49), compact ? button : px(142), px(33), FALSE);
        MoveWindow(close, w - margin - button, h - px(49), button, px(33), FALSE);
        for (auto list : lists) {
            SendMessageW(list, LB_RESETCONTENT, 0, 0);
            SendMessageW(list, LB_SETITEMHEIGHT, 0, row);
        }
        for (size_t i = 0; i < rows.size(); ++i) {
            HWND list = lists[wide && i >= split];
            if (SendMessageW(list, LB_ADDSTRING, 0, reinterpret_cast<LPARAM>(rows[i].c_str())) < 0)
                return false;
        }
        if (!wide && top > 0)
            SendMessageW(lists[0], LB_SETTOPINDEX, std::min(top, lines - visible), 0);
        RedrawWindow(dlg, nullptr, nullptr, RDW_INVALIDATE | RDW_ERASE | RDW_ALLCHILDREN);
        return true;
    }

    void draw_row(const DRAWITEMSTRUCT &item) const {
        const int col = item.CtlID == second;
        const size_t i = item.itemID + (col ? split : 0);
        if (item.itemID == UINT(-1) || i >= rows.size())
            return;
        const text line(rows[i]);
        const auto tab = line.find(L'\t');
        auto dc = item.hDC;
        auto r = item.rcItem;
        if (tab == text::npos) {
            const auto color = contrast ? GetSysColor(COLOR_WINDOWTEXT) : RGB(0, 99, 163);
            label(dc, line, r, color);
            int mid = (r.top + r.bottom) / 2 + 1;
            RECT rule{r.left + width(dc, line) + px(12), mid, r.right, mid + 1};
            SetDCBrushColor(dc, contrast ? color : RGB(219, 226, 234));
            FillRect(dc, &rule, static_cast<HBRUSH>(GetStockObject(DC_BRUSH)));
            return;
        }
        RECT input = r;
        if (stacked)
            input.bottom = input.top + px(28);
        text shortcut = line.substr(0, tab);
        if (stacked && keys(dc, shortcut) > input.right)
            label(dc, shortcut, input, GetSysColor(COLOR_WINDOWTEXT));
        else
            keys(dc, shortcut, &input);
        if (stacked) {
            r.top = input.bottom;
            r.bottom -= px(6);
        } else {
            r.left += indent[col];
        }
        SelectObject(dc, body);
        label(dc, line.substr(tab + 1), r, contrast ? GetSysColor(COLOR_WINDOWTEXT) : RGB(27, 37, 49));
    }

    void draw(const DRAWITEMSTRUCT &item) const {
        HDC dc = item.hDC;
        const int saved = SaveDC(dc);
        SetBkMode(dc, TRANSPARENT);
        SelectObject(dc, strong);
        auto r = item.rcItem;
        FillRect(dc, &r, GetSysColorBrush(COLOR_WINDOW));
        wchar_t caption[48]{};
        if (item.CtlType != ODT_LISTBOX)
            GetWindowTextW(item.hwndItem, caption, 48);
        if (item.CtlType == ODT_LISTBOX) {
            draw_row(item);
        } else if (item.CtlID == heading) {
            const int side = px(32);
            if (icon &&
                DrawIconEx(dc, r.left, (r.bottom - side) / 2, icon, side, side, 0, nullptr, DI_NORMAL))
                r.left += side + px(12);
            SelectObject(dc, large);
            label(dc, caption, r, contrast ? GetSysColor(COLOR_WINDOWTEXT) : RGB(19, 35, 53));
        } else {
            const bool primary = item.CtlID == IDOK;
            const bool pressed = item.itemState & ODS_SELECTED;
            auto accent = pressed ? RGB(0, 78, 132) : RGB(0, 104, 173);
            auto fill = primary ? accent : pressed ? RGB(232, 239, 246) : GetSysColor(COLOR_WINDOW);
            auto stroke = primary ? accent : RGB(195, 207, 220);
            auto ink = primary ? RGB(255, 255, 255) : RGB(35, 54, 77);
            if (contrast) {
                fill = GetSysColor(primary ? COLOR_HIGHLIGHT : COLOR_WINDOW);
                ink = stroke = GetSysColor(primary ? COLOR_HIGHLIGHTTEXT : COLOR_WINDOWTEXT);
            }
            box(dc, r, fill, stroke, px(10));
            label(dc, caption, r, ink, DT_CENTER);
            if ((item.itemState & (ODS_FOCUS | ODS_NOFOCUSRECT)) == ODS_FOCUS) {
                InflateRect(&r, -px(4), -px(4));
                DrawFocusRect(dc, &r);
            }
        }
        RestoreDC(dc, saved);
    }

    bool copy_text(HWND dlg) const {
        size_t n = 1;
        for (auto &line : rows)
            n += line.size() + 2;
        HGLOBAL mem = GlobalAlloc(GMEM_MOVEABLE, n * sizeof(wchar_t));
        if (!mem)
            return false;
        auto out = static_cast<wchar_t *>(GlobalLock(mem));
        if (out) {
            for (auto &line : rows) {
                out = std::copy(line.begin(), line.end(), out);
                *out++ = L'\r';
                *out++ = L'\n';
            }
            *out = 0;
            GlobalUnlock(mem);
            if (OpenClipboard(dlg)) {
                bool ok = EmptyClipboard() && SetClipboardData(CF_UNICODETEXT, mem);
                CloseClipboard();
                if (ok)
                    return true; // The clipboard owns the allocation.
            }
        }
        GlobalFree(mem);
        return false;
    }

    bool scroll(WPARAM key) {
        int top = int(SendMessageW(lists[0], LB_GETTOPINDEX, 0, 0));
        switch (key) {
        case VK_UP: --top; break;
        case VK_DOWN: ++top; break;
        case VK_PRIOR: top -= visible; break;
        case VK_NEXT: top += visible; break;
        case VK_HOME: top = 0; break;
        case VK_END: top = int(rows.size()); break;
        default: return false;
        }
        if (!wide)
            SendMessageW(lists[0], LB_SETTOPINDEX, std::clamp(top, 0, int(rows.size()) - visible), 0);
        return true;
    }
};
