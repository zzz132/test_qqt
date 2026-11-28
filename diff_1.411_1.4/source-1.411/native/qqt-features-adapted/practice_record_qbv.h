#pragma once
#include <windows.h>
#include <cstdint>
#include <cstddef>
#include <cstring>
#include <cstdlib>

// Complete QBV writer for local practice recordings.
//
// Why: the native event container (layer+0x44e2c) is a fixed 0x400-slot ring.
// 0x5c54f4 writes slot (count % 0x400) and increments the total count, so the
// native save can never hold more than 0x400 events for one game. FA2 is sent
// about 78 times per second, so a ring-only recording stops covering the match
// after roughly 13 seconds.
//
// This module keeps the full event stream in its own growable log and, at save
// time, rewrites the file the native writer just produced with every logged
// event. The envelope is taken from that file (not from guessed container
// offsets) and the rewrite is only performed after the module has rebuilt the
// native file byte-for-byte from its own parse; a build whose layout differs is
// refused instead of overwritten.
//
// Same-build evidence (Client.exe 14,041,088 B, SHA-256
// dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68):
//   append 0x5c54f4   idiv 0x400 + shl edx,5 + lea ecx,[edx+esi+0xa090],
//                     slot count guard at 0x5c553c `cmp [ebp-4],0x3ff`
//   save   0x5c55f6   fwrite("vaqq",8) / fwrite(container+0x04,0x10) /
//                     block writer 0x5f301d (container+0x14, +0x1020, then
//                     header[3] blocks at +0x202c stride 0x100c) /
//                     fwrite(container+0xa08c,4) / one directory entry per
//                     ring slot / file writer 0x5c557d
//   entry  writer 0x5f2f2b and reader 0x5f2ea3 both use
//                     u32 tick @+0x04, u16 schema @+0x08, u16 length @+0x0c,
//                     payload, u32 sequence @+0x14, u32 tail0 @+0x18,
//                     u32 tail1 @+0x1c
//   load   0x5cab8c   reads the count without any 0x400 clamp and fills
//                     count slots at container+0xa090 stride 0x20; the player
//                     object is 0x3b38a4 bytes with 0x1d4c0 (120000) slots
//                     constructed at +0xa090, so files above 1024 entries are
//                     legal (Tutorial1.qbv = 2169, Tutorial3.qbv = 3018).
// Inflating the four real samples and re-serializing them with this file's
// BuildRaw reproduces the inflated bytes exactly (39986/112606/108196/156229).
// The compressed stream is produced by the client's statically linked zlib
// 1.1.3, so byte identity of the *compressed* file is not claimed.
namespace QqtPracticeQbv {

inline constexpr uint32_t Magic = 0x71716176;  // 'vaqq'
inline constexpr size_t HeaderBytes = 16;
inline constexpr size_t BlockBytes = 0x100c;
inline constexpr size_t BlockPayloadMax = BlockBytes - 8;
inline constexpr size_t MaxBlocks = 8;
inline constexpr size_t EntryOverhead = 20;   // tick,schema,length,sequence,tail0,tail1
inline constexpr size_t EntryPayloadAt = 8;   // tick(4) + schema(2) + length(2)
// The native replay object owns 0x1d4c0 (120000) directory slots and loads the
// count without a clamp. Never build a file above that, or the player writes
// past its slot array. 100000 slots is ~21 minutes of FA2 at 78/s.
inline constexpr unsigned NativePlayerSlots = 0x1d4c0;
inline constexpr unsigned MaxEntries = 100000;
inline constexpr size_t MaxPayloadBytes = 12u * 1024u * 1024u;
inline constexpr size_t MaxRawBytes = 64u * 1024u * 1024u;
static_assert(MaxEntries <= NativePlayerSlots, "QBV directory would overrun the player");
static_assert(MaxEntries * EntryOverhead < MaxRawBytes, "entry table exceeds the raw bound");

struct Entry {
    uint32_t tick;
    uint16_t schema;
    uint16_t length;
    uint32_t sequence;
    uint32_t tail0;
    uint32_t tail1;
    uint32_t payloadOffset;
};

// Fixed, allocation-free log. Appends happen on the game thread; the save copy
// runs on the script thread, so every access goes through a spin lock.
class Log {
public:
    void Reset() {
        Lock();
        count_ = 0;
        used_ = 0;
        overflow_ = false;
        Unlock();
    }
    bool Append(uint32_t tick, uint16_t schema, uint32_t sequence, const void* payload,
                uint16_t length, uint32_t tail0, uint32_t tail1) {
        if (!payload && length) return false;
        if (length > BlockPayloadMax) return false;
        Lock();
        if (overflow_ || count_ >= MaxEntries || used_ + length > MaxPayloadBytes) {
            overflow_ = true;
            Unlock();
            return false;
        }
        Entry& e = entries_[count_];
        e.tick = tick;
        e.schema = schema;
        e.length = length;
        e.sequence = sequence;
        e.tail0 = tail0;
        e.tail1 = tail1;
        e.payloadOffset = static_cast<uint32_t>(used_);
        if (length) std::memcpy(payload_ + used_, payload, length);
        used_ += length;
        ++count_;
        Unlock();
        return true;
    }
    unsigned Count() const { Lock(); const unsigned value = count_; Unlock(); return value; }
    size_t PayloadBytes() const { Lock(); const size_t value = used_; Unlock(); return value; }
    bool Overflowed() const { Lock(); const bool value = overflow_; Unlock(); return value; }
    void MarkOverflow() { Lock(); overflow_ = true; Unlock(); }

