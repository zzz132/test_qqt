#include "room_pet_appearance.h"
#include <cassert>
#include <cstdio>
#include <fstream>
#include <iterator>
#include <vector>

static unsigned char room[0x300]{}, wrapper[16]{}, actor[16]{}, pet[0x60]{};
static unsigned adds=0,removes=0;
using NativeSetOwner = void (__thiscall*)(void*,void*);
static NativeSetOwner nativeSetOwner=nullptr;
using NativeSetType = void (__thiscall*)(void*,unsigned,unsigned short);
static NativeSetType nativeSetType=nullptr;
using NativePackModel = unsigned (__cdecl*)(unsigned,unsigned,unsigned);
static NativePackModel nativePackModel=nullptr;
static void* spriteVtable[4]{};
static unsigned spriteBuilds=0;
static void* resourceVtable[16]{};
static void** resources=resourceVtable;
static int32_t resourceResult=0;
static bool zeroModel=false;
template<class T> static void put(void* at,size_t off,T value) { std::memcpy(static_cast<unsigned char*>(at)+off,&value,sizeof(value)); }
static unsigned modelFor(unsigned type,unsigned short level) {
    return level<4 ? 100 : type==25914 ? (level<7 ? 127 : 128) : 108;
}
static unsigned packedModelFor(unsigned type,unsigned short level) {
    const unsigned raw=modelFor(type,level);
    return nativePackModel ? nativePackModel(0x24,raw,1) : 0x24000001u | (raw<<8);
}
static int32_t __stdcall resolveModel(void* self,unsigned type,unsigned short level,unsigned* model) {
    assert(self==&resources);
    *model=zeroModel ? 0 : modelFor(type,level);
    return resourceResult;
}
static void setOwner(void* owner) {
    if (nativeSetOwner) nativeSetOwner(pet,owner);
    else put(pet,0x1c,owner);
}

