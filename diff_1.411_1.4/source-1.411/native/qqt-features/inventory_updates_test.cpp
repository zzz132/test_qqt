#include "server_inventory.h"
#include <cassert>
#include <cstdio>

// Used by Unicorn to execute this compiled production wrapper together with
// the original retail updater/getter, without loading DLLs into a game.
extern "C" __declspec(dllexport) int __cdecl InventoryFixture(
    void* context,int count,const QqtInventoryUpdates::Item* items,uintptr_t native) {
    QqtInventoryUpdates::original=reinterpret_cast<QqtInventoryUpdates::Updater>(native);
    return QqtInventoryUpdates::Update(context,nullptr,count,items);
}
extern "C" __declspec(dllexport) uintptr_t __cdecl InventoryHookTarget() {
    return reinterpret_cast<uintptr_t>(&QqtInventoryUpdates::Update);
}
int main() {
    namespace I=QqtInventoryUpdates;
    auto* image=static_cast<unsigned char*>(VirtualAlloc(nullptr,0x30000,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    assert(image);QqtMemoryPatchObservationV2::ObserveAllocation(image,0x30000);
    assert(!QqtServerInventory::Install(image));
    std::memcpy(image+QqtServerInventory::responseRVA,QqtServerInventory::original,sizeof(QqtServerInventory::original));
    std::memcpy(image+I::callRVA,I::callOriginal,sizeof(I::callOriginal));
    std::memcpy(image+I::limitRVA,I::limitOriginal,sizeof(I::limitOriginal));
    std::memcpy(image+I::updateRVA,I::updateOriginal,sizeof(I::updateOriginal));
    image[I::updateRVA]^=1;
    assert(!QqtServerInventory::Install(image));
    assert(!std::memcmp(image+I::callRVA,I::callOriginal,sizeof(I::callOriginal)));
    image[I::updateRVA]^=1;
    assert(QqtServerInventory::Install(image)&&QqtServerInventory::Ready(image));
    assert(QqtServerInventory::Install(image));
    DWORD old=0;assert(VirtualProtect(image+I::limitRVA,sizeof(I::limitPatched),PAGE_READWRITE,&old));
    image[I::limitRVA]^=1;
    assert(!QqtServerInventory::Ready(image));
    assert(QqtMemoryPatchObservationV2::ObservedVirtualFree(image,0,MEM_RELEASE));
    std::puts("PASS: version checks, installation, idempotence and tamper detection");
}
