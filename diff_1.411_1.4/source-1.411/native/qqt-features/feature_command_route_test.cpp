#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "feature_commands.h"
#include <array>
#include <cassert>
#include <cstdio>
#include <stdexcept>
#include <thread>

namespace feature = QqtFeatureCommands;
using Context = std::array<unsigned char,0xc600>;
static thread_local Context context{}, before{};
static thread_local int called=0;

static uint32_t Get(unsigned offset) {
    uint32_t value=0;std::memcpy(&value,context.data()+offset,4);return value;
}
static void Set(unsigned offset,uint32_t value) {
    std::memcpy(context.data()+offset,&value,4);
}
static void Prepare(uint32_t whisper,uint32_t kin) {
    context.fill(0x6d);
    Set(0xc5b0,whisper);Set(0xc5dc,kin);
    // The recipient names and other state must survive, as must the draft UI
    // represented by untouched bytes. No chat setter is part of this API.
    before=context;called=0;
}
static void Preserved() {
    assert(context==before);
    assert(feature::sending==nullptr && !feature::isolateRoute);
    assert(feature::isolatedContext==nullptr);
}
static void __cdecl Accepted(int target,const char* text) {
    assert(target==0);++called;
    assert(feature::Classify(context.data(),text)==1);
    assert(Get(0xc5b0)==0 && Get(0xc5dc)==0);
    auto onlySelectors=before;
    const uint32_t zero=0;
    std::memcpy(onlySelectors.data()+0xc5b0,&zero,4);
    std::memcpy(onlySelectors.data()+0xc5dc,&zero,4);
    assert(context==onlySelectors);
    // Native senders may validate the same control again. They must retain
    // their first saved route until the complete synchronous send returns.
    assert(feature::Classify(context.data(),text)==1);
    assert(!feature::DispatchControl(Accepted,text));
}
static void __cdecl RejectedBeforeValidator(int,const char*) { ++called; }
static void __cdecl MismatchedText(int,const char*) {
    ++called;assert(feature::Classify(context.data(),"/qqt screen source") == -1);
}
static void __cdecl ThrowsAfterValidation(int target,const char* text) {
    Accepted(target,text);throw std::runtime_error("fixture transport failure");
}
static void __cdecl DifferentContext(int target,const char* text) {
    Accepted(target,text);
    Context different=before;
    assert(feature::Classify(different.data(),text)==-1);
    assert(different==before);
}
static void RunRoutes() {
    for(uint32_t whisper:{0u,1000002u}) for(uint32_t kin:{0u,7u}) {
        Prepare(whisper,kin);
        for(int poll=0;poll<60;++poll) {
            assert(feature::DispatchControl(Accepted,"/qqt screen status"));
            Preserved();
        }
        assert(called==60);
        for (const char* inventory : {"/qqt inventory page 1 0123456789abcdef",
                                     "/qqt inventory count 0 0123456789abcdef"}) {
            Prepare(whisper,kin);
            assert(feature::DispatchControl(Accepted,inventory));
            Preserved();
        }
        assert(!feature::Allowed("/qqt inventory-other page 1 0123456789abcdef"));
        Prepare(whisper,kin);
        assert(!feature::DispatchControl(RejectedBeforeValidator,"/qqt screen status"));
        assert(called==1);Preserved();
        Prepare(whisper,kin);
        assert(!feature::DispatchControl(MismatchedText,"/qqt screen status"));
        assert(called==1);Preserved();
        Prepare(whisper,kin);
        try { feature::DispatchControl(ThrowsAfterValidation,"/qqt screen status");assert(false); }
        catch(const std::runtime_error&) {}
        Preserved();
        Prepare(whisper,kin);
        assert(feature::DispatchControl(DifferentContext,"/qqt screen status"));
        Preserved();
        // All activity receipts retain the upstream draft/route guarantees,
        // including repeated native validation and exception unwinding.
        for(const char* receipt:{
            "/qqt activities 00000000000000000000000000000001 landed 456 32005 3 2 60000",
            "/qqt activities 00000000000000000000000000000001 pickup 456 32005 100 140 60000 59999",
            "/qqt activities 00000000000000000000000000000001 pickup-confirm 456 32005 100 140 60000 59999 1"
        }) {
            assert(feature::SceneReceipt(receipt));
            Prepare(whisper,kin);
            assert(feature::DispatchControl(Accepted,receipt));Preserved();
            Prepare(whisper,kin);
            try { feature::DispatchControl(ThrowsAfterValidation,receipt);assert(false); }
            catch(const std::runtime_error&) {}
            Preserved();
        }
        // Merely setting a scoped text cannot bypass private/kin validation.
        feature::sending="/qqt screen status";
        assert(feature::Classify(context.data(),feature::sending)==((whisper||kin)?-1:1));
        assert(context==before);feature::sending=nullptr;
        assert(feature::Classify(context.data(),"/qqt screen status")==0);
        Preserved();
    }
}
int main() {
    static_assert(sizeof(void*)==4,"run original client ABI tests as x86");
    Prepare(99,1);
    for(const char* text:{"ordinary draft","/qqt say draft","/qqt screen status\ntext", ""}) {
        assert(!feature::DispatchControl(Accepted,text));Preserved();
    }
    assert(!feature::DispatchControl(nullptr,"/qqt screen status"));
    assert(!feature::DispatchControl(Accepted,nullptr));
    assert(feature::Classify(nullptr,"anything")==0);
    feature::sending="/qqt screen status";
    assert(feature::Classify(nullptr,feature::sending)==-1);feature::sending=nullptr;
    RunRoutes();
    std::thread other([] { RunRoutes(); });
    RunRoutes();other.join();Preserved();
    std::puts("PASS: public/whisper/kin control sends preserve all route/draft state; rejection, exception, repeat, nesting, thread and ordinary-chat guards hold");
}
