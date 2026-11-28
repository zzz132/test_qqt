// Targeted fixture for the strict PLAYER_STATUS decode return check.
// It compiles the real native_replay.h header and calls its Decode/PreparePlayer
// through the same flattened thiscall->stdcall chain the game uses. The codec
// behind 0x5a1de1/layer+0x7cc/vtable+0x14 is a stub that replays the recorded
// QQTEncoder.dll statuses (TDR-PLAYER-CONTRACT.json rows: 152B -> 0,
// truncated 151B -> 1). The 0x5f30b0 wrapper bytes below are the original
// Client code copied from ENCODER-STRICT-DECODE-ASM.json, so the setge
// false-accept is reproduced by original instructions, not by a stub copy.
// Does not load Client.exe/QQTEncoder.dll, open a replay, or touch a process.
#include <windows.h>
#include <algorithm>
#include <array>
#include <climits>
#include <cstdio>
#include <cstring>
#include <vector>
#include "native_replay.h"

static unsigned checks = 0, failures = 0;
#define CHECK(x) do { ++checks; if (!(x)) { ++failures; std::printf("FAIL line %d: %s\n", __LINE__, #x); } } while (0)

using QqtReplay::Block;
using QqtReplay::Bytes;

static std::array<unsigned char, 0x1000> layer{};
static std::array<unsigned char, 0x40> encoder{};
static std::array<void*, 8> vtable{};
static const Block* expectedBlock = nullptr;

// Recorded behaviour of the original TDR decoder for the two fixture wires.
static int forcedStatus = INT32_MIN;
static unsigned emitItems = 0, emitKin = 17;
static bool emitNickNul = true;
struct Call {
    void* self = nullptr;
    unsigned schema = 0, length = 0, flag = 0;
    void* output = nullptr;
    const void* wire = nullptr;
    unsigned calls = 0;
};
static Call lastCall;

static int __stdcall RecordedTdrStub(void* self, unsigned schema, void* output,
                                     const void* wire, unsigned length, unsigned flag) {
    ++lastCall.calls;
    lastCall.self = self; lastCall.schema = schema; lastCall.output = output;
    lastCall.wire = wire; lastCall.length = length; lastCall.flag = flag;
    if (self != encoder.data() || schema != QqtReplay::PlayerSchema || !output || !wire || flag != 1) return 1;
    if (expectedBlock && (wire != reinterpret_cast<const unsigned char*>(expectedBlock) + sizeof(Block) ||
                          length != expectedBlock->length)) return 1;
    // Original DLL: 152-byte KinNameLen17 wire decodes (0); the same wire with
    // its last byte removed returns +1 after writing through 0x23bc.
    int status = length >= 152 ? 0 : 1;
    if (forcedStatus != INT32_MIN) status = forcedStatus;
    if (status != 0) return status;
    auto* out = static_cast<unsigned char*>(output);
    std::memset(out, 0, QqtReplay::DecodedPlayerSize);
    std::memcpy(out + QqtReplay::NickOffset, "fixture", 7);
    if (!emitNickNul) std::memset(out + QqtReplay::NickOffset, 'x', QqtReplay::NickLimit);
    const uint16_t items = static_cast<uint16_t>(emitItems), kin = static_cast<uint16_t>(emitKin);
    std::memcpy(out + QqtReplay::ItemCountOffset, &items, sizeof(items));
    std::memcpy(out + QqtReplay::KinNameLengthOffset, &kin, sizeof(kin));
    return 0;
}

static uintptr_t Esp() {
    uintptr_t value = 0;
    __asm__ __volatile__("movl %%esp, %0" : "=r"(value));
    return value;
}

static void Put(uintptr_t at, const void* bytes, size_t size) {
    std::memcpy(reinterpret_cast<void*>(at), bytes, size);
}

// Compressed view of a wire payload with its Block header, 0xc bytes.
struct Wire {
    std::vector<unsigned char> storage;
    Wire(unsigned length) : storage(sizeof(Block) + length) {
        auto* block = reinterpret_cast<Block*>(storage.data());
        block->vtable = 0; block->schema = QqtReplay::PlayerSchema; block->length = length;
        std::memcpy(storage.data() + sizeof(Block), "wire", 4);
    }
    const Block* block() const { return reinterpret_cast<const Block*>(storage.data()); }
};

