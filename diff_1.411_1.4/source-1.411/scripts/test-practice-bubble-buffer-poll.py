"""Verify default-off behavior and the explicit 111/390/30 correction through production Poll.
Executes the verbatim Poll plus real state/gate. Old shipped permit calls cannot
change the switch. Device, UI and engine endpoints are substituted; no gameplay.
"""
from pathlib import Path
import argparse
import hashlib
import tempfile
import json
import subprocess

parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('--compiler', required=True)
parser.add_argument('--work', type=Path)
parser.add_argument('--native-root', type=Path, help='Explicit frozen native source directory to verify')
parser.add_argument('--bubble-scan', type=lambda value: int(value, 0),
                    choices=(0x39, 0x1e), default=0x39,
                    help='Fixture binding: Space (0x39) or A (0x1e); direction stays held')
args=parser.parse_args()
ROOT=Path(__file__).resolve().parents[1]
WORK=args.work.resolve() if args.work else Path(tempfile.mkdtemp(prefix='qqt-buffer-poll-'))
WORK.mkdir(parents=True, exist_ok=True)
SRC=args.native_root.resolve() if args.native_root else ROOT/'native/qqt-features-adapted'
source = (SRC / 'features.cpp').read_text(encoding='utf-8-sig')
start = source.index('static int __stdcall practiceInputFillBuffer(void* manager) {')
end = source.index('\n// One increment per outer client frame', start)
poll = source[start:end]
for removed in ('qqt_practice_bubble_buffer::State', '#include "practice_bubble_buffer.h"',
                'practiceBubbleBufferRearm', 'practiceBubbleBufferObservePlacement',
                'practiceBubbleBufferPermitted', 'syntheticPresses', 'retryAccepted'):
    assert removed not in source, 'removed buffer logic survived: ' + removed

