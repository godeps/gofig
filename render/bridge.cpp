//go:build gofig_native && cgo

#include "bridge.h"
#include "corners.h"
#include "frame_resources.h"
#include "named_font_axes.h"
#include "stroke.h"
#include "text_decorations.h"

#include "include/core/SkCanvas.h"
#include "include/core/SkBlurTypes.h"
#include "include/core/SkBlender.h"
#include "include/core/SkColorFilter.h"
#include "include/core/SkColorSpace.h"
#include "include/core/SkData.h"
#include "include/core/SkFont.h"
#include "include/core/SkImage.h"
#include "include/core/SkMatrix.h"
#include "include/core/SkMaskFilter.h"
#include "include/core/SkPath.h"
#include "include/core/SkPathUtils.h"
#include "include/core/SkPathBuilder.h"
#include "include/core/SkPicture.h"
#include "include/core/SkPictureRecorder.h"
#include "include/core/SkSamplingOptions.h"
#include "include/core/SkShader.h"
#include "include/core/SkSurface.h"
#include "include/core/SkTypeface.h"
#include "include/effects/SkDashPathEffect.h"
#include "include/effects/SkGradient.h"
#include "include/effects/SkLumaColorFilter.h"
#include "include/effects/SkImageFilters.h"
#include "include/pathops/SkPathOps.h"
#include "include/effects/SkRuntimeEffect.h"
#include "include/encode/SkJpegEncoder.h"
#include "include/encode/SkPngEncoder.h"
#include "include/encode/SkWebpEncoder.h"
#include "include/ports/SkFontMgr_data.h"
#include "modules/skparagraph/include/FontCollection.h"
#include "modules/skparagraph/include/ParagraphBuilder.h"
#include "modules/skparagraph/src/ParagraphImpl.h"
#include "modules/skunicode/include/SkUnicode_icu.h"
#include "yoga/Yoga.h"

#include <algorithm>
#include <bit>
#include <cmath>
#include <numbers>
#include <cstdlib>
#include <cstring>
#include <memory>
#include <string_view>
#include <unordered_map>
#include <unordered_set>
#include <string>
#include <vector>

namespace text = skia::textlayout;

struct PeekRenderer {
    sk_sp<SkFontMgr> manager;
    PeekNamedFontAxes namedAxes;
    sk_sp<text::FontCollection> fonts;
    sk_sp<SkUnicode> unicode;
    std::vector<SkString> fallbackFamilies;
    bool metricEmoji = false;
    std::unordered_map<std::string, sk_sp<SkImage>> emojiImages;
};

static bool inBounds(PeekSpan span, size_t size) {
    return span.offset <= size && span.size <= size - span.offset;
}

PeekRenderer* peek_renderer_create(const PeekSpan* files, size_t count, const char* paths, size_t size) {
    try {
        std::vector<sk_sp<SkData>> fonts;
        fonts.reserve(count);
        for (size_t i = 0; i < count; i++) {
            auto file = files[i];
            if (!inBounds(file, size) || file.size == 0) return nullptr;
            auto path = std::string(paths + file.offset, file.size);
            auto bytes = SkData::MakeFromFileName(path.c_str());
            if (!bytes) return nullptr;
            fonts.push_back(std::move(bytes));
        }
        auto manager = SkFontMgr_New_Custom_Data(fonts);
        auto unicode = SkUnicodes::ICU::Make();
        if (!unicode || !manager || manager->countFamilies() == 0) return nullptr;
        auto renderer = std::make_unique<PeekRenderer>();
        renderer->manager = manager;
        auto metrics = manager->matchFamily("OpenPencil Emoji Metrics");
        auto colors = manager->matchFamily("Noto Color Emoji");
        renderer->metricEmoji = metrics && metrics->count() && colors && colors->count();
        const char* emoji = renderer->metricEmoji ? "OpenPencil Emoji Metrics" : "Noto Color Emoji";
        for (auto family : {"Noto Naskh Arabic", "Noto Sans SC", emoji}) {
            auto styles = manager->matchFamily(family);
            if (styles && styles->count() > 0) renderer->fallbackFamilies.emplace_back(family);
        }
        renderer->fonts = sk_make_sp<text::FontCollection>();
        renderer->fonts->setDefaultFontManager(std::move(manager));
        renderer->unicode = std::move(unicode);
        return renderer.release();
    } catch (...) {
        return nullptr;
    }
}

void peek_renderer_close(PeekRenderer* renderer) {
    delete renderer;
}

// CanvasKit registers the shipped Inter Variable file under the document family
// "Inter". Prefer an explicitly supplied Inter face, then that same bundled face.
static const char* installedFamily(PeekRenderer* renderer, const char* family) {
    if (std::string_view(family) == "Inter") {
        auto styles = renderer->manager->matchFamily(family);
        if (!styles || styles->count() == 0) return "Inter Variable";
    }
    return family;
}

int peek_has_font_family(PeekRenderer* r, const char* family) {
    if (!r || !family) return 0;
    auto styles = r->manager->matchFamily(installedFamily(r, family));
    return styles && styles->count() > 0;
}

// HarfBuzz decoration coordinates are in OpenType units. Read the face's own post
// table so archived glyph positions can retain their Figma underline geometry.
int peek_underline_metrics(PeekRenderer* r, const char* family, int weight, uint8_t italic,
                           float* top, float* thickness) {
    if (!r || !family || !top || !thickness) return 0;
    auto styles = r->manager->matchFamily(installedFamily(r, family));
    if (!styles || styles->count() == 0) return 0;
    SkFontStyle requested(weight, SkFontStyle::kNormal_Width,
                          italic ? SkFontStyle::kItalic_Slant : SkFontStyle::kUpright_Slant);
    auto face = styles->matchStyle(requested);
    if (!face) return 0;
    // Variable post metrics require applying the selected design coordinates. A
    // different MVAR entry (x-height, strikeout, etc.) does not change the underline.
    constexpr SkFontTableTag mvar = SkSetFourByteTag('M','V','A','R');
    if (face->getTableSize(mvar) != 0) {
        uint8_t header[12];
        if (face->getTableData(mvar, 0, sizeof(header), header) != sizeof(header)) return 0;
        const size_t stride = (header[6] << 8) | header[7];
        const size_t count = (header[8] << 8) | header[9];
        if (stride < 8 || count > 256) return 0;
        for (size_t i = 0; i < count; ++i) {
            char tag[4];
            if (face->getTableData(mvar, sizeof(header) + i*stride, 4, tag) != 4) return 0;
            const auto key = std::string_view(tag, 4);
            if (key == "undo" || key == "unds") return 0;
        }
    }
    uint8_t values[4];
    if (face->getTableData(SkSetFourByteTag('p','o','s','t'), 8, 4, values) != 4) return 0;
    const int em = face->getUnitsPerEm();
    const auto position = static_cast<int16_t>((values[0] << 8) | values[1]);
    const auto size = static_cast<int16_t>((values[2] << 8) | values[3]);
    if (em <= 0 || size <= 0) return 0;
    *top = (0.5f * size - position) / em;
    *thickness = static_cast<float>(size) / em;
    return 1;
}

static SkMatrix imageMatrix(const PeekDraw& draw, float width, float height, const SkRect& dest) {
    if (draw.image_crop) {
        auto m = draw.image_matrix;
        auto unit = SkMatrix::MakeAll(m[0], m[1], m[2], m[3], m[4], m[5], 0, 0, 1);
        SkMatrix result;
        if (unit.invert(&result)) {
            result.preScale(1 / width, 1 / height);
            result.postScale(dest.width(), dest.height());
            return result;
        }
    }
    auto centered = SkMatrix::Translate(-width / 2, -height / 2);
    centered.postRotate(draw.image_rotation);
    SkRect turned = centered.mapRect(SkRect::MakeWH(width, height));
    centered.postTranslate(turned.width() / 2, turned.height() / 2);
    if (draw.image_fit == 2) {
        auto scale = draw.image_scale > 0 ? draw.image_scale : 1.0f;
        centered.postScale(scale, scale);
    } else {
        auto sx = dest.width() / turned.width();
        auto sy = dest.height() / turned.height();
        auto scale = draw.image_fit == 1 ? std::min(sx, sy) : std::max(sx, sy);
        centered.postScale(scale, scale);
        centered.postTranslate((dest.width() - turned.width() * scale) / 2,
                               (dest.height() - turned.height() * scale) / 2);
    }
    return centered;
}

