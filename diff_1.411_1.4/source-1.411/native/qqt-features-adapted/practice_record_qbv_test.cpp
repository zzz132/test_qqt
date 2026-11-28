// Wire-format and capacity tests for the complete QBV writer.
//
// Scope: this file proves the module's own invariants on synthetic bytes. The
// proof that these bytes are the native layout comes from the real-file test
// (practice_record_qbv_file_test.cpp), which parses the client's own QBV files
// and requires a byte-identical rebuild.
#include "practice_record_qbv.h"

#include <cstdio>
#include <cstring>
#include <vector>

namespace {
int checks = 0;
int failures = 0;
void check(const char* name, bool ok) {
    ++checks;
    if (!ok) {
        ++failures;
        std::printf("FAIL %s\n", name);
    }
}

using namespace QqtPracticeQbv;

// Synthetic container with the audited layout: header at +0x04, block 0 at
// +0x14, block 1 at +0x1020, one extra block at +0x202c, the directory count at
// +0xa08c and the ring at +0xa090 (tick at slot+0x04).
struct Container {
    std::vector<unsigned char> bytes;
    Container(uint32_t count, uint32_t firstTick, uint32_t lastTick,
              uint32_t blockSecond = 4001) {
        bytes.assign(0x120a8, 0);
        const uint32_t header[4] = {129556359u, 252003723u, 1u, 1u};
        std::memcpy(&bytes[0x04], header, sizeof(header));
        writeBlock(0x14, 91, blockSecond, 0x11);
        writeBlock(0x1020, 0, 0, 0x22);
        writeBlock(0x202c, 423, 1066, 0x33);
        std::memcpy(&bytes[0xa08c], &count, 4);
        for (uint32_t i = 0; i < count && i < NativePlayerSlots; ++i) {
            uint32_t tick = (i + 1 == count) ? lastTick : firstTick + i * 16;
            std::memcpy(&bytes[0xa090 + i * 0x20 + 0x04], &tick, 4);
        }
    }
    void writeBlock(size_t at, uint32_t length, uint32_t second, unsigned char fill) {
        std::memcpy(&bytes[at], &length, 4);
        std::memcpy(&bytes[at + 4], &second, 4);
        std::memset(&bytes[at + 8], fill, length);
    }
    const unsigned char* base() const { return bytes.data(); }
};

struct Wire {
    Envelope envelope;
    std::vector<Entry> entries;
    std::vector<unsigned char> payload;
    std::vector<unsigned char> raw;

