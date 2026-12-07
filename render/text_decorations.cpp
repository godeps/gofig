//go:build gofig_native && cgo

#include "text_decorations.h"
#include "include/core/SkData.h"
#include "include/core/SkShader.h"
#include "include/core/SkTypeface.h"
#include "third_party/externals/harfbuzz/src/hb-ot.h"
#include "include/core/SkPathBuilder.h"
#include <optional>
#include <limits>
#include <algorithm>
#include <cmath>
#include <numbers>
#include <memory>
#include <unordered_map>
#include <vector>

bool peekCustomDecoration(const PeekDecoration& d) {
    return d.pattern || d.has_color || d.has_thickness || d.has_offset || d.continuous;
}

// FIG stores decoration segments after ink intersections. Live and archived
// text paint those same segments with the same pattern, in local glyph space.
bool peekPaintDecoration(SkCanvas* canvas, const SkRect& r, unsigned pattern, SkPaint paint) {
    if (r.isEmpty())
        return true;
    paint.setAntiAlias(true);
    if (pattern == 0) {
        canvas->drawRect(r, paint);
        return true;
    }
    const double h = r.height(), start = r.left(), end = r.right(), center = r.centerY();
    const auto clip = canvas->getLocalClipBounds().makeOutset(h, h);
    if (!SkRect::Intersects(r.makeOutset(h, h), clip))
        return true;
    if (pattern == 1) {
        const double stride = 2 * h;
        const double first = start + h / 2;
        const double a = first + std::max(0.0, std::ceil((clip.left() - first) / stride)) * stride;
        const double b = std::min(end - h / 2, static_cast<double>(clip.right()));
        if (a > b)
            return true;
        const double count = std::floor((b - a) / stride) + 1;
        if (!std::isfinite(count) || count > 1'000'000)
            return false;
        std::vector<SkPoint> dots(static_cast<size_t>(count));
        for (size_t i = 0; i < dots.size(); ++i)
            dots[i].set(a + i * stride, center);
        paint.setStyle(SkPaint::kStroke_Style);
        paint.setStrokeCap(SkPaint::kRound_Cap);
        paint.setStrokeWidth(h);
        canvas->drawPoints(SkCanvas::kPoints_PointMode, dots, paint);
        return true;
    }
    const double period = h * 3.5, step = std::max(.25, period / 32.);
    const double left = start + std::max(0.0, std::floor((clip.left() - start) / step)) * step;
    const double right = std::min(end, start + std::ceil((clip.right() - start) / step) * step);
    if (!(left < right))
        return true;
    if ((right - left) / step > 1'000'000)
        return false;
    auto wave = [&](double x) {
        return center + h * .5 * std::cos((x - start) / period * 2 * std::numbers::pi);
    };
    SkPathBuilder p;
    p.moveTo(left, wave(left));
    const size_t n = static_cast<size_t>(std::ceil((right - left) / step));
    for (size_t i = 1; i < n; ++i) {
        const auto x = left + i * step;
        p.lineTo(x, wave(x));
    }
    p.lineTo(right, wave(right));
    paint.setStyle(SkPaint::kStroke_Style);
    paint.setStrokeWidth(2 * h / 3);
    canvas->drawPath(p.detach(), paint);
    return true;
}

