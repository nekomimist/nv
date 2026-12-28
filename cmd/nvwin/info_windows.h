#pragma once

#include <dwrite.h>

// The text changes on navigation or zoom. Keep it and the DirectWrite
// layout across drags. Only the brush belongs to the Direct2D target.
struct info_overlay {
    std::wstring text;
    IDWriteFactory *factory{};
    IDWriteTextLayout *layout{};
    ID2D1SolidColorBrush *brush{};
    float font_size{}, width{}, height{};
    D2D1_SIZE_U client{};
    int dpi{};

    ~info_overlay() {
        release(brush);
        release(layout);
        release(factory);
    }

    void set(const wchar_t *value, float size) {
        release(layout);
        font_size = size;
        if (!value) {
            text.clear();
            release(brush);
            return;
        }
        try {
            text = value;
        } catch (...) {
            text.clear();
        }
    }

    bool prepare(float max_width, float max_height, float em) {
        if (!factory && FAILED(DWriteCreateFactory(DWRITE_FACTORY_TYPE_SHARED, __uuidof(IDWriteFactory),
                                                   reinterpret_cast<IUnknown **>(&factory))))
            return false;
        IDWriteTextFormat *format{};
        if (FAILED(factory->CreateTextFormat(L"Segoe UI", nullptr, DWRITE_FONT_WEIGHT_NORMAL,
                                             DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_STRETCH_NORMAL,
                                             em, L"", &format)))
            return false;
        format->SetWordWrapping(DWRITE_WORD_WRAPPING_NO_WRAP);
        IDWriteInlineObject *ellipsis{};
        if (SUCCEEDED(factory->CreateEllipsisTrimmingSign(format, &ellipsis))) {
            DWRITE_TRIMMING trim{DWRITE_TRIMMING_GRANULARITY_CHARACTER, 0, 0};
            format->SetTrimming(&trim, ellipsis);
            release(ellipsis);
        }
        HRESULT hr = factory->CreateTextLayout(text.c_str(), UINT32(text.size()), format,
                                               max_width, max_height, &layout);
        release(format);
        if (FAILED(hr))
            return false;
        auto first = text.find(L'\n');
        DWRITE_TEXT_RANGE heading{0, UINT32(first == std::wstring::npos ? text.size() : first)};
        layout->SetFontWeight(DWRITE_FONT_WEIGHT_SEMI_BOLD, heading);
        layout->SetFontSize(em * 1.16f, heading);
        DWRITE_TEXT_METRICS metrics{};
        if (FAILED(layout->GetMetrics(&metrics))) {
            release(layout);
            return false;
        }
        width = std::min(max_width, std::ceil(metrics.width));
        height = std::min(max_height, std::ceil(metrics.height));
        return true;
    }

    void draw(ID2D1RenderTarget *t, int current_dpi) {
        D2D1_SIZE_U size = t->GetPixelSize();
        const float scale = current_dpi / 96.f;
        float pad = std::ceil(10 * scale);
        if (text.empty() || size.width <= 4 * pad || size.height <= 4 * pad)
            return;
        if (!layout || client.width != size.width || client.height != size.height || dpi != current_dpi) {
            release(layout);
            client = size;
            dpi = current_dpi;
            if (!prepare(std::min(size.width - 4 * pad, 510 * scale), size.height - 4 * pad, font_size * scale))
                return;
        }
        if (!brush && FAILED(t->CreateSolidColorBrush(D2D1::ColorF(0), &brush)))
            return;
        float x = size.width - 2 * pad - width, y = size.height - 2 * pad - height;
        t->SetTransform(D2D1::Matrix3x2F::Identity());
        brush->SetColor(D2D1::ColorF(0x111923, .89f));
        auto box = D2D1::RectF(x - pad, y - pad, size.width - pad, size.height - pad);
        t->FillRoundedRectangle(D2D1::RoundedRect(box, .8f * pad, .8f * pad), brush);
        brush->SetColor(D2D1::ColorF(0xf5f8fc));
        t->DrawTextLayout({x, y}, layout, brush, D2D1_DRAW_TEXT_OPTIONS_CLIP);
    }
};