static SkPath ellipsePath(const PeekDraw& draw, const SkRect& bounds) {
    if (!draw.has_arc) {
        return SkPath::Oval(bounds);
    }
    constexpr double kFullTurn = 2 * 3.14159265358979323846;
    constexpr double kWholeTolerance = kFullTurn * 0.01 / 360;
    const double sweep = static_cast<double>(draw.arc_end) - draw.arc_start;
    const bool full = std::abs(sweep) >= kFullTurn - kWholeTolerance;
    const float startDeg = static_cast<float>(std::fmod(draw.arc_start, kFullTurn) * 360 / kFullTurn);
    const float sweepDeg = full ? 0 : static_cast<float>(sweep * 360 / kFullTurn);
    const auto center = SkPoint::Make(bounds.centerX(), bounds.centerY());
    const float innerX = bounds.width() * draw.arc_inner / 2;
    const float innerY = bounds.height() * draw.arc_inner / 2;
    auto inner = SkRect::MakeXYWH(center.x() - innerX, center.y() - innerY, 2 * innerX, 2 * innerY);
    SkPathBuilder path;
    if (full) {
        path.addOval(bounds);
        if (draw.arc_inner > 0) path.addOval(inner, SkPathDirection::kCCW);
    } else if (draw.arc_inner > 0) {
        path.arcTo(bounds, startDeg, sweepDeg, true);
        path.arcTo(inner, startDeg + sweepDeg, -sweepDeg, false);
        path.close();
    } else {
        path.moveTo(center);
        path.arcTo(bounds, startDeg, sweepDeg, false);
        path.close();
    }
    return path.detach();
}

static void drawEllipse(SkCanvas* canvas, const PeekDraw& draw, const SkRect& bounds, const SkPaint& paint) {
    if (draw.has_arc) canvas->drawPath(ellipsePath(draw, bounds), paint);
    else canvas->drawOval(bounds, paint);
}

// 与 CanvasKit 共用 Skia 的分量及 HSL 模式。两个线性模式按 Figma 的预乘覆盖率定义。
static bool applyPaintBlend(SkPaint& paint, uint32_t mode) {
    static constexpr SkBlendMode standard[] = {
        SkBlendMode::kSrcOver, SkBlendMode::kDarken, SkBlendMode::kMultiply, SkBlendMode::kColorBurn,
        SkBlendMode::kLighten, SkBlendMode::kScreen, SkBlendMode::kColorDodge, SkBlendMode::kOverlay,
        SkBlendMode::kSoftLight, SkBlendMode::kHardLight, SkBlendMode::kDifference, SkBlendMode::kExclusion,
        SkBlendMode::kHue, SkBlendMode::kSaturation, SkBlendMode::kColor, SkBlendMode::kLuminosity,
    };
    if (mode < std::size(standard)) {
        paint.setBlendMode(standard[mode]);
        return true;
    }
    constexpr auto make = [](const char* source) {
        auto effect = SkRuntimeEffect::MakeForBlender(SkString(source)).effect;
        return effect ? effect->makeBlender(nullptr) : nullptr;
    };
    if (mode == 16) {
        static const auto burn = make(R"(half4 main(half4 src, half4 dst) {
            half a = src.a + dst.a * (1 - src.a);
            return half4(max(src.rgb + dst.rgb - src.a * dst.a, half3(0)), a);
        })");
        if (!burn) return false;
        paint.setBlender(burn);
        return true;
    }
    if (mode == 17) {
        static const auto dodge = make(R"(half4 main(half4 src, half4 dst) {
            half a = src.a + dst.a * (1 - src.a);
            return half4(min(src.rgb + dst.rgb, half3(a)), a);
        })");
        if (!dodge) return false;
        paint.setBlender(dodge);
        return true;
    }
    return false;
}

static bool applyImageShader(SkPaint& paint, const PeekDraw& draw, PeekSpan source,
                             const uint8_t* data, const SkRect& dest, FrameResources& resources) {
    const uint64_t key = FrameResources::key(source.offset, source.size, draw.image_color_managed);
    auto cached = resources.images.find(key);
    sk_sp<SkImage> image;
    if (cached != resources.images.end()) {
        image = cached->second;
    } else {
        if (!resources.chargeDecode(source.size)) return false;
        auto bytes = SkData::MakeWithCopy(data + source.offset, source.size);
        image = SkImages::DeferredFromEncodedData(std::move(bytes));
        if (!image || image->width() <= 0 || image->height() <= 0) return false;
        const int64_t pixels = int64_t(image->width()) * image->height();
        if (pixels > (32 << 20)) return false;
        if (draw.image_color_managed) {
            image = image->makeColorSpace(nullptr, SkColorSpace::MakeSRGB(), {});
            if (!image) return false;
        }
        if (resources.retain(source.size + size_t(pixels) * 4))
            resources.images.emplace(key, image);
    }
    if (dest.isEmpty()) return true;
    auto local = imageMatrix(draw, image->width(), image->height(), dest);
    SkTileMode tile = SkTileMode::kClamp;
    SkSamplingOptions options(SkFilterMode::kLinear, SkMipmapMode::kLinear);
    if (draw.image_fit == 1) tile = SkTileMode::kDecal;
    if (draw.image_fit == 2) {
        tile = SkTileMode::kRepeat;
        options = SkSamplingOptions(SkCubicResampler::Mitchell());
    }
    auto shader = image->makeShader(tile, tile, options, &local);
    if (!shader) return false;
    paint.setShader(std::move(shader));
    if (draw.image_grayscale) {
        constexpr float matrix[] = {
            0.2126f, 0.7152f, 0.0722f, 0, 0,
            0.2126f, 0.7152f, 0.0722f, 0, 0,
            0.2126f, 0.7152f, 0.0722f, 0, 0,
            0, 0, 0, 1, 0,
        };
        paint.setColorFilter(SkColorFilters::Matrix(matrix));
    }
    return true;
}

static bool drawImage(SkCanvas* canvas, const PeekDraw& draw, const uint8_t* data, const SkRect& dest,
                      FrameResources& resources) {
    SkPaint paint;
    if (!applyPaintBlend(paint, draw.paint_blend)) return false;
    paint.setAlpha(SkColorGetA(draw.argb));
    paint.setAntiAlias(true);
    if (!applyImageShader(paint, draw, draw.payload, data, dest, resources)) return false;
    if (dest.isEmpty()) return true;
    if (draw.image_oval) drawEllipse(canvas, draw, dest, paint);
    else PeekRectangleOutline(draw, dest, draw.radius).draw(canvas, paint);
    return true;
}

static SkFontStyle fontStyle(const PeekTextRun& run) {
    return SkFontStyle(run.font_weight > 0 ? run.font_weight : 400,
                       SkFontStyle::kNormal_Width,
                       run.font_italic ? SkFontStyle::kItalic_Slant : SkFontStyle::kUpright_Slant);
}

// 从匹配到的具名实例开始，依次应用显式轴与自动光学字号。未安装的轴不影响绘制。
using FontCoordinate = SkFontArguments::VariationPosition::Coordinate;

static void setVariableAxes(text::TextStyle& style, const SkTypeface& face, const PeekTextRun& run,
                            const uint8_t* data, const std::vector<FontCoordinate>* named) {
    const int count = face.getVariationDesignPosition({});
    if (count <= 0) return;
    std::vector<FontCoordinate> coords(count);
    std::vector<SkFontParameters::Variation::Axis> limits(count);
    if (face.getVariationDesignPosition(coords) != count || face.getVariationDesignParameters(limits) != count) return;
    const auto weight = SkSetFourByteTag('w', 'g', 'h', 't');
    const auto optical = SkSetFourByteTag('o', 'p', 's', 'z');
    for (auto& axis : coords) {
        if (axis.axis == weight) axis.value = style.getFontStyle().weight();
        if (named) {
            for (const auto& point : *named) {
                if (point.axis == axis.axis) axis.value = point.value;
            }
        }
        for (uint32_t i = 0; i < run.font_axes.size; i += 8) {
            uint32_t tag;
            float value;
            std::memcpy(&tag, data + run.font_axes.offset + i, sizeof(tag));
            std::memcpy(&value, data + run.font_axes.offset + i + 4, sizeof(value));
            if (tag == axis.axis) axis.value = value;
        }
        if (!run.detached_optical && !run.named_postscript.size && axis.axis == optical) axis.value = run.font_size;
        for (const auto& limit : limits) {
            if (limit.tag == axis.axis) axis.value = std::clamp(axis.value, limit.min, limit.max);
        }
    }
    SkFontArguments args;
    args.setVariationDesignPosition({coords.data(), count});
    style.setFontArguments(args);
}

