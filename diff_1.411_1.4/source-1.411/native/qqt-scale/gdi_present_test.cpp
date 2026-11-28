#include "compat.h"
#include "window.h"
#include <cstdio>
#include <cstdlib>
template<class T> static void Drop(T*& p){if(p){p->Release();p=nullptr;}}
#include "gdi_present.h"
static void Check(bool okay,const char* text){if(!okay){fprintf(stderr,"FAIL %s\n",text);std::exit(1);}}
int main(){
    std::vector<DWORD> result;
    const DWORD padded[]={0xff112233,0xff445566,0xdeadbeef,0xff778899,0xffaabbcc,0xdecafbad};
    Check(QqtGdi::Pack(padded,12,2,2,D3DFMT_X8R8G8B8,result),"padded XRGB accepted");
    Check(result==std::vector<DWORD>({0xff112233,0xff445566,0xff778899,0xffaabbcc}),"pitch padding removed; top-down rows retained");
    const DWORD alpha[]={0x00112233,0x80445566};
    Check(QqtGdi::Pack(alpha,8,2,1,D3DFMT_A8R8G8B8,result) && result==std::vector<DWORD>({alpha[0],alpha[1]}),"ARGB bytes retained without unintended colour conversion");
    const unsigned short rgb565[]={0xf800,0x07e0,0x001f,0x1234,0xffff,0,0x07e0,0x4321};
    Check(QqtGdi::Pack(rgb565,8,3,2,D3DFMT_R5G6B5,result),"padded RGB565 accepted");
    Check(result==std::vector<DWORD>({0xffff0000,0xff00ff00,0xff0000ff,0xffffffff,0xff000000,0xff00ff00}),"RGB565 channel expansion and padded second row correct");
    Check(!QqtGdi::Pack(padded,4,2,2,D3DFMT_X8R8G8B8,result),"short pitch rejected");
    Check(!QqtGdi::Pack(padded,-12,2,2,D3DFMT_X8R8G8B8,result),"negative pitch rejected");
    Check(!QqtGdi::Pack(nullptr,12,2,2,D3DFMT_X8R8G8B8,result),"null pixels rejected");
    Check(!QqtGdi::Pack(padded,12,0,2,D3DFMT_X8R8G8B8,result),"zero width rejected");
    Check(!QqtGdi::Pack(padded,12,2,0,D3DFMT_X8R8G8B8,result),"zero height rejected");
    Check(!QqtGdi::Pack(padded,40000,8193,1,D3DFMT_X8R8G8B8,result),"oversized raster rejected before allocation");
    Check(!QqtGdi::Pack(padded,12,2,2,D3DFMT_R8G8B8,result),"unsupported format rejected");
    puts("PASS 12 GDI pixel-layout and boundary checks");return 0;
}