namespace {
// Count contour contacts on both edges of the band. A flat descender may
// end exactly on its upper edge; intersecting filled areas loses that contact.
std::optional<std::pair<float, float>> outlineBand(const SkPath& glyph, const SkRect& band) {
    const auto bounds = glyph.getBounds();
    if (bounds.bottom() < band.top() || bounds.top() > band.bottom())
        return {};
    float lo = std::numeric_limits<float>::infinity(), hi = -lo;
    auto add = [&](float x) {
        lo = std::min(lo, x);
        hi = std::max(hi, x);
    };
    auto line = [&](SkPoint a, SkPoint b) {
        if (a.y() >= band.top() && a.y() <= band.bottom())
            add(a.x());
        if (b.y() >= band.top() && b.y() <= band.bottom())
            add(b.x());
        for (float edge : {band.top(), band.bottom()}) {
            if ((a.y() < edge && b.y() > edge) || (a.y() > edge && b.y() < edge))
                add(a.x() + (edge - a.y()) / (b.y() - a.y()) * (b.x() - a.x()));
        }
    };
    SkPath::Iter iter(glyph, true);
    SkPoint pts[4];
    for (auto v = iter.next(pts); v != SkPath::kDone_Verb; v = iter.next(pts)) {
        if (v == SkPath::kLine_Verb) {
            line(pts[0], pts[1]);
            continue;
        }
        if (v != SkPath::kQuad_Verb && v != SkPath::kCubic_Verb)
            continue;
        auto prev = pts[0];
        for (int k = 1; k <= 24; ++k) {
            float t = k / 24.f, u = 1 - t;
            SkPoint next = v == SkPath::kQuad_Verb
                               ? pts[0] * (u * u) + pts[1] * (2 * u * t) + pts[2] * (t * t)
                               : pts[0] * (u * u * u) + pts[1] * (3 * u * u * t) + pts[2] * (3 * u * t * t) +
                                     pts[3] * (t * t * t);
            line(prev, next);
            prev = next;
        }
    }
    lo = std::max(lo, band.left());
    hi = std::min(hi, band.right());
    if (lo > hi)
        return {};
    return std::pair{lo, hi};
}

struct FaceDecorations {
    float underlineTop = .19887f, underlineHeight = .06818f;
    float strikeTop = -.32742f, strikeHeight = .06818f;
};

hb_blob_t* readFontTable(hb_face_t*, hb_tag_t tag, void* context) {
    auto* typeface = static_cast<const SkTypeface*>(context);
    auto table = typeface->copyTableData(tag);
    if (!table)
        return hb_blob_get_empty();
    auto* owner = table.release();
    return hb_blob_create(static_cast<const char*>(owner->data()), owner->size(), HB_MEMORY_MODE_READONLY,
                          owner, [](void* data) { static_cast<SkData*>(data)->unref(); });
}

// The editor reads the decoration metrics of the selected font file's default
// instance. Shaping can use a separate optical size or weight.
FaceDecorations faceDecorations(const SkTypeface& typeface) {
    using Face = std::unique_ptr<hb_face_t, decltype(&hb_face_destroy)>;
    using Font = std::unique_ptr<hb_font_t, decltype(&hb_font_destroy)>;
    Face face(hb_face_create_for_tables(readFontTable, const_cast<SkTypeface*>(&typeface), nullptr),
              hb_face_destroy);
    Font font(hb_font_create(face.get()), hb_font_destroy);
    hb_ot_font_set_funcs(font.get());
    const int em = hb_face_get_upem(face.get());
    if (em <= 0)
        return {};
    hb_font_set_scale(font.get(), em, em);
    hb_position_t top, h, strike, sh;
    if (!hb_ot_metrics_get_position(font.get(), HB_OT_METRICS_TAG_UNDERLINE_OFFSET, &top) ||
        !hb_ot_metrics_get_position(font.get(), HB_OT_METRICS_TAG_UNDERLINE_SIZE, &h) || h <= 0 ||
        !hb_ot_metrics_get_position(font.get(), HB_OT_METRICS_TAG_STRIKEOUT_OFFSET, &strike) ||
        !hb_ot_metrics_get_position(font.get(), HB_OT_METRICS_TAG_STRIKEOUT_SIZE, &sh) || sh <= 0)
        return {};
    const float unit = 1.f / em;
    return {(h * .5f - top) * unit, h * unit, -strike * unit, sh * unit};
}
} // namespace