static bool makeTextStyle(PeekRenderer* renderer, const PeekTextRun& run, const uint8_t* data, size_t size,
                          uint32_t blend, bool requireFamily, const SkPaint* foreground,
                          text::TextStyle* style) {
    if (!inBounds(run.family, size) || !inBounds(run.named_postscript, size) || !inBounds(run.font_features, size) || run.font_features.size % 5 != 0 ||
        !inBounds(run.font_axes, size) || run.font_axes.size > 512 || run.font_axes.size % 8 != 0 ||
        !std::isfinite(run.font_size) || run.font_size <= 0 || run.font_size > 2048) return false;
    style->setFontStyle(fontStyle(run));
    if (run.family.size) {
        SkString requested(reinterpret_cast<const char*>(data + run.family.offset), run.family.size);
        SkString family(installedFamily(renderer, requested.c_str()));
        // CanvasKit registers this bundled family as "Inter". Its native name is "Inter Variable".
        std::vector<SkString> families{family};
        if (run.named_postscript.size && !family.equals("Inter Variable"))
            families.emplace_back("Inter Variable");
        // The isolated native font manager cannot discover a glyph fallback from the OS.
        // Use the same shipped script families only when present in the verified manifest.
        for (const auto& fallback : renderer->fallbackFamilies)
            if (family != fallback) families.emplace_back(fallback);
        style->setFontFamilies(std::move(families));
        auto face = renderer->manager->matchFamilyStyle(family.c_str(), style->getFontStyle());
        SkString found;
        if (face) face->getFamilyName(&found);
        if (requireFamily && (!face || found != family)) return false;
        const std::vector<FontCoordinate>* named = nullptr;
        if (run.named_postscript.size) {
            if (!face || found != family) return false;
            std::string name(reinterpret_cast<const char*>(data + run.named_postscript.offset), run.named_postscript.size);
            named = renderer->namedAxes.find(*renderer->manager, *face, name);
            if (!named && !run.font_axes.size) return false;
        }
        if (face && found == family) setVariableAxes(*style, *face, run, data, named);
    } else if (requireFamily) {
        return false;
    }
    style->setFontSize(run.font_size);
    style->setHalfLeading(true);
    style->setLetterSpacing(run.letter_spacing);
    for (uint32_t i = 0; i < run.font_features.size; i += 5) {
        const auto* feature = data + run.font_features.offset + i;
        style->addFontFeature(SkString(reinterpret_cast<const char*>(feature), 4), feature[4]);
    }
    if (run.line_height > 0) {
        style->setHeight(run.line_height / run.font_size);
        style->setHeightOverride(true);
    }
    if (foreground) {
        style->setForegroundPaint(*foreground);
    } else if (blend == 0) {
        style->setColor(run.argb);
    } else {
        SkPaint foreground;
        foreground.setColor(run.argb);
        if (!applyPaintBlend(foreground, blend)) return false;
        style->setForegroundPaint(std::move(foreground));
    }
    if (!foreground && !peekCustomDecoration(run.decoration_paint)) {
        if (run.decoration == 1) style->setDecoration(text::kUnderline);
        if (run.decoration == 2) style->setDecoration(text::kLineThrough);
    }
    return true;
}

static std::unique_ptr<text::Paragraph> makeParagraph(PeekRenderer* renderer, const PeekDraw& draw,
                                                      const uint8_t* data, size_t size,
                                                      std::string_view characters, bool requireFamily,
                                                      const SkPaint* foreground) {
    text::ParagraphStyle paragraph;
    paragraph.setTextDirection(draw.text_rtl ? text::TextDirection::kRtl : text::TextDirection::kLtr);
    switch (draw.text_align) {
        case 1: paragraph.setTextAlign(text::TextAlign::kCenter); break;
        case 2: paragraph.setTextAlign(text::TextAlign::kEnd); break;
        case 3: paragraph.setTextAlign(text::TextAlign::kJustify); break;
        default: paragraph.setTextAlign(text::TextAlign::kStart); break;
    }
    if (draw.truncate) {
        paragraph.setEllipsis(std::u16string(1, u'\u2026'));
        if (draw.max_lines > 0) paragraph.setMaxLines(draw.max_lines);
    }
    const PeekTextRun base{draw.family, draw.font_features, draw.named_postscript, draw.font_axes, 0, draw.argb, draw.font_size,
                           draw.line_height, draw.letter_spacing, draw.font_weight, draw.font_italic, draw.detached_optical, draw.decoration, draw.decoration_paint};
    text::TextStyle baseStyle;
    if (!makeTextStyle(renderer, base, data, size, draw.paint_blend, requireFamily && !draw.text_runs.size,
                       foreground, &baseStyle)) {
        return nullptr;
    }
    paragraph.setTextStyle(baseStyle);
    auto builder = text::ParagraphBuilder::make(paragraph, renderer->fonts, renderer->unicode);
    if (!builder) return nullptr;
    if (draw.text_runs.size) {
        if (!inBounds(draw.text_runs, size) || draw.text_runs.size % sizeof(PeekTextRun) != 0) return nullptr;
        if (draw.paragraph_indent > 0) {
            builder->pushStyle(baseStyle);
            builder->addPlaceholder(text::PlaceholderStyle(draw.paragraph_indent, 0,
                text::PlaceholderAlignment::kBaseline, text::TextBaseline::kAlphabetic, 0));
            builder->pop();
        }
        size_t start = 0;
        for (size_t i = 0; i < draw.text_runs.size; i += sizeof(PeekTextRun)) {
            PeekTextRun run;
            std::memcpy(&run, data + draw.text_runs.offset + i, sizeof(run));
            if (run.end <= start || run.end > characters.size()) return nullptr;
            text::TextStyle style;
            if (!makeTextStyle(renderer, run, data, size, draw.paint_blend, true, foreground, &style)) return nullptr;
            style.setDecorationMode(text::kGaps);
            builder->pushStyle(style);
            builder->addText(characters.data() + start, run.end - start);
            builder->pop();
            start = run.end;
        }
        if (start != characters.size()) return nullptr;
    } else {
        builder->pushStyle(baseStyle);
        if (draw.paragraph_indent > 0) {
            builder->addPlaceholder(text::PlaceholderStyle(draw.paragraph_indent, 0,
                text::PlaceholderAlignment::kBaseline, text::TextBaseline::kAlphabetic, 0));
        }
        builder->addText(characters.data(), characters.size());
    }
    return builder->Build();
}

struct TextBlock {
    std::unique_ptr<text::Paragraph> paragraph;
    float top;
    std::string_view characters;
};

struct TextLayout {
    std::vector<TextBlock> blocks;
    float width = 0;
    float height = 0;
};

static bool layoutParagraphs(PeekRenderer* renderer, const PeekDraw& draw, const uint8_t* data, size_t size, float width,
                             bool requireGlyphs, const SkPaint* foreground, TextLayout* result) {
    std::string_view characters(reinterpret_cast<const char*>(data + draw.payload.offset), draw.payload.size);
    bool split = draw.paragraph_spacing != 0 || draw.paragraph_indent != 0;
    if (split && draw.truncate && characters.find('\n') != std::string_view::npos) return false;
    for (;;) {
        if (result->blocks.size() >= 4096) return false;
        auto end = split ? characters.find('\n') : std::string_view::npos;
        auto text = characters.substr(0, end);
        if (split && text.empty()) text = " ";
        auto paragraph = makeParagraph(renderer, draw, data, size, text, requireGlyphs, foreground);
        if (!paragraph) return false;
        paragraph->layout(width);
        if (requireGlyphs && paragraph->unresolvedGlyphs() != 0) return false;
        result->width = std::max(result->width, paragraph->getLongestLine());
        if (!result->blocks.empty()) result->height += draw.paragraph_spacing;
        auto top = result->height;
        result->height += paragraph->getHeight();
        result->blocks.push_back({std::move(paragraph), top, text});
        if (end == std::string_view::npos) return true;
        characters.remove_prefix(end + 1);
    }
}

static int rasterizeEmoji(PeekRenderer*, const char*, size_t, sk_sp<SkImage>*);

// The editor lays emoji out with its 1-em metrics font, then paints each whole grapheme in
// its own colors. The text's fill never tints it; the canvas still applies layer opacity.
static void drawLiveEmoji(PeekRenderer* renderer, SkCanvas* canvas, const TextBlock& block, float y) {
    if (!renderer->metricEmoji) return;
    const auto characters = block.characters;
    std::vector<int> boundaries;
    std::unordered_set<size_t> drawn;
    block.paragraph->visit([&](int, const text::Paragraph::VisitorInfo* info) {
        if (!info || !info->font.getTypeface()) return;
        SkString family;
        info->font.getTypeface()->getFamilyName(&family);
        if (!family.equals("OpenPencil Emoji Metrics")) return;
        if (boundaries.empty()) {
            auto it = renderer->unicode->makeBreakIterator(SkUnicode::BreakType::kGraphemes);
            if (!it || !it->setText(characters.data(), characters.size())) return;
            for (auto pos = it->first(); !it->isDone(); pos = it->next())
                boundaries.push_back(pos);
        }
        for (int i = 0; i < info->count; i++) {
            const auto index = info->utf8Starts[i];
            auto end = std::upper_bound(boundaries.begin(), boundaries.end(), static_cast<int>(index));
            if (end == boundaries.end() || end == boundaries.begin()) continue;
            size_t start = *(end - 1);
            if (!drawn.insert(start).second) continue;
            const auto glyph = characters.substr(start, *end - start);
            if (glyph.size() > 128) continue;
            const std::string key(glyph);
            auto cached = renderer->emojiImages.find(key);
            sk_sp<SkImage> image;
            if (cached != renderer->emojiImages.end())
                image = cached->second;
            else if (rasterizeEmoji(renderer, glyph.data(), glyph.size(), &image) == 1 &&
                     renderer->emojiImages.size() < 64)
                renderer->emojiImages.emplace(key, image);
            if (!image) continue;
            const float size = info->font.getSize();
            const float x = info->origin.x() + info->positions[i].x();
            const float baseline = y + info->origin.y() + info->positions[i].y();
            canvas->drawImageRect(image, SkRect::MakeXYWH(x, baseline - .93f * size, size, size),
                                  SkSamplingOptions(SkFilterMode::kLinear, SkMipmapMode::kLinear), nullptr);
        }
    });
}

