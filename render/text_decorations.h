#ifndef PEEK_FIG_TEXT_DECORATIONS_H
#define PEEK_FIG_TEXT_DECORATIONS_H

#include "bridge.h"
#include "include/core/SkCanvas.h"
#include "modules/skparagraph/include/Paragraph.h"

#include <vector>

bool peekCustomDecoration(const PeekDecoration&);
bool peekPaintDecoration(SkCanvas*, const SkRect&, unsigned pattern, SkPaint);
bool peekDrawLiveDecorations(SkCanvas*, skia::textlayout::Paragraph&, float y,
                             const std::vector<PeekTextRun>&, const SkPaint* foreground);

#endif
