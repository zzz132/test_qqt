"""Exercise both production player-bubble factories and the retail x86 fuse tick.

No game process is loaded. Native creation is a boundary substitute; the
original timer decrement executes from the supplied Client.exe, with its two
animation-update calls redirected to a ret-4 stub in private memory.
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
    start = source.index('static bool normalizePlayerBubbleAppearance(')
    end = source.index('static bool shouldHideReceivedPlayerBubble(',start)
    production = source[start:end]
    client = args.client_root/'Client.exe'
    pe = pefile.PE(str(client), fast_load=True)
    read = lambda address,size: pe.get_data(address-pe.OPTIONAL_HEADER.ImageBase,size)
    assert read(0x5df50c,7) == bytes.fromhex('c74630b80b0000')
    tick = bytearray(read(0x5df518,0x2b))
    assert tick[0x23:0x26] == bytes.fromhex('297e30')
    assert tick[-3:] == bytes.fromhex('c20400')
    for offset in (0x14,0x1e):
        assert tick[offset] == 0xe8
        struct.pack_into('<i',tick,offset+1,0x80-offset-5)
    array = ','.join('0x%02x' % x for x in tick)
    fixture = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
static unsigned checks=0;
static void check(bool ok,const char* why){if(!ok){std::fprintf(stderr,"FAIL: %s\n",why);std::exit(1);}++checks;}
template<class T> static T& field(void* p,unsigned o){return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+o);}
static bool supported=true,practiceLatencyInstalled=true,practiceAdventure=true,practice=true;
static int practiceLatencyMs=0,appearance=0;
static bool inPractice(){return practice;}
static void* clientLayer(){return nullptr;}
static bool bubbleAppearanceInstalled=true,appearanceMatrixEnabled=false;
static bool hideReceivedPlayerBubble=false,hideReceivedBubbleForge=false;
static constexpr unsigned defaultBubbleAppearance=0xf20c7fff;
namespace qqt_appearance {static bool hidesPlayer(int mode,bool self){return mode==2||(mode==1&&self)||(mode==3&&!self);}}
static bool appearanceVisible(bool,bool,unsigned){return true;}
namespace QqtPetrificationNative {
static void* scene=nullptr;
static bool Current(void*,void*){return false;}
static bool Frozen(void*){return false;}
}
using BubbleFactory=void*(__thiscall*)(void*,unsigned,unsigned,unsigned);
static std::array<unsigned char,0x60> bubble{};
static unsigned creates=0;
static bool nullFactory=false;
static int initialFuse=3000;
static void* __thiscall createStub(void*,unsigned style,unsigned effect,unsigned color){
 ++creates;if(nullFactory)return nullptr;bubble.fill(0xa5);
 field<unsigned>(bubble.data(),4)=style;field<unsigned>(bubble.data(),8)=effect;
 field<unsigned>(bubble.data(),12)=color;field<int>(bubble.data(),0x30)=initialFuse;
 return bubble.data();
}
template<class T> static T native(uintptr_t address){check(address==0x5cc58f,"factory entry unchanged");return reinterpret_cast<T>(&createStub);}
'''
    fixture += production
    fixture += '\nstatic const unsigned char retailTick[] = {%s};\n' % array
    fixture += r'''
int main(){
 static_assert(sizeof(void*)==4,"x86 ABI fixture");
 struct TimingCase {int latency,extra;};
 constexpr TimingCase timings[]={{-1,0},{0,0},{1,0},{2,1},{3,1},{50,25},{100,50},
   {198,99},{199,99},{200,100},{201,100},{500,100},{2000,100},{0x7fffffff,100}};
 for(unsigned flags=0;flags<16;++flags)for(const auto& sample:timings){
  const int latency=sample.latency;
  supported=(flags&1)!=0;practiceLatencyInstalled=(flags&2)!=0;
  practiceAdventure=(flags&4)!=0;practice=(flags&8)!=0;practiceLatencyMs=latency;
  const int extra=(supported&&practiceLatencyInstalled&&practiceAdventure&&inPractice()&&practiceLatencyMs>0)
      ?sample.extra:0;
  for(bool remote:{false,true}){
   void* made=remote?createRemotePlayerBubble(nullptr,nullptr,0xf20c0031,2,3):createLocalPlayerBubble(nullptr,nullptr,0xf20c0031,2,3);
   check(made==bubble.data(),"factory return preserved");
   check(field<int>(made,0x30)==3000+extra,"scope, half latency and 100ms cap at actual factory");
   check(field<unsigned>(made,4)==0xf20c0031&&field<unsigned>(made,8)==2&&field<unsigned>(made,12)==3,"appearance identity unchanged");
   for(unsigned i=0;i<bubble.size();++i)
    if(!((i>=4&&i<16)||(i>=0x30&&i<0x34)))check(bubble[i]==0xa5,"unrelated bubble bytes untouched");
  }
 }
 supported=practiceLatencyInstalled=practiceAdventure=practice=true;practiceLatencyMs=2000;
 for(int timer:{0,-1,0x7ffffffe}){
  initialFuse=timer;createRemotePlayerBubble(nullptr,nullptr,11,2,3);
  check(field<int>(bubble.data(),0x30)==timer,"expired or overflowing fuse not revived");
 }
 initialFuse=3000;nullFactory=true;
 check(createRemotePlayerBubble(nullptr,nullptr,11,2,3)==nullptr,"remote null creation safe");
 check(createLocalPlayerBubble(nullptr,nullptr,11,2,3)==nullptr,"local null creation safe");
 nullFactory=false;
 // Replay deliberately suppresses input/event re-delay. The production
 // constructor check depends on configured practice mode, so it remains the
 // same when the recorder rebuilds an already-timed FA3 action.
 createRemotePlayerBubble(nullptr,nullptr,11,2,3);
 check(field<int>(bubble.data(),0x30)==3100,"reconstructed bubble gets configured fuse");
 void* code=VirtualAlloc(nullptr,0x1000,MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE);
 check(code!=nullptr,"private tick mapping");
 std::memcpy(code,retailTick,sizeof(retailTick));
 const unsigned char updateStub[]={0xc2,0x04,0x00};
 std::memcpy(static_cast<unsigned char*>(code)+0x80,updateStub,sizeof(updateStub));
 FlushInstructionCache(GetCurrentProcess(),code,0x1000);
 using Tick=void(__thiscall*)(void*,int);
 const auto tick=reinterpret_cast<Tick>(code);
 unsigned nativeRuns=0;
 for(const auto& sample:timings)for(int fps:{64,128,256,1024}){
  const int latency=sample.latency;
  practiceLatencyMs=latency;createRemotePlayerBubble(nullptr,nullptr,11,2,3);
  bubble[0x2c]=1;const int expected=3000+sample.extra;int elapsed=0,frame=0;
  while(field<int>(bubble.data(),0x30)>0){
   const int next=(++frame*1000)/fps;const int step=next-elapsed;
   tick(bubble.data(),step);elapsed=next;
   check(field<int>(bubble.data(),0x30)==expected-elapsed,"real retail tick preserves milliseconds at frame cap");
  }
  check(elapsed>=expected&&elapsed-expected<=16,"native expiry bound");++nativeRuns;
 }
 check(VirtualFree(code,0,MEM_RELEASE)!=0,"release private tick mapping");
 check(creates==510,"each requested factory entry creates at most one bubble");
 std::printf("PASS: %u checks; 448 factory/scope cases; %u native expiry runs\n",checks,nativeRuns);
 return 0;
}
'''
    cpp=work/'practice_fuse_fixture.cpp'
    exe=work/'practice_fuse_fixture.exe'
    cpp.write_text(fixture,'utf-8')
    compile_result=subprocess.run([args.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror',
                                   '-static',str(cpp),'-o',str(exe)],capture_output=True)
    (work/'compile.txt').write_bytes(compile_result.stdout+compile_result.stderr)
    compile_result.check_returncode()
    result=subprocess.run([str(exe)],capture_output=True,timeout=30)
    output=(result.stdout+result.stderr).decode('utf-8','replace')
    (work/'result.txt').write_text(output,'utf-8')
    receipt=dict(passed=result.returncode==0,result=output,exit_code=result.returncode,
                 source_sha256=hashlib.sha256((native/'features.cpp').read_bytes()).hexdigest(),
                 client_sha256=hashlib.sha256(client.read_bytes()).hexdigest(),
                 game_started=False,installed_client_modified=False,
                 scope='Compiled production factories and original native timer decrement; creation/animation boundary substitutes.')
    (work/'receipt.json').write_text(json.dumps(receipt,ensure_ascii=True,indent=2)+'\n','utf-8')
    print(output,end='')
    result.check_returncode()


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler',required=True)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--work',type=Path,required=True)
    parser.add_argument('--native-root',type=Path)
    run(parser.parse_args())
