#pragma once
#include <windows.h>
#include <cstring>
#include "memory_patch_observer_win32_v2.h"
#include "inventory_updates.h"

namespace QqtServerInventory {
inline constexpr size_t responseRVA=0x8c5d;
inline constexpr unsigned char original[]={0xff,0x4e,0x24,0x59,0x8b,0x4e,0x0c,0x6a,0x01,0xe8,0xd7,0x96,0xff,0xff};
// pop ecx removes the log argument; add esp,4 removes the skipped inventory call's argument.
inline constexpr unsigned char patched[]={0x90,0x90,0x90,0x59,0x8b,0x4e,0x0c,0x6a,0x01,0x83,0xc4,0x04,0x90,0x90};
inline bool Ready(unsigned char* section) {
 unsigned char bytes[sizeof(patched)]{}; SIZE_T read=0;
 return ReadProcessMemory(GetCurrentProcess(),section+responseRVA,bytes,sizeof(bytes),&read)&&read==sizeof(bytes)&&!std::memcmp(bytes,patched,sizeof(bytes))&&QqtInventoryUpdates::Ready(section);
}
inline bool Install(unsigned char* section) {
 if(Ready(section))return true;
 unsigned char bytes[sizeof(original)]{};SIZE_T read=0;
 if(!ReadProcessMemory(GetCurrentProcess(),section+responseRVA,bytes,sizeof(bytes),&read)||read!=sizeof(bytes))return false;
 const bool legacyReady=!std::memcmp(bytes,patched,sizeof(bytes));
 if(!legacyReady&&std::memcmp(bytes,original,sizeof(bytes)))return false;
 if(!QqtInventoryUpdates::Install(section))return false;
 if(legacyReady)return Ready(section);
 DWORD old=0;auto* target=section+responseRVA;
 QqtMemoryPatchObservationV2::WriteGuard observation(7,target,patched,sizeof(patched));
 if(!VirtualProtect(target,sizeof(patched),PAGE_EXECUTE_READWRITE,&old))return false;
 std::memcpy(target,patched,sizeof(patched));FlushInstructionCache(GetCurrentProcess(),target,sizeof(patched));
 DWORD unused=0;const bool restored=VirtualProtect(target,sizeof(patched),old,&unused)!=FALSE;
 observation.Complete(restored);
 return restored&&Ready(section);
}
}