    // One-lock size read for the save path. The caller allocates exactly this
    // much and then calls Snapshot() with those capacities; an event appended in
    // between makes Snapshot() fail instead of silently truncating the file.
    struct Sizes {
        unsigned count = 0;
        size_t payload = 0;
    };
    Sizes Size() const {
        Lock();
        const Sizes value{count_, used_};
        Unlock();
        return value;
    }

    // Copies the entries under the lock. Returns false when the destination is
    // too small for the current log.
    bool Snapshot(Entry* destination, unsigned capacity, unsigned& count,
                  unsigned char* payload, size_t payloadCapacity) const {
        Lock();
        if (count_ > capacity || used_ > payloadCapacity) {
            Unlock();
            return false;
        }
        std::memcpy(destination, entries_, count_ * sizeof(Entry));
        if (used_) std::memcpy(payload, payload_, used_);
        count = count_;
        Unlock();
        return true;
    }

private:
    static void Lock() {
        while (InterlockedExchange(&lock_, 1) != 0) Sleep(0);
    }
    static void Unlock() { InterlockedExchange(&lock_, 0); }

    Entry entries_[MaxEntries] = {};
    unsigned char payload_[MaxPayloadBytes] = {};
    unsigned count_ = 0;
    size_t used_ = 0;
    bool overflow_ = false;
    inline static volatile long lock_ = 0;
};

// The native QBV envelope, copied verbatim from the container. Blocks keep
// their {length, second} words; payloads are bounded by the container stride.
struct Envelope {
    uint32_t header[4] = {};
    struct Block {
        uint32_t length = 0;
        uint32_t second = 0;
        unsigned char payload[BlockPayloadMax] = {};
    };
    Block fixed[2];
    Block extra[MaxBlocks];
    unsigned extraCount = 0;

