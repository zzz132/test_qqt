// Hidden original-GFX pet comparison. Test proxy and isolated resources only.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <cstring>
#include <vector>
#include <cstdint>
#include "third_party/d3d8.h"
template<class T> static T Method(void* p,int slot){return reinterpret_cast<T>((*static_cast<void***>(p))[slot]);}
static LRESULT CALLBACK Window(HWND h,UINT m,WPARAM w,LPARAM l){return DefWindowProcW(h,m,w,l);}
int main(int argc,char** argv){
 if(argc!=2)return 1;const bool hd=std::strcmp(argv[1],"hd")==0;
 SetProcessDPIAware();if(FAILED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED)))return 2;
 HMODULE gfx=LoadLibraryW(L"GFX.dll");if(!gfx)return 3;
 auto factory=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"));if(!factory)return 4;
 void* api=factory();WNDCLASSW wc{};wc.hInstance=GetModuleHandleW(nullptr);wc.lpfnWndProc=Window;wc.lpszClassName=L"QQTang.Pet.ScaleQA";
 if(!RegisterClassW(&wc))return 5;
 HWND hwnd=CreateWindowW(wc.lpszClassName,L"hidden pet scale QA",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
 using Init=bool(__thiscall*)(void*,HWND,int,int,bool);using Upload=DWORD(__thiscall*)(void*,DWORD*);
 using Begin=HRESULT(__thiscall*)(void*);using Draw=int(__thiscall*)(void*,DWORD,int,int,DWORD,int);
 using End=HRESULT(__thiscall*)(void*);using Release=void(__thiscall*)(void*,DWORD);
 if(!hwnd || !Method<Init>(api,51)(api,hwnd,800,600,false))return 6;
 HMODULE proxy=GetModuleHandleW(L"d3d8.dll");
 auto capture=reinterpret_cast<HRESULT(__cdecl*)(void*,const wchar_t*)>(GetProcAddress(proxy,"CaptureGfxAssetPng"));
 auto geometry=reinterpret_cast<int(__cdecl*)(void*,DWORD,DWORD*)>(GetProcAddress(proxy,"GetHDImageGeometry"));
 auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);
 if(!capture || !geometry || !device)return 7;
 std::vector<DWORD> bg(800*600,0xffd2ebf3);DWORD bgDesc[7]={8,800,600,3200,0,0,DWORD(reinterpret_cast<uintptr_t>(bg.data()))};
 DWORD background=Method<Upload>(api,56)(api,bgDesc);if(!background)return 8;
 FILE* f=fopen("jobs.bin","rb");if(!f)return 9;char magic[8];DWORD pages=0;
 if(fread(magic,1,8,f)!=8 || std::memcmp(magic,"QQTPET01",8) || fread(&pages,4,1,f)!=1 || (pages!=4 && pages!=8 && pages!=16))return 10;
 CreateDirectoryW(L"captures",nullptr);unsigned checked=0;
 for(DWORD page=0;page<pages;++page){
  if(FAILED(Method<Begin>(api,54)(api)) || !Method<Draw>(api,58)(api,background,0,0,0,255))return 11;
  std::vector<DWORD> handles;
  DWORD count=0;if(fread(&count,4,1,f)!=1 || (count!=12 && count!=24 && count!=48))return 23;
  for(DWORD n=0;n<count;++n){
   DWORD info[5];if(fread(info,4,5,f)!=5)return 12;
   DWORD w=info[0],h=info[1];if(!w||!h||w>160||h>160)return 13;
   std::vector<DWORD> pixels(size_t(w)*h);if(fread(pixels.data(),4,pixels.size(),f)!=pixels.size())return 14;
   DWORD desc[7]={8,w,h,w*4,0,0,DWORD(reinterpret_cast<uintptr_t>(pixels.data()))};
   DWORD id=Method<Upload>(api,56)(api,desc);if(!id)return 15;handles.push_back(id);
   DWORD dimensions[4]{};bool found=geometry(api,id,dimensions)!=0;
   if(found!=(hd && info[4]!=0))return 16;
   if(found && (dimensions[0]!=w||dimensions[1]!=h||dimensions[2]!=w*2||dimensions[3]!=h*2))return 17;
   if(info[4]==1)++checked;
   if(!Method<Draw>(api,58)(api,id,int(info[2]),int(info[3]),0,255))return 18;
  }
  if(FAILED(Method<End>(api,55)(api)))return 19;
  wchar_t name[80];swprintf(name,80,L"captures/page-%lu.png",page);
  if(FAILED(capture(device,name)))return 20;
  for(DWORD h:handles)Method<Release>(api,57)(api,h);
 }
 if(fgetc(f)!=EOF)return 21;fclose(f);printf("DONE %u pet frames; HD=%d\n",checked,int(hd));return checked==96?0:22;
}
