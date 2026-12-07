//go:build gofig_native && cgo

// 描边算法改编自 OpenPencil 的 strokes.ts 和 strokes/ 下的绘制代码（本仓导入提交 d60c31b6）。
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors
// MIT 许可见 design/LICENSE。

#include "stroke.h"

#include "include/core/SkContourMeasure.h"
#include "include/core/SkPathBuilder.h"
#include "include/core/SkPathUtils.h"
#include "include/core/SkRRect.h"
#include "include/effects/SkDashPathEffect.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <numbers>
#include <numeric>
#include <utility>

namespace {

using Sides = std::array<float, 4>;
using Span = std::pair<double, double>;

struct FittedDashes {
    const std::vector<float>& pattern;
    double period;
    size_t remaining = 200000;

    // 每段容纳整轮间隔，首尾各留半个线段。按轮计算位置，零间隔不会阻止推进。
    template <typename Visitor>
    bool visit(double length, Visitor render) {
        if (length <= 0) return true;
        const double count = std::max(1.0, std::round(length / period));
        if (count + 1 > remaining / pattern.size()) return false;
        remaining -= (static_cast<size_t>(count) + 1) * pattern.size();
        const double fittedPeriod = length / count;
        const double scale = fittedPeriod / period;
        const double phase = pattern.front() * scale / 2;
        for (int cycle = 0; cycle <= count; ++cycle) {
            const double base = cycle * fittedPeriod - phase;
            double offset = 0;
            for (size_t i = 0; i < pattern.size(); i += 2) {
                const double start = std::max(0.0, base + offset * scale);
                offset += pattern[i];
                const double end = std::min(length, base + offset * scale);
                if (end > start) render(start, end);
                offset += pattern[i + 1];
            }
        }
        return true;
    }
};

struct Ring {
    SkRRect outer, inner;

    void draw(SkCanvas* canvas, const SkPaint& paint) const {
        if (inner.isEmpty()) canvas->drawRRect(outer, paint);
        else canvas->drawDRRect(outer, inner, paint);
    }
};

struct RectangleStroke {
    float width, height, share;
    Sides weights, radii;

    Sides offsets(float fraction) const {
        Sides result;
        for (int i = 0; i < 4; ++i) result[i] = weights[i] * fraction;
        return result;
    }

    Ring ring() const {
        const auto [top, right, bottom, left] = offsets(share);
        const auto [inTop, inRight, inBottom, inLeft] = offsets(1 - share);
        auto grow = [&](int corner, int a, int b) {
            const float radius = radii[corner];
            if (radius <= 0) return 0.0f;
            const float aOut = weights[a] * share, bOut = weights[b] * share;
            if (aOut == 0 || bOut == 0) return radius + std::max(aOut, bOut);
            return radius + std::min(aOut, bOut);
        };
        const float tl = grow(0, 0, 3), tr = grow(1, 0, 1);
        const float br = grow(2, 2, 1), bl = grow(3, 2, 3);
        const SkVector outer[]{{tl, tl}, {tr, tr}, {br, br}, {bl, bl}};
        Ring result;
        result.outer.setRectRadii(SkRect::MakeLTRB(-left, -top, width + right, height + bottom), outer);
        if (inLeft + inRight < width && inTop + inBottom < height) {
            auto shrink = [&](int corner, float x, float y) {
                return SkVector::Make(std::max(0.0f, radii[corner] - x), std::max(0.0f, radii[corner] - y));
            };
            const SkVector inner[]{shrink(0, inLeft, inTop), shrink(1, inRight, inTop),
                                  shrink(2, inRight, inBottom), shrink(3, inLeft, inBottom)};
            result.inner.setRectRadii(SkRect::MakeLTRB(inLeft, inTop, width - inRight, height - inBottom), inner);
        }
        return result;
    }

