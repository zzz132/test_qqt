"""Run the production potion hook and original x86 expiry loop in isolation.

No game process/DLL initializer is run. XML parsing, attribute/render callbacks
and registration are explicit stand-ins; the original tick arithmetic and
expiry branches run unchanged. Test durations are fixtures, not retail values.
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import struct
import subprocess

ROOT = Path(__file__).resolve().parents[1]
HEADER = "native/qqt-features/adventure_invincibility.h"
HARNESS = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <array>
#include <cassert>
#include <cstdio>
#include <cstdint>
#include <cstring>
#include <vector>
static bool failWrite=false;
static BOOL WINAPI Protect(LPVOID p,SIZE_T n,DWORD mode,PDWORD old) {
    if(failWrite && mode==PAGE_EXECUTE_READWRITE) {failWrite=false;return FALSE;}
    return ::VirtualProtect(p,n,mode,old);
}
#define VirtualProtect Protect
#include "native/qqt-features/adventure_invincibility.h"
#undef VirtualProtect
using QqtAdventureInvincibility::Field;
struct Xml {uint32_t duration;bool valid;};
static unsigned parses=0,applied=0,undone=0,removed=0;
static bool invincible=false;
static std::array<unsigned char,0xe8> trigger;
static std::array<unsigned char,0x90> prop;
static void Jump(uintptr_t address,void* target) {
    auto* bytes=reinterpret_cast<unsigned char*>(address);bytes[0]=0xe9;
    const int32_t delta=int32_t(reinterpret_cast<uintptr_t>(target)-address-5);
    std::memcpy(bytes+1,&delta,4);
}
static bool __fastcall Parse(void*,void*,void* raw,void* state) {
    ++parses;auto* xml=static_cast<Xml*>(raw);
    if(!xml->valid)return false;
    Field<uint32_t>(state,8)=xml->duration;return true;
}
static void __fastcall Noop(void*,void*) {}
static void __fastcall Apply(void*,void*) {invincible=true;++applied;}
static void __fastcall Undo(void*,void*) {invincible=false;++undone;}
static void __fastcall Remove(void*,void*,void* value) {
    assert(value==prop.data());Field<unsigned char>(value,0x8a)=0;++removed;
}
static bool ParseThroughCall(Xml& xml) {
    // Invoke the call target actually installed by the production header.
    const auto target=0x5eb126+5+*reinterpret_cast<int32_t*>(0x5eb127);
    return reinterpret_cast<QqtAdventureInvincibility::Parse>(target)(nullptr,&xml,trigger.data());
}
static void Tick(unsigned ms) {
    reinterpret_cast<void (__thiscall*)(void*,unsigned)>(0x5f95bb)(trigger.data(),ms);
}
static void Setup(unsigned item) {
    trigger.fill(0);prop.fill(0);applied=undone=removed=0;invincible=false;
    Field<uintptr_t>(trigger.data(),0)=0x7a3e0c;
    Field<void*>(trigger.data(),4)=prop.data();Field<unsigned>(prop.data(),4)=item;
    Field<unsigned char>(prop.data(),0x8a)=1;
    Field<unsigned>(trigger.data(),0xc)=1;
    Field<unsigned char>(trigger.data(),0x71)=1;
}
int wmain(int argc,wchar_t** argv) {
    assert(argc==2);
    FILE* file=_wfopen(argv[1],L"rb");assert(file);
    std::fseek(file,0,SEEK_END);const auto length=std::ftell(file);std::rewind(file);
    void* image=VirtualAlloc(reinterpret_cast<void*>(0x20400000),length,MEM_COMMIT|MEM_RESERVE,PAGE_EXECUTE_READWRITE);
    assert(image==reinterpret_cast<void*>(0x20400000));
    assert(std::fread(image,1,length,file)==size_t(length));std::fclose(file);
    // Each preflight rejects incompatible bytes without changing the call.
    for(uintptr_t address:{uintptr_t(0x5eb126),uintptr_t(0x5eb160),uintptr_t(0x5eb17f)}) {
        auto* p=reinterpret_cast<unsigned char*>(address);*p^=1;
        unsigned char before[5];std::memcpy(before,reinterpret_cast<void*>(0x5eb126),5);
        assert(!QqtAdventureInvincibility::Install());
        assert(!std::memcmp(before,reinterpret_cast<void*>(0x5eb126),5));*p^=1;
    }
    failWrite=true;assert(!QqtAdventureInvincibility::Install());
    assert(*reinterpret_cast<uint32_t*>(0x5eb127)==0x1c);
    assert(QqtAdventureInvincibility::Install());
    const auto installed=*reinterpret_cast<uint32_t*>(0x5eb127);
    assert(QqtAdventureInvincibility::Install());
    assert(*reinterpret_cast<uint32_t*>(0x5eb127)==installed);
    Jump(0x5eb147,reinterpret_cast<void*>(&Parse));
    Jump(0x5fad25,reinterpret_cast<void*>(&Noop));
    Jump(0x5fa2ac,reinterpret_cast<void*>(&Apply));
    Jump(0x5fafb5,reinterpret_cast<void*>(&Noop));
    Jump(0x5faf8a,reinterpret_cast<void*>(&Noop));
    Jump(0x5fab5c,reinterpret_cast<void*>(&Noop));
    Jump(0x5faca1,reinterpret_cast<void*>(&Undo));
    Jump(0x5dbcf5,reinterpret_cast<void*>(&Remove));
    *reinterpret_cast<uintptr_t*>(0x7a3e0c+0x14)=reinterpret_cast<uintptr_t>(&Noop);
    unsigned cases=0;
    for(unsigned id:{1U,20033U,20035U,20042U,20047U,20048U}) {
        for(unsigned duration:{1000U,30000U,60000U,60001U}) {
            Setup(id);Xml xml{duration,true};
            assert(ParseThroughCall(xml));
            const auto expected=id==20047?duration/2:duration;
            assert(Field<unsigned>(trigger.data(),8)==expected);
            assert(ParseThroughCall(xml)); // Reparse reads the original again.
            assert(Field<unsigned>(trigger.data(),8)==expected);
            xml.valid=false;assert(!ParseThroughCall(xml));
            assert(Field<unsigned>(trigger.data(),8)==expected);
            Field<unsigned>(trigger.data(),0xc0)=expected;
            Tick(1);assert(invincible && applied==1 && undone==0);
            Tick(expected-1);assert(invincible && removed==0);
            Tick(1);assert(!invincible && undone==1 && removed==1);
            Tick(duration);assert(undone==1 && removed==1); // No duplicate expiry.
            ++cases;
        }
    }
    Setup(20047);Xml zero{0,true};assert(ParseThroughCall(zero));assert(Field<unsigned>(trigger.data(),8)==0);
    std::printf("PASS %u original x86 expiry cases; target potion halved, other IDs unchanged, reload/failed parse/zero and installer guards\n",cases);
    assert(parses==cases*3+1);
    VirtualFree(image,0,MEM_RELEASE);return 0;
}
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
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
    tick = image[0x5f95bb-0x400000:0x5f96a8-0x400000]
    digest = hashlib.sha256(tick).hexdigest()
    assert digest == "ac001383e4803ebc71cf61b9818e89020406d32c78d3c1fa79dc44efa48cc6d9", "unrecognized native tick; inspect before executing"
    assert image[0x5eb126-0x400000:0x5eb12b-0x400000] == bytes.fromhex("e81c000000")
    mapped = out / "client.mapped"
    mapped.write_bytes(image)

    def relocate(text):
        return re.sub(r"0x[0-9a-fA-F]+", lambda m: hex(int(m[0],16)+0x20000000)
                      if 0x500000 <= int(m[0],16) < 0x880000 else m[0], text)

    shadow = out / HEADER
    shadow.parent.mkdir(parents=True, exist_ok=True)
    shadow.write_text(relocate((ROOT / HEADER).read_text(encoding="utf-8")), encoding="utf-8")
    for relative, prefix in (("native/qqt-features/features.cpp", ""), ("native/qqt-features-adapted/features.cpp", "../qqt-features/")):
        source = (ROOT / relative).read_text(encoding="utf-8-sig")
        assert source.count('#include "'+prefix+'adventure_invincibility.h"') == 1
        assert source.count('if (supported) QqtAdventureInvincibility::Install();') == 1
    cpp, exe = out / "potion.cpp", out / "potion.exe"
    cpp.write_text(relocate(HARNESS), encoding="utf-8")
    records = []
    for i, command in enumerate((
        [str(args.compiler), "-std=c++17", "-O2", "-Wall", "-Wextra", "-Werror", "-static", "-municode", "-iquote", str(out), str(cpp), "-o", str(exe)],
        [str(exe), str(mapped)],
    )):
        run = subprocess.run(command, capture_output=True)
        log = out / f"step-{i}.log"
        log.write_bytes(run.stdout + run.stderr)
        records.append({"exit_code": run.returncode, "log": str(log)})
        print((run.stdout + run.stderr).decode(errors="replace"))
        if run.returncode:
            break
    (out / "result.json").write_text(json.dumps({"client_sha256": hashlib.sha256(data).hexdigest(), "tick_sha256": digest, "steps": records}, indent=2), encoding="utf-8")
    raise SystemExit(records[-1]["exit_code"])


if __name__ == "__main__":
    main()
