#pragma once

#include <arm_neon.h>

// Round x/255 exactly for x = color * alpha. The high byte of
// x + 128 + ((x + 128) >> 8) equals (x + 127) / 255 for 0..65025.
static inline uint8x16_t nv_png_premultiply(uint8x16_t v, uint8x16_t a) {
    uint16x8_t lo = vmull_u8(vget_low_u8(v), vget_low_u8(a));
    uint16x8_t hi = vmull_high_u8(v, a);
    return vcombine_u8(vraddhn_u16(lo, vrshrq_n_u16(lo, 8)),
                       vraddhn_u16(hi, vrshrq_n_u16(hi, 8)));
}

static inline size_t nv_png_expand_simd(const unsigned char *src, unsigned char *out,
                                        size_t width, int channels) {
    size_t x = 0;
    for (; x + 16 <= width; x += 16) {
        const unsigned char *p = src + x * channels;
        uint8x16x4_t rgba;
        if (channels == 4) {
            rgba = vld4q_u8(p);
            for (int c = 0; c < 3; ++c)
                rgba.val[c] = nv_png_premultiply(rgba.val[c], rgba.val[3]);
        } else if (channels == 3) {
            uint8x16x3_t rgb = vld3q_u8(p);
            for (int c = 0; c < 3; ++c)
                rgba.val[c] = rgb.val[c];
            rgba.val[3] = vdupq_n_u8(255);
        } else {
            uint8x16_t gray;
            if (channels == 2) {
                uint8x16x2_t ga = vld2q_u8(p);
                gray = nv_png_premultiply(ga.val[0], ga.val[1]);
                rgba.val[3] = ga.val[1];
            } else {
                gray = vld1q_u8(p);
                rgba.val[3] = vdupq_n_u8(255);
            }
            rgba.val[0] = rgba.val[1] = rgba.val[2] = gray;
        }
        vst4q_u8(out + 4 * x, rgba);
    }
    return x;
}

// Each lane sums two columns over d rows. Load only complete groups
// of sixteen input pixels. The caller handles the right and bottom edges.
static inline uint16x8x4_t nv_png_sum16(const unsigned char *src, size_t stride,
                                       int channels, size_t d) {
    uint16x8x4_t sum;
    for (int c = 0; c < 4; ++c)
        sum.val[c] = vdupq_n_u16(0);
    for (size_t y = 0; y < d; ++y) {
        const unsigned char *p = src + y * stride;
        if (channels == 3) {
            uint8x16x3_t rgb = vld3q_u8(p);
            for (int c = 0; c < 3; ++c)
                sum.val[c] = vpadalq_u8(sum.val[c], rgb.val[c]);
        } else {
            uint8x16x4_t rgba = vld4q_u8(p);
            uint8x16_t alpha = rgba.val[3];
            for (int c = 0; c < 3; ++c)
                sum.val[c] = vpadalq_u8(sum.val[c], nv_png_premultiply(rgba.val[c], alpha));
            sum.val[3] = vpadalq_u8(sum.val[3], alpha);
        }
    }
    if (channels == 3)
        sum.val[3] = vdupq_n_u16(510 * d);
    return sum;
}

static void nv_png_color_blocks(const unsigned char *src, size_t stride, size_t width,
                                int channels, size_t d, unsigned char *out) {
    for (size_t x = 0; x < width; x += 8 * d, out += 32) {
        const unsigned char *p = src + x * channels;
        uint16x8x4_t left = nv_png_sum16(p, stride, channels, d);
        uint8x8x4_t rgba;
        if (d == 2) {
            for (int c = 0; c < 4; ++c)
                rgba.val[c] = vrshrn_n_u16(left.val[c], 2);
        } else {
            uint16x8x4_t right = nv_png_sum16(p + 16 * channels, stride, channels, d);
            for (int c = 0; c < 4; ++c)
                rgba.val[c] = vrshrn_n_u16(vpaddq_u16(left.val[c], right.val[c]), 4);
        }
        vst4_u8(out, rgba);
    }
}
