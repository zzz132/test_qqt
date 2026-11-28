// Execute only pure UI routines from published gameUI.dll bytes. No DLL
// loader, imports, entry point, client process, network or renderer is invoked.
// This checks the contract the Python layout fixture/preview must implement.
#include <windows.h>
#include <algorithm>
#include <array>
#include <cassert>
#include <cstdio>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <string>
#include <vector>

struct Widget {
    alignas(8) std::array<unsigned char,0x280> bytes{};
    template<class T> void set(unsigned offset,T value) { std::memcpy(bytes.data()+offset,&value,sizeof(value)); }
    template<class T> T get(unsigned offset) const { T value;std::memcpy(&value,bytes.data()+offset,sizeof(value));return value; }
    void* ptr() { return bytes.data(); }
};

static void testPointerCases(unsigned char* image,const wchar_t* path) {
    auto hit=reinterpret_cast<void*(__thiscall*)(void*,int,int)>(image+0x2912c);
    auto focus=reinterpret_cast<void(__thiscall*)(void*,int)>(image+0x2a139);
    auto focusPath=reinterpret_cast<void(__thiscall*)(void*,int)>(image+0x2a150);
    auto less=reinterpret_cast<bool(__cdecl*)(void*,void*)>(image+0x29329);
    struct Entry { Widget widget;std::string name;bool visible=false,background=false; };
    std::ifstream input{std::filesystem::path(path)};
    assert(input.good());
    unsigned cases=0;
    std::string marker;
    while(input>>marker) {
        assert(marker=="case");
        std::string name,expected;int x,y,ox,oy,width,height;unsigned count;
        input>>name>>x>>y>>expected>>ox>>oy>>width>>height>>count;
        assert(input.good()&&count>0&&count<=1024);
        Widget window;std::vector<Entry> entries(count);std::vector<void*> children;
        window.set(0,image+0x3c2a8);window.set(0xe4,0x180);
        window.set(0x200,ox);window.set(0x204,oy);window.set(0x208,width);window.set(0x20c,height);
        void* expectedHit=expected=="root"?window.ptr():nullptr;
        void* previousFocus=nullptr;
        for(auto& entry:entries) {
            int left,top,w,h,visible,button,style,initial,pre,plus,focused,background;
            input>>entry.name>>left>>top>>w>>h>>visible>>button>>style>>initial>>pre>>plus>>focused>>background;
            assert(input.good());
            entry.visible=visible!=0;entry.background=background!=0;
            auto& widget=entry.widget;
            widget.set(0,image+(button?0x3c2a8:0x3c960));widget.set(0x18,window.ptr());
            widget.set(0xe4,0x100|(visible?0x80:0)|(focused?0x1000:0));widget.set(0x184,style);
            widget.set(0x200,left);widget.set(0x204,top);widget.set(0x208,w);widget.set(0x20c,h);
            widget.set(0xf8,initial);widget.set(0x100,pre);widget.set(0xfc,plus);
            if(!button)assert((style&32768)&&plus==0);
            if(entry.name==expected)expectedHit=widget.ptr();
            if(focused)previousFocus=widget.ptr();
            children.push_back(widget.ptr());
        }
        assert(expectedHit);
        std::sort(children.begin(),children.end(),less);
        window.set(0x20,children.data());window.set(0x24,children.data()+children.size());
        void* target=hit(window.ptr(),x,y);
        if(target!=expectedHit)std::fprintf(stderr,"Native pointer mismatch in %s: expected %s\n",name.c_str(),expected.c_str());
        assert(target==expectedHit);
        // Execute the same native ancestor focus transition used by 0x1003027d.
        // Python callbacks produced the next exported layout; no event/import
        // callback or live client is needed to test the offending layer path.
        if(previousFocus)focusPath(previousFocus,0);
        focusPath(target,1);
        auto check=[&]() {
            for(auto& background:entries)if(background.visible&&background.background)
                for(auto& content:entries)if(content.visible&&!content.background)
                    assert(less(background.widget.ptr(),content.widget.ptr()));
        };
        check();
        for(auto& entry:entries)if(entry.visible&&entry.background) {
            // Even a programmatic focus cannot resurrect the local fade.
            focus(entry.widget.ptr(),1);check();focus(entry.widget.ptr(),0);
        }
        ++cases;
    }
    assert(input.eof()&&cases>100);
    std::printf("PASS: %u actual-layout pointer hits and native focus transitions; backgrounds remain below every visible label/control\n",cases);
}

