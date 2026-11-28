// actor4.cpp - 安装期纯美术 4x xBRZ 桥（64-bit Windows DLL，与游戏 ABI 无关）
//
// 导出（名字与签名固定）：
//   extern "C" __declspec(dllexport)
//   int qqt_actor4(unsigned mode, unsigned w, unsigned h,
//                  const unsigned char* native, size_t n,
//                  unsigned char* out, size_t cap) noexcept;
//
// 输入 native 是紧凑 DIMG 帧 plane（无文件头、无逐行填充），n 是这段平面的字节数：
//   mode 1 : w*h 个小端 RGB565（2 字节/像素），alpha 补 255
//   mode 3 : w*h 个小端 RGB565，紧接 w*h 字节 alpha 整面
//   mode 8 : w*h 个原生 BGRA（4 字节/像素）
//   mode 16: w*h 个紧凑 BGR（3 字节/像素），alpha 补 255
// 只需要 n 不少于该模式的平面字节数；超出部分不读（调用方可以传更大的帧缓冲区）。
// 输出 out 是 4w * 4h 个 BGRA 字节（裸像素，不含 QTHDPIX1 之类头部），
// 因此 cap 必须 >= (4w * 4h) * 4 = 64 * w * h 字节。native 与 out 可以重叠：
// 输入总是先解码进内部副本，之后才写 out。
//
// 逐字节对齐以下既有产物，不新增像素规则：
//   src/scripts/build-character-xbrz-hd.py 的 decode_bgra()（mode 3 的 alpha 语义）
//   src/scripts/art-upscale-xbrz/xbrz_raw_batch.cpp（同一 xbrz::scale 调用与 A==0 清零）
//
// 返回码：
//   0 成功
//   1 参数非法（空指针、零尺寸、未知 mode、输入字节不足）
//   2 尺寸/容量溢出或超界（同 xbrz_raw_batch.cpp 的 kMaxPixels / kMaxSide）
//   3 out 容量不足
//   4 底层（xbrz / STL）异常
//
// 本文件只做 pure 计算，不做任何 IO；仅目标 Windows x64（小端）。
#include "xbrz.h"

#include <stddef.h> // 导出签名使用全局 size_t
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <vector>

#if !defined(_WIN32)
#  define __declspec(x) __attribute__((visibility("default"))) // 仅便于非 Windows 语法检查
#endif

namespace {

constexpr std::size_t kFactor = 4;
constexpr std::size_t kMaxPixels = 64u * 1024u * 1024u; // 与 xbrz_raw_batch.cpp 一致
constexpr std::size_t kMaxSide = 32768u;

static_assert(sizeof(std::uint32_t) == 4, "ARGB 像素按 4 字节原样交给 xBRZ");

// 按 B,G,R,A 字节写入；小端下等价于 0xAARRGGBB，即 xbrz::ColorFormat::ARGB 的布局。
inline void storeBgra(unsigned char* p, unsigned b, unsigned g, unsigned r, unsigned a) {
    p[0] = static_cast<unsigned char>(b & 0xffu);
    p[1] = static_cast<unsigned char>(g & 0xffu);
    p[2] = static_cast<unsigned char>(r & 0xffu);
    p[3] = static_cast<unsigned char>(a & 0xffu);
}

// RGB565 -> 8bit，位复制扩展，与 decode_bgra() 的 r5<<3|r5>>2 / g6<<2|g6>>4 完全一致。
inline void expand565(unsigned v, unsigned* r, unsigned* g, unsigned* b) {
    const unsigned r5 = (v >> 11) & 31u;
    const unsigned g6 = (v >> 5) & 63u;
    const unsigned b5 = v & 31u;
    *r = (r5 << 3) | (r5 >> 2);
    *g = (g6 << 2) | (g6 >> 4);
    *b = (b5 << 3) | (b5 >> 2);
}

// mode 3 的 alpha 整面：原语义是 0..32（32 表示不透明），
// decode_bgra() 用 raw*255//32 再 min(255)，此处逐字节照搬。
inline unsigned alpha32To8(unsigned raw) {
    const unsigned v = (raw * 255u) / 32u;
    return v < 255u ? v : 255u;
}

std::size_t planeBytes(unsigned mode, std::size_t pixels) {
    switch (mode) {
        case 1:  return pixels * 2;
        case 3:  return pixels * 3; // 565 面 + alpha 整面
        case 8:  return pixels * 4;
        case 16: return pixels * 3;
        default: return 0;
    }
}

// 解码成 xBRZ 输入（每个 uint32_t 为 B,G,R,A 字节序）。
void decodeInto(unsigned mode, const unsigned char* native, std::vector<std::uint32_t>& src) {
    const std::size_t pixels = src.size();
    unsigned char* bytes = reinterpret_cast<unsigned char*>(src.data());
    if (mode == 1 || mode == 3) {
        const unsigned char* alpha = (mode == 3) ? native + pixels * 2 : nullptr;
        for (std::size_t i = 0; i < pixels; ++i) {
            const unsigned v = static_cast<unsigned>(native[i * 2]) |
                               (static_cast<unsigned>(native[i * 2 + 1]) << 8);
            unsigned r = 0, g = 0, b = 0;
            expand565(v, &r, &g, &b);
            const unsigned a = alpha ? alpha32To8(alpha[i]) : 255u;
            storeBgra(bytes + i * 4, b, g, r, a);
        }
        return;
    }
    if (mode == 8) {
        std::memcpy(bytes, native, pixels * 4); // 原生 BGRA 直接透传
        return;
    }
    // mode 16：紧凑 BGR，alpha 补 255
    for (std::size_t i = 0; i < pixels; ++i) {
        const unsigned char* p = native + i * 3;
        storeBgra(bytes + i * 4, p[0], p[1], p[2], 255u);
    }
}

} // namespace

