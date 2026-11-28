// Isolated HAL test: real shipping GFX uploader/DrawHD and production Device.
// Only this fixture replaces GFX's documented Direct3DCreate8 import in its
// own process. It never loads Client.exe or edits the installed client.
#include "scaler.cpp"
#include <cstdio>
#include <cstdlib>
static void Check(bool ok,const char* s){if(!ok){fprintf(stderr,"FAIL %s\n",s);exit(2);}}
static void HR(HRESULT h,const char* s){if(FAILED(h)){fprintf(stderr,"FAIL %s %08lx\n",s,h);exit(2);}}
template<class T> static T Method(void* a,int n){return reinterpret_cast<T>((*static_cast<void***>(a))[n]);}
using Init=bool(__thiscall*)(void*,HWND,int,int,bool);
using Flow=HRESULT(__thiscall*)(void*);
using Upload=DWORD(__thiscall*)(void*,DWORD*);
using Draw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,int);
using Destroy=void*(__thiscall*)(void*,DWORD);
static LRESULT CALLBACK HiddenWindow(HWND hwnd,UINT message,WPARAM w,LPARAM l){
 if(message==WM_GETMINMAXINFO){auto* m=reinterpret_cast<MINMAXINFO*>(l);m->ptMaxSize={8192,8192};m->ptMaxTrackSize={8192,8192};return 0;}
 return DefWindowProcW(hwnd,message,w,l);
}
static void RouteGfx(HMODULE module){
 auto* b=reinterpret_cast<unsigned char*>(module);
 auto* dos=reinterpret_cast<IMAGE_DOS_HEADER*>(b);
 auto* nt=reinterpret_cast<IMAGE_NT_HEADERS*>(b+dos->e_lfanew);
 auto* imp=reinterpret_cast<IMAGE_IMPORT_DESCRIPTOR*>(b+nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT].VirtualAddress);
 bool patched=false;
 for(;imp->Name;++imp){
  if(_stricmp(reinterpret_cast<char*>(b+imp->Name),"d3d8.dll"))continue;
  auto* names=reinterpret_cast<IMAGE_THUNK_DATA*>(b+imp->OriginalFirstThunk);
  auto* slots=reinterpret_cast<IMAGE_THUNK_DATA*>(b+imp->FirstThunk);
  for(;names->u1.AddressOfData;++names,++slots){
   auto* name=reinterpret_cast<IMAGE_IMPORT_BY_NAME*>(b+names->u1.AddressOfData);
   if(strcmp(reinterpret_cast<char*>(name->Name),"Direct3DCreate8"))continue;
   DWORD old=0;Check(VirtualProtect(slots,sizeof(*slots),PAGE_READWRITE,&old)!=0,"private IAT writable");
   slots->u1.Function=reinterpret_cast<ULONG_PTR>(&QqtDirect3DCreate8);
   DWORD unused=0;Check(VirtualProtect(slots,sizeof(*slots),old,&unused)!=0,"private IAT restored");patched=true;
  }
 }
 Check(patched,"real GFX factory routed to production Device");
}
static std::vector<DWORD> Read(IDirect3DDevice8* d,IDirect3DSurface8* surface){
 D3DSURFACE_DESC desc{};HR(surface->GetDesc(&desc),"surface desc");
 IDirect3DSurface8* staging=nullptr;HR(d->CreateImageSurface(desc.Width,desc.Height,desc.Format,&staging),"staging");
 HR(d->CopyRects(surface,nullptr,0,staging,nullptr),"GPU readback");D3DLOCKED_RECT lock{};HR(staging->LockRect(&lock,nullptr,D3DLOCK_READONLY),"staging lock");
 std::vector<DWORD> result;Check(QqtGdi::Pack(lock.pBits,lock.Pitch,desc.Width,desc.Height,desc.Format,result),"pack readback");
 staging->UnlockRect();staging->Release();return result;
}
static unsigned long long Fingerprint(const std::vector<DWORD>& p){unsigned long long h=1469598103934665603ull;for(DWORD c:p){h^=c&0xffffff;h*=1099511628211ull;}return h;}
int main(int argc,char** argv){
 Check(argc==3||argc==4,"master size arguments");const bool repaired=argc==4;const bool master=atoi(argv[1])!=0;const int width=atoi(argv[2]),height=width*3/4;
 SetProcessDPIAware();HR(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED),"COM");
 HMODULE gfx=LoadLibraryW(L"GFX.dll");Check(gfx,"real GFX load");RouteGfx(gfx);
 auto create=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"));Check(create,"GFX factory");
 WNDCLASSW wc{};wc.lpfnWndProc=HiddenWindow;wc.hInstance=GetModuleHandleW(nullptr);wc.lpszClassName=L"QQT.Clarity.Private";Check(RegisterClassW(&wc)!=0,"window class");
 HWND w=CreateWindowExW(WS_EX_NOACTIVATE,wc.lpszClassName,L"",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);Check(w,"hidden window");
 void* api=create();Check(api&&Method<Init>(api,51)(api,w,800,600,false),"real GFX init");
 auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<unsigned char*>(api)+0x24);auto* wrapped=static_cast<Device*>(device);Check(wrapped==testCurrentDevice,"real GFX has production wrapper");
 Check(QqtMasterArt::Active(),"complete tiny 1.5 atlas installed");QqtMasterArt::installed.store(master);
 SetWindowLongPtrW(w,GWLP_WNDPROC,LONG_PTR(HiddenWindow));RECT outer{},client{};GetWindowRect(w,&outer);GetClientRect(w,&client);
 Check(SetWindowPos(w,nullptr,0,0,width+outer.right-outer.left-client.right,height+outer.bottom-outer.top-client.bottom,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE)!=0,"resize hidden only");GetClientRect(w,&client);Check(client.right==width&&client.bottom==height,"requested client grid");
 // Source bytes match the private atlas pin. HD plane has independent 1px
 // detail, so down/up-sampling cannot silently pass as genuine master output.
 std::vector<DWORD> source(64*64);
 for(unsigned y=0;y<64;++y)for(unsigned x=0;x<64;++x)source[y*64+x]=0xff000000u|((40+x*2)<<16)|((45+y*2)<<8)|(50+(x+y)%90);
 DWORD desc[7]={8,64,64,256,0,0,DWORD(uintptr_t(source.data()))};DWORD image=Method<Upload>(api,56)(api,desc);Check(image!=0,"real uploader");
 QqtHD::Geometry geo{};Check(QqtHD::Lookup(api,image,geo)&&geo.width==96&&geo.height==96,"real HD lookup96");
 HR(Method<Flow>(api,54)(api),"GFX begin");HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff607080,1,0),"clear");
 Check(Method<Draw>(api,58)(api,image,100,100,0,255)==1,"real GFX DrawHD Normal");HR(Method<Flow>(api,55)(api),"GFX end");
 auto raw=Read(device,wrapped->TestNativeTarget());D3DSURFACE_DESC target{};HR(wrapped->TestNativeTarget()->GetDesc(&target),"target grid");
 if(width==800)wrapped->TestFrame().ProtectRoomTab(1,RECT{100,100,120,120});
 HR(device->Present(nullptr,nullptr,nullptr,nullptr),"production present");auto display=Read(device,wrapped->TestDisplaySurface());
 const auto& detailed=wrapped->TestFrame().TestPresented();unsigned detailChanges=0;
 if(!detailed.empty()){Check(detailed.size()==raw.size(),"detail pixel dimensions");for(size_t i=0;i<raw.size();++i)detailChanges+=(raw[i]&0xffffff)!=(detailed[i]&0xffffff);}
 if(repaired&&width==800){
  Check(wrapped->TestFrame().TestNativeDetailed()==2&&detailChanges>0,"master and legacy800 both present real sharpened pixels");
  Check(display==raw,"local presentation never cumulatively sharpens the retained game surface");
  for(unsigned y=100;y<120;++y)for(unsigned x=100;x<120;++x)Check(raw[y*800+x]==detailed[y*800+x],"protected room tab retains source pixels");
 }
 unsigned masterExact=0,masterCompared=0;unsigned blackwhite=0;
 if(width==1200){
  for(unsigned y=2;y<94;++y)for(unsigned x=2;x<94;++x){DWORD expected=((x+y)&1)?0xffdedede:0xff303030;DWORD actual=display[size_t(150+y)*width+150+x];++masterCompared;masterExact+=(actual&0xffffff)==(expected&0xffffff);if((actual&0xff)==0x30||(actual&0xff)==0xde)++blackwhite;}
 }
 Check(wrapped->TestFrame().TestSharpPrepared()==((width==1000||(width==1200&&!master))?1u:0u),"Sharp prepare follows intended fractional policy");
 // GFX End presents once and this fixture explicitly presents a retained
 // frame again. Both must resolve; preparing the resize target happens once.
 Check(wrapped->TestFrame().TestSharpResolved()==wrapped->TestFrame().TestSharpPrepared()*2,"both GFX End and retained Present truly resolve");
 if(master&&width==1200)Check(masterExact==masterCompared&&masterCompared==8464,"true1.5 master preserves every interior texel without a second filter");
 printf("PIXELHASH raw=%016llx display=%016llx detail=%016llx\n",Fingerprint(raw),Fingerprint(display),Fingerprint(detailed));
 printf("{\"master\":%s,\"width\":%d,\"height\":%d,\"target_width\":%u,\"target_height\":%u,\"sharp_prepare\":%u,\"sharp_resolve\":%u,\"native_detail\":%u,\"detail_changed_pixels\":%u,\"master_exact_pixels\":%u,\"master_compared_pixels\":%u,\"master_binary_pixels\":%u}\n",master?"true":"false",width,height,target.Width,target.Height,wrapped->TestFrame().TestSharpPrepared(),wrapped->TestFrame().TestSharpResolved(),wrapped->TestFrame().TestNativeDetailed(),detailChanges,masterExact,masterCompared,blackwhite);
 using Release=void(__thiscall*)(void*,DWORD);Method<Release>(api,57)(api,image);Method<Destroy>(api,77)(api,1);DestroyWindow(w);CoUninitialize();
}
