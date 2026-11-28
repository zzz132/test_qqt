// Raw-byte bridge for upstream xBRZ (atheros/xbrzscale @ a2d8dce723e8).
// File format: <u32 LE width><u32 LE height><width*height u32 LE ARGB>.
// ARGB here means 0xAARRGGBB, i.e. BGRA byte order on little-endian hosts.
// Usage: xbrz-raw.exe <factor 2..6> <ascii-relative-in.raw> <ascii-relative-out.raw>
// Does not modify the algorithm; only validates sizes and calls xbrz::scale.
#include "xbrz.h"

#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>

namespace {

bool asciiRelative(const char* s) {
    const size_t n = std::strlen(s);
    if (n == 0 || n > 512) return false;
    if (s[0] == '/' || s[0] == '\\' || std::strstr(s, "..") != nullptr) return false;
    for (size_t i = 0; i < n; ++i) {
        const unsigned char c = static_cast<unsigned char>(s[i]);
        if (c >= 0x80 || c == ':' || c < 0x20) return false;
    }
    return true;
}

uint32_t le32(const unsigned char* p) {
    return static_cast<uint32_t>(p[0]) | (static_cast<uint32_t>(p[1]) << 8) |
           (static_cast<uint32_t>(p[2]) << 16) | (static_cast<uint32_t>(p[3]) << 24);
}

void putLe32(unsigned char* p, uint32_t v) {
    p[0] = static_cast<unsigned char>(v & 0xff);         p[1] = static_cast<unsigned char>((v >> 8) & 0xff);
    p[2] = static_cast<unsigned char>((v >> 16) & 0xff); p[3] = static_cast<unsigned char>((v >> 24) & 0xff);
}

bool readExact(std::FILE* f, void* buf, size_t bytes) { return std::fread(buf, 1, bytes, f) == bytes; }
bool writeExact(std::FILE* f, const void* buf, size_t bytes) { return std::fwrite(buf, 1, bytes, f) == bytes; }

} // namespace

int main(int argc, char** argv) {
    if (argc != 4) {
        std::fprintf(stderr, "usage: xbrz-raw.exe <factor 2..6> <in.raw> <out.raw>\n");
        return 1;
    }
    char* end = nullptr;
    const long factorLong = std::strtol(argv[1], &end, 10);
    if (end == argv[1] || *end != '\0' || factorLong < 2 || factorLong > xbrz::SCALE_FACTOR_MAX) {
        std::fprintf(stderr, "error: factor must be integer 2..%d\n", xbrz::SCALE_FACTOR_MAX);
        return 2;
    }
    if (!asciiRelative(argv[2]) || !asciiRelative(argv[3])) {
        std::fprintf(stderr, "error: paths must be ASCII relative names without '..'\n");
        return 2;
    }

    std::FILE* in = std::fopen(argv[2], "rb");
    if (!in) { std::fprintf(stderr, "error: cannot open input %s\n", argv[2]); return 3; }
    unsigned char header[8];
    if (!readExact(in, header, 8)) { std::fclose(in); std::fprintf(stderr, "error: short header\n"); return 3; }
    const uint32_t width = le32(header), height = le32(header + 4);
    const size_t factor = static_cast<size_t>(factorLong);
    const size_t kMaxPixels = 64u * 1024u * 1024u;
    if (width == 0 || height == 0 || width > 32768u || height > 32768u) {
        std::fclose(in); std::fprintf(stderr, "error: bad dimensions\n"); return 3;
    }
    const size_t pixels = static_cast<size_t>(width) * static_cast<size_t>(height);
    const size_t outPixels = pixels * factor * factor;
    if (pixels > kMaxPixels || pixels / static_cast<size_t>(width) != static_cast<size_t>(height) ||
        outPixels / factor / factor != pixels || outPixels > kMaxPixels ||
        width * factor > 32768u || height * factor > 32768u) {
        std::fclose(in); std::fprintf(stderr, "error: dimensions/factor overflow the accepted range\n"); return 3;
    }
    std::vector<uint32_t> src(pixels), dst(outPixels);
    if (!readExact(in, src.data(), pixels * sizeof(uint32_t))) {
        std::fclose(in); std::fprintf(stderr, "error: truncated pixel data\n"); return 3;
    }
    unsigned char extra = 0;
    const bool trailing = std::fread(&extra, 1, 1, in) == 1;
    std::fclose(in);
    if (trailing) { std::fprintf(stderr, "error: trailing bytes after pixel data\n"); return 3; }

    xbrz::scale(factor, src.data(), dst.data(), static_cast<int>(width), static_cast<int>(height),
                xbrz::ColorFormat::ARGB);

    std::FILE* out = std::fopen(argv[3], "wb");
    if (!out) { std::fprintf(stderr, "error: cannot open output %s\n", argv[3]); return 5; }
    unsigned char outHeader[8];
    putLe32(outHeader, width * static_cast<uint32_t>(factor));
    putLe32(outHeader + 4, height * static_cast<uint32_t>(factor));
    const bool ok = writeExact(out, outHeader, 8) && writeExact(out, dst.data(), outPixels * sizeof(uint32_t));
    if (std::fclose(out) != 0 || !ok) { std::fprintf(stderr, "error: write failed\n"); return 5; }
    std::printf("OK %u %u x%lu -> %u %u\n", width, height, static_cast<unsigned long>(factor),
                width * static_cast<uint32_t>(factor), height * static_cast<uint32_t>(factor));
    return 0;
}
