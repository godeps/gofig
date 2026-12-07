#ifndef PEEK_FIG_NAMED_FONT_AXES_H
#define PEEK_FIG_NAMED_FONT_AXES_H

#include "include/core/SkFontMgr.h"
#include "include/core/SkStream.h"
#include "include/core/SkTypeface.h"
#include <map>
#include <string>
#include <vector>

// FreeType exposes an OpenType named instance through the high 16 bits of the
// collection index. A family/style match alone can still return the font's default
// variation position, even when its CSS weight matches the request.
class PeekNamedFontAxes {
    using Coordinates = std::vector<SkFontArguments::VariationPosition::Coordinate>;
    std::map<std::pair<SkTypefaceID, std::string>, Coordinates> cache;

public:
    const Coordinates* find(const SkFontMgr& manager, const SkTypeface& face, const std::string& postscript) {
        auto key = std::make_pair(face.uniqueID(), postscript);
        auto found = cache.find(key);
        if (found != cache.end()) return &found->second;
        if (postscript.empty() || postscript.size() > 255 || postscript.find(char(0)) != std::string::npos) return nullptr;

        sk_sp<SkTypeface> named;
        const SkTypeface* selected = &face;
        SkString name;
        auto table = SkSetFourByteTag('f', 'v', 'a', 'r');
        if (face.getTableSize(table) != 0) {
            uint8_t header[16];
            if (face.getTableData(table, 0, sizeof(header), header) != sizeof(header)) return nullptr;
            int instances = (header[12] << 8) | header[13];
            if (instances > 4096) return nullptr;
            int index = 0;
            auto stream = face.openStream(&index);
            if (!stream) return nullptr;
            for (int i = 1; i <= instances; ++i) {
                auto next = manager.makeFromStream(stream->duplicate(), (index & 0xffff) | (i << 16));
                if (next && next->getPostScriptName(&name) && name.equals(postscript.c_str())) {
                    named = std::move(next);
                    selected = named.get();
                    break;
                }
            }
        }
        if (!named) {
            if (!face.getPostScriptName(&name) || !name.equals(postscript.c_str())) return nullptr;
        }
        int count = selected->getVariationDesignPosition({});
        if (count < 0 || count > 256) return nullptr;
        Coordinates axes(count);
        if (count && selected->getVariationDesignPosition(axes) != count) return nullptr;
        if (cache.size() >= 4096) cache.clear();
        return &cache.emplace(std::move(key), std::move(axes)).first->second;
    }
};
#endif
