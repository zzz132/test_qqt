#include <windows.h>
#include <cstdint>
#include <cstring>
static uint32_t frame[600*520]{};
static int rect[4]{0,0,600,520};
static unsigned current=1,copies=0;
static bool active=false;
extern "C" __declspec(dllexport) void __cdecl FixtureSet(const uint32_t* p,const int* r,unsigned v,int on){
 if(p)std::memcpy(frame,p,sizeof(frame));if(r)std::memcpy(rect,r,sizeof(rect));current=v;active=on!=0;}
extern "C" __declspec(dllexport) unsigned __cdecl FixtureCopies(){return copies;}
extern "C" __declspec(dllexport) int __cdecl QqtScreenRequest(){return 0;}
extern "C" __declspec(dllexport) int __cdecl QqtScreenReadEx(uint32_t* p,unsigned* v,int* r){
 if(!active)return 0;std::memcpy(r,rect,sizeof(rect));if(*v==current)return 1;
 std::memcpy(p,frame,sizeof(frame));*v=current;++copies;return 2;}
