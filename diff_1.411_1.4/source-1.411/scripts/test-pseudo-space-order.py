"""Current production3arg pseudo input, real queue, correction glue/state and audio.
Native engine/focus/audio endpoints substituted; no client process/listening.
"""
from pathlib import Path
import argparse
import hashlib
import json
import subprocess
import tempfile

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--compiler', required=True)
parser.add_argument('--work', type=Path)
parser.add_argument('--native-root', type=Path, help='Explicit frozen native source directory to verify')
args = parser.parse_args()
ROOT = Path(__file__).resolve().parents[1]
WORK = args.work.resolve() if args.work else Path(tempfile.mkdtemp(prefix='qqt-pseudo-space-'))
WORK.mkdir(parents=True, exist_ok=True)
SRC = args.native_root.resolve() if args.native_root else ROOT / 'native/qqt-features-adapted'
source = (SRC / 'features.cpp').read_text(encoding='utf-8-sig')


def cut(start_marker, end_marker):
    start = source.index(start_marker)
    end = source.index(end_marker, start)
    return source[start:end].rstrip() + '\n'


cells = cut('static void* pseudoLocalReceiver() {',
            '// Playback/rebuild consumes recorded gameplay only; immediate audio belongs')
space = cut('static bool pseudoBubbleSoundScope(const void* game, uint64_t generation, const void* actor) {',
            '\nstatic void practiceRecordCapture(unsigned, const void*, unsigned);')
active = cut('static bool pseudoClientActive() {', '\nstruct BossDropEntry {')
assert 'uint32_t mask, uint32_t presses) {' in space
assert 'qqt_practice_bubble_sound::accepted(' in space
assert 'qqt_practice_bubble_sound::Delivery soundDelivery(' in space

prefix = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <cstdio>
#include <cstdlib>
#include <cstdarg>
#include <algorithm>
#include <array>
#include <cmath>
#include "practice_space_delay.h"
#include "practice_space_input.h"
#include "practice_bubble_sound.h"
using BubbleLookup = void* (__thiscall*)(void*, int, int);
using EventHandler = void (__thiscall*)(void*, int, void*);
template<class T> static T& field(void* p,unsigned o){return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+o);}
static unsigned char gameBuf[0x8000],playerBuf[0x800],layerBuf[0x1000];
static void* activeConstructedGame=gameBuf;
static void* currentGame(){return gameBuf;}
static void* clientLayer(){return layerBuf;}
struct PyObject;
static int FakeParse(PyObject*,const char*,...){return 0;}
static PyObject* FakeInteger(long){return nullptr;}
static PyObject* FakeBuild(const char*,...){return nullptr;}
static auto parse=&FakeParse;
static auto integer=&FakeInteger;
static auto buildValue=&FakeBuild;
static int foreground=42;
static HWND FakeForeground(){return reinterpret_cast<HWND>(1);}
static DWORD FakePid(HWND,DWORD* p){*p=foreground;return 1;}
static DWORD FakeSelf(){return 42;}
static bool supported=true,practiceAdventure=true,practiceLatencyInstalled=true;
static bool practiceInstalled=true,practiceBubblePositionCorrection=false;
static bool fixtureInPractice=true;
static bool practiceMp4EditFocusNative(){return false;}
static bool inPractice(){return fixtureInPractice;}
static uint64_t practiceSceneGeneration=1;
static int practiceLatencyMs=50;
static bool practiceBubbles=true;
static unsigned pseudoBubbleUploads=0,pseudoBubbleUploadsDelivered=0;
static void practiceTracef(const char*,...){}
namespace qqt_practice_frame_timing {static uint32_t now=0;static uint32_t wallMs(){return now;}}
namespace practice_checkpoint {
enum class Phase {Idle,Replay,Failed};static Phase ph=Phase::Idle;
static Phase phase(){return ph;}
static bool g_watchOnly=false;
static uint32_t realTick(){return qqt_practice_frame_timing::now;}
namespace detail {static uint32_t get32(const unsigned char* p){uint32_t v=0;std::memcpy(&v,p,4);return v;}}
}