static bool drawText(PeekRenderer* renderer, SkCanvas* canvas, const PeekDraw& draw, const uint8_t* data, size_t size,
                     const SkPaint* foreground) {
    if (draw.payload.size == 0 || draw.width <= 0 || draw.height <= 0) return true;
    TextLayout layout;
    if (!layoutParagraphs(renderer, draw, data, size, draw.width, draw.text_runs.size != 0, foreground, &layout)) return false;
    float gap = draw.height - layout.height;
    float y = draw.text_valign == 1 ? gap / 2 : draw.text_valign == 2 ? gap : 0;
    std::vector<PeekTextRun> styles;
    if (draw.text_runs.size) {
        styles.resize(draw.text_runs.size / sizeof(PeekTextRun));
        std::memcpy(styles.data(), data + draw.text_runs.offset, draw.text_runs.size);
    } else if (draw.decoration && (foreground || peekCustomDecoration(draw.decoration_paint))) {
        PeekTextRun base{};
        base.end = draw.payload.size;
        base.argb = draw.argb;
        base.decoration = draw.decoration;
        base.decoration_paint = draw.decoration_paint;
        styles.push_back(base);
    }
    for (const auto& block : layout.blocks) {
        if (draw.line_offsets.size != 0) {
            // Keep justification, bidi runs and decorations on the original shaped lines.
            auto lines = static_cast<text::ParagraphImpl&>(*block.paragraph).lines();
            if (layout.blocks.size() != 1 || !inBounds(draw.line_offsets, size) ||
                draw.line_offsets.size != lines.size() * sizeof(float)) return false;
            for (size_t i = 0; i < lines.size(); ++i) {
                float offset;
                std::memcpy(&offset, data + draw.line_offsets.offset + i * sizeof(offset), sizeof(offset));
                if (!std::isfinite(offset)) return false;
                lines[i].shiftVertically(offset);
            }
        }
        block.paragraph->paint(canvas, 0, y + block.top);
        drawLiveEmoji(renderer, canvas, block, y + block.top);
        if (!peekDrawLiveDecorations(canvas, *block.paragraph, y + block.top, styles, foreground)) return false;
    }
    return true;
}

// 行框采用实际字形的字体度量，显式行高则独立于字体。
static void measureLineBoxes(text::Paragraph& paragraph, const PeekDraw& draw, const uint8_t* data,
                             const std::vector<text::LineMetrics>& lines, std::vector<PeekTextLine>& result) {
    struct Box {
        float height = 0, natural = 0, ascent = 0;
    };
    std::vector<Box> boxes(lines.size());
    const char* content = reinterpret_cast<const char*>(data + draw.payload.offset);
    unsigned start16 = draw.paragraph_indent > 0 ? 1 : 0;
    size_t start8 = 0;
    auto measureRun = [&](size_t end8, float lineHeight) {
        unsigned end16 = start16;
        for (size_t i = start8; i < end8; ++i) {
            const auto c = static_cast<unsigned char>(content[i]);
            if (c >= 0xf0)
                end16 += 2;
            else if ((c & 0xc0) != 0x80)
                ++end16;
        }
        for (const auto& rect :
             paragraph.getRectsForRange(start16, end16, text::RectHeightStyle::kTight, text::RectWidthStyle::kTight)) {
            const float natural = std::round(rect.rect.height() * 1e4) / 1e4;
            if (natural <= 0) continue;
            const auto mid = rect.rect.centerY();
            auto it = std::lower_bound(lines.begin(), lines.end(), mid,
                                       [](const auto& line, float y) { return line.fBaseline + line.fDescent <= y; });
            if (it == lines.end()) it = lines.end() - 1;
            auto& box = boxes[it - lines.begin()];
            box.height = std::max(box.height, std::round(lineHeight > 0 ? lineHeight : natural));
            if (natural > box.natural) {
                box.natural = natural;
                box.ascent = std::round((it->fBaseline - rect.rect.top()) * 1e4) / 1e4;
            }
        }
        start8 = end8;
        start16 = end16;
    };
    if (draw.text_runs.size) {
        for (size_t i = 0; i < draw.text_runs.size; i += sizeof(PeekTextRun)) {
            PeekTextRun run;
            std::memcpy(&run, data + draw.text_runs.offset + i, sizeof(run));
            measureRun(run.end, run.line_height);
        }
    } else
        measureRun(draw.payload.size, draw.line_height);
    for (size_t i = 0; i < boxes.size(); i++) {
        const auto& box = boxes[i];
        result[i].box_height = box.height;
        result[i].box_ascent = box.ascent + (box.height - box.natural) / 2;
    }
}

static bool collectTextLines(text::Paragraph& paragraph, const PeekDraw& draw, const uint8_t* data,
                             PeekTextMetrics& metrics) {
    if (paragraph.lineNumber() == 0 || paragraph.lineNumber() > 4096) return false;
    std::vector<text::LineMetrics> lines;
    paragraph.getLineMetrics(lines);
    if (lines.empty() || lines.size() > 4096) return false;
    std::vector<PeekTextLine> result(lines.size());
    const size_t indent = draw.paragraph_indent > 0 ? 3 : 0; // UTF-8 的占位符
    auto offset = [&](size_t index) {
        return static_cast<uint32_t>(std::clamp(index, indent, indent + draw.payload.size) - indent);
    };
    for (size_t i = 0; i < lines.size(); i++) {
        const auto& line = lines[i];
        auto& out = result[i];
        const auto range = paragraph.getActualTextRange(i, true);
        out.start = offset(range.start);
        out.end = offset(range.end);
        out.left = line.fLeft;
        out.width = line.fWidth;
        out.baseline = line.fBaseline;
        out.descent = line.fDescent;
    }
    measureLineBoxes(paragraph, draw, data, lines, result);
    paragraph.visit([&](int i, const text::Paragraph::VisitorInfo* info) {
        if (!info || info->count == 0 || i < 0 || static_cast<size_t>(i) >= result.size()) return;
        auto& line = result[i];
        if (line.has_glyph) return;
        line.glyph_x = info->origin.x() + info->positions[0].x();
        line.glyph_y = info->origin.y() + info->positions[0].y();
        line.has_glyph = 1;
    });
    metrics.lines = static_cast<PeekTextLine*>(std::malloc(result.size() * sizeof(PeekTextLine)));
    if (!metrics.lines) return false;
    std::memcpy(metrics.lines, result.data(), result.size() * sizeof(PeekTextLine));
    metrics.line_count = result.size();
    metrics.truncated = paragraph.didExceedMaxLines();
    return true;
}

int peek_measure_text(PeekRenderer* renderer, const PeekDraw* draw, const uint8_t* data, size_t size, float max_width,
                      PeekTextMetrics* metrics, int withLines) {
    try {
        if (draw->payload.size == 0 || !inBounds(draw->payload, size)) return 0;
        TextLayout layout;
        if (!layoutParagraphs(renderer, *draw, data, size, max_width, true, nullptr, &layout)) return 0;
        metrics->width = layout.width;
        metrics->height = layout.height;
        if (withLines) {
            if (layout.blocks.size() != 1 ||
                !collectTextLines(*layout.blocks.front().paragraph, *draw, data, *metrics)) return 0;
            if (draw->family.size && inBounds(draw->family, size)) {
                SkString family(reinterpret_cast<const char*>(data + draw->family.offset), draw->family.size);
                const auto style = SkFontStyle(draw->font_weight ? draw->font_weight : 400, SkFontStyle::kNormal_Width,
                    draw->font_italic ? SkFontStyle::kItalic_Slant : SkFontStyle::kUpright_Slant);
                auto face = renderer->manager->matchFamilyStyle(installedFamily(renderer, family.c_str()), style);
                if (face && face->countGlyphs() > 48) {
                    SkFont font(face, draw->font_size);
                    metrics->digit_advance = font.getWidth(48);
                }
            }
        }
        return 1;
    } catch (...) {
        return 0;
    }
}