// Execute the retail CPet::SetOwner leaf, not a fixture that repeats the
// production header's assumed layout. Its +0x1c store is position independent.
static void* loadNativeSetOwner(const char* filename) {
    std::ifstream input(filename,std::ios::binary);
    std::vector<unsigned char> raw((std::istreambuf_iterator<char>(input)),{});
    assert(raw.size()>0x1000);
    const auto* dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(raw.data());
    assert(dos->e_magic==IMAGE_DOS_SIGNATURE && dos->e_lfanew>0 &&
           static_cast<size_t>(dos->e_lfanew)+sizeof(IMAGE_NT_HEADERS32)<=raw.size());
    const auto* nt=reinterpret_cast<const IMAGE_NT_HEADERS32*>(raw.data()+dos->e_lfanew);
    assert(nt->Signature==IMAGE_NT_SIGNATURE && nt->FileHeader.Machine==IMAGE_FILE_MACHINE_I386);
    constexpr unsigned char expected[]={
        0x55,0x8b,0xec,0x83,0xec,0x44,0x53,0x56,0x57,0x89,0x4d,0xfc,
        0x8b,0x45,0xfc,0x8b,0x4d,0x08,0x89,0x48,0x1c,0x5f,0x5e,0x5b,
        0x8b,0xe5,0x5d,0xc2,0x04,0x00};
    constexpr uint32_t rva=0x51480;
    const auto* sections=IMAGE_FIRST_SECTION(nt);
    const unsigned char* code=nullptr;
    for(unsigned i=0;i<nt->FileHeader.NumberOfSections;++i) {
        const auto& section=sections[i];
        if (rva>=section.VirtualAddress && rva+sizeof(expected)<=section.VirtualAddress+section.SizeOfRawData) {
            const auto offset=section.PointerToRawData+rva-section.VirtualAddress;
            assert(offset+sizeof(expected)<=raw.size());code=raw.data()+offset;break;
        }
    }
    assert(code && !std::memcmp(code,expected,sizeof(expected)));
    // Leave a readable prefix: instrumented indirect-call checks may inspect
    // the bytes preceding a generated entry point (it has no compiler type tag).
    auto* allocation=static_cast<unsigned char*>(VirtualAlloc(nullptr,sizeof(expected)+16,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    assert(allocation);void* leaf=allocation+16;std::memcpy(leaf,code,sizeof(expected));
    DWORD old=0;assert(VirtualProtect(allocation,sizeof(expected)+16,PAGE_EXECUTE_READ,&old));
    FlushInstructionCache(GetCurrentProcess(),leaf,sizeof(expected));
    nativeSetOwner=reinterpret_cast<NativeSetOwner>(leaf);
    return allocation;
}
static void* __thiscall pointConstruct(void* point,int x,int y) {
    put(point,0,x);put(point,4,y);return point;
}
static void* __thiscall pointAssign(void* point,void* source) {
    std::memcpy(point,source,8);return point;
}
static void __thiscall clearQueue(void* queue) { std::memset(queue,0,12); }
static void __cdecl diagnostic(const char*,...) {}
static void __cdecl releaseSprite(void** sprite) {
    if(*sprite) HeapFree(GetProcessHeap(),0,*sprite);
    *sprite=nullptr;
}
static void* __cdecl allocateSprite(size_t size) {
    assert(size==0x80);
    void* result=HeapAlloc(GetProcessHeap(),HEAP_ZERO_MEMORY,size);
    assert(result);return result;
}
static void* __thiscall constructSprite(void* sprite,int zero,unsigned model,int flags) {
    assert(!zero && !flags);
    put(sprite,0,static_cast<void*>(spriteVtable));put(sprite,4,model);
    ++spriteBuilds;return sprite;
}
static void __thiscall sizeSprite(void* sprite,int x,int y) { assert(sprite && x==50 && y==84); }
static void __thiscall petPosition(void* object,void* point) { assert(object==pet && point==pet+0x2c); }
static void __thiscall spriteState(void* sprite,int state,int end) { assert(sprite && state==1 && end==-1); }

// Execute the retail SetType allocation/store path, including the actual
// 49-byte ID packing leaf. Graphics/heap/point/queue calls use inert local
// fixtures; resource lookup, raw-vs-packed comparison and native field stores
// run unchanged. In particular the fixture must not preload a RAW +0x10 ID:
// that previously hid the real client's raw/packed model mismatch.
// Do not call Client.exe or any function in a live game process.
static void* loadNativeSetType(const char* filename) {
    std::ifstream input(filename,std::ios::binary);
    std::vector<unsigned char> raw((std::istreambuf_iterator<char>(input)),{});
    assert(raw.size()>0x1000);
    const auto* dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(raw.data());
    assert(dos->e_magic==IMAGE_DOS_SIGNATURE && dos->e_lfanew>0 &&
           static_cast<size_t>(dos->e_lfanew)+sizeof(IMAGE_NT_HEADERS32)<=raw.size());
    const auto* nt=reinterpret_cast<const IMAGE_NT_HEADERS32*>(raw.data()+dos->e_lfanew);
    assert(nt->Signature==IMAGE_NT_SIGNATURE && nt->FileHeader.Machine==IMAGE_FILE_MACHINE_I386);
    constexpr uint32_t rva=0x50dc0,size=0x2ae;
    const auto* sections=IMAGE_FIRST_SECTION(nt);
    const unsigned char* code=nullptr;
    for(unsigned i=0;i<nt->FileHeader.NumberOfSections;++i) {
        const auto& section=sections[i];
        if(rva>=section.VirtualAddress && rva+size<=section.VirtualAddress+section.SizeOfRawData) {
            const auto offset=section.PointerToRawData+rva-section.VirtualAddress;
            assert(offset+size<=raw.size());code=raw.data()+offset;break;
        }
    }
    constexpr unsigned char start[]={0x55,0x8b,0xec,0x6a,0xff,0x68,0x6b,0x5b,0x64,0};
    constexpr unsigned char end[]={0x5f,0x5e,0x5b,0x8b,0xe5,0x5d,0xc2,0x08,0};
    constexpr unsigned char modelStore[]={0x8b,0x45,0xf0,0x8b,0x4d,0xe0,0x89,0x48,0x10};
    assert(code && !std::memcmp(code,start,sizeof(start)) &&
           !std::memcmp(code+0x2a5,end,sizeof(end)) &&
           !std::memcmp(code+0x238,modelStore,sizeof(modelStore)));
    auto* allocation=static_cast<unsigned char*>(VirtualAlloc(nullptr,size+16,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    assert(allocation);auto* function=allocation+16;std::memcpy(function,code,size);
    constexpr unsigned char packExpected[]={
        0x55,0x8b,0xec,0x83,0xec,0x40,0x53,0x56,0x57,0x8b,0x45,0x08,
        0x25,0xff,0,0,0,0xc1,0xe0,0x18,0x8b,0x4d,0x0c,0x81,0xe1,0xff,0xff,0,0,
        0xc1,0xe1,0x08,0x0b,0xc1,0x8b,0x55,0x10,0x83,0xe2,0x7f,0x0b,0xc2,
        0x5f,0x5e,0x5b,0x8b,0xe5,0x5d,0xc3};
    const unsigned char* packCode=nullptr;
    for(unsigned i=0;i<nt->FileHeader.NumberOfSections;++i) {
        const auto& section=sections[i];
        if(0x25400>=section.VirtualAddress && 0x25400+sizeof(packExpected)<=section.VirtualAddress+section.SizeOfRawData) {
            const auto offset=section.PointerToRawData+0x25400-section.VirtualAddress;
            assert(offset+sizeof(packExpected)<=raw.size());packCode=raw.data()+offset;break;
        }
    }
    assert(packCode && !std::memcmp(packCode,packExpected,sizeof(packExpected)));
    auto* packAllocation=static_cast<unsigned char*>(VirtualAlloc(nullptr,sizeof(packExpected)+16,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    assert(packAllocation);void* pack=packAllocation+16;std::memcpy(pack,packCode,sizeof(packExpected));
    DWORD packOld=0;assert(VirtualProtect(packAllocation,sizeof(packExpected)+16,PAGE_EXECUTE_READ,&packOld));
    FlushInstructionCache(GetCurrentProcess(),pack,sizeof(packExpected));
    nativePackModel=reinterpret_cast<NativePackModel>(pack);
    assert(nativePackModel(0x24,108,1)==0x24006c01u);
    struct Call {unsigned offset,original;void* replacement;};
    const Call calls[]={
        {0x38,0x40840e,reinterpret_cast<void*>(&pointConstruct)},
        {0x44,0x40650f,reinterpret_cast<void*>(&pointAssign)},
        {0x4f,0x40e03e,reinterpret_cast<void*>(&clearQueue)},
        {0x152,0x401dac,reinterpret_cast<void*>(&diagnostic)},
        {0x165,0x4013ca,reinterpret_cast<void*>(&diagnostic)},
        {0x184,0x413a93,pack},
        {0x196,0x4076cb,reinterpret_cast<void*>(&releaseSprite)},
        {0x1a3,0x62004e,reinterpret_cast<void*>(&allocateSprite)},
        {0x1c6,0x40ca95,reinterpret_cast<void*>(&constructSprite)},
        {0x200,0x405a3d,reinterpret_cast<void*>(&sizeSprite)},
        {0x20f,0x411bf8,reinterpret_cast<void*>(&petPosition)},
        {0x254,0x401dac,reinterpret_cast<void*>(&diagnostic)},
        {0x267,0x4013ca,reinterpret_cast<void*>(&diagnostic)}};
    for(const auto& call:calls) {
        int32_t original=0;std::memcpy(&original,code+call.offset+1,4);
        assert(code[call.offset]==0xe8 && 0x400000+rva+call.offset+5+original==call.original);
        const uint32_t relative=reinterpret_cast<uintptr_t>(call.replacement)-reinterpret_cast<uintptr_t>(function+call.offset+5);
        std::memcpy(function+call.offset+1,&relative,4);
    }
    DWORD old=0;assert(VirtualProtect(allocation,size+16,PAGE_EXECUTE_READ,&old));
    FlushInstructionCache(GetCurrentProcess(),function,size);
    nativeSetType=reinterpret_cast<NativeSetType>(function);
    return allocation;
}
static void __thiscall add(void* manager,unsigned seat,void* owner,unsigned type,unsigned short level) {
    assert(manager==room+4 && seat==3 && owner==actor);
    ++adds; put(manager,4+seat*4,static_cast<void*>(pet));
    setOwner(owner);
    put(pet,0x18,static_cast<void*>(&resources));
    if(nativeSetType) nativeSetType(pet,type,level);
    else {
        put(pet,0x10,packedModelFor(type,level));put(pet,0x20,static_cast<void*>(actor));
        put(pet,0x2c,-1000);put(pet,0x30,-1000);put(pet,0x40,0);
    }
    assert(QqtRoomPetAppearance::Read<unsigned>(pet,0x10)==packedModelFor(type,level));
    // Retail SetType retains constructor zeros at +8/+0xc, even after loading
    // a nonzero model at +0x10. The previous fixture incorrectly filled them.
    assert(QqtRoomPetAppearance::Read<unsigned>(pet,8)==0);
    assert(QqtRoomPetAppearance::Read<unsigned short>(pet,12)==0);
}
static void __thiscall remove(void* manager,unsigned seat) {
    assert(manager==room+4 && seat==3);++removes;setOwner(nullptr);
}
int main(int argc,char** argv) {
    static_assert(sizeof(void*)==4,"Retail client is x86");
    if(argc!=1 && argc!=2)return 2;
    void* leaf=argc==2 ? loadNativeSetOwner(argv[1]) : nullptr;
    void* setType=argc==2 ? loadNativeSetType(argv[1]) : nullptr;
    spriteVtable[3]=reinterpret_cast<void*>(&spriteState);
    resourceVtable[15]=reinterpret_cast<void*>(&resolveModel);
    put(pet,4,uint32_t{1234}); // This member is not the native owner pointer.
    setOwner(actor);
    assert(QqtRoomPetAppearance::Read<void*>(pet,0x1c)==actor);
    assert(QqtRoomPetAppearance::Read<uint32_t>(pet,4)==1234);
    put(room,0x230+3*4,static_cast<void*>(wrapper));put(wrapper,4,static_cast<void*>(actor));
    using namespace QqtRoomPetAppearance;
    assert(!Apply(nullptr,3,25001,1,add,remove));
    assert(!Apply(room,8,25001,1,add,remove));
    assert(!Apply(room,2,25001,1,add,remove));
    assert(!Apply(room,3,0,1,add,remove));
    assert(!adds && !removes);
    assert(Apply(room,3,25001,1,add,remove) && adds==1);
    assert(Read<unsigned>(pet,0x10)==0x24006401u);
    if(nativeSetType) assert(Read<int>(pet,0x2c)==-1000 && Read<int>(pet,0x30)==-1000);
    put(pet,0x2c,42);put(pet,0x30,84);put(pet,0x40,1234);
    const void* originalSprite=Read<void*>(pet,0x20);
    const unsigned originalSpriteBuilds=spriteBuilds;
    for (unsigned i=0;i<10000;++i) {
        put(pet,4,i+1234); // Unrelated member changes cannot reset a pet.
        assert(Apply(room,3,25001,1,add,remove));
    }
    if(adds!=1) {
        std::fprintf(stderr,"FAIL: 10000 unchanged room syncs reloaded packed-model pet %u times; native sprite builds %u\n",adds-1,spriteBuilds);
        if(leaf)VirtualFree(leaf,0,MEM_RELEASE);
        if(setType)VirtualFree(setType,0,MEM_RELEASE);
        return 10;
    }
    assert(Read<int>(pet,0x2c)==42 && Read<int>(pet,0x30)==84 && Read<int>(pet,0x40)==1234);
    assert(Read<void*>(pet,0x20)==originalSprite && spriteBuilds==originalSpriteBuilds);
    assert(Apply(room,3,25914,7,add,remove) && adds==2);
    assert(Apply(room,3,0,0,add,remove) && removes==1);
    assert(Apply(room,3,0,0,add,remove) && removes==1);
    assert(Apply(room,3,25914,7,add,remove) && adds==3);
    assert(Apply(room,3,25914,8,add,remove) && adds==3); // Same adult model.
    put(pet,0x10,0x24006401u); // Retail role rebuild loaded a different packed model.
    assert(Apply(room,3,25914,7,add,remove) && adds==4);
    put(pet,0x2c,42);put(pet,0x40,1234);
    resourceResult=static_cast<int32_t>(0x80004005u);
    assert(!Apply(room,3,25001,7,add,remove) && adds==4);
    resourceResult=0;zeroModel=true;
    assert(!Apply(room,3,25001,7,add,remove) && adds==4);
    zeroModel=false;resourceVtable[15]=nullptr;
    assert(!Apply(room,3,25001,7,add,remove) && adds==4);
    resourceVtable[15]=reinterpret_cast<void*>(&resolveModel);
    put(pet,0x18,static_cast<void*>(nullptr));
    assert(!Apply(room,3,25001,7,add,remove) && adds==4);
    put(pet,0x18,static_cast<void*>(&resources));
    assert(Read<int>(pet,0x2c)==42 && Read<int>(pet,0x40)==1234);
    assert(Apply(room,3,25001,7,add,remove) && adds==5);
    assert(Read<unsigned>(pet,0x10)==0x24006c01u); // The live room's model 108.
    for(unsigned i=0;i<10000;++i) assert(Apply(room,3,25001,7,add,remove));
    assert(adds==5);
    assert(Apply(room,3,25001,1,add,remove) && adds==6);
    assert(Apply(room,3,25914,1,add,remove) && adds==6); // Shared native ball model.
    if(nativeSetType) {void* sprite=Read<void*>(pet,0x20);releaseSprite(&sprite);}
    put(pet,0x20,static_cast<void*>(nullptr));
    assert(Apply(room,3,25914,1,add,remove) && adds==7); // Retry a missing sprite.
    setOwner(nullptr);
    assert(Apply(room,3,25914,1,add,remove) && adds==8);
    assert(!Apply(room,3,0x80000000u,1,add,remove) && adds==8);
    assert(!Apply(room,3,25914,0x10000,add,remove) && adds==8);
    put(wrapper,4,static_cast<void*>(nullptr));
    assert(!Apply(room,3,25001,1,add,remove) && adds==8);
    if(leaf)VirtualFree(leaf,0,MEM_RELEASE);
    if(setType)VirtualFree(setType,0,MEM_RELEASE);
    if(nativePackModel)VirtualFree(reinterpret_cast<unsigned char*>(nativePackModel)-16,0,MEM_RELEASE);
    if(nativeSetType) {void* sprite=Read<void*>(pet,0x20);releaseSprite(&sprite);}
    std::puts("PASS: retail SetOwner/SetType allocation and packed store; 20000 unchanged syncs preserve sprite/position/timer; model switch/remove/rebuild/shared ball; lookup failure/missing sprite/invalid input passed");
}
