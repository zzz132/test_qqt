#include "adventure_chat.h"
#include <cassert>
#include <fstream>
#include <iostream>
#include <iterator>
#include <vector>

// Reserve legacy addresses in the PE before the CRT creates its low heaps.
// Link this test at 0x300000, without ASLR; its own code ends below this arena.
__attribute__((section(".qqtfixture"), used)) static unsigned char fixtureArena[0x600000];

static const char* screen = "game";
static std::string rendered, path;
static int red, green, blue, channel, calls;
static const char* __fastcall Screen(void*, void*) { return screen; }
static void __fastcall Draw(void*, void*, const char* p, const char* s, int c, int r, int g, int b) {
    path=p; rendered=s; channel=c; red=r; green=g; blue=b; ++calls;
}
int main(int argc, char** argv) {
    _set_error_mode(_OUT_TO_STDERR);
    static_assert(sizeof(void*)==4,"retail x86 ABI");
    using namespace QqtAdventureChat;
    const std::string header="/<kin=2>/<level=12345>/<name=17:uin=1000001>";
    const std::string nick="/<level=1700000103>player", says="\xcb\xb5:";
    for (int level=0;level<=40;++level) {
        const std::string token="/<level="+std::to_string(1700000000+level)+">";
        for (const auto& separator : {says,std::string()}) {
            const auto raw=header+nick+separator+token+"   hello /<level=1700000009> literal";
            const auto expected="/<kin=2>"+token+"/<name=17:uin=1000001>"+nick+separator+"  hello /<level=1700000009> literal";
            assert(Rewrite(raw)==expected);
            assert(Rewrite(expected)==expected);
        }
    }
    for (const auto& s : {"plain", "/<level=1700000040> body only", "/<kin=2>broken"}) assert(Rewrite(s)==s);
    for (const auto& body : {"text", "/<level=1700000041> invalid", "/<level=1700000101> staff", "/<level=999999999999999> invalid"}) {
        const auto raw=header+nick+says+body;
        assert(Rewrite(raw)==raw);
    }
    assert(argc==3);
    // Map retail instructions without running the PE entry point, imports or
    // any game session. Only strcmp and the GameUI output boundary are doubled.
    std::ifstream file(argv[1],std::ios::binary);
    const std::vector<unsigned char> bytes((std::istreambuf_iterator<char>(file)),{});
    assert(bytes.size()>0x1000);
    const auto* dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(bytes.data());
    const auto* nt=reinterpret_cast<const IMAGE_NT_HEADERS32*>(bytes.data()+dos->e_lfanew);
    assert(nt->Signature==IMAGE_NT_SIGNATURE && nt->OptionalHeader.ImageBase==0x400000);
    const auto arena=reinterpret_cast<uintptr_t>(fixtureArena);
    assert(arena<=0x48a890 && arena+sizeof(fixtureArena)>0x870000);
    DWORD fixtureProtection=0;
    assert(VirtualProtect(fixtureArena,sizeof(fixtureArena),PAGE_EXECUTE_READWRITE,&fixtureProtection));
    const auto copy=[&](uintptr_t address,size_t size) {
        for (unsigned i=0;i<nt->FileHeader.NumberOfSections;++i) {
            const auto& s=IMAGE_FIRST_SECTION(nt)[i];
            const auto rva=address-0x400000;
            if (rva>=s.VirtualAddress && rva+size<=s.VirtualAddress+s.SizeOfRawData) {
                std::memcpy(reinterpret_cast<void*>(address),bytes.data()+s.PointerToRawData+rva-s.VirtualAddress,size);
                return;
            }
        }
        assert(false);
    };
    copy(0x48f2b0,0x20); copy(0x48a890,0x400);
    // The linker thunk lives in a CRT-owned test page. Follow its verified
    // E9 target directly; the actual native color constructor still executes.
    const auto thunkDisplacement=static_cast<int32_t>(0x48f2b0-0x48a8a8);
    std::memcpy(reinterpret_cast<void*>(0x48a8a4),&thunkDisplacement,4);
    copy(0x6200bc,6); copy(0x797e00,0x100); copy(0x79ac00,0x200);
    uintptr_t table[32]{};
    table[0x28/4]=reinterpret_cast<uintptr_t>(&Screen);
    table[0x34/4]=reinterpret_cast<uintptr_t>(&Draw);
    uintptr_t object=reinterpret_cast<uintptr_t>(table);
    *reinterpret_cast<uintptr_t*>(0x7fa410)=reinterpret_cast<uintptr_t>(&object);
    *reinterpret_cast<uintptr_t*>(0x8621a4)=reinterpret_cast<uintptr_t>(&std::strcmp);
    const auto dispatch=reinterpret_cast<Dispatch>(0x48a890);
    const auto raw=header+"player"+says+"/<level=1700000040> hello";
    dispatch(3,0,raw.c_str(),0xff123456);
    assert(rendered==raw && path=="UI.game.chatList"); // reproduces duplicate
    HMODULE ui=LoadLibraryExA(argv[2],nullptr,DONT_RESOLVE_DLL_REFERENCES);
    assert(ui);
    auto* uiBase=reinterpret_cast<unsigned char*>(ui);
    DWORD iatProtection=0;
    assert(VirtualProtect(uiBase+0x3c11c,8,PAGE_READWRITE,&iatProtection));
    *reinterpret_cast<uintptr_t*>(uiBase+0x3c11c)=reinterpret_cast<uintptr_t>(&std::strncmp);
    *reinterpret_cast<uintptr_t*>(uiBase+0x3c120)=reinterpret_cast<uintptr_t>(&std::atoi);
    DWORD unused=0;
    assert(VirtualProtect(uiBase+0x3c11c,8,iatProtection,&unused));
    const auto parser=reinterpret_cast<ParseToken>(uiBase+0x231aa);
    const auto token=[](int value) {
        RichToken out{};
        const auto text="/<level="+std::to_string(value)+">";
        std::memcpy(out.text,text.c_str(),text.size()+1);
        return out;
    };
    auto nativeToken=token(1700000040);parser(&nativeToken);
    assert(nativeToken.kind==12 && nativeToken.width==20 && nativeToken.height==12);
    auto* entry=reinterpret_cast<unsigned char*>(0x48a890);
    entry[0]^=1;
    assert(!Install() && original==nullptr);
    entry[0]^=1;
    assert(Install() && Install());
    for (int level=0;level<=40;++level) {
        auto item=token(1700000000+level);parser(&item);
        assert(item.kind==12 && item.value==1700000000+level);
        assert(item.width==(level>30?27:(level?22:0)));
        assert(item.height==(level>30?25:(level?20:12)));
    }
    for (int value : {12345,1700000101,1700000104,1700000105,1700000041}) {
        auto item=token(value);parser(&item);
        assert(item.kind==12 && item.width==20 && item.height==12);
    }
    for (int i=0;i<100;++i) {
        dispatch(3,0,raw.c_str(),0xff123456);
        assert(rendered==Rewrite(raw) && path=="UI.game.chatList");
        assert(channel==207 && red==0x12 && green==0x34 && blue==0x56);
    }
    const auto competitive=header+"player"+says+"hello /m11";
    dispatch(3,0,competitive.c_str(),0xff123456);
    assert(rendered==competitive);
    assert(calls==102);
    screen="room";
    dispatch(2,0,raw.c_str(),0xff123456);
    assert(rendered==Rewrite(raw) && path=="UI.room.chatArea.chatPanel.chatList");
    assert(calls==103);
    std::cout<<"PASS: 41 ranks, both native formats, idempotence, literal preservation; actual retail dispatch before/after, x86 gateways, 100 calls, original colors; actual GameUI parser dimensions, competitive/staff preserved\n";
}