int wmain(int argc,wchar_t** argv) {
    static_assert(sizeof(void*)==4,"Use the x86 toolchain");
    assert(argc==2||argc==3);
    std::ifstream stream(std::filesystem::path(argv[1]),std::ios::binary);
    assert(stream.good());
    std::vector<unsigned char> file{std::istreambuf_iterator<char>(stream),std::istreambuf_iterator<char>()};
    assert(file.size()>sizeof(IMAGE_DOS_HEADER));
    auto dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(file.data());
    assert(dos->e_magic==IMAGE_DOS_SIGNATURE&&dos->e_lfanew>0);
    assert(static_cast<size_t>(dos->e_lfanew)+sizeof(IMAGE_NT_HEADERS32)<file.size());
    auto pe=reinterpret_cast<const IMAGE_NT_HEADERS32*>(file.data()+dos->e_lfanew);
    assert(pe->Signature==IMAGE_NT_SIGNATURE&&pe->FileHeader.Machine==IMAGE_FILE_MACHINE_I386);
    assert(pe->OptionalHeader.ImageBase==0x10000000&&pe->OptionalHeader.SizeOfImage>0x30000);
    auto image=static_cast<unsigned char*>(VirtualAlloc(reinterpret_cast<void*>(0x10000000),pe->OptionalHeader.SizeOfImage,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    assert(image);
    auto section=IMAGE_FIRST_SECTION(pe);
    assert(reinterpret_cast<const unsigned char*>(section+pe->FileHeader.NumberOfSections)<=file.data()+file.size());
    for(unsigned i=0;i<pe->FileHeader.NumberOfSections;++i) {
        assert(static_cast<size_t>(section[i].PointerToRawData)+section[i].SizeOfRawData<=file.size());
        assert(static_cast<size_t>(section[i].VirtualAddress)+section[i].SizeOfRawData<=pe->OptionalHeader.SizeOfImage);
        std::memcpy(image+section[i].VirtualAddress,file.data()+section[i].PointerToRawData,section[i].SizeOfRawData);
    }
    const unsigned char moveSignature[]={0x8b,0x44,0x24,0x08,0x2b,0x81,0x04,0x02,0,0};
    const unsigned char stateSignature[]={0x55,0x8b,0xec,0x51,0x51,0x8b,0x81,0xe4,0,0,0,0xa8,0x08};
    const unsigned char layerSignature[]={0x8b,0x81,0xe4,0,0,0,0xc1,0xe8,0x0c,0xa8,0x01};
    const unsigned char compareSignature[]={0x8b,0x4c,0x24,0x04,0x56,0xe8,0x20,0x5d,0,0};
    const unsigned char hitSignature[]={0x55,0x8b,0xec,0x53,0x8b,0x5d,0x0c,0x56};
    const unsigned char focusSignature[]={0x56,0x8b,0xf1,0xff,0x74,0x24,0x08,0xe8};
    const unsigned char focusPathSignature[]={0x56,0x8b,0xf1,0x85,0xf6,0x74,0x10};
    assert(std::memcmp(image+0x284c7,moveSignature,sizeof(moveSignature))==0);
    assert(std::memcmp(image+0x2a16b,stateSignature,sizeof(stateSignature))==0);
    assert(std::memcmp(image+0x2f053,layerSignature,sizeof(layerSignature))==0);
    assert(std::memcmp(image+0x29329,compareSignature,sizeof(compareSignature))==0);
    assert(std::memcmp(image+0x2912c,hitSignature,sizeof(hitSignature))==0);
    assert(std::memcmp(image+0x2a139,focusSignature,sizeof(focusSignature))==0);
    assert(std::memcmp(image+0x2a150,focusPathSignature,sizeof(focusPathSignature))==0);
    DWORD previous=0;
    assert(VirtualProtect(image,pe->OptionalHeader.SizeOfImage,PAGE_EXECUTE_READ,&previous));
    FlushInstructionCache(GetCurrentProcess(),image,pe->OptionalHeader.SizeOfImage);
    auto move=reinterpret_cast<void(__thiscall*)(void*,int,int)>(image+0x284c7);
    auto frame=reinterpret_cast<void(__thiscall*)(void*,float)>(image+0x2a16b);
    auto layer=reinterpret_cast<int(__thiscall*)(void*)>(image+0x2f053);
    auto less=reinterpret_cast<bool(__cdecl*)(void*,void*)>(image+0x29329);

    Widget parent,child;
    void* children[]={child.ptr()};
    parent.set(0x20,children);parent.set(0x24,children+1);
    parent.set(0x200,150);parent.set(0x204,25);
    child.set(0x200,170);child.set(0x204,157);
    move(child.ptr(),20,132); // Original regression: absolute, not parent-local.
    assert(child.get<int>(0x200)==20&&child.get<int>(0x204)==132);
    move(child.ptr(),parent.get<int>(0x200)+20,parent.get<int>(0x204)+132);
    assert(child.get<int>(0x200)==170&&child.get<int>(0x204)==157);
    move(parent.ptr(),24,25); // Native parent movement moves children too.
    assert(child.get<int>(0x200)==44&&child.get<int>(0x204)==157);
    move(child.ptr(),parent.get<int>(0x200)+245,parent.get<int>(0x204)+152);
    assert(child.get<int>(0x200)==269&&child.get<int>(0x204)==177);
    move(parent.ptr(),80,40);
    assert(child.get<int>(0x200)==325&&child.get<int>(0x204)==192);

    // Loader de-interleaves Python (start,end)*4 into start[4],end[4].
    int oldFrames[]={0,0,1,1,0,0,1,1};
    int fixedFrames[]={0,0,0,1,0,0,0,1};
    Widget button;
    button.set(0x1e4,oldFrames);button.set(0x1f4,-1);button.set(0xe4,0);
    frame(button.ptr(),0.0f);
    assert(button.get<int>(0x1f4)==2&&button.get<int>(0xe8)==1);
    button.set(0x1e4,fixedFrames);
    for(int flags=0;flags<16;++flags) {
        button.set(0xe4,flags);button.set(0x1f4,-1);
        frame(button.ptr(),0.0f);
        const int expectedState=(flags&8)?3:(flags&2)?0:(flags&1)?1:2;
        assert(button.get<int>(0x1f4)==expectedState);
        assert(button.get<int>(0xe8)==((flags&8)?1:0));
    }
    // +f8 is initlayer, +100 is the sibling's prelayer. A difference of 1/2
    // does not isolate a card from any of this dialog's 218 foreground peers.
    Widget background,label,control;
    background.set(0xf8,0);background.set(0x100,180);
    label.set(0xf8,1);label.set(0x100,20);
    assert(layer(background.ptr())==180&&layer(label.ptr())==21);
    assert(less(label.ptr(),background.ptr())); // Original fade/overpaint bug.
    label.set(0xf8,1000);control.set(0xf8,2000);
    for(int sibling=0;sibling<218;++sibling) {
        background.set(0x100,sibling);label.set(0x100,217-sibling);
        control.set(0x100,sibling);
        assert(less(background.ptr(),label.ptr()));
        assert(less(label.ptr(),control.ptr()));
    }
    // The separate, optional pluslayer channel is not an initlayer substitute.
    label.set(0xfc,77);label.set(0xe4,0x1000);
    assert(layer(label.ptr())==1077);
    // Reproduce the remaining bug with the previous 0/1000/2000 bands:
    // clicking one default label/card raises only it over nearby controls.
    auto focus=reinterpret_cast<void(__thiscall*)(void*,int)>(image+0x2a139);
    background.set(0xe4,0);background.set(0xfc,10000);background.set(0x100,180);
    label.set(0xe4,0);label.set(0x100,20);control.set(0x100,30);
    assert(less(background.ptr(),label.ptr()));
    focus(background.ptr(),1);
    assert(layer(background.ptr())==10180);
    assert(less(label.ptr(),background.ptr())&&less(control.ptr(),background.ptr()));
    background.set(0xfc,0);
    assert(layer(background.ptr())==180&&less(background.ptr(),label.ptr()));
    if(argc==3)testPointerCases(image,argv[2]);
    VirtualFree(image,0,MEM_RELEASE);
    std::puts("PASS: original movement, 16 button states, effective-layer comparator and 218 sibling prelayers; old regressions reproduced");
}