bool peekDrawLiveDecorations(SkCanvas* canvas, skia::textlayout::Paragraph& paragraph, float y,
                             const std::vector<PeekTextRun>& runs, const SkPaint* foreground) {
    if (std::none_of(runs.begin(), runs.end(),
                     [&](const auto& r) { return r.decoration && (foreground || peekCustomDecoration(r.decoration_paint)); }))
        return true;
    struct Segment {
        int line;
        size_t run;
        float left, right, baseline, top, height;
        std::vector<std::pair<float, float>> gaps;
    };
    std::vector<Segment> segments;
    std::unordered_map<SkTypefaceID, FaceDecorations> metrics;
    bool ok = true;
    paragraph.visit([&](int line, const skia::textlayout::Paragraph::VisitorInfo* info) {
        if (!info || !ok)
            return;
        for (int i = 0; i < info->count; ++i) {
            auto it = std::upper_bound(runs.begin(), runs.end(), info->utf8Starts[i],
                                       [](uint32_t offset, const PeekTextRun& r) { return offset < r.end; });
            if (it == runs.end() || !it->decoration || (!foreground && !peekCustomDecoration(it->decoration_paint)))
                continue;
            const auto& d = it->decoration_paint;
            const bool underline = it->decoration == 1;
            const float size = info->font.getSize();
            auto* face = info->font.getTypeface();
            if (!face) {
                ok = false;
                return;
            }
            auto [slot, inserted] = metrics.try_emplace(face->uniqueID());
            if (inserted)
                slot->second = faceDecorations(*face);
            const auto& m = slot->second;
            float h = (underline ? m.underlineHeight : m.strikeHeight) * size;
            float off = (underline ? m.underlineTop : m.strikeTop) * size;
            if (underline && d.has_offset)
                off = d.offset;
            if (underline && d.has_thickness)
                h = d.thickness;
            if (h <= 0)
                continue;
            const float x = info->origin.x() + info->positions[i].x();
            const float baseline = info->origin.y() + info->positions[i].y();
            skia::textlayout::Paragraph::GlyphClusterInfo cluster;
            if (!paragraph.getGlyphClusterAt(info->utf8Starts[i], &cluster))
                continue;
            const float left = cluster.fBounds.left(), right = cluster.fBounds.right();
            const auto n = static_cast<size_t>(it - runs.begin());
            if (segments.empty() || segments.back().line != line || segments.back().run != n ||
                segments.back().baseline != baseline || segments.back().top != off ||
                segments.back().height != h) {
                segments.push_back({line, n, left, right, baseline, off, h, {}});
            }
            auto& seg = segments.back();
            seg.left = std::min(seg.left, left);
            seg.right = std::max(seg.right, right);
            if (!underline || d.continuous)
                continue;
            // Use the original design outlines for intersections. Screen-size hinting
            // can move a descender across the underline without changing its advance.
            SkFont outlineFont = info->font;
            const float em = face->getUnitsPerEm();
            if (em <= 0) {
                ok = false;
                return;
            }
            outlineFont.setSize(em);
            outlineFont.setHinting(SkFontHinting::kNone);
            outlineFont.setLinearMetrics(true);
            const float toPixels = size / em;
            auto glyph = outlineFont.getPath(info->glyphs[i]);
            SkRect band = SkRect::MakeLTRB((left - x) / toPixels, off / toPixels, (right - x) / toPixels,
                                           (off + h) / toPixels);
            if (!glyph)
                continue;
            if (auto span = outlineBand(*glyph, band)) {
                const float pad = d.pattern ? h * .6f : h;
                seg.gaps.emplace_back(x + span->first * toPixels - pad, x + span->second * toPixels + pad);
            }
        }
    });
    if (!ok)
        return false;
    for (auto& s : segments) {
        const auto& run = runs[s.run];
        const auto& d = run.decoration_paint;
        const auto pattern = run.decoration == 1 ? d.pattern : 0;
        SkPaint paint = foreground ? *foreground : SkPaint{};
        if (d.has_color || !foreground) {
            paint.setShader(nullptr);
            paint.setColor(d.has_color ? d.color : run.argb);
        }
        auto part = [&](float a, float b) {
            if (b <= a || (!s.gaps.empty() && !pattern && b - a < s.height))
                return true;
            return peekPaintDecoration(
                canvas, SkRect::MakeXYWH(a, y + std::floor(s.baseline + .5f) + s.top, b - a, s.height),
                pattern, paint);
        };
        std::sort(s.gaps.begin(), s.gaps.end());
        float start = s.left;
        for (auto [lo, hi] : s.gaps) {
            if (!part(start, std::min(lo, s.right)))
                return false;
            start = std::max(start, hi);
        }
        if (!part(start, s.right))
            return false;
    }
    return true;
}
