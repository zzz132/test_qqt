"""Run production health wrappers against the supplied retail x86 stat methods.

Private memory only. Integrity bookkeeping is replaced at its external boundary;
the original signed-WORD conversion, DWORD add/subtract, maximum clamp and XOR
writes execute unchanged. No game is started, attached to, or modified.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import subprocess

import pefile


def run(args):
    root = Path(__file__).resolve().parents[1]
    native = (args.native_root or root/'native/qqt-features-adapted').resolve()
    work = args.work.resolve()
    work.mkdir(parents=True, exist_ok=True)
    source = (native/'features.cpp').read_text('utf-8-sig')
    start = source.index('static void __fastcall practiceSetHealth(')
    end = source.index('static int __fastcall practiceBubbleCapacity(', start)
    production = source[start:end]
    client = args.client_root/'Client.exe'
    pe = pefile.PE(str(client), fast_load=True)
    read = lambda address, size: pe.get_data(address-pe.OPTIONAL_HEADER.ImageBase, size)
    assert read(0x5aac4a, 4) == bytes.fromhex('0fbf7d08')
    assert read(0x5aad7e, 3) == bytes.fromhex('2b4508')
    ranges = [(0x5aa8e8, 0x28), (0x5aac3a, 0x1c4), (0x7a1b7c, 0x28)]
    copies = []
    for index, (address, size) in enumerate(ranges):
        data = read(address, size)
        copies.append('static const unsigned char code%d[]={%s};' %
                      (index, ','.join('0x%02x' % x for x in data)))
    guard = native.parent/'qqt-features/practice_health_guard.h'
    # An old-source negative control may not contain the new helper.
    helper = guard.read_text('utf-8-sig') if guard.exists() else ''
    cpp = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <array>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <climits>
static unsigned checks=0,records=0;
static void need(bool ok,const char* what){if(!ok){std::fprintf(stderr,"FAIL: %s\n",what);std::exit(1);}++checks;}
template<class T> static T& field(void* p,unsigned o){return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+o);}
static uintptr_t relocated(uintptr_t a){return a>=0x5a0000&&a<0x5c0000?a-0x5a0000+0x30000000:a;}
template<class T> static T native(uintptr_t a){return reinterpret_cast<T>(relocated(a));}
using OneArg=void(__thiscall*)(void*,int);
static bool practiceInfinite=false,scope=true,contest=false;
static uint32_t recorded=0;
static bool practiceStats(void*,bool){return scope;}
static bool contestDamageStats(void*,uint32_t& tick){tick=77;return contest;}
namespace QqtContest {static void Record(uint32_t tick,uint32_t value){need(tick==77,"contest tick unchanged");recorded+=value;++records;}}
static int readStat(void* stats,unsigned offset){return field<int>(stats,offset);}
static void __thiscall integrity(void*,int,int*){}
static void jump(uintptr_t at,uintptr_t to){auto* p=reinterpret_cast<unsigned char*>(at);p[0]=0xe9;field<uint32_t>(p,1)=uint32_t(to-at-5);}
'''
    cpp += helper.replace('#pragma once', '') + '\n' + production + '\n' + '\n'.join(copies)
    cpp += r'''
static std::array<unsigned char,0x400> stats{};
static std::array<unsigned char,0x28> runtimeTable{};
static void reset(int current,int maximum){stats.fill(0);field<uintptr_t>(stats.data(),0)=reinterpret_cast<uintptr_t>(runtimeTable.data());field<int>(stats.data(),0xe0)=current^0x1234;field<int>(stats.data(),0x2fc)=maximum;}
static int health(){return field<int>(stats.data(),0xe0)^0x1234;}
static int direct(unsigned method,int current,int maximum,int value){reset(current,maximum);native<OneArg>(method)(stats.data(),value);return health();}
static int protectedCall(unsigned method,int current,int maximum,int value){reset(current,maximum);
 if(method==0x5aac41)practiceSetHealth(stats.data(),nullptr,value);
 else if(method==0x5aac9e)practiceAddHealth(stats.data(),nullptr,value);
 else practiceSubtractHealth(stats.data(),nullptr,value);
 return health();}
int main(){
 static_assert(sizeof(void*)==4,"x86 ABI");
 void* image=VirtualAlloc(reinterpret_cast<void*>(0x30000000),0x20000,MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE);
 need(image==reinterpret_cast<void*>(0x30000000),"private relocated native functions");
 std::memcpy(reinterpret_cast<void*>(relocated(0x5aa8e8)),code0,sizeof(code0));
 std::memcpy(reinterpret_cast<void*>(relocated(0x5aac3a)),code1,sizeof(code1));
 std::memcpy(runtimeTable.data(),code2,sizeof(code2));
 for(unsigned slot=0;slot<runtimeTable.size();slot+=4)field<uintptr_t>(runtimeTable.data(),slot)=relocated(field<uintptr_t>(runtimeTable.data(),slot));
 jump(relocated(0x5bdbc4),reinterpret_cast<uintptr_t>(&integrity));
 FlushInstructionCache(GetCurrentProcess(),image,0x20000);
 // Both low and high WORD spellings must protect exactly the same HP write.
 for(int current:{2868,30000})for(unsigned bits=0;bits<65536;++bits){
  const int maximum=current==2868?2868:(30000^0x1234);
  const int old=direct(0x5aac41,current,maximum,int(bits));
  practiceInfinite=true;scope=true;contest=false;
  need(protectedCall(0x5aac41,current,maximum,int(bits))==(old<current?current:old),"infinite guard predicts real signed WORD and legacy clamp");
 }
 const int values[]={INT_MIN,-1000000000,-65536,-40000,-32768,-1,0,1,32767,32768,40000,65535,65536,1000000000,INT_MAX};
 unsigned deltas=0;
 for(unsigned method:{0x5aac41u,0x5aac9eu,0x5aad4eu})
 for(int current:{0,1,2868,6400,26372,30000})for(int maximum:{2868,6400,26372,30000})for(int value:values){
  const int original=direct(method,current,maximum,value);
  for(unsigned flags=0;flags<4;++flags){
   practiceInfinite=(flags&1)!=0;scope=(flags&2)!=0;contest=false;
   const bool originalProtection=(method==0x5aac9e&&value<0)||(method==0x5aad4e&&value>0);
   const int expected=practiceInfinite&&scope&&(originalProtection||(current>0&&original<current))?current:original;
   need(protectedCall(method,current,maximum,value)==expected,"real retail result / practice isolation / overflow");++deltas;
  }
 }
 // The user requires this mechanic. It must remain bit-for-bit unchanged
 // with protection off, including after toggling infinite health back off.
 const int threshold=6400^0x1234;
 need(threshold==2868,"pinned live monster maximum encoding");
 practiceInfinite=false;scope=true;
 need(protectedCall(0x5aac41,6400,threshold,6399)==2868,"legacy full-health critical minimum retained");
 practiceInfinite=true;
 need(protectedCall(0x5aac41,6400,threshold,6399)==6400,"protection freezes HP without decoding maximum");
 practiceInfinite=false;
 need(protectedCall(0x5aac41,6400,threshold,6399)==2868,"turning infinite off restores identical critical minimum");
 // Contest reporting retains its original branch and full-width quantities.
 contest=practiceInfinite=scope=true;records=0;recorded=0;
 need(protectedCall(0x5aac41,1000,1000,900)==1000&&recorded==100,"contest set accounting unchanged");
 need(protectedCall(0x5aac9e,1000,1000,-20)==1000&&recorded==120,"contest add accounting unchanged");
 need(protectedCall(0x5aad4e,1000,1000,30)==1000&&recorded==150&&records==3,"contest subtract accounting unchanged");
 need(VirtualFree(image,0,MEM_RELEASE)!=0,"release private functions");
 std::printf("PASS: %u checks; 131072 setter WORD cases; %u native delta/scope cases; legacy critical minimum preserved\n",checks,deltas);
}
'''
    path = work/'practice_health_fixture.cpp'
    exe = work/'practice_health_fixture.exe'
    path.write_text(cpp, 'utf-8')
    build = subprocess.run([args.compiler, '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
                            '-static', '-Wl,--image-base,0x10000000,--disable-dynamicbase',
                            str(path), '-o', str(exe)], capture_output=True)
    (work/'compile.txt').write_bytes(build.stdout+build.stderr)
    build.check_returncode()
    result = subprocess.run([str(exe)], capture_output=True, timeout=40)
    output = (result.stdout+result.stderr).decode('utf-8', 'replace')
    (work/'result.txt').write_text(output, 'utf-8')
    receipt = dict(passed=result.returncode == 0, result=output, exit_code=result.returncode,
                   source_sha256=hashlib.sha256((native/'features.cpp').read_bytes()).hexdigest(),
                   guard_sha256=hashlib.sha256(guard.read_bytes()).hexdigest() if guard.exists() else None,
                   client_sha256=hashlib.sha256(client.read_bytes()).hexdigest(),
                   game_started=False, installed_client_modified=False,
                   scope='Production wrappers plus retail x86 HP arithmetic; integrity bookkeeping boundary replaced.')
    (work/'receipt.json').write_text(json.dumps(receipt, indent=2)+'\n', 'utf-8')
    print(output, end='')
    result.check_returncode()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler', required=True)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--work', type=Path, required=True)
    parser.add_argument('--native-root', type=Path)
    run(parser.parse_args())
