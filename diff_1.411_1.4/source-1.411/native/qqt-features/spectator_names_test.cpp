#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <winsock2.h>
#include <windows.h>
#include <algorithm>
#include <cassert>
#include <cstdio>
struct PyObject;
static int (__cdecl* parse)(PyObject*, const char*, ...);
static PyObject* (__cdecl* integer)(long);
static PyObject* (__cdecl* buildValue)(const char*, ...);
#include "spectator_screen.h"
template<class T> static T& field(void* object,unsigned offset) { return *reinterpret_cast<T*>(static_cast<unsigned char*>(object)+offset); }
static unsigned char layer[0x57000]{};
static void* __cdecl FakeLayer() {return layer;}
template<class T> static T native(uintptr_t address) {assert(address==0x5a1de1);return reinterpret_cast<T>(&FakeLayer);}
static bool writeCode(void*,const void*,size_t){return false;}
#include "spectator_name_capture.h"
int main() {
    std::vector<QqtScreenNames::Name> names;
    for(unsigned i=1;i<=8;++i)names.push_back({i,int(i*60),int(i*50),"\xb2\xe2\xca\xd4"+std::to_string(i)});
    const auto wire=QqtScreenNames::Serialize(names);assert(!wire.empty());
    std::vector<QqtScreenNames::Name> decodedNames;assert(QqtScreenNames::Parse(wire,decodedNames));
    assert(decodedNames.size()==8&&decodedNames[7].x==480&&decodedNames[7].text==names[7].text);
    for(const char* bad:{"1,1,1,41;1,2,2,42","20000,1,1,41","1,601,1,41","1,1,521,41","1,0,1,41",
                        "1,1,1,0a","1,1,1,4g","1,1,1,4","1,1,1,41;","1,1,1,"})
        assert(!QqtScreenNames::Parse(bad,decodedNames));
    assert(!QqtScreenNames::Parse(std::string(513,'a'),decodedNames));
    Gdiplus::GdiplusStartupInput input;ULONG_PTR gdiplus=0;
    assert(Gdiplus::GdiplusStartup(&gdiplus,&input,nullptr)==Gdiplus::Ok);
    CLSID encoder{0x557cf401,0x1a04,0x11d3,{0x9a,0x73,0,0,0xf8,0x1e,0xf3,0x2e}};
    std::vector<uint32_t> pixels(QqtScreen::Pixels,0xff246899),decoded;
    auto jpeg=QqtScreen::Encode(pixels,encoder);assert(!jpeg.empty());
    assert(QqtScreen::Decode(jpeg.data(),jpeg.size(),decoded));const auto raw=decoded;
    const std::string roster="1,924162422,b2e2cad4";
    assert(QqtScreenRoster::Attach(jpeg,roster));assert(QqtScreenNames::Attach(jpeg,wire));
    assert(QqtScreenNames::Read(jpeg.data(),jpeg.size())==wire);
    assert(QqtScreenRoster::Read(jpeg.data(),jpeg.size())==roster);
    assert(QqtScreen::Decode(jpeg.data(),jpeg.size(),decoded)&&decoded==raw);
    for(size_t i=0;i<wire.size()+sizeof(QqtScreenNames::Signature)+6;++i)assert(QqtScreenNames::Read(jpeg.data(),i).empty());
    auto duplicate=jpeg;assert(QqtScreenNames::Attach(duplicate,wire));assert(QqtScreenNames::Read(duplicate.data(),duplicate.size()).empty());
    auto huge=std::vector<unsigned char>(60000,0);huge[0]=255;huge[1]=216;assert(!QqtScreenNames::Attach(huge,wire));
    auto& state=QqtScreen::Get();state.mode=1;state.heartbeat=GetTickCount64();state.pendingNames=names;
    QqtScreenSubmit(pixels.data());assert(state.outgoing.empty()&&state.outgoingNames.empty()); // no frame without an active request
    state.wanted=true;state.heartbeat=GetTickCount64();
    QqtScreenSubmit(pixels.data());assert(state.outgoingNames==wire);QqtScreenEndFrame();assert(state.pendingNames.empty());
    state.pendingNames=names;QqtScreenSubmitFullView(pixels.data());assert(state.outgoingNames==QqtScreenNames::Serialize(QqtScreenNames::FullViewFit(names)));
    const auto fullNames=QqtScreenNames::FullViewFit(names);assert(fullNames[0].x==51&&fullNames[0].y==88);assert(state.pendingNames[0].x==60&&state.pendingNames[0].y==50);QqtScreenEndFrame();
    QqtScreenSubmit(pixels.data());assert(state.outgoingNames.empty()); // no stale label after an actor stops drawing
    unsigned char actor[0x500]{},object[0x20]{};
    field<void*>(object,4)=actor;field<uint16_t>(actor,0x328)=15;
    field<float>(actor,0x338)=200;field<float>(actor,0x33c)=300;
    field<int>(layer,0x56fec)=20;field<int>(layer,0x56ff0)=40;
    memcpy(actor+0x380,"\xb2\xe2\xca\xd4",5);state.wanted=true;
    for(uintptr_t hidden:{0x5ac764u,0x5aeedfu,0x5d0000u})QqtScreenNameCapture::Collect(object,hidden);
    assert(state.pendingNames.empty());
    for(uintptr_t caller:{0x5ac789u,0x5aef20u,0x5af29eu})QqtScreenNameCapture::Collect(object,caller);
    assert(state.pendingNames.size()==1&&state.pendingNames[0].id==15&&state.pendingNames[0].x==182&&state.pendingNames[0].y==169);
    field<float>(actor,0x338)=220;QqtScreenNameCapture::Collect(object,0x5ac789);
    assert(state.pendingNames.size()==1&&state.pendingNames[0].x==202);QqtScreenEndFrame();
    // Each shared return address has two native selectors: +40c names and
    // +48c in-house arrows. A return address alone cannot distinguish them.
    unsigned char arrow[0x20]{};field<void*>(arrow,4)=actor;
    field<void*>(actor,0x40c)=object;field<void*>(actor,0x48c)=arrow;
    for(uintptr_t caller:{0x5ac764u,0x5aeedfu}) {
        QqtScreenNameCapture::Collect(object,caller);
        assert(state.pendingNames.size()==1&&state.pendingNames[0].id==15);
        QqtScreenEndFrame();
        QqtScreenNameCapture::Collect(arrow,caller);assert(state.pendingNames.empty());
    }
    field<void*>(actor,0x40c)=nullptr;
    QqtScreenNameCapture::Collect(object,0x5ac764);assert(state.pendingNames.empty());
    field<void*>(actor,0x40c)=object;field<void*>(actor,0x48c)=object;
    QqtScreenNameCapture::Collect(object,0x5aeedf);assert(state.pendingNames.empty());
    field<void*>(actor,0x48c)=arrow;
    // Room previews can use the same renderer with a different owner layout.
    // Inactive/viewer/stale publishers must return before inspecting objects.
    state.mode=0;QqtScreenNameCapture::Collect(reinterpret_cast<void*>(1),0x5ac764);
    state.mode=2;QqtScreenNameCapture::Collect(reinterpret_cast<void*>(1),0x5aeedf);
    state.mode=1;state.wanted=false;QqtScreenNameCapture::Collect(reinterpret_cast<void*>(1),0x5ac764);
    state.wanted=true;state.heartbeat=GetTickCount64()-251;
    QqtScreenNameCapture::Collect(reinterpret_cast<void*>(1),0x5aeedf);
    state.heartbeat=GetTickCount64();
    field<uint16_t>(actor,0x328)=30000;QqtScreenNameCapture::Collect(object,0x5ac789);assert(state.pendingNames.empty());
    field<uint16_t>(actor,0x328)=15;state.mode=0;QqtScreenNameCapture::Collect(object,0x5ac789);assert(state.pendingNames.empty());
    state.mode=2;state.namesVisible=true;state.f8Down=true;
    QqtScreen::NameKey(state,true,true);assert(state.namesVisible); // held on entering
    QqtScreen::NameKey(state,true,false);QqtScreen::NameKey(state,true,true);assert(!state.namesVisible);
    QqtScreen::NameKey(state,true,true);assert(!state.namesVisible); // held, no repeat
    QqtScreen::NameKey(state,false,false);QqtScreen::NameKey(state,true,true);assert(!state.namesVisible); // held on refocus
    QqtScreen::NameKey(state,true,false);QqtScreen::NameKey(state,true,true);assert(state.namesVisible);
    state.mode=1;QqtScreen::NameKey(state,true,false);QqtScreen::NameKey(state,true,true);assert(state.namesVisible); // player unaffected
    state.mode=2;state.incoming=raw;state.incomingNames=wire;state.frameAt=GetTickCount64();state.incomingVersion=7;
    unsigned version=0;assert(QqtScreenRead(decoded.data(),&version)==2);assert(decoded!=raw);assert(state.incoming==raw);
    state.namesVisible=false;++state.incomingVersion;
    assert(QqtScreenRead(decoded.data(),&version)==2&&decoded==raw);
    state.namesVisible=true;++state.incomingVersion;
    assert(QqtScreenRead(decoded.data(),&version)==2&&decoded!=raw);
    state.frameAt=GetTickCount64()-2001;assert(QqtScreenRead(decoded.data(),&version)==0);
    QqtScreen::Stop();assert(state.incomingNames.empty()&&state.outgoingNames.empty()&&state.pendingNames.empty());
    assert(state.namesVisible&&QqtScreenRead(decoded.data(),&version)==0);
    Gdiplus::GdiplusShutdown(gdiplus);
    puts("PASS: per-frame names, bounds, duplicate/truncated metadata, legacy roster/JPEG compatibility, viewer-only paint/toggle, stale-frame and stop cleanup");
}
