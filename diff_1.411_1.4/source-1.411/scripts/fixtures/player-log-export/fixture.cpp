// Isolated exporter fixture. This is not a QQTang gameplay executable.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <cstdio>

static unsigned char game[0x5200]{};
static unsigned char player[0x404]{};
static unsigned char boss[0x404]{};
static unsigned char rule[16]{};
static unsigned char bubble[0x3c]{};
static void* actors[2]{player,boss};
static uintptr_t treeHeader[3]{};
static uintptr_t treeNode[4]{};
// Reserve the legacy native-address range in this fixture's own PE image,
// before Windows chooses heap addresses. It never maps over existing memory.
static volatile unsigned char nativeAddressReservation[0x430000]{};
static HWND fixtureWindow{},fixtureReport{};
static int fixtureMode{};
static const wchar_t* exceptionText=
    L"QQTang 5.2 Beta1 Build1\r\nEXCEPTION_ACCESS_VIOLATION\r\n"
    L"Fault address: 0x0303010F\r\npassword='CANARY-NOT-TO-EXPORT'\r\n";
static void CALLBACK fixtureTimer(HWND,UINT,UINT_PTR timer,DWORD){
    KillTimer(fixtureWindow,timer);
    if(fixtureMode==1){
        SetWindowTextW(fixtureReport,exceptionText);
        NotifyWinEvent(EVENT_OBJECT_SHOW,fixtureWindow,OBJID_WINDOW,CHILDID_SELF);
    }else if(fixtureMode==2){
        PostQuitMessage(0);
    }else if(fixtureMode==3){
        ExitProcess(0xc0000005);
    }
}
template<class T> static void put(void* owner,unsigned offset,T value){
    std::memcpy(static_cast<unsigned char*>(owner)+offset,&value,sizeof(value));
}
int WINAPI WinMain(HINSTANCE instance,HINSTANCE,LPSTR arguments,int){
    if(std::strstr(arguments,"--error-after"))fixtureMode=1;
    if(std::strstr(arguments,"--clean-exit"))fixtureMode=2;
    if(std::strstr(arguments,"--abnormal-exit"))fixtureMode=3;
    if(std::strstr(arguments,"--idle"))fixtureMode=4;
    nativeAddressReservation[0]=1;
    MEMORY_BASIC_INFORMATION region{};
    if(!VirtualQuery(reinterpret_cast<void*>(0x80724c),&region,sizeof(region))||
       region.AllocationBase!=GetModuleHandleW(nullptr))return 2;
    const unsigned char signature[]{0x55,0x8b,0xec,0x56,0x8b,0x75,0x08};
    std::memcpy(reinterpret_cast<void*>(0x5d3c1d),signature,sizeof(signature));
    *reinterpret_cast<uint32_t*>(0x7a35cc+0x1c)=0x5df724;
    *reinterpret_cast<uint32_t*>(0x806a8a)=124;
    *reinterpret_cast<void**>(0x80724c)=game;
    put<uint32_t>(game,8,1);
    put<uint32_t>(game,0x4b48,1234);
    put<void*>(game,0x4ea4,rule);
    put<uint32_t>(rule,0,0x7a37f0);
    put<void*>(game,0x2250+0x44,game+0x1310);
    put<uint32_t>(game,0x1310+0x3b7c,13);
    put<uint32_t>(game,0x1310+0x3b78,15);
    put<void*>(game,0x4b34,player);
    put<void*>(game,0x4b40,player);
    put<void*>(game,0x264c,actors);
    put<void*>(game,0x2650,actors+2);
    for(void* actor:actors){
        put<uint32_t>(actor,0,actor==player?0x7a1bcc:0x7a1d2c);
        put<uint16_t>(actor,0x328,actor==player?1:30001);
        put<float>(actor,0x338,actor==player?120.f:160.f);
        put<float>(actor,0x33c,120.f);
        put<void*>(actor,0x3fc,game+0x1310);
    }
    put<uint32_t>(bubble,0,0x7a35cc);
    put<uint32_t>(bubble,4,1);
    put<uint16_t>(bubble,0x1c,30001);
    put<uint16_t>(bubble,0x1e,3);
    put<uint32_t>(bubble,0x24,0x11223344);
    put<uint16_t>(bubble,0x28,3);
    put<uint16_t>(bubble,0x2a,4);
    const auto head=reinterpret_cast<uintptr_t>(treeHeader);
    const auto node=reinterpret_cast<uintptr_t>(treeNode);
    treeHeader[0]=treeHeader[1]=treeHeader[2]=node;
    treeNode[0]=treeNode[1]=treeNode[2]=head;
    treeNode[3]=reinterpret_cast<uintptr_t>(bubble);
    put<void*>(game,0x2250+0x18,treeHeader);
    HWND window=CreateWindowExW(WS_EX_NOACTIVATE,L"STATIC",L"QQTang isolated diagnostic fixture",
        WS_POPUP,0,0,100,100,nullptr,nullptr,instance,nullptr);
    if(!window)return 3;
    HWND report=CreateWindowExW(0,L"EDIT",fixtureMode?L"":exceptionText,
        WS_CHILD|ES_MULTILINE|ES_READONLY,0,0,100,100,window,nullptr,instance,nullptr);
    if(!report)return 4;
    wchar_t ready[MAX_PATH]{};
    GetModuleFileNameW(nullptr,ready,MAX_PATH);
    wchar_t* slash=wcsrchr(ready,L'\\');
    if(!slash)return 5;
    wcscpy(slash+1,L"fixture.ready");
    HANDLE file=CreateFileW(ready,GENERIC_WRITE,FILE_SHARE_READ,nullptr,CREATE_NEW,0,nullptr);
    if(file==INVALID_HANDLE_VALUE)return 6;
    DWORD written=0;const char marker[]="ready";
    WriteFile(file,marker,sizeof(marker)-1,&written,nullptr);CloseHandle(file);
    fixtureWindow=window;fixtureReport=report;
    if(fixtureMode>0&&fixtureMode<4&&!SetTimer(window,1,1000,fixtureTimer))return 7;
    MSG message{};
    while(GetMessageW(&message,nullptr,0,0)>0){TranslateMessage(&message);DispatchMessageW(&message);}
    DestroyWindow(window);
    return 0;
}
