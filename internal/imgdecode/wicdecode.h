#ifndef NV_WICDECODE_H
#define NV_WICDECODE_H

#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

// Keep the process MTA available across a batch without pinning an idle thread.
void *nv_wic_begin_batch(void);
void nv_wic_end_batch(void *cookie);

typedef struct nv_wic_source nv_wic_source;
typedef struct {
    nv_wic_source *source;
    int width, height, jpeg, status;
} nv_wic_info;

// Open, copy once and close on the same OS thread. The stream borrows data
// through close. The destination is borrowed only during nv_wic_copy.
nv_wic_info nv_wic_open(const unsigned char *data, size_t len);
int nv_wic_copy(nv_wic_source *source, int width, int height, int fast_jpeg, unsigned char *dst, size_t size);
void nv_wic_close(nv_wic_source *source);

#ifdef __cplusplus
}
#endif

#endif
