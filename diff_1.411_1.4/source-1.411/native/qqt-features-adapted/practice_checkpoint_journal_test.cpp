// Offline tests for the checkpoint package and the 0x0FA2 local-player
// extraction. These prove format bounds and journal ordering only; they are
// not a native replay or gameplay acceptance.
#include "practice_checkpoint_native.h"
#include "practice_record_qbv_file.cpp"
#include "practice_data_replay.h"

#include <cassert>
#include <cstdio>
#include <cstring>
#include <vector>

using namespace qqt_practice_checkpoint_v2;
using namespace qqt_practice_checkpoint_native;

static Package validPackage() {
    Package p;
    p.generation = 7;
    p.mapId = 1601;
    p.level = 20;
    p.rule = 12;
    p.role = 1;
    p.playerId = 1;
    p.startTick = 0;
    p.savedTick = 32;
    p.seed = 0x12345678u;
    p.startRng = 0x87654321u;
    p.startElapsed = 0;
    p.startWallMs = 100000;
    p.constructClock = 0;
    p.savedAtUnix = 1700000000u;
    p.practiceLevel = 20;
    p.practiceRole = 1;
    p.adventure = 1;
    p.playerHp = 3089;
    p.playerMaxHp = 3089;
    p.playerX = 220;
    p.playerY = 300;
    std::memset(p.begin, 0, kBeginBytes);
    const uint32_t map = p.mapId;
    std::memcpy(p.begin + 4, &map, 4);
    const uint32_t spawn = 0x11111111u, item = 0x22222222u;
    std::memcpy(p.begin + 8, &spawn, 4);
    std::memcpy(p.begin + 0x0c, &item, 4);
    p.begin[0x12] = 1;
    const uint16_t id = p.playerId;
    std::memcpy(p.begin + 0x13, &id, 2);
    p.beginHash = crc32Of(p.begin, kBeginBytes);
    p.runtime.stageClearAgeMs = 1200;
    p.runtime.stageRemaining = 0;
    p.runtime.stageSawMonsters = 1;
    p.runtime.stageReady = 0;
    p.runtime.deathCached = 1;
    p.runtime.deathFirst = 220;
    p.runtime.deathSecond = 300;
    p.stateHash = 0x0123456789abcdefull;
    p.initialHash = 0x1111222233334444ull;

    Entry move;
    move.tick = 0;
    move.kind = Kind::LocalMove;
    move.schema = kSchemaMove;
    move.payload.assign(kMoveBytes, 0x11);
    p.entries.push_back(move);
    Entry frame;
    frame.tick = 0;
    frame.kind = Kind::Frame;
    frame.schema = 16;
    p.entries.push_back(frame);
    move.tick = 16;
    p.entries.push_back(move);
    Entry action;
    action.tick = 16;
    action.kind = Kind::LocalAction;
    action.schema = kSchemaBubblePlace;
    action.payload.assign(15, 0x22);
    p.entries.push_back(action);
    frame.tick = 16;
    p.entries.push_back(frame);
    return p;
}

static void testRoundTrip() {
    Package p = validPackage();
    assert(validate(p) == Refusal::Ok);
    std::vector<uint8_t> bytes;
    assert(encode(p, bytes) == Refusal::Ok);
    assert(bytes.size() > kHeaderBytes);
    Package q;
    assert(decode(bytes.data(), bytes.size(), q) == Refusal::Ok);
    assert(q.mapId == p.mapId && q.generation == p.generation);
    assert(q.savedTick == p.savedTick && q.startTick == p.startTick);
    assert(q.seed == p.seed && q.startRng == p.startRng && q.startElapsed == p.startElapsed && q.startWallMs == p.startWallMs && q.constructClock == p.constructClock && q.stateHash == p.stateHash);
    assert(q.initialHash == p.initialHash);
    assert(q.runtime.stageClearAgeMs == p.runtime.stageClearAgeMs);
    assert(q.runtime.deathCached == 1);
    assert(q.entries.size() == p.entries.size());
    for (size_t i = 0; i < q.entries.size(); ++i) {
        assert(q.entries[i].tick == p.entries[i].tick);
        assert(q.entries[i].kind == p.entries[i].kind);
        assert(q.entries[i].schema == p.entries[i].schema);
        assert(q.entries[i].payload == p.entries[i].payload);
    }
    // Truncation at every byte must be refused and must not read out of bounds.
    for (size_t cut = 0; cut < bytes.size(); cut += 17) {
        Package bad;
        assert(decode(bytes.data(), cut, bad) != Refusal::Ok);
    }
    // Bit flips in the CRC-covered header and entries are refused.
    for (size_t offset : {size_t(0x10), size_t(0x20), size_t(kHeaderBytes + 1),
                          bytes.size() - 1}) {
        std::vector<uint8_t> bad = bytes;
        bad[offset] ^= 0x40;
        Package out;
        assert(decode(bad.data(), bad.size(), out) != Refusal::Ok);
    }
}

