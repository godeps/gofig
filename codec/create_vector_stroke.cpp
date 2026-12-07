//go:build gofig_native && cgo

#include "include/core/SkPaint.h"
#include "include/core/SkPath.h"
#include "include/core/SkPathBuilder.h"
#include "include/core/SkPathUtils.h"
#include "include/effects/SkDashPathEffect.h"

// FIG 路径读写沿用本仓 pkg/fig/render/bridge.cpp 的命令格式。
#include <bit>
#include <cmath>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <utility>
#include <vector>

namespace {

SkPath read_path(const uint8_t* data, size_t length) {
    // 调用方已校验命令和浮点数。每个操作码随 0 到 6 个小端坐标。
    constexpr size_t coordinates[] = {0, 2, 2, 4, 6};
    SkPathBuilder path;
    size_t offset = 0;
    while (offset < length) {
        const auto op = data[offset++];
        float xy[6];
        for (size_t i = 0; i < coordinates[op]; ++i) {
            uint32_t bits = 0;
            for (int shift = 0; shift < 32; shift += 8) {
                bits |= static_cast<uint32_t>(data[offset++]) << shift;
            }
            xy[i] = std::bit_cast<float>(bits);
        }
        switch (op) {
            case 0: path.close(); break;
            case 1: path.moveTo(xy[0], xy[1]); break;
            case 2: path.lineTo(xy[0], xy[1]); break;
            case 3: path.quadTo(xy[0], xy[1], xy[2], xy[3]); break;
            case 4: path.cubicTo(xy[0], xy[1], xy[2], xy[3], xy[4], xy[5]); break;
        }
    }
    return path.detach();
}

bool append_verb(std::vector<uint8_t>& out, uint8_t op, const SkPoint* points, size_t count) {
    if (out.size() + 1 + 8 * count > (16u << 20)) return false;
    out.push_back(op);
    for (size_t i = 0; i < count; ++i) {
        for (auto coordinate : {points[i].x(), points[i].y()}) {
            if (!std::isfinite(coordinate) || std::abs(coordinate) > 1e9f) return false;
            const auto bits = std::bit_cast<uint32_t>(coordinate);
            for (int shift = 0; shift < 32; shift += 8) out.push_back(bits >> shift);
        }
    }
    return true;
}

bool write_path(const SkPath& path, std::vector<uint8_t>& out) {
    SkPath::RawIter iter(path);
    SkPoint points[4];
    for (;;) {
        switch (iter.next(points)) {
            case SkPath::kMove_Verb:
                if (!append_verb(out, 1, points, 1)) return false;
                break;
            case SkPath::kLine_Verb:
                if (!append_verb(out, 2, points + 1, 1)) return false;
                break;
            case SkPath::kQuad_Verb:
                if (!append_verb(out, 3, points + 1, 2)) return false;
                break;
            case SkPath::kConic_Verb: {
                constexpr int precision = 5;
                SkPoint quads[2 * (1 << precision) + 1];
                const int count = SkPath::ConvertConicToQuads(points[0], points[1], points[2],
                                                               iter.conicWeight(), quads, precision);
                for (int i = 0; i < count; ++i) {
                    if (!append_verb(out, 3, quads + 2 * i + 1, 2)) return false;
                }
                break;
            }
            case SkPath::kCubic_Verb:
                if (!append_verb(out, 4, points + 1, 3)) return false;
                break;
            case SkPath::kClose_Verb:
                if (!append_verb(out, 0, nullptr, 0)) return false;
                break;
            case SkPath::kDone_Verb:
                return true;
        }
    }
}

}  // namespace

extern "C" int peek_create_stroke_outline(const uint8_t* commands, size_t length, float weight,
    int cap, int join, const float* dashes, size_t dash_count,
    uint8_t** result, size_t* result_length, int* even_odd) {
    SkPaint paint;
    paint.setStyle(SkPaint::kStroke_Style);
    paint.setStrokeWidth(weight);
    paint.setStrokeCap(static_cast<SkPaint::Cap>(cap));
    paint.setStrokeJoin(static_cast<SkPaint::Join>(join));
    if (dash_count != 0) {
        auto effect = SkDashPathEffect::Make({dashes, dash_count}, 0);
        if (!effect) return 0;
        paint.setPathEffect(std::move(effect));
    }
    SkPathBuilder outlines;
    auto source = read_path(commands, length);
    if (!skpathutils::FillPathWithPaint(source, paint, &outlines)) return 0;
    auto path = outlines.detach();
    std::vector<uint8_t> bytes;
    if (!write_path(path, bytes)) return 0;
    *result = nullptr;
    *result_length = bytes.size();
    *even_odd = path.getFillType() == SkPathFillType::kEvenOdd;
    if (!bytes.empty()) {
        *result = static_cast<uint8_t*>(std::malloc(bytes.size()));
        if (!*result) return 0;
        std::memcpy(*result, bytes.data(), bytes.size());
    }
    return 1;
}
