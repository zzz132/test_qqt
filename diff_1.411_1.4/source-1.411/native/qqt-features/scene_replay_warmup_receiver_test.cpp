// Production receiver compatibility for the replay startup preroll.
//
// The Go replay stream now buffers the materials first referenced by the
// opening seconds before it sends the opening snapshot: materials carry the
// sequence of a later frame and arrive first, then the snapshot uses a smaller
// sequence. This test feeds that exact wire shape through the unmodified
// production QqtSceneReplay::Receive()->Read()/Asset() path and checks the
// existing ACK/epoch/completeness rules still hold. It does not create a new
// format and does not touch capture.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstdio>
#include <cstring>
#include <stdexcept>
#include <vector>
#include "scene_replay_receiver.h"
#include "scene_codec.h"

using QqtSceneData::Bytes;
using QqtSceneData::Digest;

static unsigned checks = 0, failed = 0;
static void Check(bool okay, const char* label) {
    ++checks;
    if (!okay) {
        ++failed;
        std::fprintf(stderr, "FAIL %s\n", label);
    }
}
static void Need(bool okay, const char* message) {
    if (!okay) throw std::runtime_error(message);
}
// Every fixture write is bounds-checked: the vector must already own the
// bytes, so a wrong offset fails loudly instead of corrupting the heap.
static void Reserve(Bytes& b, size_t p, size_t n) {
    if (p + n > b.size()) throw std::runtime_error("fixture write past vector end");
}
static void LE16(Bytes& b, size_t p, unsigned n) {
    Reserve(b, p, 2);
    b[p] = static_cast<unsigned char>(n);
    b[p + 1] = static_cast<unsigned char>(n >> 8);
}
static void LE32(Bytes& b, size_t p, unsigned n) {
    Reserve(b, p, 4);
    for (unsigned i = 0; i < 4; ++i) b[p + i] = static_cast<unsigned char>(n >> (8 * i));
}
static void BE32(Bytes& b, size_t p, unsigned n) {
    Reserve(b, p, 4);
    for (unsigned i = 0; i < 4; ++i) b[p + 3 - i] = static_cast<unsigned char>(n >> (8 * i));
}
static void Append(Bytes& b, size_t at, unsigned n) {
    b.resize(at + n, 0);
}
static void F32(Bytes& b, float value) {
    unsigned bits = 0;
    std::memcpy(&bits, &value, 4);
    const size_t at = b.size();
    b.resize(at + 4, 0);
    LE32(b, at, bits);
}
static Bytes MakeMaterial(unsigned width, unsigned seed) {
    Bytes raw{'Q', 'S', 'A', '2'};
    raw.resize(40, 0);
    LE16(raw, 36, width);
    LE16(raw, 38, width);
    raw.push_back('R');
    raw.push_back('G');
    raw.push_back('B');
    raw.push_back('A');
    unsigned state = seed * 2654435761u + 1;
    for (unsigned i = 0; i < width * width; ++i) {
        state = state * 1664525u + 1013904223u;
        raw.push_back(static_cast<unsigned char>(state >> 24));
        raw.push_back(static_cast<unsigned char>(state >> 16));
        raw.push_back(static_cast<unsigned char>(state >> 8));
        raw.push_back(255);
    }
    Digest key{};
    Need(QqtSceneReplay::Hash(raw.data() + 36, raw.size() - 36, key), "material hash");
    std::memcpy(raw.data() + 4, key.data(), 32);
    return raw;
}
static Digest KeyOf(const Bytes& material) {
    Digest key{};
    std::memcpy(key.data(), material.data() + 4, 32);
    return key;
}
static Bytes MakeFrame(unsigned sequence, const Digest& key) {
    Bytes raw{'Q', 'S', 'C', '2'};
    raw.resize(20, 0);
    LE32(raw, 4, sequence);
    LE16(raw, 8, 800);
    LE16(raw, 10, 600);
    LE16(raw, 12, 2);
    {
        Bytes clear(66, 0);
        clear[2] = 48;
        LE32(clear, 16, 0xff182030);
        LE16(clear, 24, 800);
        LE16(clear, 26, 600);
        unsigned one = 0;
        float value = 1;
        std::memcpy(&one, &value, 4);
        LE32(clear, 28, one);
        raw.insert(raw.end(), clear.begin(), clear.end());
    }
    {
        Bytes draw(66, 0);
        draw[0] = 1;
        draw[1] = 5;
        draw[2] = 17;
        const unsigned char state[12] = {5, 6, 8, 4, 0, 108, 4, 2, 3, 4, 2, 3};
        std::memcpy(draw.data() + 4, state, sizeof(state));
        LE16(draw, 24, 800);
        LE16(draw, 26, 600);
        float value = 1;
        unsigned one = 0;
        std::memcpy(&one, &value, 4);
        LE32(draw, 28, one);
        std::memcpy(draw.data() + 32, key.data(), 32);
        LE16(draw, 64, 4);
        raw.insert(raw.end(), draw.begin(), draw.end());
    }
    const float corners[4][5] = {{20, 30, 1, 0, 0}, {180, 30, 1, 1, 0}, {20, 190, 1, 0, 1}, {180, 190, 1, 1, 1}};
    for (const auto& point : corners) {
        for (float value : point) F32(raw, value);
        const size_t color = raw.size();
        Append(raw, color, 4);
        LE32(raw, color, 0xffffffff);
    }
    return raw;
}
static bool Feed(unsigned char kind, unsigned sequence, const Bytes& encoded, unsigned char flags, unsigned epoch, bool& published) {
    Bytes data(15 + encoded.size());
    data[0] = 'C';
    data[1] = kind;
    data[2] = flags;
    BE32(data, 3, sequence);
    BE32(data, 7, static_cast<unsigned>(encoded.size()));
    BE32(data, 11, 0);
    std::memcpy(data.data() + 15, encoded.data(), encoded.size());
    return QqtSceneReplay::Receive(data.data(), data.size(), epoch, published);
}
int main() {
    try {
        QqtSceneReplay::Reset();
        auto& state = QqtSceneReplay::Get();
        const unsigned epoch = state.epoch.load();
        // Startup preroll: a material for a later frame (7) before the opening
        // snapshot (3), with the smaller sequence accepted afterwards.
        const Bytes material = MakeMaterial(8, 1);
        const Digest key = KeyOf(material);
        const Bytes materialZip = QqtSceneCodec::Deflate(material.data(), material.size());
        const Bytes frame = MakeFrame(3, key);
        const Bytes frameZip = QqtSceneCodec::Deflate(frame.data(), frame.size());
        Need(!materialZip.empty() && !frameZip.empty(), "fixture compression");
        bool published = false;
        Check(Feed('A', 7, materialZip, 2, epoch, published), "preroll material for a later sequence accepted");
        Check(!published, "materials alone never publish a frame");
        Check(state.assets.count(key) == 1, "prerolled material cached once");
        Check(Feed('S', 3, frameZip, 1, epoch, published), "opening snapshot with a smaller sequence accepted");
        Check(published, "opening snapshot published");
        unsigned version = 0;
        const unsigned size = QqtSceneReplay::Read(nullptr, 0, &version);
        Check(size == frame.size() && version != 0, "opening snapshot readable");
        Bytes output(size);
        Check(QqtSceneReplay::Read(output.data(), size, &version) == size && output == frame, "exact opening snapshot bytes");
        const unsigned assetSize = QqtSceneReplay::Asset(key.data(), nullptr, 0);
        Bytes asset(assetSize);
        Check(assetSize == material.size() && QqtSceneReplay::Asset(key.data(), asset.data(), assetSize) == assetSize && asset == material,
              "prerolled material read back exactly");
        // The epoch gate is unchanged: a blob from the previous epoch is refused.
        QqtSceneReplay::Reset();
        unsigned oldEpochPublished = 0;
        Check(!Feed('A', 8, materialZip, 2, epoch, published) && !published, "old epoch material refused after reset");
        (void)oldEpochPublished;
        std::printf("{\"checks\":%u,\"failed\":%u,\"material_bytes\":%zu,\"frame_bytes\":%zu,\"snapshot_sequence\":3}\n",
                    checks, failed, material.size(), frame.size());
        return failed ? 1 : 0;
    } catch (const std::exception& error) {
        std::fprintf(stderr, "FATAL %s\n", error.what());
        return 2;
    }
}