namespace QqtItemKeys {
static unsigned char pressCode[4]={},releaseCode[4]={},pressBytes[4]={};
static unsigned rearmed=0;
static void __thiscall release(void*,int a){if(a==5)++rearmed;}
static uintptr_t pressAddress=reinterpret_cast<uintptr_t>(pressBytes);
static uintptr_t releaseAddress=reinterpret_cast<uintptr_t>(&release);
}
#define GetForegroundWindow FakeForeground
#define GetWindowThreadProcessId FakePid
#define GetCurrentProcessId FakeSelf
#include "practice_bubble_buffer_native.h"
static bool pseudo=true;
static bool practiceCheckpointReplaySuppressPseudo(){return !pseudo;}
// QQT_CURRENT_PSEUDO_ACTIVE
static bool pseudoSceneCurrent(void*){return true;}
static bool pseudoLocalBubbleCreating=false;
static void* pseudoLocalBubbleReceiver[2]={};
static int occupiedRow=-1,occupiedCol=-1,capacity=5;
static unsigned char occupiedCell[16];
static void* __thiscall FixtureLookup(void*,int row,int col){
 if(row!=occupiedRow||col!=occupiedCol)return nullptr;
 *reinterpret_cast<void**>(occupiedCell+4)=reinterpret_cast<void*>(1);
 *reinterpret_cast<void**>(occupiedCell+8)=reinterpret_cast<void*>(2);
 return occupiedCell;
}
static unsigned char cellRuleBlocked=0;
static unsigned char __thiscall FixtureCellAllowed(void*,int,int){return cellRuleBlocked?0:1;}
static unsigned char __thiscall FixtureAllowed(void*){return 1;}

static unsigned sounds=0,arrivals=0,spent=0;
static unsigned char soundManager[4]={},bubble[0x40]={};
static bool failFactory=false,echoArrival=false,moveDuringArrival=false;
static float dueMoveX=220,dueMoveY=160;
static std::array<unsigned char,15> lastPacket{};
static void* __cdecl SoundGetter(){return soundManager;}
static void __thiscall SoundPlay(void*,const char* name){if(!std::strcmp(name,"x09_01.wav"))++sounds;}
static void __thiscall FixtureSpend(void*,int value){spent+=value;}
static void __thiscall FixtureEventHandler(void* receiver,int schema,void* data){
 if(!receiver||field<void*>(receiver,4)!=gameBuf||schema!=0xfa3||!pseudoLocalBubbleCreating)std::exit(91);
 std::memcpy(lastPacket.data(),data,15);++arrivals;
 if(moveDuringArrival){moveDuringArrival=false;field<float>(playerBuf,0x338)=dueMoveX;field<float>(playerBuf,0x33c)=dueMoveY;}
 if(failFactory)return;
 occupiedRow=lastPacket[10];occupiedCol=lastPacket[11];
 std::memcpy(bubble+0x1c,data,2);std::memcpy(bubble+0x24,lastPacket.data()+2,4);
 std::memcpy(bubble+4,lastPacket.data()+6,4);field<int16_t>(bubble,0x28)=lastPacket[10];
 field<int16_t>(bubble,0x2a)=lastPacket[11];std::memcpy(bubble+0x1e,lastPacket.data()+12,2);
 // Known retail receive is silent. Optional fixture echo only tests insurance.
 if(echoArrival)qqt_practice_bubble_sound::dispatch(soundManager,playerBuf,bubble,qqt_practice_bubble_sound::state.name);
}

