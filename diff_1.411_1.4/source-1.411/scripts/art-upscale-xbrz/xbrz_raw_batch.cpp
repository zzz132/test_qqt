// Batch raw-byte bridge for pinned upstream xBRZ (atheros/xbrzscale @ a2d8dce723e8).
//
// One process handles an ASCII job list so ~40k unique native planes do not pay
// a process start each. Each line is: <ascii-relative-in.raw> <ascii-relative-out.bin>
// Input:  <u32 LE w><u32 LE h><w*h u32 LE ARGB> (BGRA byte order on little endian).
// Output: "QTHDPIX1"<u32 LE 4w><u32 LE 4h><4w*4h u32 LE BGRA>
// The output stage zeroes RGB only where A==0 and reports how many pixels changed;
// visible RGBA bytes are untouched. Upstream xBRZ is called unchanged at factor 4
// with ColorFormat::ARGB.
//
// Usage: xbrz-raw-batch.exe <ascii-relative-job-list.txt>
// cwd must be the independent build/work directory; the job file names are
// resolved relative to it, never through a shell.
#include "xbrz.h"

#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <chrono>
#include <string>
#include <vector>

namespace {

constexpr size_t kFactor = 4;
constexpr size_t kMaxPixels = 64u * 1024u * 1024u;
constexpr size_t kMaxSide = 32768u;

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
    p[0] = static_cast<unsigned char>(v & 0xff);
    p[1] = static_cast<unsigned char>((v >> 8) & 0xff);
    p[2] = static_cast<unsigned char>((v >> 16) & 0xff);
    p[3] = static_cast<unsigned char>((v >> 24) & 0xff);
}

bool readExact(std::FILE* f, void* buf, size_t bytes) { return std::fread(buf, 1, bytes, f) == bytes; }
bool writeExact(std::FILE* f, const void* buf, size_t bytes) { return std::fwrite(buf, 1, bytes, f) == bytes; }

struct Job {
    std::string in;
    std::string out;
};

} // namespace

int main(int argc, char** argv) {
    if (argc != 2) {
        std::fprintf(stderr, "usage: xbrz-raw-batch.exe <job-list.txt>\n");
        return 1;
    }
    if (!asciiRelative(argv[1])) {
        std::fprintf(stderr, "error: job list must be an ASCII relative name without '..'\n");
        return 2;
    }
    std::FILE* list = std::fopen(argv[1], "rb");
    if (!list) {
        std::fprintf(stderr, "error: cannot open job list %s\n", argv[1]);
        return 2;
    }
    std::vector<Job> jobs;
    std::string line;
    int ch = 0;
    bool bad = false;
    while ((ch = std::fgetc(list)) != EOF) {
        if (ch == '\n') {
            if (!line.empty()) {
                const size_t space = line.find(' ');
                if (space == std::string::npos || space == 0 || space + 1 >= line.size()) {
                    std::fprintf(stderr, "error: malformed job line\n");
                    bad = true;
                    line.clear();
                    continue;
                }
                Job job;
                job.in = line.substr(0, space);
                job.out = line.substr(space + 1);
                if (!asciiRelative(job.in.c_str()) || !asciiRelative(job.out.c_str())) {
                    std::fprintf(stderr, "error: job path rejected by ASCII relative rule\n");
                    bad = true;
                    line.clear();
                    continue;
                }
                jobs.push_back(job);
            }
            line.clear();
            continue;
        }
        if (ch == '\r') continue;
        if (line.size() >= 1100) {
            std::fprintf(stderr, "error: job line too long\n");
            return 2;
        }
        line.push_back(static_cast<char>(ch));
    }
    std::fclose(list);
    if (!line.empty()) {
        std::fprintf(stderr, "error: unterminated final job line\n");
        return 2;
    }
    if (bad) return 2;

    const auto started = std::chrono::steady_clock::now();
    std::vector<uint32_t> src;
    std::vector<uint32_t> dst;
    size_t okCount = 0, errCount = 0;
    for (size_t index = 0; index < jobs.size(); ++index) {
        const Job& job = jobs[index];
        std::FILE* in = std::fopen(job.in.c_str(), "rb");
        if (!in) {
            std::printf("ERR\t%zu\tcannot-open-input\n", index);
            ++errCount;
            continue;
        }
        unsigned char header[8];
        if (!readExact(in, header, 8)) {
            std::fclose(in);
            std::printf("ERR\t%zu\tshort-input-header\n", index);
            ++errCount;
            continue;
        }
        const uint32_t width = le32(header), height = le32(header + 4);
        if (width == 0 || height == 0 || width > kMaxSide || height > kMaxSide) {
            std::fclose(in);
            std::printf("ERR\t%zu\tbad-dimensions\n", index);
            ++errCount;
            continue;
        }
        const size_t pixels = static_cast<size_t>(width) * static_cast<size_t>(height);
        const size_t outPixels = pixels * kFactor * kFactor;
        if (pixels > kMaxPixels || pixels / width != height ||
            outPixels / kFactor / kFactor != pixels || outPixels > kMaxPixels ||
            width * kFactor > kMaxSide || height * kFactor > kMaxSide) {
            std::fclose(in);
            std::printf("ERR\t%zu\tdimensions-overflow\n", index);
            ++errCount;
            continue;
        }
        src.resize(pixels);
        if (!readExact(in, src.data(), pixels * sizeof(uint32_t))) {
            std::fclose(in);
            std::printf("ERR\t%zu\ttruncated-pixels\n", index);
            ++errCount;
            continue;
        }
        unsigned char extra = 0;
        const bool trailing = std::fread(&extra, 1, 1, in) == 1;
        std::fclose(in);
        if (trailing) {
            std::printf("ERR\t%zu\ttrailing-input-bytes\n", index);
            ++errCount;
            continue;
        }
        dst.resize(outPixels);
        xbrz::scale(kFactor, src.data(), dst.data(), static_cast<int>(width), static_cast<int>(height),
                    xbrz::ColorFormat::ARGB);
        size_t zeroed = 0;
        for (size_t i = 0; i < outPixels; ++i) {
            if ((dst[i] >> 24) == 0) {
                if (dst[i] != 0) ++zeroed;
                dst[i] = 0;
            }
        }
        std::FILE* out = std::fopen(job.out.c_str(), "wb");
        if (!out) {
            std::printf("ERR\t%zu\tcannot-open-output\n", index);
            ++errCount;
            continue;
        }
        unsigned char outHeader[16];
        std::memcpy(outHeader, "QTHDPIX1", 8);
        putLe32(outHeader + 8, width * static_cast<uint32_t>(kFactor));
        putLe32(outHeader + 12, height * static_cast<uint32_t>(kFactor));
        const bool wrote = writeExact(out, outHeader, 16) &&
                           writeExact(out, dst.data(), outPixels * sizeof(uint32_t));
        const bool closed = std::fclose(out) == 0;
        if (!wrote || !closed) {
            std::printf("ERR\t%zu\twrite-failed\n", index);
            ++errCount;
            continue;
        }
        std::printf("OK\t%zu\t%u\t%u\t%zu\n", index, width, height, zeroed);
        ++okCount;
        if ((okCount % 200) == 0) std::fflush(stdout);
    }
    const auto elapsed = std::chrono::duration_cast<std::chrono::milliseconds>(
        std::chrono::steady_clock::now() - started).count();
    std::printf("DONE\t%zu\t%zu\t%lld\n", okCount, errCount, static_cast<long long>(elapsed));
    std::fflush(stdout);
    return errCount == 0 ? 0 : 3;
}