    Wire() { envelope.header[3] = 1; envelope.extraCount = 1; }
    void add(uint32_t tick, uint16_t schema, uint32_t sequence, const void* body, uint16_t length,
             uint32_t tail0 = 0, uint32_t tail1 = 0) {
        Entry e{};
        e.tick = tick;
        e.schema = schema;
        e.length = length;
        e.sequence = sequence;
        e.tail0 = tail0;
        e.tail1 = tail1;
        e.payloadOffset = static_cast<uint32_t>(payload.size());
        const auto* bytes = static_cast<const unsigned char*>(body);
        payload.insert(payload.end(), bytes, bytes + length);
        entries.push_back(e);
    }
    void build() {
        size_t size = 0;
        unsigned char* out = BuildRaw(envelope, entries.data(), static_cast<unsigned>(entries.size()),
                                      payload.data(), payload.size(), size);
        raw.assign(out, out + size);
        std::free(out);
    }
};

void testEnvelope() {
    Container container(3, 3000, 3032);
    Envelope envelope;
    check("read-envelope-ok", ReadEnvelope(container.base(), envelope));
    check("read-envelope-uin", envelope.header[1] == 252003723u);
    check("read-envelope-blocks", envelope.extraCount == 1);
    check("read-envelope-block0-id", envelope.fixed[0].second == 4001);
    check("read-envelope-block0-length", envelope.fixed[0].length == 91);
    check("read-envelope-extra", envelope.extra[0].second == 1066 && envelope.extra[0].length == 423);

    Container wrongId(1, 3000, 3000, 4002);
    check("read-envelope-wrong-id", !ReadEnvelope(wrongId.base(), envelope));

    Container badLength(1, 3000, 3000);
    uint32_t tooLong = BlockPayloadMax + 1;
    std::memcpy(&badLength.bytes[0x1020], &tooLong, 4);
    check("read-envelope-block-too-long", !ReadEnvelope(badLength.base(), envelope));

    Container noBlocks(1, 3000, 3000);
    uint32_t zero = 0;
    std::memcpy(&noBlocks.bytes[0x10], &zero, 4);
    check("read-envelope-no-blocks", !ReadEnvelope(noBlocks.base(), envelope));

    Container tooMany(1, 3000, 3000);
    uint32_t many = MaxBlocks + 1;
    std::memcpy(&tooMany.bytes[0x10], &many, 4);
    check("read-envelope-too-many-blocks", !ReadEnvelope(tooMany.base(), envelope));
    check("read-envelope-null", !ReadEnvelope(nullptr, envelope));
}

void testBuildParseRoundTrip() {
    Container container(2, 3000, 3032);
    Envelope envelope;
    check("roundtrip-envelope", ReadEnvelope(container.base(), envelope));

    Wire wire;
    wire.envelope = envelope;
    const unsigned char fa2[] = {0, 1, 1, 0, 0, 0, 0, 0, 1, 0, 1, 0};
    const unsigned char fa3[] = {6, 1, 0, 0, 0, 0, 1, 2};
    wire.add(3000, 4002, 1, fa2, sizeof(fa2));
    wire.add(3032, 4003, 2, fa3, sizeof(fa3), 3594, 7);
    wire.build();
    check("roundtrip-verify", VerifyRaw(wire.raw.data(), wire.raw.size(), 2));

    Parsed parsed;
    check("roundtrip-parse", ParseRaw(wire.raw.data(), wire.raw.size(), parsed));
    check("roundtrip-count", parsed.count == 2);
    check("roundtrip-tick0", parsed.count == 2 && parsed.entries[0].tick == 3000);
    check("roundtrip-tick1", parsed.count == 2 && parsed.entries[1].tick == 3032);
    check("roundtrip-schema", parsed.count == 2 && parsed.entries[1].schema == 4003);
    check("roundtrip-length", parsed.count == 2 && parsed.entries[1].length == sizeof(fa3));
    check("roundtrip-sequence", parsed.count == 2 && parsed.entries[1].sequence == 2);
    check("roundtrip-tails", parsed.count == 2 && parsed.entries[1].tail0 == 3594 &&
                                parsed.entries[1].tail1 == 7);
    check("roundtrip-payload", parsed.payloadBytes == sizeof(fa2) + sizeof(fa3) &&
                                   std::memcmp(parsed.payload + sizeof(fa2), fa3, sizeof(fa3)) == 0);
    check("roundtrip-header", parsed.envelope.header[1] == envelope.header[1] &&
                                  parsed.envelope.extraCount == 1 &&
                                  parsed.envelope.extra[0].length == 423);
    check("roundtrip-rebuild", RebuildIdentical(wire.raw.data(), wire.raw.size(), parsed));
    check("roundtrip-cross-check", CrossCheckContainer(&container.bytes[0], parsed));

    // Same directory, different container tick: the cross-check must refuse.
    Container shifted(2, 3001, 3033);
    check("cross-check-wrong-tick", !CrossCheckContainer(&shifted.bytes[0], parsed));
    Container shortCount(1, 3000, 3000);
    check("cross-check-wrong-count", !CrossCheckContainer(&shortCount.bytes[0], parsed));
    Container wrongBlockId(2, 3000, 3032, 4002);
    check("cross-check-wrong-block-id", !CrossCheckContainer(&wrongBlockId.bytes[0], parsed));
    check("cross-check-null", !CrossCheckContainer(nullptr, parsed));

    Parsed empty;
    check("cross-check-empty-ok", !CrossCheckContainer(&container.bytes[0], empty));
    Container emptyContainer(0, 0, 0);
    empty.envelope.fixed[0].second = 4001;
    check("cross-check-empty-container", CrossCheckContainer(&emptyContainer.bytes[0], empty));
}

void testParseNegatives() {
    Container container(2, 3000, 3016);
    Envelope envelope;
    ReadEnvelope(container.base(), envelope);
    Wire wire;
    wire.envelope = envelope;
    const unsigned char body[4] = {1, 2, 3, 4};
    wire.add(3000, 4002, 1, body, sizeof(body));
    wire.add(3016, 4002, 2, body, sizeof(body));
    wire.build();
    const std::vector<unsigned char> good = wire.raw;
    Parsed parsed;

    auto copy = good;
    copy[0] ^= 0xff;
    check("parse-bad-magic", !ParseRaw(copy.data(), copy.size(), parsed));

    copy = good;
    copy[4] = 2;
    check("parse-bad-version", !ParseRaw(copy.data(), copy.size(), parsed));

    copy = good;
    copy.push_back(0);
    check("parse-trailing-byte", !ParseRaw(copy.data(), copy.size(), parsed));

    copy = good;
    copy.pop_back();
    check("parse-truncated", !ParseRaw(copy.data(), copy.size(), parsed));

    // Directory count larger than the entries actually present.
    copy = good;
    const size_t countAt = 8 + HeaderBytes + (8 + 91) + 8 + (8 + 423);
    uint32_t bumped = 3;
    std::memcpy(&copy[countAt], &bumped, 4);
    check("parse-count-overrun", !ParseRaw(copy.data(), copy.size(), parsed));

    // Entry length beyond the payload bound (tick(4), schema(2), length at +6).
    copy = good;
    uint16_t huge = static_cast<uint16_t>(BlockPayloadMax + 1);
    std::memcpy(&copy[countAt + 8 + 2], &huge, 2);
    check("parse-entry-too-long", !ParseRaw(copy.data(), copy.size(), parsed));

    // Block length beyond the container stride.
    copy = good;
    uint32_t blockHuge = BlockPayloadMax + 1;
    std::memcpy(&copy[8 + HeaderBytes], &blockHuge, 4);
    check("parse-block-too-long", !ParseRaw(copy.data(), copy.size(), parsed));

    // Block count zero and above the module bound (header[3] at 8+12).
    copy = good;
    uint32_t zero = 0;
    std::memcpy(&copy[8 + 12], &zero, 4);
    check("parse-zero-blocks", !ParseRaw(copy.data(), copy.size(), parsed));
    copy = good;
    uint32_t many = MaxBlocks + 1;
    std::memcpy(&copy[8 + 12], &many, 4);
    check("parse-too-many-blocks", !ParseRaw(copy.data(), copy.size(), parsed));

    // Empty input and null.
    check("parse-empty", !ParseRaw(good.data(), 0, parsed));
    check("parse-null", !ParseRaw(nullptr, good.size(), parsed));

    // A file with MaxEntries+1 declared entries is refused before allocating.
    copy = good;
    uint32_t over = MaxEntries + 1;
    std::memcpy(&copy[countAt], &over, 4);
    check("parse-count-above-max", !ParseRaw(copy.data(), copy.size(), parsed));
}

void testBuildNegatives() {
    Wire wire;
    wire.envelope.header[3] = 1;
    wire.envelope.extraCount = 1;
    const unsigned char body[2] = {9, 9};
    wire.add(1, 4002, 1, body, 2);
    wire.build();
    check("build-ok", !wire.raw.empty());

    size_t size = 0;
    Envelope noExtras;
    noExtras.header[3] = 1;
    noExtras.extraCount = 0;
    check("build-no-extras", BuildRaw(noExtras, wire.entries.data(), 1, wire.payload.data(), 2,
                                      size) == nullptr);

    // Count above the directory bound is refused; pointers are never touched.
    check("build-count-above-max",
          BuildRaw(wire.envelope, nullptr, MaxEntries + 1, nullptr, 0, size) == nullptr);

    // A payload offset/length outside the supplied payload buffer is refused.
    Entry bad = wire.entries[0];
    bad.payloadOffset = 1;
    bad.length = 2;
    check("build-payload-overrun",
          BuildRaw(wire.envelope, &bad, 1, wire.payload.data(), 2, size) == nullptr);

    check("verify-wrong-count", !VerifyRaw(wire.raw.data(), wire.raw.size(), 2));
    check("verify-truncated", !VerifyRaw(wire.raw.data(), wire.raw.size() - 1, 1));
    check("verify-null", !VerifyRaw(nullptr, 100, 1));
}

void testLog() {
    static Log log;
    log.Reset();
    check("log-empty", log.Count() == 0 && log.PayloadBytes() == 0 && !log.Overflowed());

    const unsigned char body[5] = {1, 2, 3, 4, 5};
    check("log-append", log.Append(3000, 4002, 1, body, 5, 0, 0));
    check("log-append2", log.Append(3016, 4002, 2, body, 5, 0, 0));
    check("log-count", log.Count() == 2);
    check("log-bytes", log.PayloadBytes() == 10);
    const Log::Sizes sizes = log.Size();
    check("log-sizes", sizes.count == 2 && sizes.payload == 10);

    Entry entries[4] = {};
    unsigned char payload[16] = {};
    unsigned count = 0;
    check("log-snapshot", log.Snapshot(entries, 4, count, payload, 16));
    check("log-snapshot-count", count == 2 && entries[1].sequence == 2 &&
                                    entries[1].payloadOffset == 5);
    check("log-snapshot-payload", std::memcmp(payload, body, 5) == 0 &&
                                      std::memcmp(payload + 5, body, 5) == 0);
    check("log-snapshot-small-count", !log.Snapshot(entries, 1, count, payload, 16));
    check("log-snapshot-small-payload", !log.Snapshot(entries, 4, count, payload, 9));

    // A payload above the per-entry bound is refused without changing the log.
    check("log-entry-too-long",
          !log.Append(1, 4002, 3, body, static_cast<uint16_t>(BlockPayloadMax + 1), 0, 0));
    check("log-entry-too-long-count", log.Count() == 2);
    check("log-null-payload", !log.Append(1, 4002, 3, nullptr, 4, 0, 0));

    log.Reset();
    check("log-reset", log.Count() == 0 && !log.Overflowed());

    // Directory bound: exactly MaxEntries appends succeed, the next one is an
    // overflow (and a save is then refused instead of writing a partial file).
    for (unsigned i = 0; i < MaxEntries; ++i) {
        if (!log.Append(i, 4002, i + 1, body, 1, 0, 0)) {
            check("log-max-entries", false);
            break;
        }
    }
    check("log-max-count", log.Count() == MaxEntries);
    check("log-max-not-overflowed", !log.Overflowed());
    check("log-overflow-append", !log.Append(0, 4002, 0, body, 1, 0, 0));
    check("log-overflow-flag", log.Overflowed());
    log.Reset();
    check("log-overflow-reset", !log.Overflowed() && log.Count() == 0);

    // Payload bound: filling past MaxPayloadBytes marks the log overflowed.
    unsigned char chunk[BlockPayloadMax] = {};
    unsigned expected = static_cast<unsigned>(MaxPayloadBytes / BlockPayloadMax);
    bool appended = true;
    for (unsigned i = 0; i <= expected + 1 && appended; ++i) {
        appended = log.Append(i, 4002, i + 1, chunk, BlockPayloadMax, 0, 0);
    }
    check("log-payload-overflow", log.Overflowed());
    check("log-payload-overflow-count", log.Count() < MaxEntries);
}

}  // namespace

int main() {
    testEnvelope();
    testBuildParseRoundTrip();
    testParseNegatives();
    testBuildNegatives();
    testLog();
    std::printf("{\"checks\":%d,\"failures\":%d,\"max_entries\":%u,\"native_player_slots\":%u}\n",
                checks, failures, MaxEntries, NativePlayerSlots);
    return failures ? 1 : 0;
}
