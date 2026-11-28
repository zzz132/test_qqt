// Execute only the source-patched chat cave and retail mode getter in an
// isolated fixture. No LoadLibrary, game process, networking or UI is started.
// Build with an i686 Windows C++17 compiler, then pass a scratch QQTSection.dll
// patched by cmd/qqt-static-start-rejection. Never pass a running game binary.
#include <windows.h>
#include <cstdio>
#include <cstring>
#include <vector>
#include <fstream>
#include <iterator>
#include <cstdint>
#include <cstdlib>
extern "C" {
uintptr_t savedStack, testFrame, testContext, testPacket, testCave;
uintptr_t stoppedStack, stoppedECX, stoppedEAX;
__attribute__((naked)) void StopFixture() {
 __asm__ __volatile__("movl %esp,_stoppedStack; movl %ecx,_stoppedECX; movl %eax,_stoppedEAX; movl _savedStack,%esp; popal; popfl; ret");
}
__attribute__((naked)) void RunFixture() {
 __asm__ __volatile__("pushfl; pushal; movl %esp,_savedStack; movl _testFrame,%ebp; movl _testContext,%edi; movl _testPacket,%ebx; subl $24,%esp; jmp *_testCave");
}
}
static int calls, gotMode, gotPlayer;
static unsigned gotColor;
static const char* gotMessage;
static void __stdcall Present(void*,int mode,int player,const char* message,unsigned color) {
 ++calls;gotMode=mode;gotPlayer=player;gotMessage=message;gotColor=color;
}
static void Check(bool ok,const char* message) {if(!ok){std::fprintf(stderr,"FAIL: %s\n",message);std::exit(1);}}
static void Jump(unsigned char* at,void* target) {
 at[0]=0xe9;*reinterpret_cast<int32_t*>(at+1)=static_cast<int32_t>(reinterpret_cast<uintptr_t>(target)-reinterpret_cast<uintptr_t>(at+5));
}
int main(int argc,char** argv) {
 Check(argc==2,"pass source-patched QQTSection.dll");
 std::ifstream f(argv[1],std::ios::binary);std::vector<char> raw((std::istreambuf_iterator<char>(f)),{});
 Check(raw.size()>4096,"PE input");auto* dos=reinterpret_cast<IMAGE_DOS_HEADER*>(raw.data());
 auto* nt=reinterpret_cast<IMAGE_NT_HEADERS32*>(raw.data()+dos->e_lfanew);
 Check(nt->FileHeader.Machine==IMAGE_FILE_MACHINE_I386,"x86 fixture");
 auto* image=static_cast<unsigned char*>(VirtualAlloc(nullptr,nt->OptionalHeader.SizeOfImage,MEM_COMMIT|MEM_RESERVE,PAGE_EXECUTE_READWRITE));
 Check(image!=nullptr,"allocate fixture");
 auto* section=IMAGE_FIRST_SECTION(nt);
 for(unsigned i=0;i<nt->FileHeader.NumberOfSections;++i)std::memcpy(image+section[i].VirtualAddress,raw.data()+section[i].PointerToRawData,section[i].SizeOfRawData);
 Check(image[0x1fc25]==0xe9,"system hook installed");
 Check(!std::memcmp(image+0x1fe86,"\x33\xc0",2),"native zero return preserved");
 Jump(image+0x1fe88,reinterpret_cast<void*>(&StopFixture));
 Jump(image+0x1fc2e,reinterpret_cast<void*>(&StopFixture));
 unsigned char frame[4096]{},context[0xc600]{},room[32]{};
 uint16_t packet=0xffff;
 uintptr_t vtable[7]{};vtable[6]=reinterpret_cast<uintptr_t>(&Present);uintptr_t ui=reinterpret_cast<uintptr_t>(vtable);
 testFrame=reinterpret_cast<uintptr_t>(frame+2048);testContext=reinterpret_cast<uintptr_t>(context);
 testPacket=reinterpret_cast<uintptr_t>(&packet);testCave=reinterpret_cast<uintptr_t>(image+0x1fc25);
 *reinterpret_cast<void**>(context+0xc558)=room;
 *reinterpret_cast<uintptr_t*>(testFrame+8)=reinterpret_cast<uintptr_t>(&ui);
 std::strcpy(reinterpret_cast<char*>(testFrame-0x474),"player: daily XP limit reached");
 for(unsigned mode=1;mode<=4;++mode) {
  *reinterpret_cast<unsigned*>(room+4)=mode;calls=0;RunFixture();
  Check(calls==1,"one system notification");Check(gotMode==(mode==1?2:3),"waiting/game scene routing");
  Check(gotPlayer==0,"public chat list, no teammate or self filter");Check(gotColor==0xb8ff79,"system color");
  Check(!std::strcmp(gotMessage,"player: daily XP limit reached"),"message intact");
  Check(stoppedStack==savedStack && stoppedEAX==0,"system stack and return value");
 }
 packet=2;calls=0;RunFixture();
 Check(calls==0,"ordinary player chat follows native path");
 Check(stoppedECX==reinterpret_cast<uintptr_t>(room) && (stoppedEAX&0xffff)==2,"ordinary overwritten instructions replayed");
 Check(stoppedStack==savedStack-24,"ordinary stack preserved for resume");
 VirtualFree(image,0,MEM_RELEASE);
 std::puts("PASS: real x86 system hook, room/game modes 1-4, public receiver, text/color, ordinary chat and stack balance");
}
