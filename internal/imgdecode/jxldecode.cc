//go:build cgo && native_decode && (windows || (linux && libjxl))

#include "jxldecode.h"

#ifdef _WIN32
#define JXL_STATIC_DEFINE
#define JXL_THREADS_STATIC_DEFINE
#endif
#include <jxl/decode.h>
#include <jxl/resizable_parallel_runner.h>

#include <algorithm>
#include <atomic>
#include <memory>

namespace {

// libjxl delivers partial rows in any order. Without progressive flushing
// it visits each source pixel exactly once. Several workers can therefore
// contribute to one output pixel, even within the same input scanline.
struct reduction {
    size_t width = 0, height = 0, divisor = 0, stride = 0;
    std::unique_ptr<std::atomic<uint64_t>[]> sums;
    std::atomic<bool> invalid{false};

    static uint64_t sample(const uint8_t *p) {
        const uint64_t a = p[3];
        auto premultiply = [a](uint64_t c) { return (c * a + 127) / 255; };
        return premultiply(p[0]) | (premultiply(p[1]) << 16) |
               (premultiply(p[2]) << 32) | (a << 48);
    }

    static void add(void *ctx, size_t x, size_t y, size_t count, const void *pixels) {
        auto &r = *static_cast<reduction *>(ctx);
        if (!count)
            return;
        if (y >= r.height || x >= r.width || count > r.width - x || !pixels) {
            r.invalid.store(true, std::memory_order_relaxed);
            return;
        }
        auto p = static_cast<const uint8_t *>(pixels);
        auto out = r.sums.get() + y / r.divisor * r.stride + x / r.divisor;
        size_t take = r.divisor - x % r.divisor;
        while (count) {
            take = std::min(take, count);
            uint64_t sum = 0;
            for (size_t i = 0; i < take; ++i, p += 4)
                sum += sample(p);
            // Four independent 16-bit lanes. Even a full 16x16 block
            // sums to at most 65280 per lane, so there is no carry.
            out->fetch_add(sum, std::memory_order_relaxed);
            ++out;
            count -= take;
            take = r.divisor;
        }
    }

    bool read(JxlDecoder *decoder, size_t d, uint8_t *dst, size_t size) {
        if (d < 2 || d > 16)
            return false;
        divisor = d;
        stride = (width + d - 1) / d;
        const size_t rows = (height + d - 1) / d;
        if (size != stride * rows * 4)
            return false;
        sums.reset(new std::atomic<uint64_t>[rows * stride]);
        for (size_t i = 0; i < rows * stride; ++i)
            std::atomic_init(&sums[i], uint64_t{0});
        const JxlPixelFormat rgba{4, JXL_TYPE_UINT8, JXL_NATIVE_ENDIAN, 0};
        if (JxlDecoderSetImageOutCallback(decoder, &rgba, add, this) ||
            JxlDecoderProcessInput(decoder) != JXL_DEC_FULL_IMAGE ||
            invalid.load(std::memory_order_relaxed))
            return false;

        // All callbacks have completed. Edge blocks can be partial in
        // either direction. Normalize only by their actual sample counts.
        for (size_t y = 0; y < rows; ++y) {
            const auto h = std::min(d, height - y * d);
            for (size_t x = 0; x < stride; ++x) {
                const auto n = h * std::min(d, width - x * d);
                auto s = sums[y * stride + x].load(std::memory_order_relaxed);
                for (int c = 0; c < 4; ++c, s >>= 16)
                    *dst++ = static_cast<uint8_t>(((s & 65535) + n / 2) / n);
            }
        }
        return true;
    }
};

}  // namespace

struct nv_jxl_source {
    JxlDecoder *decoder = nullptr;
    void *runner = nullptr;
    JxlPixelFormat format{};
    reduction reduced;

    ~nv_jxl_source() {
        if (decoder)
            JxlDecoderDestroy(decoder);
        if (runner)
            JxlResizableParallelRunnerDestroy(runner);
    }
};

nv_jxl_info nv_jxl_open(const uint8_t *data, size_t size) try {
    auto source = std::make_unique<nv_jxl_source>();
    auto dec = source->decoder = JxlDecoderCreate(nullptr);
    source->runner = JxlResizableParallelRunnerCreate(nullptr);
    if (!dec || !source->runner ||
        JxlDecoderSetParallelRunner(dec, JxlResizableParallelRunner, source->runner) ||
        JxlDecoderSubscribeEvents(dec, JXL_DEC_BASIC_INFO | JXL_DEC_FULL_IMAGE) ||
        JxlDecoderSetUnpremultiplyAlpha(dec, JXL_TRUE) ||
        JxlDecoderSetInput(dec, data, size))
        return {};
    JxlDecoderCloseInput(dec);

    JxlBasicInfo info{};
    if (JxlDecoderProcessInput(dec) != JXL_DEC_BASIC_INFO || JxlDecoderGetBasicInfo(dec, &info))
        return {};

    // Use the default orientation and frame coalescing. A grayscale
    // image with alpha needs four channels for Go's NRGBA representation.
    const bool alpha = info.alpha_bits != 0;
    const bool gray = info.num_color_channels == 1 && !alpha;
    const bool deep = info.bits_per_sample > 8 || info.alpha_bits > 8 ||
                      info.exponent_bits_per_sample || info.alpha_exponent_bits;
    source->reduced.width = info.xsize;
    source->reduced.height = info.ysize;
    source->format = {gray ? 1u : 4u, deep ? JXL_TYPE_UINT16 : JXL_TYPE_UINT8, JXL_BIG_ENDIAN, 0};
    return {source.release(), info.xsize, info.ysize, gray, alpha, deep};
} catch (...) {
    return {};
}

int nv_jxl_copy(nv_jxl_source *source, size_t threads, size_t divisor, uint8_t *dst, size_t size) try {
    auto dec = source->decoder;
    if (threads > 1)
        JxlResizableParallelRunnerSetThreads(source->runner, threads);
    // Stop at the first composited display frame, even for animations.
    if (JxlDecoderProcessInput(dec) != JXL_DEC_NEED_IMAGE_OUT_BUFFER)
        return 0;
    if (divisor > 1)
        return source->reduced.read(dec, divisor, dst, size);
    size_t required = 0;
    return !JxlDecoderImageOutBufferSize(dec, &source->format, &required) && required == size &&
           !JxlDecoderSetImageOutBuffer(dec, &source->format, dst, size) &&
           JxlDecoderProcessInput(dec) == JXL_DEC_FULL_IMAGE;
} catch (...) {
    return 0;
}

void nv_jxl_close(nv_jxl_source *source) {
    delete source;
}