prefix = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <cstdio>
#include <cstdlib>
#include <algorithm>
#include <array>
#include <cstdarg>
#include "../common/held_direction_keys.h"
static constexpr unsigned kFixtureBubbleScan = QQT_TEST_BUBBLE_SCAN;
template<class T> T& field(void* p,unsigned o){return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+o);}
static int foreground=42;
static HWND FakeForeground(){return reinterpret_cast<HWND>(1);}
static DWORD FakePid(HWND,DWORD* p){*p=foreground;return 1;}
static DWORD FakeSelf(){return 42;}
#define GetForegroundWindow FakeForeground
#define GetWindowThreadProcessId FakePid
#define GetCurrentProcessId FakeSelf
struct PyObject;
static int requestedPermit=1;static long returnedInteger=-1;
static int statusValues[16]={};
static int FakeParse(PyObject*,const char* format,...){
 va_list ap;va_start(ap,format);*va_arg(ap,int*)=requestedPermit;va_end(ap);return 1;
}
static PyObject* FakeInteger(long value){returnedInteger=value;return nullptr;}
static PyObject* FakeBuild(const char* format,...){
 va_list ap;va_start(ap,format);for(int& value:statusValues)value=va_arg(ap,int);va_end(ap);return nullptr;
}
static auto parse=&FakeParse;static auto integer=&FakeInteger;static auto buildValue=&FakeBuild;
static bool supported=true,practiceAdventure=true,practiceLatencyInstalled=true;
static bool practiceInstalled=true,practiceBubblePositionCorrection=false;
static bool editing=false;static bool practiceMp4EditFocusNative(){return editing;}
static bool inPractice(){return true;}
static uint64_t practiceSceneGeneration=1;
static unsigned char game[0x8000]={},player[0x800]={},layer[0x1000]={},stats[0x400]={};
static void* activeConstructedGame=game;
static void* currentGame(){return game;}
static void* clientLayer(){return layer;}
namespace practice_checkpoint {
constexpr unsigned kOffInputKeyboard=0x200;
enum class Phase {Idle,Replay,Failed};static Phase ph=Phase::Idle;
static Phase phase(){return ph;}
static bool g_watchOnly=false,g_supplyInputValid=false,g_inputCodesRecorded=false,g_invalid=false;
static uint32_t g_supplyInputMask=0,g_supplySpacePresses=0;
static uint8_t g_inputCodes[32]={};
enum class Refusal{BadFlags};static void setResult(Refusal,const char*){}
static uint32_t journalMask=0,journalPresses=0;
static void noteInputMask(uint32_t,uint32_t m,uint32_t n){journalMask=m;journalPresses=n;}
}
namespace qqt_practice_frame_timing {static uint32_t now=0;static uint32_t wallMs(){return now;}}
namespace QqtItemKeys {
static unsigned char pressCode[4]={},releaseCode[4]={},pressBytes[4]={};
static unsigned rearmed=0;
static void __thiscall release(void*,int a){if(a==5)++rearmed;}
static uintptr_t pressAddress=reinterpret_cast<uintptr_t>(pressBytes);
static uintptr_t releaseAddress=reinterpret_cast<uintptr_t>(&release);
}
#include "practice_bubble_buffer_native.h"
static bool pseudo=false;
static bool pseudoClientActive(){return pseudo;}
static struct {bool held=false;} pseudoDelayedSpace;
namespace qqt_practice_space_input {
constexpr uint32_t kLegacyEdge=0xffffffffu;
static uint32_t count=0;
static unsigned samples=0,stops=0;
struct Sample{uint32_t presses=0;};
static struct {
 void stop(){++stops;} void invalidate(){} void setTrace(void(*)(const char*)){}
 Sample sample(void*,uint8_t,bool,bool,uint32_t){++samples;return {count};}
} keyboard;
}
static unsigned g_inputPollCalls=0,g_inputPollFailures=0;
static uint64_t localOperationSuccessfulReads=0;
static qqt_input::HeldDirections heldDirections;
static void filterLiveGameDirections(void*, unsigned char* keys, bool readOK, uint32_t now) {
 const unsigned char directions[] = {0xcb, 0, 0, 0};
 heldDirections.filter(keys, directions, foreground == 42, readOK, now);
}
static uint32_t practiceLogicalInputMask=0;
static void practiceSpaceInputTrace(const char*){}
static void practiceTracef(const char*,...){}
static bool practiceInputCodes(void*,uint8_t (&c)[32]){c[0]=0xcb;c[4]=kFixtureBubbleScan;return true;}
static void practiceInputApply(unsigned char* k,const uint8_t* c,uint32_t m){k[c[4]]=(m&(1u<<4))?0x80:0;}
static bool bubble=true,physical=false;
static int capacity=0,row=4,col=5,lastRow=-1,lastCol=-1;
static unsigned placements=0,submits=0,syntheticRequests=0,observedRealPresses=0;
static bool practiceBubbleBufferPlacementAllowed(void*,int& r,int& c,int& available,const char** reason){
 r=row;c=col;available=capacity;
 *reason=bubble?"existing-bubble-at-press-cell":capacity<=0?"native-state-or-capacity":nullptr;
 return !*reason;
}
static uint32_t pseudoSpaceInput(void*,uint32_t mask,uint32_t presses,uint32_t synthetic=0,bool* accepted=nullptr,uint32_t* real=nullptr){
 if(accepted)*accepted=false;if(real)*real=0;
 if(!pseudo)return mask;
 syntheticRequests+=synthetic;
 if(presses!=qqt_practice_space_input::kLegacyEdge)observedRealPresses+=presses;
 pseudoDelayedSpace.held=(mask&(1u<<4))!=0;
 if(synthetic && !bubble && capacity>0){++submits;if(accepted)*accepted=true;}
 (void)presses;return mask&~(1u<<4);
}
static int __stdcall state(void*,unsigned,void* output){
 std::memset(output,0,256);static_cast<unsigned char*>(output)[0xcb]=0x80;
 static_cast<unsigned char*>(output)[kFixtureBubbleScan]=physical?0x80:0;return 0;
}
'''
suffix = r'''
static unsigned char manager[0x600]={};
static void* vtable[10]={};static void** device=vtable;
static unsigned checks=0;
static void need(bool ok,const char* why){++checks;if(!ok){std::fprintf(stderr,"FAIL %s\n",why);std::exit(1);}}
static void reset(){
 heldDirections=qqt_input::HeldDirections{};
 practiceBubblePositionCorrection=false;practiceBubbleCorrectionReset();
 placements=submits=syntheticRequests=observedRealPresses=QqtItemKeys::rearmed=0;
 qqt_practice_space_input::samples=qqt_practice_space_input::stops=0;
 capacity=0;bubble=true;physical=false;
 row=4;col=5;lastRow=lastCol=-1;
 foreground=42;pseudo=false;practice_checkpoint::ph=practice_checkpoint::Phase::Idle;
}
static bool tick(uint32_t now,uint32_t presses,bool down){
 qqt_practice_frame_timing::now=now;qqt_practice_space_input::count=presses;
 physical=down;
 requestedPermit=1;practiceBubbleBufferPermitPy(nullptr,nullptr);
 need(returnedInteger==0,"old UI permit(1) cannot enable buffer");
 need(practiceInputFillBuffer(manager)==0,"real Poll returned success");
 need(manager[practice_checkpoint::kOffInputKeyboard+0xcb]==0x80,"held direction survives ordinary Poll");
 const bool pulse=(manager[practice_checkpoint::kOffInputKeyboard+kFixtureBubbleScan]&0x80)!=0;
 need(pulse==(pseudo?false:down),"bubble key follows ordinary native snapshot without synthetic pulse or suppression");
 need(QqtItemKeys::rearmed==0,"live input never rearms native action for a retry");
 if(pulse && !bubble && capacity>0){
  bubble=true;--capacity;++placements;lastRow=row;lastCol=col;
 }
 return pulse;
}
int main(){
 field<int>(game,8)=1;field<void*>(game,0x4b34)=player;field<void*>(layer,0x7d4)=game;
 field<void*>(player,0x400)=stats;field<int>(stats,0xe0)=100^0x1234;
 field<uint16_t>(player,0x328)=77;vtable[9]=reinterpret_cast<void*>(&state);
 field<void*>(manager,8)=&device;
 std::memcpy(QqtItemKeys::releaseCode,reinterpret_cast<void*>(&QqtItemKeys::release),4);
 std::memcpy(QqtItemKeys::pressCode,QqtItemKeys::pressBytes,4);
 for(int allowed:{0,1,-1,2147483647}){
  reset();requestedPermit=allowed;practiceBubbleBufferPermitPy(nullptr,nullptr);
  need(returnedInteger==0,"no compatibility permit value can enable buffer");
  practiceBubbleBufferStatusPy(nullptr,nullptr);
  for(unsigned i=0;i<5;++i)need(statusValues[i]==0,"retired status has no availability, mode or pending");
 }
 for(unsigned hz:{64,128,256,1024})for(bool delayed:{false,true}){
  reset();pseudo=delayed;
  // Two fast presses while the cell is occupied used to arm/hold a retry.
  // Poll while occupied, release, then clear or move cell without another press.
  tick(0,0,false);tick(10,1,true);tick(11,0,false);
  tick(60,1,true);tick(61,0,false);
  bubble=false;capacity=1;col=6;
  for(unsigned i=0;i<hz;++i)tick(62+(1000u*i)/hz,0,false);
  need(placements==0 && submits==0 && syntheticRequests==0,"clearing/moving from blocked cell never emits a later bubble");
  if(delayed){
   need(observedRealPresses==2,"pseudo input receives exactly the two physical presses");
   need(qqt_practice_space_input::samples>0,"pseudo input retains buffered device transition capture");
  }else{
   need(qqt_practice_space_input::samples==0,"ordinary input has no buffer capture lease");
   tick(1100,1,true);need(placements==1 && lastCol==6,"new ordinary physical press still places at current cell");
   tick(1101,0,false);
  }
 }

 // Explicit opt-in correction regression through the same verbatim Poll.
 auto correctionPoll=[&](uint32_t at,uint32_t count,bool down){
  qqt_practice_frame_timing::now=at;qqt_practice_space_input::count=count;physical=down;
  requestedPermit=1;practiceBubbleBufferPermitPy(nullptr,nullptr);
  need(returnedInteger==0,"old lease remains a harmless no-op with new switch on");
  need(practiceInputFillBuffer(manager)==0,"enabled production Poll succeeds");
  if(practice_checkpoint::phase()==practice_checkpoint::Phase::Idle)
   need(manager[practice_checkpoint::kOffInputKeyboard+0xcb]==(foreground==42?0x80:0),
        "correction preserves a foreground direction and an unfocused release");
  return (manager[practice_checkpoint::kOffInputKeyboard+kFixtureBubbleScan]&0x80)!=0;
 };
 auto setupCorrection=[&](bool delayed){
  reset();pseudo=delayed;editing=false;supported=practiceAdventure=practiceInstalled=true;
  practiceSceneGeneration=1;activeConstructedGame=game;field<int>(game,8)=1;field<int>(stats,0xe0)=100^0x1234;
  practiceBubblePositionCorrection=true;correctionPoll(0,0,false);
 };
 for(bool delayed:{false,true}){
  setupCorrection(delayed);
  correctionPoll(10,1,true);correctionPoll(11,0,false);
  correctionPoll(60,1,true);correctionPoll(61,0,false);
  need(practiceBubbleCorrectionState.active(61),"two real taps arm opt-in mode");
  need(!practiceBubbleCorrectionState.pending(),"activating second tap alone has no extra press");
  correctionPoll(140,1,true);correctionPoll(141,0,false);
  need(practiceBubbleCorrectionState.pending(),"subsequent manual tap owns one correction");
  need(!correctionPoll(169,0,false),"29ms is too early");
  const bool delivered=correctionPoll(170,0,false);
  need(delivered==!delayed,"30ms correction enters native keys or original pseudo pipeline exactly once");
  need(!practiceBubbleCorrectionState.pending(),"issued correction consumes its single pending slot");
  need(practice_checkpoint::journalPresses==1,"journal records the actual final correction pulse");
  need(QqtItemKeys::rearmed==(delayed?0u:1u),"native rearm only needed for direct correction, not pseudo delivery");
  correctionPoll(171,0,false);correctionPoll(200,0,false);correctionPoll(230,0,false);
  need(QqtItemKeys::rearmed==(delayed?0u:1u) && syntheticRequests==0,"synthesized pulse never self-arms or repeats");
  if(delayed)need(observedRealPresses==4,"pseudo pipeline receives three manual plus exactly one correction");
 }
 for(unsigned variant=0;variant<9;++variant){
  setupCorrection(false);
  correctionPoll(10,1,true);correctionPoll(11,0,false);correctionPoll(60,1,true);correctionPoll(61,0,false);
  correctionPoll(140,1,true);correctionPoll(141,0,false);
  switch(variant){
   case 0:practiceBubblePositionCorrection=false;break;
   case 1:foreground=9;break;
   case 2:editing=true;break;
   case 3:practiceAdventure=false;break;
   case 4:field<int>(game,8)=2;break;
   case 5:activeConstructedGame=nullptr;break;
   case 6:field<int>(stats,0xe0)=0^0x1234;break;
   case 7:practice_checkpoint::ph=practice_checkpoint::Phase::Replay;break;
   case 8:practiceSceneGeneration=0;break;
  }
  need(!correctionPoll(170,0,false),"off/focus/chat/competitive/scene/death/replay/generation cancels pending press");
  need(QqtItemKeys::rearmed==0 && !practiceBubbleCorrectionState.pending(),"cancelled context never emits a later rearm");
 }
 for(unsigned interval:{110,111,112}){
  qqt_practice_bubble_correction::State mode;
  mode.poll(0,false,0);mode.poll(10,true,1);mode.poll(11,false,0);mode.poll(10+interval,true,1);
  need(mode.active(10+interval)==(interval<=111),"inclusive 111ms activation boundary");
 }
 {
  qqt_practice_bubble_correction::State mode;
  mode.poll(0,false,0);mode.poll(10,true,1);mode.poll(11,false,0);mode.poll(60,true,1);mode.poll(61,false,0);
  need(mode.active(449) && !mode.active(450),"390ms activation duration uses wall milliseconds");
  mode.poll(440,true,1);mode.poll(441,false,0);
  need(mode.poll(470,false,0),"last eligible manual press retains its own 30ms correction deadline");
  need(!mode.poll(500,false,0),"extra press cannot reschedule itself");
 }
 setupCorrection(false);
 correctionPoll(10,1,true);correctionPoll(11,0,false);correctionPoll(60,1,true);correctionPoll(61,0,false);
 correctionPoll(140,1,true);
 for(unsigned at=141;at<500;++at)correctionPoll(at,0,true);
 need(QqtItemKeys::rearmed==1,"held key produces one due correction and no repeat activation");
 for(unsigned hz:{64,128,256,1024}){
  setupCorrection(false);
  correctionPoll(10,1,true);correctionPoll(11,0,false);correctionPoll(60,1,true);correctionPoll(61,0,false);
  correctionPoll(140,1,true);correctionPoll(141,0,false);
  unsigned at=142,deliveredAt=0;
  for(unsigned frame=0;frame<hz && at<240;++frame){
   at=142+unsigned((1000ull*(frame+1)+hz-1)/hz);
   if(correctionPoll(at,0,false))deliveredAt=at;
  }
  need(deliveredAt>=170 && deliveredAt<=186 && QqtItemKeys::rearmed==1,"actual poll cadence issues once at first frame >=30ms for 64/128/256/1024Hz");
 }
 std::printf("PASS default-off and explicit correction through production Poll: %u checks, ordinary/remapped bubble key, held direction, blocked double tap, no late/synthetic retry at 64/128/256/1024Hz, old UI lease rejected, explicit111/390/30 mode, replay/context cancellation and pseudo capture preserved. No game process.\n",checks);
}
'''
cpp = WORK/'extracted-poll.cpp'
cpp.write_text(prefix + poll + suffix, encoding='utf-8')
exe = cpp.with_suffix('.exe')
compiler = args.compiler
results = []
for command in [[compiler,'-std=c++17','-O2','-static','-DQQT_TEST_BUBBLE_SCAN='+str(args.bubble_scan),'-I',str(SRC),str(cpp),'-o',str(exe),'-luser32'],[str(exe)]]:
    r = subprocess.run(command, capture_output=True, text=True)
    results.append(dict(command=command,exit_code=r.returncode,stdout=r.stdout,stderr=r.stderr))
    if r.returncode: break
receipt = dict(source_sha256=hashlib.sha256((SRC/'features.cpp').read_bytes()).hexdigest(),
    native_glue_sha256=hashlib.sha256((SRC/'practice_bubble_buffer_native.h').read_bytes()).hexdigest(),
    fixture_bubble_scan=args.bubble_scan, fixture_held_direction_scan=0xcb,
    extracted_function_sha256=hashlib.sha256(poll.encode()).hexdigest(),
    execution_scope='Verbatim production Poll, explicit correction state/gate and inert old compatibility API; device, UI, placement, delay/network endpoints substituted; no game process',
    results=results, passed=len(results)==2 and all(x['exit_code']==0 for x in results))
(WORK/'EXTRACTED-POLL-REVIEW.json').write_text(json.dumps(receipt,ensure_ascii=False,indent=2),encoding='utf-8')
print(json.dumps(receipt,ensure_ascii=False,indent=2))
raise SystemExit(0 if receipt['passed'] else 1)
