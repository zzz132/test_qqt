#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include "memory_patch_observer_win32_v2.h"

namespace QqtInventoryUpdates {
#pragma pack(push,1)
struct Item {
    uint16_t id;
    uint32_t quantity;
    unsigned char status,role,effect,color;
    uint32_t bought,period;
};
#pragma pack(pop)
static_assert(sizeof(Item)==18,"retail ITEM_INFO layout");
inline constexpr size_t capacity=500, batchLimit=20;
inline constexpr size_t callRVA=0x2377a, limitRVA=0x2a6dc, updateRVA=0x2a543;
inline constexpr unsigned char callOriginal[]={0xe8,0x7b,0xe3,0xfd,0xff};
inline constexpr unsigned char limitOriginal[]={0x7d,0x60};
inline constexpr unsigned char limitPatched[]={0x7f,0x60};
inline constexpr unsigned char updateOriginal[]={0x55,0x8b,0xec,0x83,0xec,0x64};
using Updater=int (__thiscall*)(void*,int,const Item*);
inline Updater original=nullptr;
inline bool Active(const Item& item) {return item.id&&item.quantity&&item.period;}
inline const Item* Find(const Item* items,size_t count,uint16_t id) {
    for(size_t i=0;i<count;++i)if(items[i].id==id)return items+i;
    return nullptr;
}
// The retail notification handler already holds the Section inventory lock.
// Keep equipment/pet callbacks and status/role handling in the original updater.
inline int __fastcall Update(void* context,void*,int count,const Item* incoming) {
    if(!context||count<0||count>int(batchLimit)||(count&&!incoming)||!original)return 0;
    auto* root=static_cast<unsigned char*>(context);
    uint16_t oldCount=0;std::memcpy(&oldCount,root+0x1fc,2);
    if(oldCount>capacity)return 0;
    auto* old=reinterpret_cast<Item*>(root+0x1fe);
    Item changed[batchLimit]{};int used=0,live=0;
    for(size_t i=0;i<oldCount;++i)if(Active(old[i]))++live;
    for(int i=0;i<count;++i) {
        if(!incoming[i].id)return 0;
        // Absolute snapshots: the final occurrence wins, without double counting.
        if(Find(incoming+i+1,size_t(count-i-1),incoming[i].id))continue;
        const auto* previous=Find(old,oldCount,incoming[i].id);
        const bool before=previous&&Active(*previous), after=Active(incoming[i]);
        live+=int(after)-int(before);
        if(after||before)changed[used++]=incoming[i];
    }
    // Reject genuine overflow before any mutation, including existing rows.
    if(live>int(capacity))return 0;
    if(!used)return 1;
    const int result=original(context,used,changed);
    uint16_t newCount=0;std::memcpy(&newCount,root+0x1fc,2);
    if(newCount>capacity)return 0;
    for(int i=0;i<used;++i)if(Active(changed[i])) {
        auto* item=const_cast<Item*>(Find(old,newCount,changed[i].id));
        // Retail updates period but leaves bought stale for an existing ID.
        if(item)item->bought=changed[i].bought;
    }
    return result;
}
inline bool Matches(const unsigned char* at,const void* expected,size_t size) {
    unsigned char bytes[8]{};SIZE_T read=0;
    return size<=sizeof(bytes)&&ReadProcessMemory(GetCurrentProcess(),at,bytes,size,&read)&&
        read==size&&!std::memcmp(bytes,expected,size);
}
inline void CallPatch(unsigned char* section,unsigned char (&bytes)[5]) {
    bytes[0]=0xe8;
    const auto relative=int32_t(reinterpret_cast<uintptr_t>(&Update)-reinterpret_cast<uintptr_t>(section+callRVA+5));
    std::memcpy(bytes+1,&relative,4);
}
inline bool Ready(unsigned char* section) {
    unsigned char call[5]{};CallPatch(section,call);
    return original==reinterpret_cast<Updater>(section+updateRVA)&&
        Matches(section+callRVA,call,sizeof(call))&&Matches(section+limitRVA,limitPatched,sizeof(limitPatched));
}
inline bool Write(unsigned char* target,const unsigned char* bytes,size_t size) {
    DWORD old=0;QqtMemoryPatchObservationV2::WriteGuard observation(7,target,bytes,size);
    if(!VirtualProtect(target,size,PAGE_EXECUTE_READWRITE,&old))return false;
    std::memcpy(target,bytes,size);FlushInstructionCache(GetCurrentProcess(),target,size);
    DWORD unused=0;const bool restored=VirtualProtect(target,size,old,&unused)!=FALSE;
    observation.Complete(restored);return restored;
}
inline bool Install(unsigned char* section) {
    if(Ready(section))return true;
    if(!Matches(section+callRVA,callOriginal,sizeof(callOriginal))||
       !Matches(section+limitRVA,limitOriginal,sizeof(limitOriginal))||
       !Matches(section+updateRVA,updateOriginal,sizeof(updateOriginal)))return false;
    unsigned char call[5]{};CallPatch(section,call);
    original=reinterpret_cast<Updater>(section+updateRVA);
    // Publish the call last; it never sees the old 499-item limit.
    if(!Write(section+limitRVA,limitPatched,sizeof(limitPatched)))return false;
    return Write(section+callRVA,call,sizeof(call))&&Ready(section);
}
}