extern "C" __declspec(dllexport) int qqt_actor4(unsigned mode, unsigned w, unsigned h,
                                                const unsigned char* native, size_t n,
                                                unsigned char* out, size_t cap) noexcept {
    if (native == nullptr || out == nullptr || w == 0u || h == 0u) return 1;
    if (mode != 1 && mode != 3 && mode != 8 && mode != 16) return 1;

    // 尺寸边界：单边、总像素、4 倍后像素都不得越界或溢出。
    const std::size_t width = w;
    const std::size_t height = h;
    if (width > kMaxSide || height > kMaxSide) return 2;
    if (width * kFactor > kMaxSide || height * kFactor > kMaxSide) return 2;

    const std::size_t pixels = width * height;
    if (pixels / width != height || pixels > kMaxPixels) return 2;

    const std::size_t outPixels = pixels * kFactor * kFactor;
    if (outPixels / (kFactor * kFactor) != pixels || outPixels > kMaxPixels) return 2;
    const std::size_t outBytes = outPixels * sizeof(std::uint32_t);
    if (outBytes / sizeof(std::uint32_t) != outPixels) return 2;

    const std::size_t want = planeBytes(mode, pixels);
    if (want == 0 || n < want) return 1;
    if (cap < outBytes) return 3;

    try {
        std::vector<std::uint32_t> src(pixels);
        decodeInto(mode, native, src);

        // xbrz 会在目标缓冲区尾部借用 srcWidth 字节做预处理临时区，
        // 正常 4w*4h 的 dst 空间已足够；先用对齐指针直写 out，未对齐时再中转一次。
        std::vector<std::uint32_t> staging;
        std::uint32_t* dst = nullptr;
        if (reinterpret_cast<std::uintptr_t>(out) % alignof(std::uint32_t) == 0) {
            dst = reinterpret_cast<std::uint32_t*>(out);
        } else {
            staging.resize(outPixels);
            dst = staging.data();
        }

        // 上游 xBRZ 原样调用：因子 4、ARGB、不切片。
        xbrz::scale(kFactor, src.data(), dst, static_cast<int>(width),
                    static_cast<int>(height), xbrz::ColorFormat::ARGB);

        // 与 xbrz_raw_batch.cpp 的输出阶段一致：A==0 的像素整像素写 0（RGB 清零）。
        for (std::size_t i = 0; i < outPixels; ++i) {
            if ((dst[i] >> 24) == 0u) dst[i] = 0u;
        }

        if (!staging.empty()) std::memcpy(out, staging.data(), outBytes);
        return 0;
    } catch (...) {
        return 4;
    }
}
