#pragma once

#include <emmintrin.h>

// Two RGBA pixels in 16-bit lanes. Replicate each alpha, then multiply
// the alpha lanes by 255 so the same rounding preserves their values.
static inline __m128i nv_png_premultiply2(__m128i v) {
    __m128i a = _mm_shufflelo_epi16(v, _MM_SHUFFLE(3, 3, 3, 3));
    a = _mm_shufflehi_epi16(a, _MM_SHUFFLE(3, 3, 3, 3));
    v = _mm_or_si128(v, _mm_set_epi32(0x00ff0000, 0, 0x00ff0000, 0));
    __m128i t = _mm_add_epi16(_mm_mullo_epi16(v, a), _mm_set1_epi16(128));
    return _mm_srli_epi16(_mm_add_epi16(t, _mm_srli_epi16(t, 8)), 8);
}

static inline void nv_png_load4(const unsigned char *src, __m128i *lo, __m128i *hi) {
    __m128i bytes = _mm_loadu_si128((const __m128i *)src);
    *lo = nv_png_premultiply2(_mm_unpacklo_epi8(bytes, _mm_setzero_si128()));
    *hi = nv_png_premultiply2(_mm_unpackhi_epi8(bytes, _mm_setzero_si128()));
}

static inline size_t nv_png_expand_simd(const unsigned char *src, unsigned char *out,
                                        size_t width, int channels) {
    size_t x = 0;
    if (channels != 4)
        return 0;
    for (; x + 4 <= width; x += 4) {
        __m128i lo, hi;
        nv_png_load4(src + 4 * x, &lo, &hi);
        _mm_storeu_si128((__m128i *)(out + 4 * x), _mm_packus_epi16(lo, hi));
    }
    return x;
}

// Sum adjacent pixels, producing two RGBA sums in one register.
static inline __m128i nv_png_pairwise(__m128i lo, __m128i hi) {
    return _mm_add_epi16(_mm_unpacklo_epi64(lo, hi), _mm_unpackhi_epi64(lo, hi));
}

static inline __m128i nv_png_pairs(const unsigned char *src) {
    __m128i lo, hi;
    nv_png_load4(src, &lo, &hi);
    return nv_png_pairwise(lo, hi);
}

static inline __m128i nv_png_averages(const unsigned char *src, size_t stride, size_t d) {
    __m128i sum = _mm_setzero_si128();
    for (size_t y = 0; y < d; ++y) {
        const unsigned char *row = src + y * stride;
        __m128i pairs = nv_png_pairs(row);
        if (d == 4)
            pairs = nv_png_pairwise(pairs, nv_png_pairs(row + 16));
        sum = _mm_add_epi16(sum, pairs);
    }
    if (d == 2)
        return _mm_srli_epi16(_mm_add_epi16(sum, _mm_set1_epi16(2)), 2);
    return _mm_srli_epi16(_mm_add_epi16(sum, _mm_set1_epi16(8)), 4);
}

static void nv_png_rgba_blocks(const unsigned char *src, size_t stride, size_t width,
                               size_t d, unsigned char *out) {
    for (size_t x = 0; x < width; x += 4 * d, out += 16) {
        const unsigned char *p = src + 4 * x;
        __m128i lo = nv_png_averages(p, stride, d);
        __m128i hi = nv_png_averages(p + 8 * d, stride, d);
        _mm_storeu_si128((__m128i *)out, _mm_packus_epi16(lo, hi));
    }
}