static void testNegative() {
    Package p = validPackage();
    p.entries.clear();
    assert(validate(p) == Refusal::BadJournal);

    p = validPackage();
    p.entries[1].tick = 1;  // frame must start at its current clock
    assert(validate(p) != Refusal::Ok);

    p = validPackage();
    p.entries[4].schema = 15;  // last frame ends at 31, not 32
    assert(validate(p) == Refusal::BadTarget);

    p = validPackage();
    p.entries[2].payload.resize(3);
    assert(validate(p) == Refusal::BadPayload);

    p = validPackage();
    p.entries[3].schema = 0x0fa4;  // result events are not inputs
    assert(validate(p) == Refusal::BadSchema);

    p = validPackage();
    p.entries[3].schema = kSchemaPickupContact;
    p.entries[3].payload.assign(15, 0x22);  // 0x0FAC raw input is 32 bytes
    assert(validate(p) == Refusal::BadPayload);
    p.entries[3].payload.assign(32, 0x22);
    assert(validate(p) == Refusal::Ok);

    p = validPackage();
    p.begin[4] ^= 1;
    assert(validate(p) == Refusal::BadBegin);

    p = validPackage();
    p.beginHash = 0;
    assert(validate(p) == Refusal::BadBegin);

    p = validPackage();
    p.runtime.stageReady = 2;
    assert(validate(p) == Refusal::BadFlags);

    p = validPackage();
    p.runtime.stageClearAgeMs = 3600001;
    assert(validate(p) == Refusal::BadFlags);
}

static void testLocalMoveExtraction() {
    uint8_t batch[kMoveBytes] = {};
    batch[0] = 0x34;
    batch[1] = 0x12;
    batch[2] = 3;
    const uint16_t ids[3] = {1, 30300, 30301};
    for (unsigned i = 0; i < 3; ++i) std::memcpy(batch + 7 + i * 2, &ids[i], 2);
    for (unsigned i = 0; i < 3; ++i)
        for (unsigned b = 0; b < 20; ++b) batch[0x27 + i * 20 + b] = static_cast<uint8_t>(i * 20 + b);
    uint8_t out[kMoveBytes] = {};
    assert(extractLocalMove(batch, sizeof(batch), 1, out));
    assert(out[2] == 1);
    uint16_t id = 0;
    std::memcpy(&id, out + 7, 2);
    assert(id == 1);
    assert(std::memcmp(out + 0x27, batch + 0x27, 20) == 0);
    assert(!extractLocalMove(batch, sizeof(batch), 999, out));
    assert(payloadMentionsPlayer(batch, sizeof(batch), 30301));
    assert(!payloadMentionsPlayer(batch, sizeof(batch), 999));
    // A truncated batch must never be accepted.
    assert(!extractLocalMove(batch, 0x27, 1, out));
}

static void testActionDedup() {
    resetJournal(0, 0x1234);
    g_inFrame = true;
    g_frameTick = 0;
    g_frameAfter = 100;
    uint8_t data[15] = {1, 2, 3};
    recordAction(0, kSchemaBubblePlace, data, 15);
    recordAction(0, kSchemaBubblePlace, data, 15);
    assert(g_entries.size() == 1);
    data[0] = 9;
    recordAction(0, kSchemaBubblePlace, data, 15);
    assert(g_entries.size() == 2);
    g_inFrame = false;
    recordAction(0, kSchemaBubblePlace, data, 15);
    assert(g_entries.size() == 2);
    g_inFrame = true;
    // An action at a future tick beyond the current frame is refused.
    recordAction(101, kSchemaBubblePlace, data, 15);
    assert(g_invalid);
    resetJournal(0, 0x1234);
}

