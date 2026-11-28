// Executes owned copies of the two exact retail placement sound blocks,
// singleton getter and sound-body. Only the final sound-device endpoint is
// substituted. No Client.exe process, GUI, audio device or network is used.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST
#include <windows.h>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <vector>
#include "practice_bubble_sound.h"
namespace sound=qqt_practice_bubble_sound;
static unsigned checks=0,deviceCalls=0;
static const char* deviceName=nullptr;
static int deviceRepeat=0;
static void need(bool value,const char* label) {
    ++checks;if (!value) { std::fprintf(stderr,"FAIL %s\n",label);std::exit(1); }
}
template<class T>static void put(void* object,unsigned offset,T value) {
    std::memcpy(static_cast<unsigned char*>(object)+offset,&value,sizeof(value));
}
static unsigned char game[0x100]={},otherGame[0x100]={},actor[0x400]={},otherActor[0x400]={},bubble[0x40]={};
static uint64_t generation=3;
static bool active=true;
static bool scope(const void* g,uint64_t gen,const void* a) {
    return active && g==game && gen==generation && a==actor;
}
static void __cdecl device(const char* name,int repeat) {
    ++deviceCalls;deviceName=name;deviceRepeat=repeat;
}
extern "C" __attribute__((used,naked)) void InvokeRetailPlacement(void*,void*,void*) {
    __asm__ volatile("pushl %esi\n\tpushl %edi\n\tmovl 12(%esp),%eax\n\t"
        "movl 16(%esp),%edi\n\tmovl 20(%esp),%esi\n\tcall *%eax\n\tpopl %edi\n\tpopl %esi\n\tret");
}
static void invoke(void* entry,void* placingActor=actor,void* placedBubble=bubble) {
    uintptr_t before=0,after=0;
    __asm__ volatile("movl %%esp,%0":"=r"(before));
    InvokeRetailPlacement(entry,placingActor,placedBubble);
    __asm__ volatile("movl %%esp,%0":"=r"(after));
    need(before==after,"original push/getter/thiscall bridge and ret4 preserve ESP");
}
static sound::Context context(){return {game,generation,actor};}
static sound::Packet request(unsigned row=2,unsigned col=4,uint32_t due=250) {
    sound::Packet packet{};put<uint16_t>(packet.data(),0,7);put<uint32_t>(packet.data(),2,due);
    put<uint32_t>(packet.data(),6,9);packet[10]=static_cast<unsigned char>(row);
    packet[11]=static_cast<unsigned char>(col);put<uint16_t>(packet.data(),12,8);return packet;
}
static void materialize(const sound::Packet& packet) {
    put<uint16_t>(actor,0x328,sound::read<uint16_t>(packet.data(),0));
    put<uint16_t>(bubble,0x1c,sound::read<uint16_t>(packet.data(),0));
    put<uint32_t>(bubble,0x24,sound::read<uint32_t>(packet.data(),2));
    put<uint32_t>(bubble,4,sound::read<uint32_t>(packet.data(),6));
    put<int16_t>(bubble,0x28,packet[10]);put<int16_t>(bubble,0x2a,packet[11]);
    put<uint16_t>(bubble,0x1e,sound::read<uint16_t>(packet.data(),12));
}
static unsigned credits(){unsigned count=0;for(const auto& credit:sound::state.credits)count+=credit.used;return count;}
int main(int argc,char** argv) {
    need(argc==2,"retail fixture supplied");std::ifstream input(argv[1],std::ios::binary);
    std::vector<unsigned char> bytes((std::istreambuf_iterator<char>(input)),{});
    need(!bytes.empty(),"retail mapped bytes read");
    // Private allocation never touches another process. Absolute operands of
    // the tiny executed blocks are relocated after preflight and installation;
    // complete original relative calls remain unchanged within this mapping.
    auto* base=static_cast<unsigned char*>(VirtualAlloc(nullptr,bytes.size(),
        MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE));
    need(base!=nullptr,"private retail-code fixture allocated");
    std::memcpy(base,bytes.data(),bytes.size());qqt_practice_latency::Image image{base,bytes.size()};
    need(sound::preflight(image),"all exact native sound ABIs and both callsites match");
    for(uintptr_t address:{sound::kGetter,sound::kPlay,sound::kName,uintptr_t(0x5b0a11),uintptr_t(0x610d94)}) {
        auto* at=image.at(address,1);const auto saved=*at;*at^=1;
        qqt_practice_latency::Transaction invalid(image);
        need(!sound::plan(image,0x10001000,invalid),"modified ABI/name/callsite rejects complete plan");*at=saved;
    }
    qqt_practice_latency::Transaction rollback(image);
    need(sound::plan(image,0x10001000,rollback),"both native sound callsites planned together");
    need(!rollback.commit(1),"injected second write failure rolls back first");
    need(sound::preflight(image),"failed install leaves complete original sound path");
    need(!sound::install(image,nullptr),"missing practice scope cannot install");
    need(sound::install(image,scope),"production transactional installer succeeds");
    // Keep the entire native getter and ret4 sound-body. Its already-initialized
    // flag avoids unrelated CRT startup. Redirect only final audio endpoint.
    *image.at(0x804a6c,1)|=1;
    put<uint32_t>(image.at(sound::kGetter,44),2,reinterpret_cast<uint32_t>(image.at(0x804a6c,1)));
    put<uint32_t>(image.at(sound::kGetter,44),9,reinterpret_cast<uint32_t>(image.at(0x804a68,1)));
    put<uint32_t>(image.at(sound::kGetter,44),17,reinterpret_cast<uint32_t>(image.at(0x804a6c,1)));
    put<uint32_t>(image.at(0x5b0a11,17),1,reinterpret_cast<uint32_t>(sound::state.name));
    put<uint32_t>(image.at(0x610d94,17),1,reinterpret_cast<uint32_t>(sound::state.name));
    auto* endpoint=image.at(0x409b0b,5);endpoint[0]=0xe9;
    const uint32_t delta=static_cast<uint32_t>(reinterpret_cast<uintptr_t>(&device)-reinterpret_cast<uintptr_t>(endpoint+5));
    std::memcpy(endpoint+1,&delta,4);
    *image.at(0x5b0a22,1)=0xc3;*image.at(0x610da5,1)=0xc3;
    FlushInstructionCache(GetCurrentProcess(),nullptr,0);
    void* sites[]={image.at(0x5b0a11,17),image.at(0x610d94,17)};
    for(void* site:sites) {
        sound::reset();const auto packet=request();materialize(packet);unsigned before=deviceCalls;
        invoke(site);need(deviceCalls==before+1,"ordinary native placement remains audible");
        need(deviceName==sound::state.name && deviceRepeat==1,"exact native filename and play parameter reach endpoint");
        before=deviceCalls;need(sound::accepted(context(),packet),"accepted press preplays native sound immediately");
        need(deviceCalls==before+1 && credits()==1,"preplay occurs before any delayed construction");
        need(!sound::accepted(context(),packet),"identical request cannot preplay twice");
        {sound::Delivery delivery(context(),packet);need(credits()==0,"delivery retires its exact sound credit immediately");
            before=deviceCalls;invoke(site);need(deviceCalls==before,"only matching delayed placement is suppressed");
            invoke(site);need(deviceCalls==before+1,"one preplay suppresses at most one placement");}
        before=deviceCalls;invoke(site);need(deviceCalls==before+1,"suppression does not escape delivery lifetime");
    }
    for(unsigned variant=0;variant<13;++variant) {
        sound::reset();active=true;generation=3;const auto packet=request();materialize(packet);
        need(sound::accepted(context(),packet),"negative fixture preplayed one accepted request");
        sound::Context delivered=context();sound::Packet actual=packet;void* a=actor;void* b=bubble;
        switch(variant) {
            case 0:active=false;break;case 1:++generation;break;
            case 2:a=otherActor;break;case 3:b=nullptr;break;
            case 4:put<uint16_t>(actor,0x328,8);break;
            case 5:put<uint16_t>(bubble,0x1c,8);break;
            case 6:put<uint32_t>(bubble,0x24,251);break;
            case 7:put<uint32_t>(bubble,4,10);break;
            case 8:put<int16_t>(bubble,0x28,3);break;
            case 9:put<int16_t>(bubble,0x2a,5);break;
            case 10:put<uint16_t>(bubble,0x1e,9);break;
            case 11:delivered.game=otherGame;break;
            case 12:actual[14]=1;break;
        }
        unsigned before=deviceCalls;
        {sound::Delivery delivery(delivered,actual);invoke(sites[variant%2],a,b);}
        need(deviceCalls==before+1,"wrong context/actor/bubble/owner/tick/type/cell/power/request forwards unchanged");
    }
    sound::reset();active=true;generation=3;
    // No context (online/ordinary practice/replay/etc.) cannot preplay.
    for(unsigned variant=0;variant<5;++variant) {
        auto ctx=context();if(variant==0)ctx.game=nullptr;else if(variant==1)ctx.generation=0;
        else if(variant==2)ctx.actor=otherActor;else if(variant==3)ctx.game=otherGame;else active=false;
        const unsigned before=deviceCalls;need(!sound::accepted(ctx,request()),"inactive/foreign preplay rejected");
        need(deviceCalls==before && credits()==0,"rejected context creates no sound or suppression debt");active=true;
    }
    // Out-of-order due requests retain separate one-to-one credits.
    const auto first=request(1,1,100),second=request(2,2,200);
    need(sound::accepted(context(),first)&&sound::accepted(context(),second),"two distinct cells preplay independently");
    {sound::Delivery failed(context(),first);} // receiver missing / occupied / failed factory
    need(credits()==1,"failed construction retires only its own credit");
    materialize(second);unsigned before=deviceCalls;
    {sound::Delivery delivery(context(),second);invoke(sites[0]);}
    need(deviceCalls==before && credits()==0,"later successful request suppresses exactly its own sound");
    materialize(first);before=deviceCalls;
    {sound::Delivery retried(context(),first);invoke(sites[0]);}
    need(deviceCalls==before+1,"failed request never suppresses a later retry");
    for(const void* missingOrReplaced:{static_cast<const void*>(nullptr),static_cast<const void*>(otherActor)}) {
        sound::reset();const auto old=request();materialize(old);
        need(sound::accepted(context(),old),"old player queued sound credit before disappearance");
        auto replaced=context();replaced.actor=missingOrReplaced;
        {sound::Delivery cancelled(replaced,old);need(credits()==0,"missing or replaced player still retires exact dequeued request");}
        before=deviceCalls;invoke(sites[0]);
        need(deviceCalls==before+1,"disappeared player leaves no suppression for another placement");
    }
    const auto packet=request();materialize(packet);need(sound::accepted(context(),packet),"reset fixture preplayed");
    {sound::Delivery delivery(context(),packet);sound::reset();before=deviceCalls;invoke(sites[0]);
        need(deviceCalls==before+1,"scene/checkpoint/latency reset cancels active suppression");}
    need(sound::state.delivery==nullptr && credits()==0,"reset guard destructor cannot restore stale scope");
    // An unrelated sound is never swallowed, even during the matching bubble.
    need(sound::accepted(context(),packet),"other sound fixture preplayed");before=deviceCalls;
    {sound::Delivery delivery(context(),packet);sound::dispatch(reinterpret_cast<void*>(0x804a68),actor,bubble,"explode.wav");}
    need(deviceCalls==before+1 && std::strcmp(deviceName,"explode.wav")==0,"explosion/other sound passes unchanged");
    sound::reset();for(unsigned index=0;index<64;++index)
        need(sound::accepted(context(),request(index/16,index%16,index+1)),"bounded independent credit accepted");
    before=deviceCalls;need(!sound::accepted(context(),request(7,7,1000)),"65th audio credit safely rejected");
    need(deviceCalls==before && credits()==64,"credit overflow neither plays nor overwrites another request");
    sound::reset();need(credits()==0,"all outstanding credits reset at scene boundary");
    std::printf("PASS %u checks; exact retail getter/body/two callsites and x86 ret4 bridge; audio-device endpoint substituted; no audible listening test\n",checks);
    VirtualFree(base,0,MEM_RELEASE);return 0;
}
