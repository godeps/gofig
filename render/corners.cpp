//go:build gofig_native && cgo

// 圆角算法改编自 OpenPencil 的 smooth-corners.ts（本仓导入提交 d60c31b6）。
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors
// MIT 许可见 design/LICENSE。

#include "corners.h"

#include "include/core/SkPathBuilder.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <numbers>

namespace {

struct Corner {
    double radius;
    double budget = -1;
};

using Corners = std::array<Corner, 4>;

// 按半径从大到小为相邻的角分配边长。同样大的角保持顺时针顺序。
void fitCorners(Corners& corners, double width, double height) {
    if (std::all_of(corners.begin() + 1, corners.end(), [&](const Corner& corner) {
            return corner.radius == corners[0].radius;
        })) {
        const double budget = std::min(width, height) / 2;
        corners.fill({std::min(corners[0].radius, budget), budget});
        return;
    }
    std::array<int, 4> order{0, 1, 2, 3};
    std::sort(order.begin(), order.end(), [&](int a, int b) {
        if (corners[a].radius == corners[b].radius) return a < b;
        return corners[a].radius > corners[b].radius;
    });
    constexpr int horizontalNeighbor[] = {1, 0, 3, 2};
    constexpr int verticalNeighbor[] = {3, 2, 1, 0};
    for (int i : order) {
        auto& corner = corners[i];
        auto available = [&](const Corner& adjacent, double length) {
            if (corner.radius == 0 && adjacent.radius == 0) return 0.0;
            if (adjacent.budget >= 0) return length - adjacent.budget;
            return corner.radius / (corner.radius + adjacent.radius) * length;
        };
        corner.budget = std::min(available(corners[horizontalNeighbor[i]], width),
                                 available(corners[verticalNeighbor[i]], height));
        corner.radius = std::min(corner.radius, corner.budget);
    }
}

SkPath smoothPath(const SkRect& rect, Corners corners, double smoothing) {
    fitCorners(corners, rect.width(), rect.height());
    SkPathBuilder path;
    // 从右上开始顺时针走。每段复用右上角的局部坐标和控制点。
    for (int i : {1, 2, 3, 0}) {
        const auto [radius, budget] = corners[i];
        const double p = std::min((1 + smoothing) * radius, budget);
        auto point = [&](double x, double y) {
            switch (i) {
                case 1: return SkPoint::Make(rect.right() - p + x, rect.top() + y);
                case 2: return SkPoint::Make(rect.right() - y, rect.bottom() - p + x);
                case 3: return SkPoint::Make(rect.left() + p - x, rect.bottom() - y);
                default: return SkPoint::Make(rect.left() + y, rect.top() + p - x);
            }
        };
        if (i == 1) path.moveTo(point(0, 0));
        else path.lineTo(point(0, 0));
        if (radius == 0) continue;

        // 先压缩平滑过渡，再以两段三次贝塞尔曲线连接中间的圆弧。
        const double fitted = std::min(smoothing, budget / radius - 1);
        const double beta = fitted * std::numbers::pi / 4;
        const double arcLength = std::sin(std::numbers::pi / 4 - beta) * radius * std::numbers::sqrt2;
        const double c = radius * std::tan(beta / 2) * std::cos(beta);
        const double d = c * std::tan(beta);
        const double b = (p - arcLength - c - d) / 3;
        const double a = 2 * b;
        path.cubicTo(point(a, 0), point(a + b, 0), point(a + b + c, d));
        path.arcTo(SkPoint::Make(radius, radius), 0, SkPathBuilder::kSmall_ArcSize,
                   SkPathDirection::kCW, point(p - d, p - a - b - c));
        path.cubicTo(point(p, p - a - b), point(p, p - a), point(p, p));
    }
    path.close();
    return path.detach();
}

} // namespace

PeekRectangleOutline::PeekRectangleOutline(const PeekDraw& draw, const SkRect& rect, float radius) {
    if (!draw.independent_corners && (draw.corner_smoothing <= 0 || radius <= 0)) {
        rrect.setRectXY(rect, radius, radius);
        return;
    }
    Corners corners;
    for (size_t i = 0; i < corners.size(); ++i) {
        corners[i].radius = std::max(0.0f, draw.independent_corners ? draw.corner_radii[i] : radius);
    }
    if (draw.corner_smoothing > 0 &&
            std::any_of(corners.begin(), corners.end(), [](const Corner& corner) { return corner.radius > 0; })) {
        path = rect.isEmpty() ? SkPath::Rect(rect) : smoothPath(rect, corners, std::min(1.0f, draw.corner_smoothing));
    } else if (draw.independent_corners) {
        SkVector radii[4];
        for (size_t i = 0; i < corners.size(); ++i) {
            const float value = corners[i].radius;
            radii[i] = SkVector::Make(value, value);
        }
        rrect.setRectRadii(rect, radii);
    } else {
        rrect.setRectXY(rect, radius, radius);
    }
}

void PeekRectangleOutline::draw(SkCanvas* canvas, const SkPaint& paint) const {
    if (path.isEmpty()) canvas->drawRRect(rrect, paint);
    else canvas->drawPath(path, paint);
}

SkPath PeekRectangleOutline::asPath() const {
    return path.isEmpty() ? SkPath::RRect(rrect) : path;
}

void PeekRectangleOutline::clip(SkCanvas* canvas, SkClipOp op) const {
    if (path.isEmpty()) canvas->clipRRect(rrect, op, true);
    else canvas->clipPath(path, op, true);
}
