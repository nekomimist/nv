#ifndef NV_JXLDECODE_H
#define NV_JXLDECODE_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct nv_jxl_source nv_jxl_source;
typedef struct {
    nv_jxl_source *source;
    uint32_t width, height;
    int gray, alpha, deep;
} nv_jxl_info;

// The decoder borrows input and output storage until close.
nv_jxl_info nv_jxl_open(const uint8_t *data, size_t size, int display_rgba);
int nv_jxl_copy(nv_jxl_source *source, size_t threads, size_t divisor, uint8_t *dst, size_t size);
void nv_jxl_close(nv_jxl_source *source);

#ifdef __cplusplus
}
#endif
#endif
