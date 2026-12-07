#ifndef PEEK_FIG_CORNERS_H
#define PEEK_FIG_CORNERS_H

#include "bridge.h"
#include "include/core/SkCanvas.h"
#include "include/core/SkPath.h"
#include "include/core/SkRRect.h"

class PeekRectangleOutline {
public:
    PeekRectangleOutline(const PeekDraw&, const SkRect&, float radius);
    void draw(SkCanvas*, const SkPaint&) const;
    SkPath asPath() const;
    void clip(SkCanvas*, SkClipOp = SkClipOp::kIntersect) const;

private:
    SkPath path;
    SkRRect rrect;
};

#endif
