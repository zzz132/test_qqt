"""Win32 x86 regression for bun/hero carrier departure.

Maps a supplied client as data, never starts the game or loads its DLLs. Runs
only the two inspected leaf departure callbacks, carry getter, base increment,
and ground-cell setter. Rendering, allocation, registration and avatar cleanup
use explicit stand-ins. Production hook code is changed only by relocating its
absolute client addresses into an isolated address range.
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import struct
import subprocess

ROOT = Path(__file__).resolve().parents[1]
HEADER = "native/qqt-features/objective_departure.h"
HARNESS = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <array>
#include <cassert>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <iostream>
#include <limits>
#include <vector>
static bool failHeroWrite=false;
static BOOL WINAPI Protect(LPVOID p,SIZE_T n,DWORD mode,PDWORD old) {
    if(failHeroWrite && reinterpret_cast<uintptr_t>(p)==0x7a43ec && mode==PAGE_EXECUTE_READWRITE) {
        failHeroWrite=false;return FALSE;
    }
    return ::VirtualProtect(p,n,mode,old);
}
#define VirtualProtect Protect
#include "native/qqt-features/objective_departure.h"
#undef VirtualProtect
using QqtObjectiveDeparture::Field;
struct Scene {
    std::array<unsigned char,0x6000> game{};
    std::array<unsigned char,0x20> rule{};
    std::array<unsigned char,0x500> player{};
    std::array<unsigned char,0x300> stats{};
    std::array<unsigned char,0x50> base1{},base2{};
    void* world(){return game.data()+0x1310;}
};
static Scene* active=nullptr;
struct Pickup { unsigned char type;short row,column;void* manager; };
static std::vector<Pickup> ground;
static std::array<unsigned char,0x20> object;
static unsigned cleanups=0,recycled=0,creates=0;
static bool allocationFails=false;
static void Jump(uintptr_t at,void* target) {
    auto* p=reinterpret_cast<unsigned char*>(at);p[0]=0xe9;
    const int32_t relative=int32_t(reinterpret_cast<uintptr_t>(target)-at-5);
    std::memcpy(p+1,&relative,4);
}
static void __fastcall Cleanup(void*,void*,void*){++cleanups;}
static void __fastcall Recycle(void*,void*,uint32_t){++recycled;}
static void* __cdecl Factory(){return active;}
static void* __fastcall Create(void* factory,void*,unsigned char type) {
    assert(factory==active);++creates;if(allocationFails)return nullptr;
    object.fill(0);Field<unsigned char>(object.data(),4)=type;return object.data();
}
static void __fastcall Add(void* manager,void*,void* value) {
    assert(value==object.data() && manager==static_cast<unsigned char*>(active->world())+0x1308);
    ground.push_back({Field<unsigned char>(value,4),Field<short>(value,0x10),Field<short>(value,0x12),manager});
}
static void __fastcall SetCarry(void* stats,void*,unsigned char value) {
    assert(stats==active->stats.data());Field<unsigned char>(stats,0x2b0)=value;
}
static void* __fastcall Lookup(void* world,void*,uint16_t id) {
    return world==active->world() && id==7 ? active->player.data() : nullptr;
}
static void Setup(Scene& s,int kind,unsigned char carry,float x=183.5f,float y=247.0f) {
    s={};active=&s;ground.clear();cleanups=recycled=creates=0;allocationFails=false;
    Field<void*>(reinterpret_cast<void*>(0x806a78),0x7d4)=s.game.data();
    Field<void*>(s.game.data(),0x4ea4)=s.rule.data();
    Field<void*>(s.rule.data(),4)=s.game.data();Field<int>(s.rule.data(),8)=kind;
    Field<void*>(s.player.data(),0x400)=s.stats.data();
    Field<void*>(s.player.data(),0x3fc)=s.world();Field<uint16_t>(s.player.data(),0x328)=7;
    Field<float>(s.player.data(),0x338)=x;Field<float>(s.player.data(),0x33c)=y;
    // Deliberately different spawn cells: a drop must use the current feet.
    Field<short>(s.player.data(),0x470)=1;Field<short>(s.player.data(),0x472)=2;
    Field<unsigned char>(s.stats.data(),0x2b0)=carry;
    Field<int>(s.world(),0x3b7c)=13;Field<int>(s.world(),0x3b78)=15;
    Field<void*>(s.world(),0x12f0)=s.base1.data();Field<void*>(s.world(),0x12f4)=s.base2.data();
    Field<unsigned char>(s.base1.data(),0x39)=1;Field<unsigned char>(s.base2.data(),0x39)=2;
}
static void Leave(Scene& s,int kind,bool original=false) {
    uintptr_t fn=kind==3?0x60bc28:0x60abbe;
    if(!original)fn=*reinterpret_cast<uintptr_t*>((kind==3?0x7a44b0:0x7a43cc)+0x20);
    reinterpret_cast<QqtObjectiveDeparture::Leave>(fn)(s.rule.data(),s.player.data());
}
static void Hooks() {
    Jump(0x5f4d1f,reinterpret_cast<void*>(&Cleanup));
    Jump(0x5e2b40,reinterpret_cast<void*>(&Recycle));
    Jump(0x5cb087,reinterpret_cast<void*>(&Factory));
    Jump(0x5cc675,reinterpret_cast<void*>(&Create));
    Jump(0x5e3894,reinterpret_cast<void*>(&Add));
    Jump(0x5aa4ec,reinterpret_cast<void*>(&SetCarry));
    Jump(0x5a287f,reinterpret_cast<void*>(&Lookup));
}
int wmain(int argc,wchar_t** argv) {
    assert(argc==2);
    HANDLE file=CreateFileW(argv[1],GENERIC_READ,FILE_SHARE_READ,nullptr,OPEN_EXISTING,0,nullptr);
    assert(file!=INVALID_HANDLE_VALUE);DWORD size=GetFileSize(file,nullptr),got=0;
    auto* image=static_cast<unsigned char*>(VirtualAlloc(reinterpret_cast<void*>(0x20400000),size,MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE));
    assert(image==reinterpret_cast<void*>(0x20400000));
    assert(ReadFile(file,image,size,&got,nullptr)&&got==size);CloseHandle(file);
    // Only these inspected table slots are used. Native rel32 leaf calls keep
    // their destinations when their code/data are moved by the same delta.
    *reinterpret_cast<uintptr_t*>(0x7a44d0)=0x60bc28;
    *reinterpret_cast<uintptr_t*>(0x7a43ec)=0x60abbe;
    const auto unrelated=*reinterpret_cast<uintptr_t*>(0x7a4464+0x20);
    *reinterpret_cast<uintptr_t*>(0x7a43ec)=0;
    assert(!QqtObjectiveDeparture::Install());assert(*reinterpret_cast<uintptr_t*>(0x7a44d0)==0x60bc28);
    *reinterpret_cast<uintptr_t*>(0x7a43ec)=0x60abbe;
    auto* getter=reinterpret_cast<unsigned char*>(0x5aa586);*getter^=1;
    assert(!QqtObjectiveDeparture::Install());*getter^=1;
    failHeroWrite=true;assert(!QqtObjectiveDeparture::Install());
    assert(*reinterpret_cast<uintptr_t*>(0x7a44d0)==0x60bc28 && *reinterpret_cast<uintptr_t*>(0x7a43ec)==0x60abbe);
    assert(QqtObjectiveDeparture::Install() && QqtObjectiveDeparture::Install());
    assert(*reinterpret_cast<uintptr_t*>(0x7a4464+0x20)==unrelated);
    Hooks();Scene a,b;
    Setup(a,3,2);Leave(a,3,true);
    assert(ground.empty() && Field<short>(a.base2.data(),0x44)==1 && cleanups==1);
    Setup(a,6,12);Leave(a,6,true);
    assert(ground.empty() && recycled==1 && cleanups==1);
    std::cout<<"PASS baseline: actual native bun callback returns to base; hero callback recycles without a ground object\n";
    for(int kind:{3,6})for(unsigned char carry=(kind==3?1:12);carry<=(kind==3?8:16);++carry) {
        for(Scene* s:{&a,&b}) {
            Setup(*s,kind,carry);
            // One simulated peer is the old host, the other is not. Both
            // must apply the reliable leave independently of that role.
            Field<void*>(s->world(),0x3824)=s==&a?s->player.data():nullptr;
            Field<void*>(s->world(),0x3830)=s->player.data();
            Leave(*s,kind);
            assert(ground.size()==1 && ground[0].type==carry && ground[0].row==6 && ground[0].column==4);
            assert(Field<unsigned char>(s->stats.data(),0x2b0)==0xff && cleanups==1 && recycled==0);
            assert(Field<short>(s->base1.data(),0x44)==0 && Field<short>(s->base2.data(),0x44)==0);
            Leave(*s,kind);assert(ground.size()==1 && creates==1 && recycled==0);
        }
        Setup(a,kind,carry,599.5f,519.5f);Leave(a,kind);
        assert(ground.size()==1 && ground[0].row==12 && ground[0].column==14);
        Setup(a,kind,0xff);Leave(a,kind);assert(ground.empty() && creates==0 && cleanups==1);
        Setup(a,kind,carry);allocationFails=true;Leave(a,kind);
        assert(ground.empty() && Field<unsigned char>(a.stats.data(),0x2b0)==carry && cleanups==1);
        for(float invalid:{-1.0f,600.0f,std::numeric_limits<float>::quiet_NaN(),std::numeric_limits<float>::infinity()}) {
            Setup(a,kind,carry,invalid,80);Leave(a,kind);assert(ground.empty() && creates==0);
        }
        Setup(a,kind,carry);Field<void*>(reinterpret_cast<void*>(0x806a78),0x7d4)=b.game.data();
        Leave(a,kind);assert(ground.empty() && creates==0);
        Setup(a,kind,carry);Field<void*>(a.player.data(),0x3fc)=b.world();
        Leave(a,kind);assert(ground.empty() && creates==0);
        Setup(a,kind,carry);Field<uint16_t>(a.player.data(),0x328)=99;
        Leave(a,kind);assert(ground.empty() && creates==0);
    }
    std::cout<<"PASS production hooks: both modes, all carry types, feet cells, host/peer, duplicate/empty carry, factory failure, invalid positions and stale scene/player guards; transactional install\n";
    VirtualFree(image,0,MEM_RELEASE);return 0;
}
'''


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--compiler", required=True, type=Path)
    parser.add_argument("--client", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    out = args.output.resolve()
    out.mkdir(parents=True, exist_ok=True)
    data = args.client.read_bytes()
    nt = struct.unpack_from("<I", data, 0x3c)[0]
    assert struct.unpack_from("<H", data, nt + 4)[0] == 0x14c
    opt = nt + 24
    assert struct.unpack_from("<I", data, opt + 28)[0] == 0x400000
    image = bytearray(struct.unpack_from("<I", data, opt + 56)[0])
    headers = struct.unpack_from("<I", data, opt + 60)[0]
    image[:headers] = data[:headers]
    table = opt + struct.unpack_from("<H", data, nt + 20)[0]
    for i in range(struct.unpack_from("<H", data, nt + 6)[0]):
        _, va, size, raw = struct.unpack_from("<IIII", data, table + 40*i + 8)
        image[va:va+size] = data[raw:raw+size]
    # Check every executed original leaf before calling any vendor code.
    expected = {
        0x5aa586: "8a81b0020000c3",
        0x615546: "8a4424043a4139750666ff4144eb0466ff4146c20400",
    }
    for address, value in expected.items():
        assert image[address-0x400000:address-0x400000+len(bytes.fromhex(value))] == bytes.fromhex(value)
    checks = {}
    for address, length, digest in (
        (0x60bc28,87,"731880a043801a94cc13810b733760e78ea9e835f93dbbfafac6545a20bf9453"),
        (0x60abbe,99,"49e11511d824e911b2268d483f77e49841e43a2faaa9eccae5045c31bcd368b9"),
        (0x5f760a,95,"81581ccb268205097dab911a8c47b90b057944ec58c9c218ad35d6c202978bbc"),
    ):
        checks[hex(address)] = hashlib.sha256(image[address-0x400000:address-0x400000+length]).hexdigest()
        assert checks[hex(address)] == digest, f"unverified native leaf at {address:x}"
    for slot, target in ((0x7a44d0,0x60bc28),(0x7a43ec,0x60abbe)):
        assert struct.unpack_from("<I",image,slot-0x400000)[0] == target
    mapped = out / "client.mapped"
    mapped.write_bytes(image)
    def relocate(text):
        return re.sub(r"0x[0-9a-fA-F]+", lambda m: hex(int(m[0],16)+0x20000000)
                      if 0x500000 <= int(m[0],16) < 0x880000 else m[0], text)
    shadow = out / HEADER
    shadow.parent.mkdir(parents=True, exist_ok=True)
    shadow.write_text(relocate((ROOT / HEADER).read_text(encoding="utf-8")), encoding="utf-8")
    for relative, prefix in (("native/qqt-features/features.cpp",""),("native/qqt-features-adapted/features.cpp","../qqt-features/")):
        source = (ROOT / relative).read_text(encoding="utf-8-sig")
        assert source.count('#include "'+prefix+'objective_departure.h"') == 1
        assert source.count('if (supported) QqtObjectiveDeparture::Install();') == 1
    cpp, exe = out/"objective_departure.cpp", out/"objective_departure.exe"
    cpp.write_text(relocate(HARNESS),encoding="utf-8")
    commands = [
        [str(args.compiler),"-std=c++17","-O2","-Wall","-Wextra","-Werror","-static","-municode","-iquote",str(out),str(cpp),"-o",str(exe)],
        [str(exe),str(mapped)],
    ]
    records=[]
    for i, command in enumerate(commands):
        run=subprocess.run(command,capture_output=True)
        log=out/f"step-{i}.log"
        log.write_bytes(run.stdout+run.stderr)
        records.append({"command":command,"exit_code":run.returncode,"log":str(log)})
        print((run.stdout+run.stderr).decode(errors="replace"))
        if run.returncode: break
    (out/"result.json").write_text(json.dumps({"client_sha256":hashlib.sha256(data).hexdigest(),"leaf_sha256":checks,"commands":records},indent=2),encoding="utf-8")
    raise SystemExit(records[-1]["exit_code"])


if __name__ == "__main__":
    main()
