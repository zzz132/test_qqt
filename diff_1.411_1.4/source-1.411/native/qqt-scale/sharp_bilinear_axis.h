#pragma once
#include <cstdint>

namespace QqtSharp {
struct Samples { float first,second; };
inline Samples AxisSamples(unsigned index,unsigned sourceCount,unsigned targetCount) {
    if (!sourceCount || !targetCount || index >= targetCount || uint64_t(sourceCount)>2ull*targetCount) return {.5f,.5f};
    const uint64_t left=uint64_t(index)*sourceCount;
    const uint64_t whole=left/targetCount, denominator=uint64_t(targetCount)*2;
    const uint64_t start=(left%targetCount)*2;
    // A half footprint spans at most two source texels. Linear interpolation
    // at this coordinate is their exact weighted coverage.
    const auto location=[&](uint64_t offset,uint64_t width) {
        const uint64_t texel=whole+offset/denominator;
        if (texel>=sourceCount-1) return float(sourceCount)-.5f;
        const uint64_t end=(offset%denominator)+width;
        const float weight=end>denominator?float(double(end-denominator)/double(width)):0.0f;
        return float(texel)+.5f+weight;
    };
    if (sourceCount<=targetCount) {
        const float point=location(start,uint64_t(sourceCount)*2);
        return {point,point};
    }
    return {location(start,sourceCount),location(start+sourceCount,sourceCount)};
}
}
