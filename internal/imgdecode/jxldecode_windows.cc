//go:build windows && cgo && native_decode

#include "jxldecode.h"

#define JXL_STATIC_DEFINE
#define JXL_THREADS_STATIC_DEFINE
#include <jxl/decode.h>
#include <jxl/resizable_parallel_runner.h>

#include <memory>

struct nv_jxl_source {
    JxlDecoder *decoder = nullptr;
    void *runner = nullptr;
    JxlPixelFormat format{};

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
    source->format = {gray ? 1u : 4u, deep ? JXL_TYPE_UINT16 : JXL_TYPE_UINT8, JXL_BIG_ENDIAN, 0};
    return {source.release(), info.xsize, info.ysize, gray, alpha, deep};
} catch (...) {
    return {};
}

int nv_jxl_copy(nv_jxl_source *source, size_t threads, uint8_t *dst, size_t size) try {
    auto dec = source->decoder;
    size_t required = 0;
    if (JxlDecoderImageOutBufferSize(dec, &source->format, &required) || required != size)
        return 0;
    if (threads > 1)
        JxlResizableParallelRunnerSetThreads(source->runner, threads);
    // Stop at the first composited display frame, even for animations.
    return JxlDecoderProcessInput(dec) == JXL_DEC_NEED_IMAGE_OUT_BUFFER &&
           !JxlDecoderSetImageOutBuffer(dec, &source->format, dst, size) &&
           JxlDecoderProcessInput(dec) == JXL_DEC_FULL_IMAGE;
} catch (...) {
    return 0;
}

void nv_jxl_close(nv_jxl_source *source) {
    delete source;
}
