#pragma once

#include <stddef.h>
#if defined(__SSE2__)
#include "png_sse2.h"
#endif

// For lo = min(a,b), hi = max(a,b), the three distances from a+b-c
// are |lo-c|, |hi-c| and |lo+hi-2c|. The closest sample switches at
// c = (2*lo+hi)/3 and c = (lo+2*hi)/3. Both ties favor an endpoint
// over the upper-left sample, as required by the PNG Paeth predictor.
static inline int nv_png_paeth(int a, int b, int c) {
    const int lo = a < b ? a : b;
    const int hi = a > b ? a : b;
    const int t = 3*c - (a + b);
    return t <= lo ? hi : t >= hi ? lo : c;
}

// Keep the previous pixel's components in registers. Specializing the
// channel count lets the compiler unroll the independent components.
static inline __attribute__((always_inline)) void nv_png_predict(
        unsigned char *restrict row, const unsigned char *restrict prev,
        size_t bytes, unsigned channels, unsigned filter) {
#if defined(__SSE2__)
    if (channels == 3 && filter == 1) {
        nv_png_sub_rgb(row, bytes);
        return;
    }
    if (channels > 1 && prev && filter == 3) {
        nv_png_predict_color(row, prev, bytes, channels, 3);
        return;
    }
    if (channels > 1 && filter == 4) {
        nv_png_predict_color(row, prev, bytes, channels, 4);
        return;
    }
#endif
    unsigned char left[4] = {0};
    switch (filter) {
    case 1: // Sub
        for (size_t x = 0; x < bytes; x += channels)
            for (unsigned k = 0; k < channels; ++k) {
                left[k] += row[x + k];
                row[x + k] = left[k];
            }
        break;
    case 3: // Average
        for (size_t x = 0; x < bytes; x += channels)
            for (unsigned k = 0; k < channels; ++k) {
                left[k] = row[x + k] + (left[k] + (prev ? prev[x + k] : 0)) / 2;
                row[x + k] = left[k];
            }
        break;
    case 4: { // Paeth
        // Two independent passes avoid expensive paired-byte shuffles
        // for gray + alpha on ARM64.
        if (channels == 2) {
            for (unsigned k = 0; k < channels; ++k) {
                int a = 0, c = 0;
                for (size_t i = k; i < bytes; i += channels) {
                    int b = prev[i];
                    row[i] += nv_png_paeth(a, b, c);
                    a = row[i];
                    c = b;
                }
            }
            break;
        }
        unsigned char corner[4] = {0};
        for (size_t x = 0; x < bytes; x += channels)
            for (unsigned k = 0; k < channels; ++k) {
                int above = prev[x + k];
                left[k] = row[x + k] + nv_png_paeth(left[k], above, corner[k]);
                corner[k] = above;
                row[x + k] = left[k];
            }
        break;
    }
    }
}

static int nv_png_unfilter(unsigned char *restrict row, const unsigned char *restrict prev,
                           size_t bytes, unsigned channels, unsigned filter) {
    if (filter == 0)
        return 0;
    if (filter > 4)
        return 1;
    if (filter == 2) { // Up
        if (!prev)
            return 0;
        size_t i = 0;
#if defined(__SSE2__)
        for (; bytes - i >= 16; i += 16) {
            __m128i v = _mm_loadu_si128((const __m128i *)(row + i));
            __m128i u = _mm_loadu_si128((const __m128i *)(prev + i));
            _mm_storeu_si128((__m128i *)(row + i), _mm_add_epi8(v, u));
        }
#endif
        for (; i < bytes; ++i)
            row[i] += prev[i];
        return 0;
    }
    if (filter == 4 && !prev)
        filter = 1; // On the first row Paeth is identical to Sub.
    switch (channels) {
    case 1: nv_png_predict(row, prev, bytes, 1, filter); break;
    case 2: nv_png_predict(row, prev, bytes, 2, filter); break;
    case 3: nv_png_predict(row, prev, bytes, 3, filter); break;
    case 4: nv_png_predict(row, prev, bytes, 4, filter); break;
    }
    return 0;
}
