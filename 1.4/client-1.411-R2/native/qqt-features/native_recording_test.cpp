#include "native_recording.h"
#include <cassert>
#include <cstdio>

using namespace QqtRecording;

namespace {
alignas(Event) unsigned char recorder[RingOffset + SlotCount * sizeof(Event)]{};
unsigned char body[PayloadCapacity]{};
unsigned char packet[0x336]{};
unsigned appended = 0, written = 0, finalized = 0;
bool allocate = true;
auto* const ring = reinterpret_cast<Event*>(recorder + RingOffset);

void __thiscall StockBegin(void*) {
    appended = written = finalized = 0;
    std::memcpy(recorder + CountOffset, &appended, sizeof(appended));
}
void __thiscall StockCopy(Event* event, const unsigned char* source) {
    *event = {};
    event->length = DeclaredLength(source);
    event->payload = allocate ? body : nullptr;
    if (allocate) std::memcpy(body, source + 0x0e, event->length);
}
void __thiscall StockAppend(void* owner, const unsigned char* source) {
    Copy(&ring[appended % SlotCount], owner, source);
    ++appended;
    std::memcpy(recorder + CountOffset, &appended, sizeof(appended));
}
void __thiscall StockWrite(const Event* event, void*) {
    assert(event->length <= PayloadCapacity);
    assert(event->payload != body && event->payload != nullptr);
    for (unsigned i = 0; i < event->length; ++i)
        assert(event->payload[i] == 0x79);
    ++written;
}
unsigned char __thiscall StockSerialize(void*, void*) {
    ++finalized;
    return 1;
}
void Queue(uint16_t length) {
    std::memcpy(packet + 8, &length, sizeof(length));
    std::memset(packet + 0x0e, 0x79, PayloadCapacity);
    Append(recorder, nullptr, packet);
}
void WriteFirst() {
    Write(&ring[0], recorder, nullptr);
}
void VerifyRejected() {
    assert(!Serialize(recorder, nullptr, nullptr) && finalized == 1);
    assert(ConsumeSaveNotice() && !ConsumeSaveNotice());
}
}

int main() {
    originalBegin = &StockBegin;
    originalAppend = &StockAppend;
    originalCopy = &StockCopy;
    originalWrite = &StockWrite;
    originalSerialize = &StockSerialize;

    Begin(recorder, nullptr);
    Queue(0);
    WriteFirst();
    // Consume more than a full ring, including the maximum payload and reused slots.
    for (unsigned index = 1; index <= SlotCount + 2; ++index) {
        Queue(PayloadCapacity);
        Write(&ring[index % SlotCount], recorder, nullptr);
    }
    assert(appended == SlotCount + 3 && appended == written);
    assert(Serialize(recorder, nullptr, nullptr) && !ConsumeSaveNotice());

    for (const uint16_t length : {uint16_t(PayloadCapacity + 1), uint16_t(0xffff)}) {
        Begin(recorder, nullptr);
        Queue(length);
        Queue(4);
        assert(appended == 0 && written == 0);
        VerifyRejected();
    }

    Begin(recorder, nullptr);
    Queue(4);
    ring[0].length = 0xffff;
    WriteFirst();
    assert(appended == 1 && written == 0);
    VerifyRejected();

    Begin(recorder, nullptr);
    Queue(4);
    ring[0].length = 5; // Still inside 800, but larger than the owned copy.
    WriteFirst();
    assert(written == 0);
    VerifyRejected();

    Begin(recorder, nullptr);
    allocate = false;
    Queue(4);
    WriteFirst();
    assert(written == 0);
    VerifyRejected();

    Begin(recorder, nullptr);
    allocate = true;
    Queue(4);
    WriteFirst();
    assert(written == 1 && Serialize(recorder, nullptr, nullptr) && !ConsumeSaveNotice());
    std::puts("native recording guards: bounds, write ownership, ring wrap and next round passed");
}
