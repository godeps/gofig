#ifndef PEEK_FIG_STROKE_H
#define PEEK_FIG_STROKE_H

#include "bridge.h"
#include "include/core/SkCanvas.h"

#include <vector>

bool peekDrawFittedStroke(SkCanvas*, const PeekDraw&, const SkPaint&, const std::vector<float>&);

#endif
