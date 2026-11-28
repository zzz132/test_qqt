#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "adventure_maps.h"
#include "adventure_notices.h"
#include <cassert>
#include <cstdio>
#include <fstream>
static int calls=0;
static int __stdcall Original(void*,const unsigned char*) { ++calls;return 7; }
int main(int argc,char** argv) {
    auto* page=static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE));
    assert(page);
    const auto base=reinterpret_cast<uintptr_t>(page);
    std::vector<unsigned char> code{0x81,0xf9,0x40,0x06,0,0};
    QqtAdventureMaps::Branch(code,base,base+256,0x82); // original cmp ecx,1600/jb
    const auto gate=QqtAdventureMaps::Gate(base+code.size(),base+128,base+256);
    code.insert(code.end(),gate.begin(),gate.end());
    std::memcpy(page,code.data(),code.size());
    const unsigned char yes[]{0xb8,1,0,0,0,0xc3}, no[]{0x31,0xc0,0xc3};
    std::memcpy(page+128,yes,sizeof(yes));std::memcpy(page+256,no,sizeof(no));
    DWORD old=0;assert(VirtualProtect(page,4096,PAGE_EXECUTE_READ,&old));
    using Probe=int(__fastcall*)(uint32_t);
    const auto probe=reinterpret_cast<Probe>(page);
    for (uint32_t id=0;id<2000;++id)
        assert(probe(id)==int((id>=1600&&id<1700)||(id>=1800&&id<=1804)||id==1900));
    assert(probe(0xffffffff)==0);
    if (argc==2) {
        const auto bytes=QqtAdventureMaps::Gate(0x3000000,0x5b62d8,0x5b6332);
        std::ofstream out(argv[1],std::ios::binary);out.write(reinterpret_cast<const char*>(bytes.data()),bytes.size());assert(out.good());
    }
    unsigned char data[0x420]{};
    auto put=[&](uint32_t source,uint32_t identity,const char* message) {
        std::memset(data,0,sizeof(data));const auto size=static_cast<uint16_t>(std::strlen(message));
        std::memcpy(data+4,&size,2);std::memcpy(data+6,message,size);
        std::memcpy(data+0x406,&source,4);std::memcpy(data+0x40a,&identity,4);
    };
    QqtAdventureNotices::original=&Original;
    const char* progress="QQT_ADVENTURE_PROGRESS|1000001|4000000000|850000000|34|3000000000|4500000000";
    put(0,0x4000,progress);assert(QqtAdventureNotices::Receive(nullptr,data)==0);
    assert(QqtAdventureNotices::Pop()==progress&&calls==0);
    put(1000001,0x4000,progress);assert(QqtAdventureNotices::Receive(nullptr,data)==7);
    put(0,0,progress);assert(QqtAdventureNotices::Receive(nullptr,data)==7);
    put(0,0x4000,"ordinary system announcement");assert(QqtAdventureNotices::Receive(nullptr,data)==7);
    assert(QqtAdventureNotices::Pop().empty()&&calls==3);
    const char* track="QQT_FRIEND_TRACK|1|1000001|ok|1|1|2|0";
    put(0,0x4000,track);assert(QqtAdventureNotices::Receive(nullptr,data)==0);
    assert(QqtAdventureNotices::Pop()==track&&calls==3);
    put(1000001,0x4000,track);assert(QqtAdventureNotices::Receive(nullptr,data)==7);
    put(0,0,track);assert(QqtAdventureNotices::Receive(nullptr,data)==7);
    assert(QqtAdventureNotices::Pop().empty()&&calls==5);
    put(0,0x4000,"QQT_ADVENTURE_TIER|1000001|-1|34|34|0");
    for(int i=0;i<140;++i) assert(QqtAdventureNotices::Capture(data));
    int count=0;while(!QqtAdventureNotices::Pop().empty())++count;assert(count==128);
    const uint16_t bad=501;std::memcpy(data+4,&bad,2);assert(!QqtAdventureNotices::Capture(data));
	const char* event="QQT_EVENT|1000001|BEGIN|0123456789abcdef0123456789abcdef|damage|1650";
	put(0,0x4000,event);assert(QqtAdventureNotices::Receive(nullptr,data)==0);
	assert(QqtAdventureNotices::Pop()==event);
	put(1000001,0x4000,event);assert(QqtAdventureNotices::Receive(nullptr,data)==7);
	assert(QqtAdventureNotices::Pop().empty());
    VirtualFree(page,0,MEM_RELEASE);
    std::puts("PASS: original maps, forest and isolated event map; authenticated event receipts; chat passthrough; bounded queue");
}