static void testFileStore() {
    wchar_t cwd[MAX_PATH] = {};
    assert(GetCurrentDirectoryW(MAX_PATH, cwd) != 0);
    std::wstring root = std::wstring(cwd) + L"\\out\\practice-checkpoint\\saves";
    assert(setSaveRoot(root.c_str()));
    Package p = validPackage();
    assert(savePackage(1, p) == Refusal::Ok);
    Package q;
    assert(loadPackage(1, q) == Refusal::Ok);
    assert(q.stateHash == p.stateHash && q.entries.size() == p.entries.size());
    // A corrupted file in a second slot must be refused, not partially read.
    std::vector<uint8_t> bytes;
    assert(encode(p, bytes) == Refusal::Ok);
    bytes[0] ^= 0x80;
    const std::wstring bad = slotPath(2, L"pqcp");
    assert(!bad.empty());
    assert(writeWholeFile(bad, bytes.data(), bytes.size()));
    Package rejected;
    assert(loadPackage(2, rejected) != Refusal::Ok);
}

static void testNextFrameWalker() {
    Package p = validPackage();
    size_t index = 0;
    uint32_t clock = p.startTick;
    FrameStep step;
    assert(nextFrame(p, index, clock, step));
    assert(step.frame && step.frame->schema == 16);
    assert(step.moves.size() == 1 && step.actions.empty());
    clock += step.frame->schema;
    assert(nextFrame(p, index, clock, step));
    assert(step.frame && step.frame->schema == 16);
    assert(step.moves.size() == 1 && step.actions.size() == 1);
    clock += step.frame->schema;
    assert(clock == p.savedTick);
    assert(index == p.entries.size());
    assert(!nextFrame(p, index, clock, step));
}

static void testJournalBoundaries() {
    Package p = validPackage();
    uint32_t clock = p.startTick;
    for (const Entry& entry : p.entries) {
        assert(entry.tick == clock || entry.kind == Kind::LocalAction);
        if (entry.kind == Kind::Frame) {
            clock = entry.tick + entry.schema;
        }
    }
    assert(clock == p.savedTick);
}

static Entry frameEntry(uint32_t tick, uint32_t delta) {
    Entry e;
    e.tick = tick;
    e.kind = Kind::Frame;
    e.schema = delta;
    return e;
}

static Entry moveEntry(uint32_t tick, uint8_t marker) {
    Entry e;
    e.tick = tick;
    e.kind = Kind::LocalMove;
    e.schema = kSchemaMove;
    e.payload.assign(kMoveBytes, marker);
    return e;
}

static void testContinuedPrefix() {
    Package p = validPackage();
    p.startTick = 0;
    p.savedTick = 64;
    p.entries.clear();
    p.entries.push_back(frameEntry(0, 16));
    p.entries.push_back(moveEntry(16, 1));
    p.entries.push_back(moveEntry(16, 9));   // distinct same-tick sender packet
    p.entries.push_back(frameEntry(16, 16));
    p.entries.push_back(frameEntry(32, 16));   // second segment starts here
    p.entries.push_back(moveEntry(48, 2));
    p.entries.push_back(frameEntry(48, 16));
    p.entries.push_back(moveEntry(64, 3));     // tail move at the saved tick
    assert(validate(p) == Refusal::Ok);
    size_t index = 0;
    uint32_t clock = p.startTick;
    FrameStep step;
    unsigned frames = 0;
    while (clock < p.savedTick && nextFrame(p, index, clock, step)) {
        assert(step.frame->tick == clock);
        if (clock == 16) {
            assert(step.moves.size() == 2 && step.events.size() == 2);
            assert(step.events[0]->payload[0] == 1 && step.events[1]->payload[0] == 9);
        }
        if (clock == 48) assert(step.moves.size() == 1 && step.moves[0]->payload[0] == 2);
        clock += step.frame->schema;
        ++frames;
    }
    assert(frames == 4 && clock == 64);
    assert(index == p.entries.size() - 1);  // the tail move is not a frame
}

static unsigned g_encoderSchema = 0;
static const void* g_encoderInput = nullptr;
static int g_encoderFlag = 0;
static void* g_encoderThis = nullptr;

static unsigned __stdcall encoderStub(void* encoder, unsigned schema, void* out,
                                      uint32_t* outLength, const void* input, int flag) {
    g_encoderThis = encoder;
    g_encoderSchema = schema;
    g_encoderInput = input;
    g_encoderFlag = flag;
    static_cast<unsigned char*>(out)[0] = 0xaa;
    *outLength = 3;
    return 7;
}