    bool Valid() const { return extraCount != 0 && extraCount <= MaxBlocks; }
};

// Reads the envelope from a container. `container` is layer+0x44e2c. Every
// length is bounded and validated before it is copied, so a different client
// build or a half-initialized container is refused instead of read out of
// bounds. Observed native files always carry block 0 = 4001; that id is
// checked as evidence. Extra blocks may use other ids per map, so only their
// bounds are enforced.
inline bool ReadEnvelope(const unsigned char* container, Envelope& out) {
    if (!container) return false;
    std::memcpy(out.header, container + 0x04, HeaderBytes);
    const uint32_t blocks = out.header[3];
    if (blocks == 0 || blocks > MaxBlocks) return false;
    auto readBlock = [](const unsigned char* source, Envelope::Block& block) {
        uint32_t length = 0, second = 0;
        std::memcpy(&length, source, 4);
        std::memcpy(&second, source + 4, 4);
        if (length > BlockPayloadMax) return false;
        block.length = length;
        block.second = second;
        if (length) std::memcpy(block.payload, source + 8, length);
        return true;
    };
    if (!readBlock(container + 0x14, out.fixed[0])) return false;
    if (!readBlock(container + 0x1020, out.fixed[1])) return false;
    if (out.fixed[0].second != 4001) return false;
    for (uint32_t i = 0; i < blocks; ++i) {
        if (!readBlock(container + 0x202c + i * BlockBytes, out.extra[i])) return false;
    }
    out.extraCount = blocks;
    return true;
}

inline size_t BlockWireBytes(const Envelope::Block& block) { return 8 + block.length; }

// Serializes the envelope plus every logged event into the native byte layout.
// Returns a malloc'd buffer; the caller frees it.
inline unsigned char* BuildRaw(const Envelope& envelope, const Entry* entries, unsigned count,
                               const unsigned char* payload, size_t payloadBytes, size_t& size) {
    size = 0;
    if (!envelope.Valid() || count > MaxEntries || (count && (!entries || !payload)))
        return nullptr;
    size_t total = 8 + HeaderBytes;
    for (unsigned i = 0; i < 2; ++i) total += BlockWireBytes(envelope.fixed[i]);
    for (unsigned i = 0; i < envelope.extraCount; ++i) total += BlockWireBytes(envelope.extra[i]);
    total += 4;  // event count
    for (unsigned i = 0; i < count; ++i) {
        const Entry& e = entries[i];
        if (e.payloadOffset > payloadBytes || e.length > payloadBytes - e.payloadOffset)
            return nullptr;
        total += EntryOverhead + e.length;
        if (total > MaxRawBytes) return nullptr;
    }
    auto* raw = static_cast<unsigned char*>(std::malloc(total ? total : 1));
    if (!raw) return nullptr;
    size_t at = 0;
    auto put = [&](const void* data, size_t length) {
        if (length) std::memcpy(raw + at, data, length);
        at += length;
    };
    auto put32 = [&](uint32_t value) { put(&value, 4); };
    auto putBlock = [&](const Envelope::Block& block) {
        put32(block.length);
        put32(block.second);
        put(block.payload, block.length);
    };
    put32(Magic);
    put32(1);
    put(envelope.header, HeaderBytes);
    putBlock(envelope.fixed[0]);
    putBlock(envelope.fixed[1]);
    for (unsigned i = 0; i < envelope.extraCount; ++i) putBlock(envelope.extra[i]);
    put32(count);
    for (unsigned i = 0; i < count; ++i) {
        const Entry& e = entries[i];
        put32(e.tick);
        put(&e.schema, 2);
        put(&e.length, 2);
        put(payload + e.payloadOffset, e.length);
        put32(e.sequence);
        put32(e.tail0);
        put32(e.tail1);
    }
    size = at;
    return raw;
}

// Bounded self-check of BuildRaw output. Returns false on any inconsistency, so
// a broken buffer is never written over the native file.
inline bool VerifyRaw(const unsigned char* raw, size_t size, unsigned expectedCount) {
    if (!raw || size < 8 + HeaderBytes || expectedCount > MaxEntries) return false;
    size_t at = 0;
    auto take = [&](size_t length) {
        if (at + length > size) return false;
        at += length;
        return true;
    };
    auto u32 = [&](uint32_t& value) {
        if (at + 4 > size) return false;
        std::memcpy(&value, raw + at, 4);
        at += 4;
        return true;
    };
    uint32_t magic = 0, version = 0;
    uint32_t header[4] = {};
    if (!u32(magic) || !u32(version) || magic != Magic || version != 1) return false;
    for (uint32_t& word : header) {
        if (!u32(word)) return false;
    }
    if (header[3] == 0 || header[3] > MaxBlocks) return false;
    auto block = [&]() {
        uint32_t length = 0, second = 0;
        if (!u32(length) || !u32(second) || length > BlockPayloadMax) return false;
        (void)second;
        return take(length);
    };
    if (!block() || !block()) return false;
    for (uint32_t i = 0; i < header[3]; ++i) {
        if (!block()) return false;
    }
    uint32_t count = 0;
    if (!u32(count) || count != expectedCount) return false;
    for (uint32_t i = 0; i < count; ++i) {
        if (!take(4)) return false;                  // tick
        if (at + 4 > size) return false;
        uint16_t length = 0;
        std::memcpy(&length, raw + at + 2, 2);       // schema(2) then length(2)
        at += 4;
        if (length > BlockPayloadMax || !take(length)) return false;
        uint32_t tail[3] = {};
        for (uint32_t& word : tail) {
            if (!u32(word)) return false;
        }
    }
    return at == size;
}

// One parsed native file: envelope plus directory in the module's own layout.
// Owns heap storage; Release() must be called (or the object destroyed).
struct Parsed {
    Envelope envelope;
    Entry* entries = nullptr;
    unsigned char* payload = nullptr;
    unsigned count = 0;
    size_t payloadBytes = 0;
    ~Parsed() { Release(); }
    void Release() {
        std::free(entries);
        std::free(payload);
        entries = nullptr;
        payload = nullptr;
        count = 0;
        payloadBytes = 0;
    }
};

// Parses the inflated native layout strictly: magic/version, the two fixed
// blocks, header[3] extra blocks, the count and exactly `count` entries with no
// trailing bytes. Any mismatch returns false and leaves nothing allocated, so a
// half-recognized or foreign file is never rewritten.
inline bool ParseRaw(const unsigned char* raw, size_t size, Parsed& out) {
    out.Release();
    if (!raw || size < 8 + HeaderBytes + 4) return false;
    size_t at = 0;
    auto take = [&](size_t length) {
        if (at + length > size) return false;
        at += length;
        return true;
    };
    auto u32 = [&](uint32_t& value) {
        if (!take(4)) return false;
        std::memcpy(&value, raw + at - 4, 4);
        return true;
    };
    uint32_t magic = 0, version = 0;
    if (!u32(magic) || magic != Magic || !u32(version) || version != 1) return false;
    if (!take(HeaderBytes)) return false;
    std::memcpy(out.envelope.header, raw + at - HeaderBytes, HeaderBytes);
    auto block = [&](Envelope::Block& target) {
        uint32_t length = 0, second = 0;
        if (!u32(length) || !u32(second) || length > BlockPayloadMax) return false;
        target.length = length;
        target.second = second;
        if (!take(length)) return false;
        if (length) std::memcpy(target.payload, raw + at - length, length);
        return true;
    };
    if (!block(out.envelope.fixed[0]) || !block(out.envelope.fixed[1])) return false;
    if (out.envelope.fixed[0].second != 4001) return false;
    const uint32_t blocks = out.envelope.header[3];
    if (blocks == 0 || blocks > MaxBlocks) return false;
    for (uint32_t i = 0; i < blocks; ++i) if (!block(out.envelope.extra[i])) return false;
    out.envelope.extraCount = blocks;
    uint32_t count = 0;
    if (!u32(count) || count > MaxEntries) return false;
    // Pass 1: validate the directory and measure the payload before allocating.
    size_t payloadBytes = 0;
    {
        size_t probe = at;
        for (uint32_t i = 0; i < count; ++i) {
            if (probe + 8 > size) return false;
            uint16_t length = 0;
            std::memcpy(&length, raw + probe + 6, 2);
            if (length > BlockPayloadMax) return false;
            if (probe + EntryOverhead + length > size) return false;
            payloadBytes += length;
            probe += EntryOverhead + length;
        }
        if (probe != size) return false;   // trailing bytes are a mismatch
    }
    if (payloadBytes > MaxPayloadBytes) return false;
    out.entries = static_cast<Entry*>(std::calloc(count ? count : 1, sizeof(Entry)));
    out.payload = static_cast<unsigned char*>(std::malloc(payloadBytes ? payloadBytes : 1));
    if (!out.entries || !out.payload) {
        out.Release();
        return false;
    }
    size_t used = 0;
    for (uint32_t i = 0; i < count; ++i) {
        Entry& e = out.entries[i];
        std::memcpy(&e.tick, raw + at, 4);
        std::memcpy(&e.schema, raw + at + 4, 2);
        std::memcpy(&e.length, raw + at + 6, 2);
        e.payloadOffset = static_cast<uint32_t>(used);
        if (e.length) std::memcpy(out.payload + used, raw + at + EntryPayloadAt, e.length);
        used += e.length;
        std::memcpy(&e.sequence, raw + at + EntryPayloadAt + e.length, 4);
        std::memcpy(&e.tail0, raw + at + EntryPayloadAt + 4 + e.length, 4);
        std::memcpy(&e.tail1, raw + at + EntryPayloadAt + 8 + e.length, 4);
        at += EntryOverhead + e.length;
    }
    out.count = count;
    out.payloadBytes = used;
    return true;
}

// Rebuilds the exact inflated bytes of a parsed file. Used as the runtime proof
// that this module's serializer matches the running client before any rewrite.
inline bool RebuildIdentical(const unsigned char* raw, size_t size, const Parsed& parsed) {
    size_t rebuiltSize = 0;
    unsigned char* rebuilt =
        BuildRaw(parsed.envelope, parsed.entries, parsed.count, parsed.payload,
                 parsed.payloadBytes, rebuiltSize);
    if (!rebuilt) return false;
    const bool same = rebuiltSize == size && std::memcmp(rebuilt, raw, size) == 0;
    std::free(rebuilt);
    return same;
}

// Cross-check between the parsed file and the live container the native writer
// just serialized. This is the same-build proof that survives a layout drift:
//   container+0xa08c   directory count written by 0x5c56ca (fwrite of that word)
//   container+0x18     block 0 id word, "second" in the file
//   container+0xa090   slot 0, stride 0x20, tick at slot+0x04 (0x5f2de2)
// Every value is read from memory this build owns; no offset is guessed from
// the file. A mismatch means the running client is not the audited layout, and
// the native file must be left alone.
inline bool CrossCheckContainer(const void* containerBase, const Parsed& parsed) {
    if (!containerBase) return false;
    const auto* container = static_cast<const unsigned char*>(containerBase);
    uint32_t count = 0;
    std::memcpy(&count, container + 0xa08c, 4);
    if (count != parsed.count || count > NativePlayerSlots) return false;
    uint32_t blockSecond = 0;
    std::memcpy(&blockSecond, container + 0x14 + 4, 4);
    if (blockSecond != parsed.envelope.fixed[0].second) return false;
    if (!count) return true;
    uint32_t firstTick = 0, lastTick = 0;
    std::memcpy(&firstTick, container + 0xa090 + 0x04, 4);
    std::memcpy(&lastTick, container + 0xa090 + (count - 1) * 0x20 + 0x04, 4);
    return parsed.entries[0].tick == firstTick && parsed.entries[count - 1].tick == lastTick;
}
}  // namespace QqtPracticeQbv
