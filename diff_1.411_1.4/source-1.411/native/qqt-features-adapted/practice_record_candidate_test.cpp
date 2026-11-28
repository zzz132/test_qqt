// Candidate wiring test with injected encoder/append stubs. No game, no net.
#include "practice_record_candidate.h"
#include <cstdio>
#include <cstring>
#include <vector>

namespace C = QqtPracticeRecordCandidate;
namespace R = QqtPracticeEventRecord;
static unsigned checks = 0, failures = 0;
static void Need(bool ok, const char* what) {
    ++checks;
    if (!ok) { ++failures; std::printf("FAIL %s\n", what); }
}

namespace {
struct Fake {
    std::vector<unsigned char> layer = std::vector<unsigned char>(0x58000, 0);
    std::vector<unsigned char> game = std::vector<unsigned char>(0x5000, 0);
    unsigned encodeCalls = 0, appendCalls = 0;
    unsigned lastSchema = 0;
    unsigned char lastIn[4] = {};
    int lastFlag = 0;
    const void* inputPtr = nullptr;
    const void* outPtr = nullptr;
    bool encodeWritesLength = true;
    uint32_t forcedLength = 3;
    unsigned encodeReturn = 0;   // native S_OK is 0; must not gate
    void Setup(unsigned char rec, unsigned char practice, unsigned gameState, bool withGame) {
        layer[0x56eec] = rec;
        layer[0x56f04] = practice;
        const uint32_t g = withGame ? static_cast<uint32_t>(reinterpret_cast<uintptr_t>(game.data())) : 0;
        std::memcpy(&layer[0x7d4], &g, 4);
        const uint32_t state = gameState;
        std::memcpy(&layer[0x56ee0], &state, 4);
        const uint32_t encoder = 0x11110000;
        std::memcpy(&layer[0x7cc], &encoder, 4);
        const uint32_t clock = 777;
        std::memcpy(&game[0x4b48], &clock, 4);
        unsigned count = 0; std::memcpy(&layer[R::OffContainer + R::OffCount], &count, 4);
        unsigned cstate = 1; std::memcpy(&layer[R::OffContainer + R::OffContainerState], &cstate, 4);
    }
};
Fake* gFake = nullptr;
unsigned __stdcall EncodeStub(void* encoder, unsigned schema, void* out, uint32_t* outLength,
                              const void* input, int flag) {
    auto* fake = gFake;
    (void)encoder;
    ++fake->encodeCalls;
    fake->lastSchema = schema;
    fake->lastFlag = flag;
    std::memcpy(fake->lastIn, input, 4);          // input buffer untouched by us
    fake->inputPtr = input;
    fake->outPtr = out;
    auto* bytes = static_cast<unsigned char*>(out);
    bytes[0] = 0xAA; bytes[1] = 0xBB; bytes[2] = 0xCC;
    if (fake->encodeWritesLength) *outLength = fake->forcedLength;   // 4-byte write
    return fake->encodeReturn;
}
void AppendStub(void* container, void* packet, void* context) {
    (void)packet;
    auto* fake = static_cast<Fake*>(context);
    ++fake->appendCalls;
    auto* block = static_cast<unsigned char*>(container);
    unsigned count = 0; std::memcpy(&count, block + R::OffCount, 4);
    ++count; std::memcpy(block + R::OffCount, &count, 4);
}
}  // namespace