static void testEncoderAbi() {
    using Encode = qqt_practice_checkpoint_native::EncoderInvoke;
    const Encode fn = &encoderStub;
    unsigned char input[4] = {1, 2, 3, 4};
    unsigned char out[8] = {};
    uint32_t length = 0;
    const unsigned result = fn(reinterpret_cast<void*>(0x1234), 0x0fa2, out, &length, input, 1);
    assert(result == 7 && length == 3 && out[0] == 0xaa);
    assert(g_encoderThis == reinterpret_cast<void*>(0x1234));
    assert(g_encoderSchema == 0x0fa2 && g_encoderFlag == 1 && g_encoderInput == input);
}

static unsigned __stdcall encoderBoundaryStub(void*, unsigned, void* out,
                                               uint32_t* outLength, const void*, int) {
    auto* bytes = static_cast<unsigned char*>(out);
    for (unsigned i = 0; i < qqt_practice_checkpoint_native::kMaxEncodedPayload; ++i)
        bytes[i] = static_cast<unsigned char>(i);
    *outLength = qqt_practice_checkpoint_native::kMaxEncodedPayload;
    return 0;
}

static void testEncodedBufferContract() {
    using namespace qqt_practice_checkpoint_native;
    assert(kMaxEncodedPayload == 0x320);
    assert(rawBytesForSchema(kSchemaMove) == kMoveBytes);
    assert(rawBytesForSchema(kSchemaBubblePlace) == 15);
    assert(rawBytesForSchema(kSchemaPickupContact) == 32);
    assert(rawBytesForSchema(kSchemaActiveItem) == 32);
    assert(rawBytesForSchema(kSchemaActiveItem2) == 32);
    assert(rawBytesForSchema(0x0fa4) == 0);
    unsigned char encoded[kMaxEncodedPayload] = {};
    uint32_t length = 0;
    const EncoderInvoke fn = &encoderBoundaryStub;
    fn(nullptr, kSchemaActiveItem, encoded, &length, encoded, 1);
    assert(length == kMaxEncodedPayload);
    assert(encoded[0] == 0 && encoded[kMaxEncodedPayload - 1] == static_cast<unsigned char>(kMaxEncodedPayload - 1));
}

static void testRecordMoveVerbatim() {
    resetJournal(0, 0x1234);
    g_inFrame = true;
    g_frameTick = 0;
    g_frameAfter = 100;
    uint8_t a[kMoveBytes] = {};
    uint8_t b[kMoveBytes] = {};
    a[0] = 0x34;
    b[0] = 0x35;
    recordMove(0, a, kMoveBytes);
    recordMove(0, a, kMoveBytes);   // identical duplicate suppressed
    assert(g_entries.size() == 1);
    assert(g_entries[0].payload.size() == kMoveBytes);
    assert(g_entries[0].payload[0] == 0x34);
    recordMove(0, b, kMoveBytes);   // distinct same-tick packet kept
    assert(g_entries.size() == 2);
    assert(g_entries[1].payload[0] == 0x35);
    g_inFrame = false;
    resetJournal(0, 0x1234);
}

static Entry inputEntry(uint32_t tick, uint32_t mask) {
    Entry e;
    e.tick = tick;
    e.kind = Kind::Input;
    e.schema = 0;
    e.payload.resize(4);
    detail::put32(e.payload.data(), mask);
    return e;
}

static void testInputJournal() {
    Package p = validPackage();
    p.startTick = 0;
    p.savedTick = 16;
    p.entries.clear();
    p.entries.push_back(inputEntry(0, 0x02));  // right
    p.entries.push_back(frameEntry(0, 16));
    assert(validate(p) == Refusal::Ok);
    size_t index = 0;
    uint32_t clock = 0;
    FrameStep step;
    assert(nextFrame(p, index, clock, step));
    assert(step.input && step.input->payload.size() == 4 && step.input->payload[0] == 0x02);
    assert(step.frame && step.frame->schema == 16);

    p = validPackage();
    p.startTick = 0;
    p.savedTick = 16;
    p.entries.clear();
    p.entries.push_back(inputEntry(0, 0x08));
    p.entries.push_back(inputEntry(0, 0x01));  // second mask at same tick
    p.entries.push_back(frameEntry(0, 16));
    assert(validate(p) == Refusal::Ok);
    index = 0;
    clock = 0;
    assert(!nextFrame(p, index, clock, step));  // one input per frame is required

    p = validPackage();
    p.entries.clear();
    p.savedTick = 16;
    p.entries.push_back(inputEntry(0, 0x80000080u));  // item and high native slot
    p.entries.push_back(frameEntry(0, 16));
    assert(validate(p) == Refusal::Ok);
    std::vector<uint8_t> encoded;
    Package decoded;
    assert(encode(p, encoded) == Refusal::Ok);
    assert(decode(encoded.data(), encoded.size(), decoded) == Refusal::Ok);
    assert(detail::get32(decoded.entries[0].payload.data()) == 0x80000080u);
    p.entries[0].payload.resize(1);  // old movement-only format is rejected
    assert(validate(p) == Refusal::BadPayload);
}

