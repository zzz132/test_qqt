// Instruction fixture only: Unicorn supplies a pinned Client image and owned
// controller scalars. No process is attached and no release API is added.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstdint>
#include <cstring>
namespace real_turn {
template<class T> bool observationRead(uintptr_t p,unsigned off,T& out) {
    if(!p || p+off<p)return false;
    SIZE_T n=0;return ReadProcessMemory(GetCurrentProcess(),reinterpret_cast<void*>(p+off),&out,sizeof out,&n) && n==sizeof out;
}
}
static unsigned writes=0,failAt=0;
static bool writeCode(void* p,const void* data,size_t n) {
    ++writes;if(writes==failAt)return false;std::memcpy(p,data,n);return true;
}
static bool redirect(uintptr_t at,uintptr_t original,void* destination,unsigned char opcode) {
    const auto* p=reinterpret_cast<const unsigned char*>(at);int32_t old=0;std::memcpy(&old,p+1,4);
    if(p[0]!=opcode || at+5+old!=original)return false;
    const int32_t delta=static_cast<int32_t>(reinterpret_cast<uintptr_t>(destination)-at-5);
    return writeCode(reinterpret_cast<void*>(at+1),&delta,4);
}
#include "npc_remote_speed.h"
extern "C" {
__declspec(dllexport) int __cdecl FixtureInstall(unsigned failure) {
    writes=0;failAt=failure;qqt_npc_remote_speed::installed=false;
    return installRemoteNPCSpeed()?1:0;
}
__declspec(dllexport) unsigned __cdecl FixtureWrites() {return writes;}
__declspec(dllexport) uintptr_t __cdecl FixtureDecoder(uintptr_t ctl) {return qqt_npc_remote_speed::decoder(ctl);}
}