    Sides fittedRadii() const {
        const auto [tl, tr, br, bl] = radii;
        auto fit = [](float length, double sum) { return sum > length ? length / sum : 1.0; };
        const double scale = std::min({fit(width, tl + tr), fit(width, bl + br),
                                     fit(height, tl + bl), fit(height, tr + br)});
        return {float(tl * scale), float(tr * scale), float(br * scale), float(bl * scale)};
    }
};

// 直边与尖角一起填充，避免有透明度时重复叠色。
bool drawFlatDashes(SkCanvas* canvas, SkPaint paint, const RectangleStroke& shape, FittedDashes& dash) {
    const auto [tl, tr, br, bl] = shape.fittedRadii();
    const auto [top, right, bottom, left] = shape.offsets(shape.share);
    const auto [inTop, inRight, inBottom, inLeft] = shape.offsets(1 - shape.share);
    const auto [t, r, b, l] = shape.weights;
    const float w = shape.width, h = shape.height;
    SkPathBuilder bars;
    auto rect = [&](float x, float y, float right, float bottom) {
        if (x < right && y < bottom) bars.addRect(SkRect::MakeLTRB(x, y, right, bottom));
    };
    if (t > 0 && !dash.visit(w - tl - tr, [&](double s, double e) { rect(tl+s, -top, tl+e, inTop); })) return false;
    if (b > 0 && !dash.visit(w - bl - br, [&](double s, double e) { rect(bl+s, h-inBottom, bl+e, h+bottom); })) return false;
    if (l > 0 && !dash.visit(h - tl - bl, [&](double s, double e) { rect(-left, tl+s, inLeft, tl+e); })) return false;
    if (r > 0 && !dash.visit(h - tr - br, [&](double s, double e) { rect(w-inRight, tr+s, w+right, tr+e); })) return false;
    if (tl == 0) rect(-left, -top, 0, 0);
    if (tr == 0) rect(w, -top, w+right, 0);
    if (br == 0) rect(w, h, w+right, h+bottom);
    if (bl == 0) rect(-left, h, 0, h+bottom);
    const auto ring = shape.ring();
    paint.setStyle(SkPaint::kFill_Style);
    {
        SkAutoCanvasRestore restore(canvas, true);
        if (tl > 0 || tr > 0 || br > 0 || bl > 0) canvas->clipRRect(ring.outer, true);
        canvas->drawPath(bars.detach(), paint);
    }

    const bool even = t == r && t == b && t == l;
    const auto radii = std::array{tl, tr, br, bl};
    const bool useArcs = even && std::all_of(radii.begin(), radii.end(), [&](float radius) {
        return radius == 0 || radius >= inTop;
    });
    const SkPoint centers[]{{tl, tl}, {w-tr, tr}, {w-br, h-br}, {bl, h-bl}};
    const SkRect boxes[]{SkRect::MakeLTRB(-left, -top, tl, tl), SkRect::MakeLTRB(w-tr, -top, w+right, tr),
                         SkRect::MakeLTRB(w-br, h-br, w+right, h+bottom), SkRect::MakeLTRB(-left, h-bl, bl, h+bottom)};
    constexpr double quarter = std::numbers::pi / 2;
    for (int i = 0; i < 4; ++i) {
        const float radius = radii[i];
        if (radius <= 0) continue;
        const auto [cx, cy] = centers[i];
        const int angle = (i + 2) % 4 * 90;
        if (useArcs) {
            SkPaint stroke = paint;
            stroke.setStyle(SkPaint::kStroke_Style);
            stroke.setStrokeWidth(t);
            const float line = radius + top - t / 2;
            const auto oval = SkRect::MakeLTRB(cx-line, cy-line, cx+line, cy+line);
            if (!dash.visit(radius * quarter, [&](double s, double e) {
                    canvas->drawArc(oval, angle + s * 90 / (radius * quarter), (e - s) * 90 / (radius * quarter), false, stroke);
                })) return false;
            continue;
        }

        // 边宽不同时，以从原始角心出发的扇形裁切内外轮廓之间的区域。
        SkPathBuilder wedges;
        const double far = 2 * (radius + std::max({top, right, bottom, left})) + 2;
        if (!dash.visit(radius * quarter, [&](double s, double e) {
                const int steps = std::max(1, static_cast<int>(std::ceil(3 * (e - s) / (radius * quarter))));
                wedges.moveTo(cx, cy);
                for (int step = 0; step <= steps; ++step) {
                    const double radians = angle * std::numbers::pi / 180 + std::lerp(s, e, double(step) / steps) / radius;
                    wedges.lineTo(cx + far * std::cos(radians), cy + far * std::sin(radians));
                }
                wedges.close();
            })) return false;
        SkAutoCanvasRestore restore(canvas, true);
        canvas->clipRect(boxes[i], true);
        canvas->clipPath(wedges.detach(), true);
        ring.draw(canvas, paint);
    }
    return true;
}

bool drawSeparateSideLines(SkCanvas* canvas, const RectangleStroke& shape, SkPaint paint,
                           const std::vector<float>& pattern) {
    auto effect = SkDashPathEffect::Make(pattern, 0);
    if (!effect) return false;
    paint.setPathEffect(std::move(effect));
    paint.setStyle(SkPaint::kStroke_Style);
    const auto [top, right, bottom, left] = shape.offsets(shape.share - 0.5f);
    const float w = shape.width, h = shape.height;
    const SkPoint from[]{{0, -top}, {w+right, 0}, {0, h+bottom}, {-left, 0}};
    const SkPoint to[]{{w, -top}, {w+right, h}, {w, h+bottom}, {-left, h}};
    for (int i = 0; i < 4; ++i) {
        if (shape.weights[i] <= 0) continue;
        paint.setStrokeWidth(shape.weights[i]);
        canvas->drawLine(from[i], to[i], paint);
    }
    return true;
}

// 圆端、方端及非斜接尖角沿形状的边界分段拟合，在接缝处连接相邻的线段。
bool drawOutlinedDashes(SkCanvas* canvas, const RectangleStroke& shape, const PeekDraw& draw,
                        SkPaint paint, FittedDashes& dash) {
    SkVector corners[4];
    for (int i = 0; i < 4; ++i) corners[i] = {shape.radii[i], shape.radii[i]};
    SkRRect rrect;
    rrect.setRectRadii(SkRect::MakeWH(shape.width, shape.height), corners);
    const SkPath edge = SkPath::RRect(rrect);
    auto contour = SkContourMeasureIter(edge, true).next();
    if (!contour) return true;
    constexpr double epsilon = 1e-3;
    const double total = contour->length();
    std::vector<Span> spans;
    double position = 0;
    SkPath::Iter iter(edge, true);
    SkPoint points[4];
    for (auto verb = iter.next(points); verb != SkPath::kDone_Verb; verb = iter.next(points)) {
        double length;
        if (verb == SkPath::kLine_Verb) {
            length = SkPoint::Distance(points[0], points[1]);
        } else if (verb == SkPath::kConic_Verb) {
            SkPathBuilder arc;
            arc.moveTo(points[0]).conicTo(points[1], points[2], iter.conicWeight());
            const auto curve = SkContourMeasureIter(arc.detach(), false).next();
            length = curve ? curve->length() : 0;
        } else {
            continue;
        }
        if (!dash.visit(length, [&](double start, double end) {
                start += position;
                end += position;
                if (!spans.empty() && start - spans.back().second < epsilon) {
                    spans.back().second = std::max(spans.back().second, end);
                } else {
                    spans.emplace_back(start, end);
                }
            })) return false;
        position += length;
    }
    if (spans.size() > 1 && spans.front().first < epsilon && total - spans.back().second < epsilon) {
        spans.back().second = total + spans.front().second;
        spans.erase(spans.begin());
    }
    SkAutoCanvasRestore restore(canvas, true);
    if (draw.stroke_align != 0) {
        canvas->clipPath(edge, draw.stroke_align == 1 ? SkClipOp::kIntersect : SkClipOp::kDifference, true);
        paint.setStrokeWidth(2 * draw.stroke_width);
    }
    SkPathBuilder unionPath;
    for (const auto [start, end] : spans) {
        SkPathBuilder segment;
        if (!contour->getSegment(start, std::min(total, end), &segment, true)) continue;
        if (end > total && !contour->getSegment(0, end - total, &segment, false)) return false;
        if (start < epsilon && end >= total - epsilon && end <= total + epsilon) segment.close();
        bool filled = false;
        auto outline = skpathutils::FillPathWithPaint(segment.detach(), paint, &filled);
        if (!filled) return false;
        unionPath.addPath(outline);
    }
    paint.setStyle(SkPaint::kFill_Style);
    canvas->drawPath(unionPath.detach(), paint);
    return true;
}

bool drawFittedLine(SkCanvas* canvas, const PeekDraw& draw, const SkPaint& paint, FittedDashes& dash) {
    const double length = std::hypot(double(draw.width), double(draw.height));
    if (length <= 0) return true;
    const double ux = draw.width / length, uy = draw.height / length;
    const double half = draw.stroke_width / 2.0;
    const double inset = draw.stroke_cap == 0 ? 0 : std::min(half, length / 2);
    const auto at = [&](double distance) -> SkPoint {
        return {float(ux * distance + uy * half), float(uy * distance - ux * half)};
    };
    if (dash.pattern.empty()) {
        canvas->drawLine(at(inset), at(length - inset), paint);
        return true;
    }
    return dash.visit(length - 2 * inset, [&](double s, double e) {
        canvas->drawLine(at(inset + s), at(inset + e), paint);
    });
}

} // namespace

