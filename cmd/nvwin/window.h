#pragma once
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif
typedef struct nv_window nv_window;
typedef void (*nv_repaint)(uintptr_t session);
enum { NV_QUIT, NV_REDRAW, NV_READY, NV_KEY, NV_DRAG, NV_WHEEL, NV_DROP, NV_JUMP, NV_CLICK, NV_HWHEEL, NV_SAVE };
enum { NV_NUMBER, NV_CHECK, NV_CHOICE };
enum { NV_LEFT = 1, NV_RIGHT, NV_MIDDLE, NV_BACK, NV_FORWARD, NV_DOUBLE_OFFSET = 5 };
enum { NV_PAGE, NV_HELP, NV_ERROR, NV_WARNING };
// Bit values shared with viewer.Flip.
enum { NV_FLIP_HORIZONTAL = 1, NV_FLIP_VERTICAL = 2 };
typedef struct {
    int kind, x, y, delta, flags;
} nv_event;
typedef struct {
    int width, height;
} nv_extent;
nv_window *nv_open(int hidden);
void nv_close(nv_window *w);
void nv_set_dpi_repaint(nv_window *w, nv_repaint repaint, uintptr_t session);
void nv_resize(nv_window *w, int width, int height);
int nv_show(nv_window *w, int fullscreen);
nv_extent nv_normal_size(nv_window *w);
void nv_title(nv_window *w, const uint16_t *text);
void nv_info(nv_window *w, const uint16_t *text, float size);
void nv_error(const uint16_t *text);
void nv_mouse(nv_window *w, int enabled, int pan, int threshold, int delay, uint32_t doubles);
void nv_cancel_input(nv_window *w);
void nv_wake(nv_window *w);
void nv_activate(nv_window *w);
int nv_fullscreen(nv_window *w);
int nv_show_panel(nv_window *w, int kind, const uint16_t *text, int current, int total);
int nv_show_help(nv_window *w, const uint16_t *title, const uint16_t *rows);
void nv_dismiss_panel(nv_window *w);
int nv_settings_begin(nv_window *w);
int nv_settings_section(nv_window *w, const uint16_t *title, const uint16_t *hint);
int nv_settings_field(nv_window *w, int kind, const uint16_t *label, const uint16_t *text, int index);
int nv_settings_show(nv_window *w);
void nv_settings_close(nv_window *w);
int nv_settings_read(nv_window *w, int id, uint16_t *text, int capacity);
void nv_settings_error(nv_window *w, int id, const uint16_t *message);
nv_event nv_next(nv_window *w);
uint32_t nv_drop_query(nv_window *w, uint32_t index, uint16_t *text, uint32_t capacity);
void nv_drop_finish(nv_window *w);
nv_extent nv_size(nv_window *w);
void nv_clear(nv_window *w);
void nv_clear_slot(nv_window *w, int slot);
void nv_swap_pages(nv_window *w);
void nv_fast_scale(nv_window *w, int enabled);
uint32_t nv_upload(nv_window *w, int slot, const uint8_t *pixels, int width, int height, int stride);
uint32_t nv_upload_region(nv_window *w, int slot, const uint8_t *pixels, int width, int height, int stride,
                          int left, int top, int right, int bottom);
uint32_t nv_draw(nv_window *w, float x, float y, float scale, int rotation, int width, int height,
                 int leftWidth, int leftHeight, int rightWidth, int rightHeight, int flips);
#ifdef __cplusplus
}
#endif