int main() {
    // Original 0x5f30b0..0x5f30f0 bytes: 0x5f30e4 test eax,eax / 0x5f30e6 setge al.
    static const unsigned char originalWrapper[0x41] = {
        0x56,0x8b,0xf1,0x8b,0x46,0x04,0x3b,0x44,0x24,0x08,0x75,0x2f,0x83,0x7c,0x24,0x0c,
        0x00,0x74,0x28,0xe8,0x19,0xed,0xfa,0xff,0x6a,0x01,0x8b,0x80,0xcc,0x07,0x00,0x00,
        0xff,0x76,0x08,0x8d,0x56,0x0c,0x8b,0x08,0x52,0xff,0x74,0x24,0x18,0xff,0x76,0x04,
        0x50,0xff,0x51,0x14,0x85,0xc0,0x0f,0x9d,0xc0,0xeb,0x02,0x32,0xc0,0x5e,0xc2,0x08,
        0x00
    };
    for (const uintptr_t address : {0x5a0000u, 0x5f0000u}) {
        auto* arena = VirtualAlloc(reinterpret_cast<void*>(address), 0x10000,
                                   MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
        if (arena != reinterpret_cast<void*>(address)) {
            std::printf("Fixture address unavailable: %p error=%lu\n",
                        reinterpret_cast<void*>(address), GetLastError());
            return 2;
        }
    }
    // Structure of the embedded original wrapper: rel32 call to 0x5a1de1 at +0x13.
    CHECK(originalWrapper[0x13] == 0xe8);
    uint32_t relative = 0;
    std::memcpy(&relative, originalWrapper + 0x14, sizeof(relative));
    CHECK(0x5f30b0 + 0x13 + 5 + relative == 0x5a1de1);
    CHECK(originalWrapper[52] == 0x85 && originalWrapper[54] == 0x0f && originalWrapper[55] == 0x9d);

    // Fixture-side layer: 0x5a1de1 returns it, layer+0x7cc holds the encoder,
    // encoder[0] is the interface vtable and vtable+0x14 the strict decoder.
    vtable[0x14 / sizeof(void*)] = reinterpret_cast<void*>(&RecordedTdrStub);
    void* encoderAddress = encoder.data();
    std::memcpy(layer.data() + 0x7cc, &encoderAddress, sizeof(encoderAddress));
    unsigned char* encoderVtable = reinterpret_cast<unsigned char*>(vtable.data());
    std::memcpy(encoder.data(), &encoderVtable, sizeof(encoderVtable));
    unsigned char layerThunk[] = {0xb8,0,0,0,0,0xc3};
    const auto layerAddress = reinterpret_cast<uintptr_t>(layer.data());
    std::memcpy(layerThunk + 1, &layerAddress, sizeof(uint32_t));
    Put(0x5a1de1, layerThunk, sizeof(layerThunk));
    Put(0x5f30b0, originalWrapper, sizeof(originalWrapper));
    using WrapperFn = unsigned char (__thiscall*)(Block*, unsigned, void*);
    const auto originalWrapperCall = reinterpret_cast<WrapperFn>(0x5f30b0);

    std::array<unsigned char, QqtReplay::DecodedPlayerSize + 32> decoded{};
    decoded.fill(0xa5);
    Wire full(152), truncated(151);

    // Positive control: 152-byte KinNameLen17 wire, real status 0.
    expectedBlock = full.block();
    lastCall = {};
    const auto espBefore = Esp();
    const bool acceptedFull = QqtReplay::Decode(full.block(), decoded.data());
    CHECK(Esp() == espBefore); // stdcall callee removed exactly its 0x18 arguments
    CHECK(acceptedFull);
    CHECK(lastCall.calls == 1);
    CHECK(lastCall.self == encoder.data());            // this = layer[0x7cc]
    CHECK(lastCall.wire == full.storage.data() + sizeof(Block)); // wire = Block+0xc
    CHECK(lastCall.length == 152);                     // Block+0x08
    CHECK(lastCall.flag == 1);                         // original flag push 1
    CHECK(lastCall.schema == QqtReplay::PlayerSchema);
    CHECK(std::memcmp(decoded.data() + QqtReplay::KinNameLengthOffset, "\x11\x00", 2) == 0);
    CHECK(std::all_of(decoded.begin() + QqtReplay::DecodedPlayerSize, decoded.end(),
                      [](unsigned char value) { return value == 0xa5; }));

    // P2 negative: the real decoder returns +1 for the 151-byte truncation,
    // while item count, KinNameLen and the nickname NUL still pass.
    expectedBlock = truncated.block();
    lastCall = {};
    CHECK(!QqtReplay::Decode(truncated.block(), decoded.data()));
    CHECK(lastCall.calls == 1 && lastCall.length == 151);

    // The original Client wrapper turns that same +1 into true.
    CHECK(originalWrapperCall(const_cast<Block*>(full.block()), QqtReplay::PlayerSchema, decoded.data()) == 1);
    CHECK(originalWrapperCall(const_cast<Block*>(truncated.block()), QqtReplay::PlayerSchema, decoded.data()) == 1);

    // Any other non-zero status is a failure, even with decodable content.
    expectedBlock = full.block();
    for (const int status : {1, 2, -1, 0x7fffffff}) {
        forcedStatus = status;
        CHECK(!QqtReplay::Decode(full.block(), decoded.data()));
    }
    forcedStatus = INT32_MIN;

    // Existing damage and bounds protections must remain in place.
    emitItems = 500; CHECK(QqtReplay::Decode(full.block(), decoded.data()));
    emitItems = 501; CHECK(!QqtReplay::Decode(full.block(), decoded.data()));
    emitItems = 0;
    emitKin = 17; CHECK(QqtReplay::Decode(full.block(), decoded.data()));
    emitKin = 18; CHECK(!QqtReplay::Decode(full.block(), decoded.data()));
    emitKin = 17;
    emitNickNul = false; CHECK(!QqtReplay::Decode(full.block(), decoded.data()));
    emitNickNul = true;
    // Non-player schema and a missing layer must fail without a codec call.
    expectedBlock = nullptr;
    lastCall = {};
    Block other = *full.block();
    other.schema = 0xfbb;
    CHECK(!QqtReplay::Decode(&other, decoded.data()));
    CHECK(lastCall.calls == 0);
    const auto savedThunk = std::array<unsigned char, 6>{layerThunk[0], layerThunk[1], layerThunk[2],
        layerThunk[3], layerThunk[4], layerThunk[5]};
    const unsigned char nullLayer[] = {0x31,0xc0,0xc3};
    Put(0x5a1de1, nullLayer, sizeof(nullLayer));
    CHECK(!QqtReplay::Decode(full.block(), decoded.data()));
    Put(0x5a1de1, savedThunk.data(), savedThunk.size());

    // Whole-file path still rejects before/through the new gate.
    auto makePlayer = [](unsigned size) {
        Bytes wire(size, 0);
        wire[81] = 0; wire[82] = 0;
        QqtReplay::PlayerBlock player;
        player.header = {0, QqtReplay::PlayerSchema, size};
        std::memcpy(player.wire.data(), wire.data(), size);
        Bytes extended;
        const QqtReplay::WireBlock block{wire.data(), QqtReplay::PlayerSchema, size};
        const QqtReplay::WireBlock next{nullptr, 0, 0};
        return std::make_pair(QqtReplay::PreparePlayer(block, next, extended), extended);
    };
    QqtReplay::pendingPlayers = {};
    expectedBlock = nullptr;
    CHECK(makePlayer(152).first);
    CHECK(makePlayer(151).first == false); // truncated wire reaches the strict gate
    expectedBlock = nullptr;

    std::printf("{\"checks\":%u,\"failures\":%u,\"legal152\":\"accepted\","
                "\"truncated151\":\"rejected\",\"original_wrapper_151\":\"setge true\","
                "\"status_plus1\":\"rejected\",\"scope\":\"compiled header Decode + original wrapper bytes; "
                "codec statuses replayed from TDR-PLAYER-CONTRACT.json rows 5-6; no game run\"}\n",
                checks, failures);
    return failures ? 1 : 0;
}