static sk_sp<SkShader> gradientShader(const PeekDraw& draw, const PeekColorStop* stops) {
    auto m = draw.gradient_matrix;
    auto unitMatrix = SkMatrix::MakeAll(m[0], m[1], m[2], m[3], m[4], m[5], 0, 0, 1);
    SkMatrix local;
    if (!unitMatrix.invert(&local)) {
        local.setIdentity();
    }
    local.postScale(draw.width, draw.height);

    int count = static_cast<int>(draw.gradient_stops.size);
    std::vector<SkColor4f> colors(count);
    std::vector<SkScalar> positions(count);
    for (int i = 0; i < count; i++) {
        colors[i] = SkColor4f::FromColor(stops[i].argb);
        positions[i] = stops[i].position;
    }
    const SkPoint endpoints[] = {{0, .5f}, {1, .5f}};
    SkGradient gradient({{colors.data(), colors.size()}, {positions.data(), positions.size()}, SkTileMode::kClamp}, {});
    switch (draw.gradient) {
        case 1:
            return SkShaders::LinearGradient(endpoints, gradient, &local);
        case 2:
            return SkShaders::RadialGradient({.5f, .5f}, .5f, gradient, &local);
        case 3:
            return SkShaders::SweepGradient({.5f, .5f}, gradient, &local);
        case 4: {
            static const auto effect = SkRuntimeEffect::MakeForShader(SkString(R"(
                uniform shader ramp;
                half4 main(float2 coordinate) {
                    float2 delta = abs(coordinate - float2(0.5));
                    return ramp.eval(float2(2.0 * (delta.x + delta.y), 0.5));
                }
            )")).effect;
            auto ramp = SkShaders::LinearGradient(endpoints, gradient);
            if (!effect || !ramp) return nullptr;
            SkRuntimeShaderBuilder builder(effect);
            builder.child("ramp") = std::move(ramp);
            return builder.makeShader(&local);
        }
        default:
            return nullptr;
    }
}

static bool decodePath(SkPathBuilder& path, const uint8_t* data, size_t size) {
    size_t offset = 0;
    constexpr size_t count[] = {0, 2, 2, 4, 6};
    while (offset < size) {
        uint8_t op = data[offset++];
        if (op > 4 || count[op] * 4 > size - offset) return false;
        float xy[6];
        for (size_t i = 0; i < count[op]; ++i) {
            uint32_t bits = 0;
            for (int shift = 0; shift < 32; shift += 8) {
                bits |= static_cast<uint32_t>(data[offset++]) << shift;
            }
            xy[i] = std::bit_cast<float>(bits);
            if (!std::isfinite(xy[i]) || std::abs(xy[i]) > 1e9f) return false;
        }
        switch (op) {
            case 0: path.close(); break;
            case 1: path.moveTo(xy[0], xy[1]); break;
            case 2: path.lineTo(xy[0], xy[1]); break;
            case 3: path.quadTo(xy[0], xy[1], xy[2], xy[3]); break;
            case 4: path.cubicTo(xy[0], xy[1], xy[2], xy[3], xy[4], xy[5]); break;
        }
    }
    return true;
}

static bool readPath(const PeekDraw& draw, const uint8_t* data, SkPath* result, FrameResources& resources) {
    const uint64_t key = FrameResources::key(draw.payload.offset, draw.payload.size, draw.even_odd);
    auto cached = resources.paths.find(key);
    if (cached != resources.paths.end()) {
        *result = cached->second;
        return true;
    }
    if (!resources.chargeDecode(draw.payload.size)) return false;
    SkPathBuilder path(draw.even_odd ? SkPathFillType::kEvenOdd : SkPathFillType::kWinding);
    if (!decodePath(path, data, draw.payload.size)) return false;
    *result = path.detach();
    if (resources.retain(result->approximateBytesUsed())) resources.paths.emplace(key, *result);
    return true;
}

static SkColor4f effectColor(const PeekDraw& draw) {
    const auto* c = draw.effect_color;
    return {c[0], c[1], c[2], c[3]};
}

static bool beginEffect(SkCanvas* canvas, const PeekDraw& draw, const SkMatrix& transform) {
    SkPaint paint;
    const float sigma = draw.effect_sigma;
    switch (draw.effect_mode) {
        case 1: {
            sk_sp<SkImageFilter> spread;
            const float d = draw.effect_spread;
            if (d > 0) spread = SkImageFilters::Dilate(d, d, nullptr);
            if (d < 0) spread = SkImageFilters::Erode(-d, -d, nullptr);
            auto drop = SkImageFilters::DropShadowOnly(draw.effect_x, draw.effect_y,
                sigma, sigma, effectColor(draw), nullptr, std::move(spread));
            if (!drop) return false;
            paint.setImageFilter(std::move(drop));
            break;
        }
        case 3:
        case 4:
            paint.setImageFilter(SkImageFilters::Blur(sigma, sigma,
                draw.effect_mode == 3 ? SkTileMode::kClamp : SkTileMode::kDecal, nullptr));
            break;
        case 5:
            paint.setBlendMode(SkBlendMode::kDstOut);
            canvas->saveLayer(nullptr, &paint);
            return true;
        case 6:
            paint.setColorFilter(SkColorFilters::Blend(effectColor(draw), nullptr, SkBlendMode::kSrcIn));
            paint.setBlendMode(SkBlendMode::kSrcIn);
            break;
        default:
            return false;
    }
    // 滤镜在图层坐标中定义，图层内的绘制仍使用各自的画布变换。
    auto previous = canvas->getLocalToDevice();
    canvas->save();
    canvas->concat(transform);
    // ARM64 Skia can accumulate two 8-bit rounding steps across blur passes.
    // Keep foreground samples in half precision until final compositing.
#if defined(__aarch64__)
    if (draw.effect_mode == 3 || draw.effect_mode == 4) {
        canvas->saveLayer(SkCanvas::SaveLayerRec(nullptr, &paint, SkCanvas::kF16ColorType));
    } else
#endif
    {
        canvas->saveLayer(nullptr, &paint);
    }
    canvas->setMatrix(previous);
    return true;
}

static PeekRectangleOutline shadowRectangle(PeekDraw draw, const SkRect& rect, float grow) {
    for (auto& radius : draw.corner_radii) radius = std::max(0.0f, radius + grow);
    const float radius = draw.radius > 0 ? std::max(0.0f, draw.radius + grow) : 0;
    return PeekRectangleOutline(draw, rect, radius);
}

static void addShadowOutline(SkPathBuilder& path, const PeekDraw& draw, float grow) {
    auto rect = SkRect::MakeLTRB(-grow, -grow, draw.width + grow, draw.height + grow);
    if (rect.isEmpty()) return;
    if (draw.effect_oval) {
        path.addOval(rect);
    } else {
        path.addPath(shadowRectangle(draw, rect, grow).asPath());
    }
}

static bool drawShadowShape(SkCanvas* canvas, const PeekDraw& draw) {
    const float dx = draw.effect_x, dy = draw.effect_y, sigma = draw.effect_sigma;
    const float spread = draw.effect_spread;
    SkPaint paint;
    paint.setAntiAlias(true);
    paint.setColor4f(effectColor(draw));
    SkPathBuilder outline;
    if (draw.effect_mode == 1) {
        if (draw.effect_knockout) {
            addShadowOutline(outline, draw, draw.effect_outset);
            canvas->clipPath(outline.detach(), SkClipOp::kDifference, true);
        }
        paint.setMaskFilter(SkMaskFilter::MakeBlur(kNormal_SkBlurStyle, sigma, true));
        canvas->translate(dx, dy);
        const float grow = draw.effect_outset + spread;
        if (draw.effect_ring) {
            if (grow <= -draw.effect_inset - spread) return true;
            outline.setFillType(SkPathFillType::kEvenOdd);
            addShadowOutline(outline, draw, grow);
            addShadowOutline(outline, draw, -draw.effect_inset - spread);
            canvas->drawPath(outline.detach(), paint);
        } else {
            // Skia 的矩形和圆角矩形蒙版模糊使用解析实现。
            auto rect = SkRect::MakeLTRB(-grow, -grow, draw.width + grow, draw.height + grow);
            if (rect.isEmpty()) return true;
            if (draw.effect_oval) canvas->drawOval(rect, paint);
            else shadowRectangle(draw, rect, grow).draw(canvas, paint);
        }
        return true;
    }

    const float pad = sigma * (2 / .43f), extra = std::max(-spread, 0.0f);
    auto area = SkRect::MakeLTRB(std::min(-pad, -pad + dx - extra),
        std::min(-pad, -pad + dy - extra), std::max(draw.width + pad, draw.width + pad + dx + extra),
        std::max(draw.height + pad, draw.height + pad + dy + extra));
    addShadowOutline(outline, draw, -spread);
    auto hole = outline.detach().makeOffset(dx, dy);
    auto shadow = Op(SkPath::Rect(area), hole, kDifference_SkPathOp);
    if (!shadow) return false;
    paint.setImageFilter(SkImageFilters::Blur(sigma, sigma, SkTileMode::kDecal, nullptr));
    if (draw.effect_isolated) {
        // 在抗锯齿裁切前扣除填充，避免阴影边缘重复合成填充。
        paint.setBlendMode(SkBlendMode::kDstOut);
        canvas->drawPath(*shadow, paint);
        paint.setBlendMode(SkBlendMode::kPlus);
    }
    addShadowOutline(outline, draw, 0);
    canvas->clipPath(outline.detach(), SkClipOp::kIntersect, true);
    canvas->drawPath(*shadow, paint);
    return true;
}

static bool appendPathVerb(std::vector<uint8_t>& out, uint8_t verb, const SkPoint* points, int count) {
    if (out.size() + 1 + 8 * count > (16u << 20)) return false;
    out.push_back(verb);
    for (int i = 0; i < count; ++i) {
        for (const float value : {points[i].x(), points[i].y()}) {
            if (!std::isfinite(value) || std::abs(value) > 1e9f) return false;
            const auto bits = std::bit_cast<uint32_t>(value);
            for (int shift = 0; shift < 32; shift += 8) out.push_back(bits >> shift);
        }
    }
    return true;
}

static bool encodePath(const SkPath& path, std::vector<uint8_t>& out) {
    SkPath::RawIter iter(path);
    SkPoint points[4];
    for (;;) {
        switch (iter.next(points)) {
            case SkPath::kMove_Verb:
                if (!appendPathVerb(out, 1, points, 1)) return false;
                break;
            case SkPath::kLine_Verb:
                if (!appendPathVerb(out, 2, points + 1, 1)) return false;
                break;
            case SkPath::kQuad_Verb:
                if (!appendPathVerb(out, 3, points + 1, 2)) return false;
                break;
            case SkPath::kCubic_Verb:
                if (!appendPathVerb(out, 4, points + 1, 3)) return false;
                break;
            case SkPath::kConic_Verb: {
                // FIG 路径没有有理二次曲线操作码，使用 Skia 的二次曲线细分。
                constexpr int power = 5;
                SkPoint quads[2 * (1 << power) + 1];
                int count = SkPath::ConvertConicToQuads(points[0], points[1], points[2],
                                                       iter.conicWeight(), quads, power);
                for (int i = 0; i < count; ++i) {
                    if (!appendPathVerb(out, 3, quads + 2 * i + 1, 2)) return false;
                }
                break;
            }
            case SkPath::kClose_Verb:
                if (!appendPathVerb(out, 0, nullptr, 0)) return false;
                break;
            case SkPath::kDone_Verb:
                return true;
        }
    }
}

// FIG result paths have polynomial Bézier segments only. Starting with a cubic
// oval keeps the stroke smooth after PathOps and avoids a chain of tiny
// quadratic joins from re-encoding Skia's rational conics.
static void addBooleanEllipse(SkPathBuilder& builder, const SkRect& rect) {
    constexpr int pieces = 16;
    constexpr double step = 2.0 * std::numbers::pi / pieces;
    const double handle = (4.0 / 3.0) * std::tan(step / 4.0);
    const double rx = rect.width() / 2.0;
    const double ry = rect.height() / 2.0;
    double x = 0, y = -1;
    builder.moveTo(rx, 0);
    for (int i = 1; i <= pieces; ++i) {
        const double nextX = i == pieces ? 0 : std::sin(i * step);
        const double nextY = i == pieces ? -1 : -std::cos(i * step);
        builder.cubicTo(rx * (1 + x - handle * y), ry * (1 + y + handle * x),
                        rx * (1 + nextX + handle * nextY), ry * (1 + nextY - handle * nextX),
                        rx * (1 + nextX), ry * (1 + nextY));
        x = nextX;
        y = nextY;
    }
    builder.close();
}

// 布尔操作数提供填充与可见描边的并集。CanvasKit 用 makeStroked({width})
// 构造描边区域；端点、连接和虚线样式只用于图层单独绘制。
static bool strokeBooleanOperand(const PeekPathOperand& operand, SkPath& path) {
    if (operand.stroke_width == 0 || (operand.include_fill && operand.stroke_align == 1)) return true;
    SkPaint stroke;
    stroke.setStyle(SkPaint::kStroke_Style);
    stroke.setStrokeWidth(operand.stroke_width * (operand.stroke_align == 0 ? 1 : 2));
    bool filled = false;
    SkPath band = skpathutils::FillPathWithPaint(path, stroke, &filled);
    if (!filled) return false;
    if (operand.stroke_align != 0) {
        const auto side = operand.stroke_align == 1 ? kIntersect_SkPathOp : kDifference_SkPathOp;
        if (!Op(band, path, side, &band)) return false;
    }
    if (operand.include_fill) return Op(path, band, kUnion_SkPathOp, &path);
    path = std::move(band);
    return true;
}

int peek_path_op(uint32_t operation, const PeekPathOperand* operands, size_t count,
                 const uint8_t* data, size_t size, PeekPNG* out, uint8_t* evenOdd, float* bounds) {
    constexpr SkPathOp ops[] = {kUnion_SkPathOp, kDifference_SkPathOp, kIntersect_SkPathOp, kXOR_SkPathOp};
    if (operation < 1 || operation > std::size(ops) || count == 0) return 0;
    SkPath result;
    for (size_t i = 0; i < count; ++i) {
        const auto& operand = operands[i];
        SkPathBuilder builder(operand.even_odd ? SkPathFillType::kEvenOdd : SkPathFillType::kWinding);
        const SkRect rect = SkRect::MakeWH(operand.width, operand.height);
        switch (operand.shape) {
            case 1: builder.addRRect(SkRRect::MakeRectXY(rect, operand.radius, operand.radius)); break;
            case 2: addBooleanEllipse(builder, rect); break;
            case 8:
                if (!inBounds(operand.data, size) || (operand.data.size != 0 &&
                        !decodePath(builder, data + operand.data.offset, operand.data.size))) return 0;
                break;
            default: return 0;
        }
        const float* m = operand.matrix;
        SkPath local = builder.detach();
        if (!strokeBooleanOperand(operand, local)) return 0;
        auto placed = local.tryMakeTransform(SkMatrix::MakeAll(m[0], m[1], m[2], m[3], m[4], m[5], 0, 0, 1));
        if (!placed || !placed->isFinite()) return 0;
        if (i == 0) {
            result = std::move(*placed);
        } else if (!Op(result, *placed, ops[operation - 1], &result)) {
            return 0;
        }
    }
    if (result.isEmpty()) return 1;
    std::vector<uint8_t> bytes;
    if (!encodePath(result, bytes)) return 0;
    out->data = static_cast<uint8_t*>(std::malloc(bytes.size()));
    if (!out->data) return 0;
    std::memcpy(out->data, bytes.data(), bytes.size());
    out->size = bytes.size();
    *evenOdd = result.getFillType() == SkPathFillType::kEvenOdd;
    const auto tight = result.computeTightBounds();
    bounds[0] = tight.left();
    bounds[1] = tight.top();
    bounds[2] = tight.right();
    bounds[3] = tight.bottom();
    return 1;
}

static bool drawLayer(PeekRenderer* renderer, SkCanvas* canvas, const PeekDraw& draw,
                      const PeekDraw* draws, size_t drawCount, const uint8_t* data, size_t size,
                      const PeekColorStop* stops, size_t stopCount, FrameResources& resources, int depth);

static bool drawRange(PeekRenderer* renderer, SkCanvas* canvas, const PeekDraw* draws,
                      size_t drawCount, size_t start, size_t count, const uint8_t* data, size_t size,
                      const PeekColorStop* stops, size_t stopCount, FrameResources& resources, int depth) {
    if (depth > 32 || start > drawCount || count > drawCount - start) return false;
    const size_t end = start + count;
    std::vector<int> groups;
    for (size_t i = start; i < end;) {
        const auto& draw = draws[i];
        if (draw.op == 7) {
            if (groups.empty()) return false;
            canvas->restoreToCount(groups.back());
            groups.pop_back();
            ++i;
            continue;
        }
        if (draw.op == 5 || draw.op == 6 || draw.op == 9) groups.push_back(canvas->getSaveCount());
        if (!drawLayer(renderer, canvas, draw, draws, drawCount, data, size, stops, stopCount, resources, depth))
            return false;
        ++i;
        if (draw.has_pattern) {
            if (draw.pattern_draws.offset != i || draw.pattern_draws.size > end - i) return false;
            i += draw.pattern_draws.size;
        }
    }
    return groups.empty();
}

static sk_sp<SkShader> patternShader(PeekRenderer* renderer, const PeekDraw& draw,
                                     const PeekDraw* draws, size_t drawCount,
                                     const uint8_t* data, size_t size,
                                     const PeekColorStop* stops, size_t stopCount,
                                     FrameResources& resources, int depth) {
    if (!draw.has_pattern || draw.pattern_width <= 0 || draw.pattern_height <= 0 ||
        !std::isfinite(draw.pattern_width) || !std::isfinite(draw.pattern_height) ||
        !inBounds(draw.pattern_draws, drawCount)) return nullptr;
    const auto tile = SkRect::MakeWH(draw.pattern_width, draw.pattern_height);
    SkPictureRecorder recorder;
    auto canvas = recorder.beginRecording(tile);
    if (!canvas || !drawRange(renderer, canvas, draws, drawCount, draw.pattern_draws.offset,
                              draw.pattern_draws.size, data, size, stops, stopCount, resources, depth + 1))
        return nullptr;
    auto picture = recorder.finishRecordingAsPicture();
    if (!picture) return nullptr;
    return picture->makeShader(SkTileMode::kRepeat, SkTileMode::kRepeat,
                               SkFilterMode::kLinear, nullptr, &tile);
}

static bool drawLayer(PeekRenderer* renderer, SkCanvas* canvas, const PeekDraw& draw,
                      const PeekDraw* draws, size_t drawCount, const uint8_t* data, size_t size,
                      const PeekColorStop* stops, size_t stopCount, FrameResources& resources, int depth) {
    if (!inBounds(draw.payload, size) || !inBounds(draw.paint_image, size) || !inBounds(draw.family, size) ||
        !inBounds(draw.font_features, size) || draw.font_features.size % 5 != 0 ||
        !inBounds(draw.stroke_dashes, size) || draw.stroke_dashes.size % 8 != 0) return false;
    if (draw.op == 5) {
        SkRect bounds;
        const SkRect* layerBounds = nullptr;
        if (draw.width > 0 && draw.height > 0) {
            const auto* m = draw.transform;
            const auto transform = SkMatrix::MakeAll(m[0], m[1], m[2], m[3], m[4], m[5], 0, 0, 1);
            bounds = transform.mapRect(SkRect::MakeWH(draw.width, draw.height));
            layerBounds = &bounds;
        }
        if (draw.mask_layer == 0 && draw.paint_blend == 0) {
            canvas->saveLayerAlpha(layerBounds, SkColorGetA(draw.argb));
        } else {
            SkPaint paint;
            paint.setAlpha(SkColorGetA(draw.argb));
            if (draw.mask_layer == 0) {
                if (!applyPaintBlend(paint, draw.paint_blend)) return false;
            } else if (draw.mask_layer == 1) paint.setBlendMode(SkBlendMode::kDstIn);
            else if (draw.mask_layer == 2) paint.setColorFilter(SkLumaColorFilter::Make());
            else return false;
            canvas->saveLayer(layerBounds, &paint);
        }
        return true;
    }
    if (draw.op == 11) {
        SkPaint paint;
        paint.setColor(draw.argb);
        canvas->drawPaint(paint);
        return true;
    }
    const auto* m = draw.transform;
    auto transform = SkMatrix::MakeAll(m[0], m[1], m[2], m[3], m[4], m[5], 0, 0, 1);
    if (draw.op == 9) return beginEffect(canvas, draw, transform);
    auto rect = SkRect::MakeWH(draw.width, draw.height);
    auto clipOutline = [&]() -> bool {
        const SkClipOp op = draw.clip_outside ? SkClipOp::kDifference : SkClipOp::kIntersect;
        if (draw.payload.size > 0) {
            SkPath path;
            if (!readPath(draw, data + draw.payload.offset, &path, resources)) return false;
            canvas->clipPath(path, op, true);
        } else if (draw.image_oval) {
            canvas->clipPath(ellipsePath(draw, rect), op, true);
        } else {
            PeekRectangleOutline(draw, rect, draw.radius).clip(canvas, op);
        }
        return true;
    };
    if (draw.op == 6) {
        canvas->save();
        auto previous = canvas->getLocalToDevice();
        canvas->concat(transform);
        if (!clipOutline()) return false;
        canvas->setMatrix(previous);
        return true;
    }
    SkAutoCanvasRestore restore(canvas, true);
    canvas->concat(transform);
    if (draw.op == 13) {
        // OpenPencil canvas/effects.ts, MIT (design/LICENSE). Noise uses
        // reproducible local-space samples and one un-antialiased pixel per hit.
        SkPaint paint;
        paint.setAntiAlias(false);
        for (double y = 0; y < draw.height; y += draw.noise_step) {
            for (double x = 0; x < draw.width; x += draw.noise_step) {
                const double seed = (x + 1) * 73856093.0 + (y + 1) * 19349663.0;
                const double hash = std::sin(seed * 12.9898) * 43758.5453;
                const double value = hash - std::floor(hash);
                if (value > draw.noise_density) continue;
                const float alpha = std::clamp(draw.noise_color[3] * (0.35 + value * 0.65), 0.0, 1.0);
                paint.setColor4f({draw.noise_color[0], draw.noise_color[1], draw.noise_color[2], alpha});
                canvas->drawRect(SkRect::MakeLTRB(x, y, std::min(x + 1, double(draw.width)),
                                                  std::min(y + 1, double(draw.height))), paint);
            }
        }
        return true;
    }
    if (draw.op == 10) return drawShadowShape(canvas, draw);
    if (draw.op == 12) {
        // 仅在当前节点轮廓内合成当前 Skia 图层已有的像素。
        if (!clipOutline()) return false;
        auto filter = SkImageFilters::Blur(draw.effect_sigma, draw.effect_sigma, SkTileMode::kClamp, nullptr);
        canvas->saveLayer(SkCanvas::SaveLayerRec(&rect, nullptr, filter.get(), 0));
        canvas->restore();
        return true;
    }
    float radius = draw.radius;
    SkPaint paint;
    if (!applyPaintBlend(paint, draw.paint_blend)) return false;
    paint.setColor(draw.argb);
    paint.setAntiAlias(draw.hard_coverage == 0);
    if (draw.gradient) {
        if (rect.isEmpty()) return true;
        if (!inBounds(draw.gradient_stops, stopCount) || draw.gradient_stops.size < 2 ||
                draw.gradient_stops.size > 512) return false;
        auto shader = gradientShader(draw, stops + draw.gradient_stops.offset);
        if (!shader) return false;
        paint.setShader(std::move(shader));
    }
    if (draw.paint_image.size) {
        if (rect.isEmpty() || !applyImageShader(paint, draw, draw.paint_image, data, rect, resources))
            return rect.isEmpty();
    }
    if (draw.has_pattern) {
        if (draw.gradient || draw.paint_image.size || (draw.op != 1 && draw.op != 2 && draw.op != 4 && draw.op != 8)) return false;
        auto shader = patternShader(renderer, draw, draws, drawCount, data, size, stops, stopCount,
                                    resources, depth);
        if (!shader) return false;
        paint.setShader(std::move(shader));
    }
    if (draw.stroke_width > 0) {
        paint.setStrokeWidth(draw.stroke_width);
        paint.setStyle(SkPaint::kStroke_Style);
        if (draw.stroke_cap == 1) paint.setStrokeCap(SkPaint::kRound_Cap);
        if (draw.stroke_cap == 2) paint.setStrokeCap(SkPaint::kSquare_Cap);
        if (draw.stroke_join == 1) paint.setStrokeJoin(SkPaint::kRound_Join);
        if (draw.stroke_join == 2) paint.setStrokeJoin(SkPaint::kBevel_Join);
        if (draw.has_stroke_miter_limit) paint.setStrokeMiter(draw.stroke_miter_limit);
    }
    std::vector<float> dashes;
    if (draw.stroke_dashes.size > 0) {
        dashes.reserve(draw.stroke_dashes.size / 4);
        for (size_t i = draw.stroke_dashes.offset; i < draw.stroke_dashes.offset + draw.stroke_dashes.size; i += 4) {
            uint32_t bits = 0;
            for (int j = 0; j < 4; ++j) bits |= static_cast<uint32_t>(data[i + j]) << (8 * j);
            dashes.push_back(std::bit_cast<float>(bits));
        }
    }
    if ((draw.op == 1 && (draw.has_stroke_sides || !dashes.empty())) || draw.fitted_line) {
        if (dashes.empty() && !draw.fitted_line) paint.setStyle(SkPaint::kFill_Style);
        return peekDrawFittedStroke(canvas, draw, paint, dashes);
    }
    if (draw.stroke_width > 0) {
        if (!dashes.empty()) {
            auto effect = SkDashPathEffect::Make(dashes, 0);
            if (!effect) return false;
            paint.setPathEffect(std::move(effect));
        }
        if (draw.stroke_align != 0 && (draw.op == 1 || draw.op == 2)) {
            auto side = draw.stroke_align == 1 ? SkClipOp::kIntersect : SkClipOp::kDifference;
            if (draw.op == 1) PeekRectangleOutline(draw, rect, radius).clip(canvas, side);
            else canvas->clipPath(ellipsePath(draw, rect), side, true);
            paint.setStrokeWidth(draw.stroke_width * 2);
        }
    }
    switch (draw.op) {
        case 1: {
            if (draw.has_decoration_bounds) {
                const float* b = draw.decoration_bounds;
                return peekPaintDecoration(canvas, SkRect::MakeXYWH(b[0], b[1], b[2], b[3]), draw.decoration_paint.pattern, paint);
            }
            if (draw.decoration_paint.pattern) return peekPaintDecoration(canvas, rect, draw.decoration_paint.pattern, paint);
            const PeekRectangleOutline outline(draw, rect, radius);
            outline.draw(canvas, paint);
            return true;
        }
        case 2:
            drawEllipse(canvas, draw, rect, paint);
            return true;
        case 3:
            return draw.payload.size > 0 && drawImage(canvas, draw, data, rect, resources);
        case 4:
            return drawText(renderer, canvas, draw, data, size,
                            draw.gradient || draw.paint_image.size || draw.has_pattern ? &paint : nullptr);
        case 8: {
            SkPath path;
            if (draw.payload.size == 0 || !readPath(draw, data + draw.payload.offset, &path, resources)) return false;
            canvas->drawPath(path, paint);
            return true;
        }
        default:
            return false;
    }
}

static sk_sp<SkData> encodeRaster(SkImage* image, uint32_t format) {
    if (format == 1) {
        SkPngEncoder::Options options;
        options.fZLibLevel = 3;
        return SkPngEncoder::Encode(nullptr, image, options);
    }
    if (format == 2 || format == 4) {
        SkJpegEncoder::Options options;
        options.fQuality = format == 4 ? 85 : 90;
        return SkJpegEncoder::Encode(nullptr, image, options);
    }
    if (format == 3) {
        SkWebpEncoder::Options options;
        options.fQuality = 90;
        return SkWebpEncoder::Encode(nullptr, image, options);
    }
    return nullptr;
}

static int rasterizeEmoji(PeekRenderer* renderer, const char* utf8, size_t length, sk_sp<SkImage>* output) {
    if (!renderer || !utf8 || !length || length > 128 || !output) return 0;
    const char* family = "Noto Color Emoji";
    auto faces = renderer->manager->matchFamily(family);
    if (!faces || faces->count() == 0) return -1;
    constexpr int size = 160;
    text::TextStyle style;
    style.setFontFamilies({SkString(family)});
    style.setFontSize(size);
    style.setColor(SK_ColorBLACK);
    text::ParagraphStyle paragraphStyle;
    paragraphStyle.setTextStyle(style);
    auto fonts = sk_make_sp<text::FontCollection>();
    fonts->setAssetFontManager(renderer->manager);
    fonts->disableFontFallback();
    auto builder = text::ParagraphBuilder::make(paragraphStyle, fonts, renderer->unicode);
    if (!builder) return 0;
    builder->pushStyle(style);
    builder->addText(utf8, length);
    builder->pop();
    auto paragraph = builder->Build();
    if (!paragraph) return 0;
    paragraph->layout(size * 4);
    const float advance = paragraph->getMaxIntrinsicWidth();
    if (paragraph->unresolvedGlyphs() != 0) return -2;
    if (!std::isfinite(advance) || advance <= 0) return -3;
    const float scale = size / advance;
    auto surface = SkSurfaces::Raster(SkImageInfo::MakeN32Premul(size, size));
    if (!surface) return 0;
    auto canvas = surface->getCanvas();
    canvas->clear(SK_ColorTRANSPARENT);
    canvas->translate(0, (size - paragraph->getHeight() * scale) / 2);
    canvas->scale(scale, scale);
    paragraph->paint(canvas, 0, 0);
    *output = surface->makeImageSnapshot();
    return *output ? 1 : 0;
}

int peek_emoji_image(PeekRenderer* renderer, const char* utf8, size_t length, PeekPNG* output) {
    try {
        if (!output) return 0;
        sk_sp<SkImage> image;
        int status = rasterizeEmoji(renderer, utf8, length, &image);
        if (status != 1) return status;
        auto bytes = image ? encodeRaster(image.get(),1) : nullptr;
        if (!bytes || !bytes->size()) return 0;
        auto copy = static_cast<uint8_t*>(std::malloc(bytes->size()));
        if (!copy) return 0;
        std::memcpy(copy, bytes->data(), bytes->size());
        output->data=copy;
        output->size=bytes->size();
        return 1;
    } catch (...) {
        return 0;
    }
}

int peek_render_raster(PeekRenderer* renderer, uint32_t format, int sampling, int width, int height, uint32_t background,
                    const PeekDraw* draws, size_t count, const uint8_t* data, size_t size,
                    const PeekColorStop* stops, size_t stopCount, PeekPNG* output) {
    try {
        if (sampling != 1 && sampling != 2) return 0;
        auto surface = SkSurfaces::Raster(SkImageInfo::MakeN32Premul(width * sampling, height * sampling));
        if (!surface) return 0;
        auto canvas = surface->getCanvas();
        canvas->clear(background);
        canvas->scale(sampling, sampling);
        FrameResources resources;
        if (!drawRange(renderer, canvas, draws, count, 0, count, data, size, stops, stopCount, resources, 0)) return 0;
        auto image = surface->makeImageSnapshot();
        if (!image) return 0;
        if (sampling == 2) {
            auto downsampled = SkSurfaces::Raster(SkImageInfo::MakeN32Premul(width, height));
            if (!downsampled) return 0;
            auto target = downsampled->getCanvas();
            target->clear(SK_ColorTRANSPARENT);
            target->drawImageRect(image, SkRect::MakeWH(width, height),
                                  SkSamplingOptions(SkFilterMode::kLinear, SkMipmapMode::kNone), nullptr);
            image = downsampled->makeImageSnapshot();
            if (!image) return 0;
        }
        auto encoded = encodeRaster(image.get(), format);
        if (!encoded || encoded->size() == 0) return 0;
        auto copy = static_cast<uint8_t*>(std::malloc(encoded->size()));
        if (!copy) return 0;
        std::memcpy(copy, encoded->data(), encoded->size());
        output->data = copy;
        output->size = encoded->size();
        return 1;
    } catch (...) {
        return 0;
    }
}

static void apply_flex_limits(YGNodeRef node, const PeekFlexLimits& limits) {
    YGNodeStyleSetMinWidth(node, limits.min_width);
    YGNodeStyleSetMinHeight(node, limits.min_height);
    YGNodeStyleSetMaxWidth(node, limits.max_width);
    YGNodeStyleSetMaxHeight(node, limits.max_height);
}

int peek_calculate_flex(const PeekFlexFrame* frame, const PeekFlexItem* items, size_t count,
                        PeekLayout* container, PeekLayout* result) {
    try {
        auto config = std::unique_ptr<YGConfig, decltype(&YGConfigFree)>(YGConfigNew(), &YGConfigFree);
        if (!config) return 0;
        YGConfigSetPointScaleFactor(config.get(), 0);
        auto root = std::unique_ptr<YGNode, decltype(&YGNodeFreeRecursive)>(YGNodeNewWithConfig(config.get()), &YGNodeFreeRecursive);
        if (!root) return 0;
        YGNodeStyleSetFlexDirection(root.get(), frame->direction == 1 ? YGFlexDirectionRow : YGFlexDirectionColumn);
        const YGJustify justify[] = {YGJustifyFlexStart, YGJustifyCenter, YGJustifyFlexEnd, YGJustifySpaceBetween, YGJustifySpaceEvenly};
        const YGAlign align[] = {YGAlignFlexStart, YGAlignCenter, YGAlignFlexEnd, YGAlignStretch, YGAlignBaseline};
        if (frame->justify >= 5 || frame->align >= 5) return 0;
        YGNodeStyleSetJustifyContent(root.get(), justify[frame->justify]);
        YGNodeStyleSetAlignItems(root.get(), align[frame->align]);
        if (!frame->hug_width) YGNodeStyleSetWidth(root.get(), frame->width);
        if (!frame->hug_height) YGNodeStyleSetHeight(root.get(), frame->height);
        apply_flex_limits(root.get(), frame->limits);
        if (frame->wrap) {
            YGNodeStyleSetFlexWrap(root.get(), YGWrapWrap);
            if (frame->distribute_lines) YGNodeStyleSetAlignContent(root.get(), YGAlignSpaceBetween);
        }
        YGNodeStyleSetGap(root.get(), frame->direction == 1 ? YGGutterColumn : YGGutterRow, frame->gap);
        YGNodeStyleSetGap(root.get(), frame->direction == 1 ? YGGutterRow : YGGutterColumn, frame->cross_gap);
        const YGEdge edges[] = {YGEdgeTop, YGEdgeRight, YGEdgeBottom, YGEdgeLeft};
        for (size_t i = 0; i < 4; i++) {
            YGNodeStyleSetPadding(root.get(), edges[i], frame->padding[i]);
        }
        for (size_t i = 0; i < count; i++) {
            auto item = std::unique_ptr<YGNode, decltype(&YGNodeFree)>(YGNodeNewWithConfig(config.get()), &YGNodeFree);
            if (!item) return 0;
            if (!items[i].auto_width && (!items[i].stretch || frame->direction == 1)) {
                YGNodeStyleSetWidth(item.get(), items[i].width);
            }
            if (!items[i].auto_height && (!items[i].stretch || frame->direction != 1)) {
                YGNodeStyleSetHeight(item.get(), items[i].height);
            }
            if (items[i].aspect_ratio > 0) YGNodeStyleSetAspectRatio(item.get(), items[i].aspect_ratio);
            apply_flex_limits(item.get(), items[i].limits);
            if (items[i].align_self > 5) return 0;
            if (items[i].align_self) {
                YGNodeStyleSetAlignSelf(item.get(), align[items[i].align_self - 1]);
            }
            YGNodeStyleSetFlexGrow(item.get(), items[i].grow);
            YGNodeInsertChild(root.get(), item.get(), i);
            item.release();
        }
        YGNodeCalculateLayout(root.get(), frame->hug_width ? YGUndefined : frame->width,
                              frame->hug_height ? YGUndefined : frame->height,
                              frame->rtl ? YGDirectionRTL : YGDirectionLTR);
        *container = {YGNodeLayoutGetLeft(root.get()), YGNodeLayoutGetTop(root.get()),
                      YGNodeLayoutGetWidth(root.get()), YGNodeLayoutGetHeight(root.get())};
        for (size_t i = 0; i < count; i++) {
            auto child = YGNodeGetChild(root.get(), i);
            result[i] = {YGNodeLayoutGetLeft(child), YGNodeLayoutGetTop(child),
                         YGNodeLayoutGetWidth(child), YGNodeLayoutGetHeight(child)};
        }
        return 1;
    } catch (...) {
        return 0;
    }
}
