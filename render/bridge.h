#ifndef PEEK_FIG_BRIDGE_H
#define PEEK_FIG_BRIDGE_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct PeekRenderer PeekRenderer;

typedef struct {
    uint32_t offset;
    uint32_t size;
} PeekSpan;

typedef struct {
    uint32_t color;
    float thickness, offset;
    uint8_t pattern, has_color, has_thickness, has_offset, continuous;
} PeekDecoration;

typedef struct {
    PeekSpan family;
    PeekSpan font_features;
    PeekSpan named_postscript;
    PeekSpan font_axes;
    uint32_t end;
    uint32_t argb;
    float font_size;
    float line_height;
    float letter_spacing;
    uint16_t font_weight;
    uint8_t font_italic;
    uint8_t detached_optical;
    uint8_t decoration;
    PeekDecoration decoration_paint;
} PeekTextRun;

typedef struct {
    uint32_t op;
    float noise_color[4];
    float noise_density;
    double noise_step;
    float transform[6];
    float width;
    float height;
    float radius;
    float corner_radii[4];
    float corner_smoothing;
    uint8_t independent_corners;
    float arc_start;
    float arc_end;
    float arc_inner;
    uint8_t has_arc;
    float stroke_width;
    uint32_t stroke_align;
    uint32_t stroke_cap;
    uint32_t stroke_join;
    float stroke_miter_limit;
    uint8_t has_stroke_miter_limit;
    PeekSpan stroke_dashes;
    float stroke_radii[4];
    float stroke_sides[4];
    uint8_t has_stroke_sides;
    uint8_t fitted_line;
    uint32_t argb;
    uint32_t mask_layer;
    uint32_t paint_blend;
    PeekSpan payload;
    PeekSpan paint_image;
    PeekSpan text_runs;
    PeekSpan line_offsets;
    PeekSpan family;
    PeekSpan font_features;
    PeekSpan named_postscript;
    PeekSpan font_axes;
    float font_size;
    float line_height;
    float letter_spacing;
    float paragraph_spacing;
    float paragraph_indent;
    uint16_t font_weight;
    uint8_t font_italic;
    uint8_t detached_optical;
    uint8_t text_align;
    uint8_t text_valign;
    uint8_t text_rtl;
    uint8_t decoration;
    PeekDecoration decoration_paint;
    float decoration_bounds[4];
    uint8_t has_decoration_bounds;
    uint8_t truncate;
    int32_t max_lines;
    uint32_t gradient;
    float gradient_matrix[6];
    PeekSpan gradient_stops;
    PeekSpan pattern_draws;
    float pattern_width;
    float pattern_height;
    uint8_t has_pattern;
    uint32_t image_fit;
    uint32_t image_crop;
    uint32_t image_oval;
    uint32_t image_grayscale;
    uint32_t image_color_managed;
    float image_rotation;
    float image_scale;
    float image_matrix[6];
    uint32_t even_odd;
    uint32_t clip_outside;
    uint32_t hard_coverage;
    uint32_t effect_mode;
    float effect_color[4];
    float effect_sigma, effect_x, effect_y, effect_spread;
    float effect_outset, effect_inset;
    uint8_t effect_oval, effect_ring, effect_knockout, effect_isolated;
} PeekDraw;

typedef struct {
    float position;
    uint32_t argb;
} PeekColorStop;

typedef struct {
    uint8_t* data;
    size_t size;
} PeekPNG;

typedef struct {
    float min_width, min_height, max_width, max_height;
} PeekFlexLimits;

typedef struct {
    uint32_t shape;
    float matrix[6];
    float width;
    float height;
    float radius;
    PeekSpan data;
    uint8_t even_odd;
    float stroke_width;
    uint8_t stroke_align, include_fill;
} PeekPathOperand;

typedef struct {
    uint32_t direction;
    uint32_t justify;
    uint32_t align;
    uint8_t hug_width;
    uint8_t hug_height;
    uint8_t wrap;
    uint8_t distribute_lines;
    uint8_t rtl;
    float width;
    float height;
    float gap;
    float cross_gap;
    float padding[4];
    PeekFlexLimits limits;
} PeekFlexFrame;

typedef struct {
    float width;
    float height;
    float grow;
    uint8_t align_self;
    uint8_t stretch;
    uint8_t auto_width;
    uint8_t auto_height;
    float aspect_ratio;
    PeekFlexLimits limits;
} PeekFlexItem;

typedef struct {
    float x;
    float y;
    float width;
    float height;
} PeekLayout;

PeekRenderer* peek_renderer_create(const PeekSpan*, size_t, const char*, size_t);
void peek_renderer_close(PeekRenderer*);
int peek_render_raster(PeekRenderer*, uint32_t, int, int, int, int, uint32_t, const PeekDraw*, size_t,
                    const uint8_t*, size_t, const PeekColorStop*, size_t, PeekPNG*);
int peek_emoji_image(PeekRenderer*, const char*, size_t, PeekPNG*);
int peek_has_font_family(PeekRenderer*, const char*);
int peek_underline_metrics(PeekRenderer*, const char*, int, uint8_t, float*, float*);
typedef struct {
    uint32_t start, end;
    float left, width, baseline, descent, box_height, box_ascent;
    float glyph_x, glyph_y;
    int has_glyph;
} PeekTextLine;
typedef struct {
    float width, height, digit_advance;
    PeekTextLine* lines;
    size_t line_count;
    int truncated;
} PeekTextMetrics;
int peek_measure_text(PeekRenderer*, const PeekDraw*, const uint8_t*, size_t, float, PeekTextMetrics*, int);
int peek_calculate_flex(const PeekFlexFrame*, const PeekFlexItem*, size_t, PeekLayout*, PeekLayout*);
int peek_path_op(uint32_t, const PeekPathOperand*, size_t, const uint8_t*, size_t, PeekPNG*, uint8_t*, float*);

#ifdef __cplusplus
}
#endif

#endif