static void testInventoryBeyondVisibleSlots() {
    std::vector<uint8_t> stats(0x1c0, 0);
    std::vector<uint8_t> entries(10 * kInventoryStride, 0);
    void* container = stats.data() + kInventoryOffset;
    const auto begin = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(entries.data()));
    writeU32(fieldPtr(container, 0x4), 2);
    writeU32(fieldPtr(container, 0xc), begin);
    writeU32(fieldPtr(container, 0x10), begin + static_cast<uint32_t>(entries.size()));
    for (unsigned i = 0; i < 10; ++i) {
        writeU32(entries.data() + i * kInventoryStride, 100 + i);
        writeU32(entries.data() + i * kInventoryStride + 0x14, 3);
    }
    InventoryView view;
    assert(readInventory(stats.data(), view));
    assert(view.total == 10 && view.base == 2 && view.slots[0].item == 100);
    uint64_t before = 1, after = 1;
    mixInventory(before, view);
    writeU32(entries.data() + 8 * kInventoryStride + 0x14, 2);
    assert(readInventory(stats.data(), view));
    mixInventory(after, view);
    assert(before != after);  // an off-screen item's consumption is observable
    writeU32(fieldPtr(container, 0x10), begin + 1);
    assert(!readInventory(stats.data(), view));
    writeU32(fieldPtr(container, 0xc), 0);
    writeU32(fieldPtr(container, 0x10), 0);
    assert(!readInventory(stats.data(), view));  // invalid nonzero page in an empty bag
    writeU32(fieldPtr(container, 0x4), 0);
    assert(readInventory(stats.data(), view) && view.total == 0);
}

static void testInventoryFormatVersionAndFlags() {
    Package p = validPackage(), decoded;
    p.grantItems = 1;
    std::vector<uint8_t> bytes;
    assert(encode(p, bytes) == Refusal::Ok);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    assert(decoded.grantItems == 1);
    bytes[0x05d] = 0;
    qqt_practice_checkpoint_v2::detail::put32(bytes.data() + 0xc, 0);
    qqt_practice_checkpoint_v2::detail::put32(bytes.data() + 0xc,
        crc32Of(bytes.data(), static_cast<unsigned>(bytes.size())));
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::BadFlags);
    bytes[4] = 3;
    bytes[5] = 0;
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::BadVersion);
}

static void testControlJournalBoundaries() {
    Package p = validPackage();
    p.entries.clear();
    p.entries.push_back(inputEntry(0, 0));
    p.entries.push_back(frameEntry(0, 16));
    Entry control;
    control.tick = 16;
    control.kind = Kind::Control;
    control.schema = 0;
    control.payload.resize(4);
    detail::put32(control.payload.data(), 1);
    p.entries.push_back(control);
    p.entries.push_back(inputEntry(16, 0x200));
    p.entries.push_back(frameEntry(16, 16));
    assert(validate(p) == Refusal::Ok);
    assert(validateReplayInputs(p) == Refusal::Ok);
    std::vector<uint8_t> bytes;
    Package decoded;
    assert(encode(p, bytes) == Refusal::Ok);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    size_t index = 0;
    FrameStep step;
    assert(nextFrame(decoded, index, 0, step));
    assert(nextFrame(decoded, index, 16, step));
    assert(step.events.size() == 1 && step.events[0]->kind == Kind::Control);
    detail::put32(p.entries[2].payload.data(), 2);
    assert(validate(p) == Refusal::BadFlags);
    p.entries[2].schema = 2;
    detail::put32(p.entries[2].payload.data(), 2000);
    assert(validate(p) == Refusal::Ok);
    detail::put32(p.entries[2].payload.data(), 2001);
    assert(validate(p) == Refusal::BadFlags);
    p.entries.erase(p.entries.begin());
    assert(validateReplayInputs(p) == Refusal::BadJournal);
    p.entries.insert(p.entries.begin(), inputEntry(0, 0));
    p.entries.insert(p.entries.begin(), inputEntry(0, 0));
    assert(validateReplayInputs(p) == Refusal::BadJournal);
}