int main() {
    Fake fake;
    gFake = &fake;
    C::Recorder rec;
    unsigned char payload[8] = {1, 2, 3, 4, 0, 0, 0, 0};
    // Uninitialised generation must not record.
    fake.Setup(1, 1, 1, true);
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 0) ==
         C::Result::NoGeneration, "zero generation refuses");
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 42) ==
         C::Result::NoGeneration, "unsynced generation refuses");
    Need(rec.Sync(42, fake.game.data()), "sync adopts the scene generation");
    fake.Setup(1, 1, 1, true);
    auto r = rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 42);
    std::printf("first result=%d\n", (int)r);
    Need(r == C::Result::Recorded, "records under full gate");
    Need(fake.encodeCalls == 1 && fake.appendCalls == 1, "encoder and append each called once");
    Need(fake.lastSchema == 0x0fa3, "encoder receives the schema");
    Need(fake.inputPtr != fake.outPtr, "input and output buffers are separate");
    Need(std::memcmp(fake.lastIn, payload, 4) == 0, "encoder sees the original input bytes");
    Need(fake.lastFlag == 1, "encoder receives the trailing flag");
    Need(rec.diag().lastEncodedLength == 3, "4-byte length output is recorded");
    Need(rec.diag().accepted == 1 && rec.diag().recorded[0x0fa3 - 0xfa2] == 1, "diagnostics count it");
    auto again = rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 42);
    Need(again == C::Result::Duplicate, "capture+delivery duplicate dropped");
    Need(rec.diag().duplicates == 1, "duplicate counted");
    payload[0] = 9;
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 42) ==
         C::Result::Recorded, "different payload records");
    fake.Setup(0, 1, 1, true);
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 42) ==
         C::Result::NotRequested, "no request refuses");
    fake.Setup(1, 0, 1, true);
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 42) ==
         C::Result::NotPractice, "non-practice refuses");
    fake.Setup(1, 1, 2, true);
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 42) ==
         C::Result::NotInGame, "state 2 refuses");
    fake.Setup(1, 1, 1, true);
    const unsigned calls = fake.appendCalls;
    Need(rec.Record(fake.layer.data(), 0x0fa1, payload, 4, &EncodeStub, &AppendStub, &fake, 42) ==
         C::Result::UnsupportedSchema, "FA1 not recorded");
    Need(rec.Record(fake.layer.data(), 0x0fa6, payload, 4, &EncodeStub, &AppendStub, &fake, 42) ==
         C::Result::UnsupportedSchema, "FA6 not recorded");
    Need(fake.appendCalls == calls, "refusals append nothing");
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 99) ==
         C::Result::NoGeneration, "stale generation refuses");
    Need(rec.Sync(99, fake.game.data()), "scene switch resets the recorder");
    Need(rec.diag().accepted == 0 && rec.diag().duplicates == 0, "counters reset on scene change");
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 42) ==
         C::Result::NoGeneration, "previous generation no longer records");
    // Native ignores the encoder return value, so a 0 (S_OK) with a valid
    // length must still record. A zero or oversized length must not.
    fake.encodeReturn = 0;
    fake.encodeWritesLength = false;
    Need(rec.Record(fake.layer.data(), 0x0fa4, payload, 4, &EncodeStub, &AppendStub, &fake, 99) ==
         C::Result::EncodeFailed, "unwritten length refuses");
    fake.encodeWritesLength = true;
    fake.forcedLength = 0x321;
    Need(rec.Record(fake.layer.data(), 0x0fa4, payload, 4, &EncodeStub, &AppendStub, &fake, 99) ==
         C::Result::EncodeFailed, "oversized length refuses");
    fake.forcedLength = 3;
    Need(rec.Record(fake.layer.data(), 0x0fa4, payload, 4, &EncodeStub, &AppendStub, &fake, 99) ==
         C::Result::Recorded, "zero/S_OK return with a valid length records");
    Need(rec.diag().lastEncoderReturn == 0 && rec.diag().lastEncodedLength == 3,
         "encoder return is observed but not used as success");
    fake.encodeReturn = 1;
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 99) ==
         C::Result::Recorded, "non-zero return does not matter either");
    fake.encodeReturn = 0;
    fake.Setup(0, 1, 1, true);
    const unsigned long long acceptedBeforeStop = rec.diag().accepted;
    Need(rec.Record(fake.layer.data(), 0x0fa3, payload, 4, &EncodeStub, &AppendStub, &fake, 99) ==
         C::Result::NotRequested, "recording stop refuses");
    Need(rec.diag().accepted == acceptedBeforeStop, "stop does not fake success");
    fake.Setup(1, 1, 1, true);
    rec.Sync(100, fake.game.data());
    for (unsigned schema = 0xfa2; schema <= 0xfa5; ++schema) {
        unsigned char p2[4] = {static_cast<unsigned char>(schema), 0, 0, 0};
        Need(rec.Record(fake.layer.data(), schema, p2, 4, &EncodeStub, &AppendStub, &fake, 100) ==
             C::Result::Recorded, "FA2..FA5 all recordable");
    }
    // --- 0x0FA3 placement identity ---------------------------------------
    // The same placement can reach the ordinary and the immediate sender on
    // different clock values; the clock is not part of the placement key.
    {
        C::Recorder place;
        fake.Setup(1, 1, 1, true);
        Need(place.Sync(200, fake.game.data()), "placement scene synced");
        auto clock = [&](uint32_t value) { std::memcpy(&fake.game[0x4b48], &value, 4); };
        auto record = [&](unsigned schema, const void* data, unsigned short size) {
            return place.Record(fake.layer.data(), schema, data, size, &EncodeStub, &AppendStub,
                                &fake, 200);
        };
        unsigned char a[15] = {};
        unsigned char b[15] = {};
        // owner = 0x1234, ClientTime = 0x01020304 in the first six bytes.
        a[0] = 0x34; a[1] = 0x12; a[2] = 0x04; a[3] = 0x03; a[4] = 0x02; a[5] = 0x01;
        std::memcpy(b, a, sizeof(b));
        b[9] = 0x7f;   // the local path rewrites a trailing mode byte
        clock(1000);
        Need(record(0x0fa3, a, sizeof(a)) == C::Result::Recorded, "first placement records");
        clock(1001);
        Need(record(0x0fa3, a, sizeof(a)) == C::Result::Duplicate,
             "same placement at the next clock is a duplicate");
        clock(1016);
        Need(record(0x0fa3, b, sizeof(b)) == C::Result::Duplicate,
             "same owner+ClientTime with a rewritten trailing byte is a duplicate");
        unsigned char c[15] = {};
        std::memcpy(c, a, sizeof(c));
        c[2] ^= 0x01;   // a different ClientTime is a different placement
        clock(1017);
        Need(record(0x0fa3, c, sizeof(c)) == C::Result::Recorded, "different ClientTime records");
        clock(1017 + 60000);
        Need(record(0x0fa3, c, sizeof(c)) == C::Result::Recorded,
             "same identity outside the 60 s window records again");
        // Non-placement schemas keep the exact clock+payload rule.
        clock(2000);
        Need(record(0x0fa4, a, sizeof(a)) == C::Result::Recorded, "FA4 records");
        clock(2001);
        Need(record(0x0fa4, a, sizeof(a)) == C::Result::Recorded,
             "FA4 at a different clock is a new event");
        Need(place.diag().fa2CallsiteFound == 0, "FA2 detour mask starts at zero");
        place.SetFa2CallsiteMask(3);
        place.Sync(201, fake.game.data());
        Need(place.diag().fa2CallsiteFound == 3, "FA2 detour mask survives a scene reset");
    }
    // --- complete-log hook (the QBV writer's only data source) -------------
    // The hook must see the encoded blob of every accepted event, including an
    // event the native 0x400 ring refuses: that refusal is what truncates the
    // native file to the first 1024 events, so the log is the only place a long
    // session survives.
    {
        struct Captured {
            unsigned calls = 0;
            uint32_t tick = 0, sequence = 0;
            unsigned schema = 0;
            uint16_t size = 0;
            unsigned char bytes[4] = {};
        };
        static Captured captured;
        static void (*hook)(uint32_t, unsigned, const void*, uint16_t, uint32_t) =
            [](uint32_t tick, unsigned schema, const void* payload, uint16_t size,
               uint32_t sequence) {
                ++captured.calls;
                captured.tick = tick;
                captured.schema = schema;
                captured.size = size;
                captured.sequence = sequence;
                if (payload && size <= sizeof(captured.bytes))
                    std::memcpy(captured.bytes, payload, size);
            };
        C::LogHook() = hook;
        C::Recorder hooked;
        fake.Setup(1, 1, 1, true);
        Need(hooked.Sync(300, fake.game.data()), "hook scene synced");
        unsigned char event[4] = {0x31, 0x32, 0x33, 0x34};
        Need(hooked.Record(fake.layer.data(), 0x0fa2, event, sizeof(event), &EncodeStub,
                           &AppendStub, &fake, 300) == C::Result::Recorded,
             "hooked event records");
        Need(captured.calls == 1, "hook fired once");
        Need(captured.tick == 777 && captured.schema == 0x0fa2 && captured.size == 3 &&
                 captured.sequence == 1,
             "hook sees tick/schema/encoded length/sequence");
        Need(captured.bytes[0] == 0xAA && captured.bytes[1] == 0xBB && captured.bytes[2] == 0xCC,
             "hook sees the encoded blob, not the input");
        // Ring full: the native append is refused, the log still gets the event.
        fake.Setup(1, 1, 1, true);
        unsigned full = R::RingCapacity;
        std::memcpy(&fake.layer[R::OffContainer + R::OffCount], &full, 4);
        unsigned char later[15] = {0x41, 0x42, 0x43, 0x44, 0x45, 0x46};
        Need(hooked.Record(fake.layer.data(), 0x0fa3, later, sizeof(later), &EncodeStub,
                           &AppendStub, &fake, 300) == C::Result::AppendFailed,
             "full ring reports append-failed");
        Need(captured.calls == 2, "event refused by the ring is still logged");
        Need(captured.schema == 0x0fa3, "logged schema is the refused one");
        Need(hooked.diag().appendFailed == 1, "append failure counted");
        C::LogHook() = nullptr;
        const unsigned calls = captured.calls;
        unsigned char after[4] = {0x51, 0x52, 0x53, 0x54};
        Need(hooked.Record(fake.layer.data(), 0x0fa3, after, sizeof(after), &EncodeStub,
                           &AppendStub, &fake, 300) == C::Result::AppendFailed,
             "ring still full after hook removal");
        Need(captured.calls == calls, "no hook call after removal");
    }
    std::printf("{\"checks\":%u,\"failures\":%u,\"accepted\":%llu,\"duplicates\":%llu,"
                "\"refused\":%llu,\"network_send\":false}\n",
                checks, failures, (unsigned long long)rec.diag().accepted,
                (unsigned long long)rec.diag().duplicates,
                (unsigned long long)rec.diag().refused);
    return failures ? 23 : 0;
}