template<class T> static T native(uintptr_t address){
 if(address==0x5d3bd3u)return reinterpret_cast<T>(&FixtureLookup);
 if(address==0x5b792du)return reinterpret_cast<T>(&FixtureCellAllowed);
 if(address==0x5cc8f3u)return reinterpret_cast<T>(&FixtureAllowed);
 if(address==0x6084bfu)return reinterpret_cast<T>(&FixtureEventHandler);
 return reinterpret_cast<T>(address);
}
static int __thiscall FixtureCapacity(void*){return capacity;}
static int __thiscall FixturePower(void*){return 3;}
static qqt_practice_peer::DelayedSpace pseudoDelayedSpace;
struct FixturePrepareCall{int row,col;};
'''
prefix = prefix.replace('// QQT_CURRENT_PSEUDO_ACTIVE', active)


suffix = r'''
#include <vector>
static std::vector<FixturePrepareCall> prepared;
static int prepareCalls=0;static unsigned checks=0;
static const char* FixtureRecordPrepare(void* game,const PseudoSpaceCell& c,std::array<unsigned char,15>& p,int& a){
 ++prepareCalls;prepared.push_back({c.row,c.col});return FixtureRealPrepare(game,c,p,a);
}
static void need(bool v,const char* why){++checks;if(!v){std::fprintf(stderr,"FAIL %s\n",why);std::exit(1);}}
static uintptr_t playerVtable[16]={},statsVtable[16]={};static unsigned char statsBuf[0x100]={};
static void moveTo(float x,float y){field<float>(playerBuf,0x338)=x;field<float>(playerBuf,0x33c)=y;}
static unsigned credits(){unsigned n=0;for(const auto& c:qqt_practice_bubble_sound::state.credits)n+=c.used;return n;}
static uint32_t tick(uint32_t now,unsigned presses,uint32_t mask=1u<<4){
 field<uint32_t>(gameBuf,0x4b48)=now;qqt_practice_frame_timing::now=now;prepared.clear();prepareCalls=0;
 return pseudoSpaceInput(gameBuf,mask,presses);
}
static void reset(){
 pseudoDelayedSpace.reset();qqt_practice_bubble_sound::reset();practiceBubbleCorrectionReset();
 sounds=arrivals=spent=pseudoBubbleUploads=pseudoBubbleUploadsDelivered=0;
 occupiedRow=occupiedCol=-1;capacity=5;cellRuleBlocked=0;failFactory=echoArrival=moveDuringArrival=false;
 pseudo=fixtureInPractice=true;practiceLatencyMs=50;practiceInstalled=supported=practiceAdventure=practiceLatencyInstalled=true;
 practiceBubblePositionCorrection=false;practiceBubbles=true;practice_checkpoint::ph=practice_checkpoint::Phase::Idle;
 practice_checkpoint::g_watchOnly=false;foreground=42;
 field<int>(gameBuf,8)=1;field<void*>(gameBuf,0x4b34)=playerBuf;field<void*>(layerBuf,0x7d4)=gameBuf;
 field<uint16_t>(playerBuf,0x328)=77;field<void*>(playerBuf,0)=playerVtable;
 field<void*>(statsBuf,0)=statsVtable;field<void*>(playerBuf,0x400)=statsBuf;field<int>(statsBuf,0xe0)=10^0x1234;
 moveTo(100,160);
}
static bool correctionTick(uint32_t now,unsigned manual,bool down){
 bool pulse=false;if(practiceBubbleCorrectionAllowed())pulse=practiceBubbleCorrectionState.poll(now,down,manual);
 else practiceBubbleCorrectionReset();
 tick(now,manual+(pulse?1u:0u),(down||pulse)?1u<<4:0u);return pulse;
}
int main(){
 std::memcpy(QqtItemKeys::releaseCode,reinterpret_cast<void*>(QqtItemKeys::releaseAddress),4);
 playerVtable[0x2c/4]=reinterpret_cast<uintptr_t>(&FixtureCapacity);
 playerVtable[0x1c/4]=reinterpret_cast<uintptr_t>(&FixtureSpend);statsVtable[0x20/4]=reinterpret_cast<uintptr_t>(&FixturePower);
 auto& audio=qqt_practice_bubble_sound::state;audio.installed=true;audio.getter=&SoundGetter;audio.play=&SoundPlay;
 audio.name="x09_01.wav";audio.active=&pseudoBubbleSoundScope;
 reset();
 // Real due queue triggers the substituted engine callback while a new press
 // has acquired A; callback crossing to B cannot change its request location.
 std::array<unsigned char,15> old{};const uint16_t owner=77,power=3;const uint32_t due=10,mode=9;
 std::memcpy(old.data(),&owner,2);std::memcpy(old.data()+2,&due,4);std::memcpy(old.data()+6,&mode,4);std::memcpy(old.data()+12,&power,2);
 need(pseudoDelayedSpace.submit(0,10,true,old),"old due request seeded in real production queue");
 moveDuringArrival=true;need(tick(10,1)==0,"pseudo suppresses early native Space flag");
 need(arrivals==1&&field<float>(playerBuf,0x338)==220,"real queue due handler crossed A to B");
 need(prepareCalls==1&&prepared[0].row==4&&prepared[0].col==2,"acquisition A remains frozen through native callback");
 need(pseudoDelayedSpace.count==1&&pseudoDelayedSpace.requests[0].packet[11]==2,"production queue stores original A");
 need(pseudoDelayedSpace.requests[0].due==60&&practice_checkpoint::detail::get32(pseudoDelayedSpace.requests[0].packet.data()+2)==60,"queue and FA3 timestamp retain exact n-ms delay");
 need(sounds==1&&credits()==1,"accepted physical press sounds during acquisition tick");
 tick(59,0,0);need(arrivals==1&&sounds==1,"no early delivery or audio");
 tick(60,0,0);need(arrivals==2&&lastPacket[10]==4&&lastPacket[11]==2,"due delivery uses immutable press cell");
 need(!pseudoDelayedSpace.count&&!credits()&&sounds==1,"silent retail arrival retires credit without second sound");
 reset();echoArrival=true;tick(100,1);need(sounds==1,"insurance request immediately sounds");
 tick(150,0,0);need(sounds==1&&arrivals==1&&audio.delivery==nullptr,"optional fixture echo suppressed only by exact request scope");
 qqt_practice_bubble_sound::dispatch(soundManager,playerBuf,bubble,audio.name);
 need(sounds==2,"outside delivery sound passes normally");
 for(unsigned variant=0;variant<6;++variant){
  reset();switch(variant){case 0:occupiedRow=4;occupiedCol=2;break;case 1:cellRuleBlocked=1;break;
   case 2:capacity=0;break;case 3:moveTo(-1,160);break;case 4:moveTo(NAN,160);break;case 5:field<int>(gameBuf,8)=2;break;}
  tick(200,1);need(!pseudoDelayedSpace.count&&!sounds&&!credits(),"blocked/state/invalid cell rejects queue and immediate sound");
  occupiedRow=occupiedCol=-1;cellRuleBlocked=0;capacity=5;moveTo(100,160);field<int>(gameBuf,8)=1;
  tick(300,0,0);need(!pseudoDelayedSpace.count&&!sounds,"free cell never revives a rejected real press");
 }
 reset();tick(10,1);tick(20,2);need(pseudoDelayedSpace.count==1&&sounds==1,"same-cell pending rejects duplicate explicit pulses");
 reset();practiceBubbles=false;capacity=1;tick(10,1);moveTo(180,160);tick(20,1);
 need(pseudoDelayedSpace.count==1&&sounds==1,"real pending queue reserves capacity");
 for(bool failed:{false,true}){
  reset();tick(10,1);if(failed)failFactory=true;else{occupiedRow=4;occupiedCol=2;}
  tick(60,0,0);need(!pseudoDelayedSpace.count&&!credits()&&sounds==1,"occupied arrival/failed factory retires exact sound credit");
  failFactory=false;occupiedRow=occupiedCol=-1;echoArrival=true;moveTo(180,160);tick(100,1);tick(150,0,0);
  need(sounds==2,"failed earlier bubble cannot swallow next accepted sound");
 }
 reset();practiceBubblePositionCorrection=true;
 need(practiceBubbleCorrectionAllowed(),"current correction glue accepts practice/focus/health");
 need(!correctionTick(1000,1,true),"first manual tap has no extra");
 moveTo(140,160);need(!correctionTick(1100,1,true),"second tap within111 activates");
 moveTo(180,160);need(!correctionTick(1140,1,true),"later manual tap schedules30ms");
 moveTo(220,160);need(!correctionTick(1169,0,false),"extra pulse not early");
 need(correctionTick(1170,0,false),"current correction state emits final pulse at30ms");
 need(sounds==4&&pseudoDelayedSpace.count==2,"three manual and one corrected request each immediately sound once");
 need(pseudoDelayedSpace.requests[1].packet[11]==5&&pseudoDelayedSpace.requests[1].due==1220,"correction uses its acquisition cell and unchanged n-ms delay");
 correctionTick(1220,0,false);need(sounds==4,"arrival never reactivates correction/audio");
 for(unsigned variant=0;variant<5;++variant){
  reset();switch(variant){case 0:pseudo=false;break;case 1:fixtureInPractice=false;break;
   case 2:practiceAdventure=false;break;case 3:practiceLatencyMs=0;break;case 4:practiceLatencyInstalled=false;break;}
  need(tick(10,1)==(1u<<4),"production nonpseudo predicate preserves native key");
  need(!pseudoDelayedSpace.count&&!sounds&&!credits(),"online/ordinary/zero-latency/uninstalled/replay-suppressed never queue or preplay");
 }
 reset();practice_checkpoint::ph=practice_checkpoint::Phase::Replay;tick(10,1);
 need(pseudoDelayedSpace.count==1&&!sounds&&!credits(),"replay request never generates live sound credit");
 reset();tick(10,65);need(!pseudoDelayedSpace.count&&!sounds,"invalid explicit count over64 ignored");
 reset();tick(10,qqt_practice_space_input::kLegacyEdge);tick(11,qqt_practice_space_input::kLegacyEdge);
 need(pseudoDelayedSpace.count==1&&sounds==1,"legacy rising edge accepted once, held does not repeat");
 std::printf("PASS %u checks: current3arg input/cells, real delay queue, new correction glue/state and sound header; native engine/focus/audio endpoint substituted; no game process/listening\n",checks);
}
'''

# The wrapper needs the real definition before the macro renames the call in
# pseudoSpaceInput; the real gate stays reachable under its own name.
body = (prefix + cells
        + 'static const char* FixtureRealPrepare(void* game,const PseudoSpaceCell& c,'
          'std::array<unsigned char,15>& p,int& a){\n    return pseudoPrepareSpace(game,c,p,a);\n}\n'
        + 'static const char* FixtureRecordPrepare(void*,const PseudoSpaceCell&,'
          'std::array<unsigned char,15>&,int&);\n'
        + '#define pseudoPrepareSpace FixtureRecordPrepare\n'
        + space
        + '#undef pseudoPrepareSpace\n'
        + suffix)

cpp = WORK / 'extracted-pseudo-space.cpp'
cpp.write_text(body, encoding='utf-8')
exe = cpp.with_suffix('.exe')
results = []
for command in [[args.compiler, '-std=c++17', '-O2', '-static', '-I', str(SRC),
                 str(cpp), '-o', str(exe), '-luser32'], [str(exe)]]:
    r = subprocess.run(command, capture_output=True, text=True, errors='replace')
    results.append(dict(command=command, exit_code=r.returncode,
                        stdout=r.stdout, stderr=r.stderr))
    if r.returncode:
        break

receipt = dict(
    source_sha256=hashlib.sha256((SRC / 'features.cpp').read_bytes()).hexdigest(),
    runner_sha256=hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
    headers_sha256={f:hashlib.sha256((SRC/f).read_bytes()).hexdigest() for f in ['practice_space_delay.h','practice_bubble_buffer_native.h','practice_bubble_correction.h','practice_bubble_sound.h']},
    extracted_cell_helpers_sha256=hashlib.sha256(cells.encode()).hexdigest(),
    extracted_pseudoSpaceInput_sha256=hashlib.sha256(space.encode()).hexdigest(),
    extracted_active_predicate_sha256=hashlib.sha256(active.encode()).hexdigest(),
    execution_scope='Verbatim production pseudoSpaceInput + pseudoPressCell + prepare gate, '
                    'production correction state/glue, bounded DelayedSpace and sound header; '
                    'native/focus/final audio endpoints substituted; no game process/listening',
    results=results,
    passed=len(results) == 2 and all(x['exit_code'] == 0 for x in results))
(WORK / 'EXTRACTED-PSEUDO-SPACE-REVIEW.json').write_text(
    json.dumps(receipt, ensure_ascii=False, indent=2), encoding='utf-8')
print(json.dumps(receipt, ensure_ascii=False, indent=2))
raise SystemExit(0 if receipt['passed'] else 1)