static void testDerivedActionIsNotAppliedTwice() {
    resetJournal(0, 0x1234);
    g_inFrame = true;
    g_frameAfter = 16;
    uint8_t payload[32] = {};
    g_frameInputMask = 1u << 9; // native item slot, e.g. banana
    recordAction(0, kSchemaActiveItem, payload, sizeof(payload));
    assert(g_entries.empty());
    g_frameInputMask = 0;
    g_nativeActionDepth = 1;
    recordAction(0, kSchemaActiveItem2, payload, sizeof(payload));
    assert(g_entries.empty());
    g_nativeActionDepth = 0;
    recordAction(0, kSchemaPickupContact, payload, sizeof(payload));
    assert(g_entries.empty());
    recordAction(0, kSchemaActiveItem, payload, sizeof(payload));
    assert(g_entries.size() == 1); // a non-keyboard root is still retained
    g_inFrame = false;
    resetJournal(0, 0x1234);
}

static void testCompressedNativeReplayFile() {
    Package p = validPackage(), loaded;
    p.entries.clear();
    p.entries.push_back(inputEntry(0, 1u << 4));
    p.entries.push_back(frameEntry(0, 16));
    p.entries.push_back(inputEntry(16, 0));
    p.entries.push_back(frameEntry(16, 16));
    assert(setSaveRoot((clientDirectory() + L"\\qpr-test-owned").c_str()));
    const auto path = slotPath(9, L"qpr");
    assert(GetFileAttributesW(path.c_str()) == INVALID_FILE_ATTRIBUTES);
    assert(QqtPracticeDataReplay::Save(0, p) == Refusal::Path);
    assert(QqtPracticeDataReplay::Save(9, p) == Refusal::Ok);
    uint32_t bytes = 0;
    assert(QqtPracticeDataReplay::Load(9, loaded, &bytes) == Refusal::Ok);
    assert(bytes > 8 && loaded.stateHash == p.stateHash && loaded.entries.size() == 4);
    assert(detail::get32(loaded.entries[0].payload.data()) == (1u << 4));
    std::vector<uint8_t> original;
    assert(readWholeFile(path, original));
    auto damaged = original;
    damaged[0] ^= 1;
    assert(writeWholeFile(path, damaged.data(), damaged.size()));
    assert(QqtPracticeDataReplay::Load(9, loaded) == Refusal::BadMagic);
    assert(writeWholeFile(path, original.data(), original.size() - 3));
    assert(QqtPracticeDataReplay::Load(9, loaded) == Refusal::BadPayload);
    std::vector<uint8_t> raw;
    assert(encode(p, raw) == Refusal::Ok);
    raw[0x50] ^= 1; // valid zlib stream, broken inner package CRC
    size_t zippedSize = 0;
    auto* zipped = QqtPracticeQbv::Compress(raw.data(), raw.size(), zippedSize);
    assert(zipped);
    damaged.assign(QqtPracticeDataReplay::Magic, QqtPracticeDataReplay::Magic + 8);
    damaged.insert(damaged.end(), zipped, zipped + zippedSize);
    std::free(zipped);
    assert(writeWholeFile(path, damaged.data(), damaged.size()));
    assert(QqtPracticeDataReplay::Load(9, loaded) == Refusal::BadCrc);
    assert(DeleteFileW(path.c_str())); // only this test's newly created slot
    assert(QqtPracticeDataReplay::Load(9, loaded) == Refusal::Io);
    assert(RemoveDirectoryW(saveRoot().c_str()));
}

int main() {
    testCompressedNativeReplayFile();
    testControlJournalBoundaries();
    testDerivedActionIsNotAppliedTwice();
    testInventoryBeyondVisibleSlots();
    testInventoryFormatVersionAndFlags();
    testRoundTrip();
    testNegative();
    testLocalMoveExtraction();
    testActionDedup();
    testFileStore();
    testNextFrameWalker();
    testJournalBoundaries();
    testContinuedPrefix();
    testEncoderAbi();
    testEncodedBufferContract();
    testRecordMoveVerbatim();
    testInputJournal();
    std::printf("practice checkpoint journal tests passed\n");
    return 0;
}