bool peekDrawFittedStroke(SkCanvas* canvas, const PeekDraw& draw, const SkPaint& paint,
                          const std::vector<float>& pattern) {
    FittedDashes dash{pattern, std::accumulate(pattern.begin(), pattern.end(), 0.0)};
    if (draw.fitted_line) return drawFittedLine(canvas, draw, paint, dash);
    const float share = draw.stroke_align == 1 ? 0 : draw.stroke_align == 2 ? 1 : 0.5f;
    RectangleStroke shape{draw.width, draw.height, share, {}, {}};
    for (int i = 0; i < 4; ++i) {
        shape.weights[i] = draw.has_stroke_sides ? draw.stroke_sides[i] : draw.stroke_width;
        shape.radii[i] = draw.stroke_radii[i];
    }
    if (std::all_of(shape.weights.begin(), shape.weights.end(), [](float weight) { return weight == 0; })) return true;
    if (pattern.empty()) {
        shape.ring().draw(canvas, paint);
        return true;
    }
    const bool rounded = std::any_of(shape.radii.begin(), shape.radii.end(), [](float radius) { return radius > 0; });
    if (draw.stroke_cap == 0 && (draw.has_stroke_sides || rounded || draw.stroke_join == 0)) {
        return drawFlatDashes(canvas, paint, shape, dash);
    }
    if (draw.has_stroke_sides) return drawSeparateSideLines(canvas, shape, paint, pattern);
    return drawOutlinedDashes(canvas, shape, draw, paint, dash);
}
