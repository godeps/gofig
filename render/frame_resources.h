#pragma once

#include "include/core/SkImage.h"
#include "include/core/SkPath.h"

#include <cstddef>
#include <cstdint>
#include <unordered_map>

// Each frame has its own backing store. The encoded-span offset has no meaning
// in another frame. Limit both retained decoded data and work after eviction.
struct FrameResources {
    std::unordered_map<uint64_t, sk_sp<SkImage>> images;
    std::unordered_map<uint64_t, SkPath> paths;

    static uint64_t key(uint32_t offset, uint32_t size, bool variant) {
        // Offsets and counts both fit the frame's 160 MiB wire limit.
        return (uint64_t(offset) << 32) | (uint64_t(size) << 1) | variant;
    }

    bool chargeDecode(size_t bytes) {
        constexpr size_t limit = 160u << 20;
        if (bytes > limit - decodedInput) return false;
        decodedInput += bytes;
        return true;
    }

    bool retain(size_t bytes) {
        constexpr size_t limit = 64u << 20;
        if (bytes > limit) return false;
        if (bytes > limit - retained) {
            images.clear();
            paths.clear();
            retained = 0;
        }
        retained += bytes;
        return true;
    }

private:
    size_t retained = 0;
    size_t decodedInput = 0;
};
