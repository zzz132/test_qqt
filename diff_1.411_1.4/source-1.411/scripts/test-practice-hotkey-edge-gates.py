"""Compare extracted production hotkey routers with the reviewed old routers.

The native OS/UI endpoints are deterministic stand-ins. No game or keyboard
is opened. Keys are still sampled every tick; only no-edge window queries
are removed. The old source root must be provided explicitly.
"""
from pathlib import Path
import argparse,hashlib,json,subprocess,time

def sha(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def function(text,name):
    a=text.index('static void '+name+'(');brace=text.index('{',a);depth=1;at=brace+1
    while depth:
        if text[at]=='{':depth+=1
        elif text[at]=='}':depth-=1
        at+=1
    return text[a:at]

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--compiler',type=Path,required=True);p.add_argument('--baseline-native',type=Path,required=True)
    p.add_argument('--native-root',type=Path,default=Path(__file__).resolve().parents[1]/'native/qqt-features-adapted')
    p.add_argument('--work',type=Path,required=True);args=p.parse_args();args.work.mkdir(parents=True,exist_ok=False)
    names=[('mp4_native_bindings.h','practiceMp4Hotkeys'),('practice_training_keys_native.h','practiceTrainingHotkeys'),('features.cpp','practiceCheckpointKeys')]
    groups=[];pins={}
    for ns,root in [('before',args.baseline_native),('after',args.native_root)]:
        chunks=[]
        for file,name in names:
            path=root/file;pins[ns+'/'+file]=sha(path);chunks.append(function(path.read_text('utf-8-sig'),name))
        groups.append('namespace '+ns+' {\n'+STUB+'\n'+'\n'.join(chunks)+'\n}\n')
    include='\n'.join('#include "'+(args.native_root/f).resolve().as_posix()+'"' for f in ['practice_record_keys.h','practice_training_keys.h'])
    source=args.work/'hotkey-edge.cpp';source.write_text(PREFIX+include+'\n'+''.join(groups)+TEST,encoding='utf-8',newline='\n')
    exe=args.work/'hotkey-edge.exe';cmd=[str(args.compiler),'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static',str(source),'-o',str(exe)]
    build=subprocess.run(cmd,capture_output=True,timeout=60);(args.work/'compile.log').write_bytes(build.stdout+build.stderr)
    assert build.returncode==0,build.stderr.decode('utf-8','replace')[-3000:]
    start=time.monotonic();run=subprocess.run([str(exe)],capture_output=True,timeout=60);(args.work/'run.log').write_bytes(run.stdout+run.stderr)
    assert run.returncode==0,run.stdout.decode('utf-8','replace')[-3000:]
    result=json.loads(run.stdout);assert result['passed'] and result['idle_window_queries_after']==0
    result.update(scope='extracted production routers; deterministic OS/UI stand-ins, not live game input',source_pins=pins,
                  test_sha256=sha(source),exe_sha256=sha(exe),seconds=time.monotonic()-start)
    (args.work/'REVIEW.json').write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print(json.dumps(result,ensure_ascii=False))

PREFIX=r'''
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <vector>
using DWORD=unsigned;using HWND=void*;
constexpr int VK_F5=116,VK_F9=120;
constexpr int QQT_MP4_IDLE=0,QQT_MP4_STARTING=1,QQT_MP4_RECORDING=2,QQT_MP4_FINALIZING=3;
struct Env{unsigned down=0,fg=0,pid=0,edit=0;bool focus=true,editing=false,practice=true;int recording=0;std::vector<unsigned> actions;};
'''
STUB=r'''
static Env env;
static bool supported=true,practiceInstalled=true,practiceAdventure=true,practicePositionMode=false;
static qqt_practice_record_keys::Lease practiceRecordKeyLease,practiceTrainingKeyLease;
static qqt_practice_record_keys::Press practiceRecordKeyPress;
static qqt_practice_training_keys::Press practiceTrainingKeyPress;
static unsigned practiceTrainingPendingAction=0,practiceTrainingPendingAt=0;
static DWORD practiceCheckpointLastSave=0,practiceCheckpointLastRestore=0;
static bool inPractice(){return env.practice;}
static int GetAsyncKeyState(int key){unsigned bit=key=='1'?1:key=='2'?2:key=='3'?4:key=='4'?8:key==VK_F5?16:key==VK_F9?32:0;return env.down&bit?0x8000:0;}
static HWND GetForegroundWindow(){++env.fg;return reinterpret_cast<void*>(1);}
static unsigned GetWindowThreadProcessId(HWND,DWORD* pid){++env.pid;*pid=env.focus?42:17;return 1;}
static unsigned GetCurrentProcessId(){return 42;}
static bool practiceMp4EditFocusNative(){++env.edit;return env.editing;}
static int practiceMp4State(){return env.recording;}
static bool practiceMp4StartNative(){env.actions.push_back(1);env.recording=QQT_MP4_RECORDING;return true;}
static void QqtPracticeMp4Stop(){env.actions.push_back(2);env.recording=QQT_MP4_IDLE;}
static void practiceBubbleCorrectionReset(){env.actions.push_back(8);}
static void practicePositionSaveNative(){env.actions.push_back(10);}
static void practicePositionRestoreNative(){env.actions.push_back(11);}
static void practiceCheckpointSave(unsigned){env.actions.push_back(12);}
static void practiceCheckpointRestore(unsigned){env.actions.push_back(13);}
'''
TEST=r'''
static uint32_t rng=0x58132345;static unsigned checks=0;
static unsigned next(){rng^=rng<<13;rng^=rng>>17;rng^=rng<<5;return rng;}
#define SAME(x) do{++checks;if(!(x)){std::printf("failed line %d\n",__LINE__);return 1;}}while(0)
int main(){
    // Idle retains the key sampling functions, while eliminating all 3 sets
    // of window queries. Held keys and releases need no new permission.
    for(unsigned i=0;i<10240;++i){
        before::practiceMp4Hotkeys(&before::env,i);after::practiceMp4Hotkeys(&after::env,i);
        before::practiceTrainingHotkeys(&before::env,i);after::practiceTrainingHotkeys(&after::env,i);
        before::practiceCheckpointKeys(&before::env,i);after::practiceCheckpointKeys(&after::env,i);
    }
    const unsigned idleBefore=before::env.fg,idleAfter=after::env.fg;
    SAME(idleBefore==30720 && idleAfter==0);
    // Include wraparound, lease changes, simultaneous digits, loss of focus,
    // typing, holds/releases, short taps and save/restore debounce boundaries.
    unsigned now=0xffff0000;
    for(unsigned i=0;i<300000;++i){
        unsigned bits=next(),down=(bits>>11)&63u;now+=(bits>>17)&7u;
        bool focus=(bits&7u)!=0,editing=(bits&0x30u)==0;
        before::env.down=after::env.down=down;
        before::env.focus=after::env.focus=focus;
        before::env.editing=after::env.editing=editing;
        before::env.practice=after::env.practice=(bits&0x400u)!=0;
        before::practiceAdventure=after::practiceAdventure=(bits&0x800u)!=0;
        before::practicePositionMode=after::practicePositionMode=(bits&0x1000u)!=0;
        if(bits&0x100u){
            qqt_practice_record_keys::permit(before::practiceRecordKeyLease,now,(bits&0x200u)!=0);
            qqt_practice_record_keys::permit(after::practiceRecordKeyLease,now,(bits&0x200u)!=0);
            qqt_practice_record_keys::permit(before::practiceTrainingKeyLease,now,(bits&0x200u)!=0);
            qqt_practice_record_keys::permit(after::practiceTrainingKeyLease,now,(bits&0x200u)!=0);
        }
        before::practiceMp4Hotkeys(&before::env,now);after::practiceMp4Hotkeys(&after::env,now);
        before::practiceTrainingHotkeys(&before::env,now);after::practiceTrainingHotkeys(&after::env,now);
        before::practiceCheckpointKeys(&before::env,now);after::practiceCheckpointKeys(&after::env,now);
        SAME(before::env.actions==after::env.actions);
        SAME(before::env.recording==after::env.recording);
        SAME(std::memcmp(&before::practiceRecordKeyPress,&after::practiceRecordKeyPress,sizeof(before::practiceRecordKeyPress))==0);
        SAME(std::memcmp(&before::practiceTrainingKeyPress,&after::practiceTrainingKeyPress,sizeof(before::practiceTrainingKeyPress))==0);
        SAME(before::practiceTrainingPendingAction==after::practiceTrainingPendingAction);
        SAME(before::practiceTrainingPendingAt==after::practiceTrainingPendingAt);
        SAME(before::practiceCheckpointLastSave==after::practiceCheckpointLastSave);
        SAME(before::practiceCheckpointLastRestore==after::practiceCheckpointLastRestore);
        before::env.actions.clear();after::env.actions.clear();
    }
    std::printf("{\"passed\":true,\"checks\":%u,\"random_samples\":300000,\"idle_samples\":10240,\"idle_window_queries_before\":%u,\"idle_window_queries_after\":%u,\"window_queries_before\":%u,\"window_queries_after\":%u}\n",checks,idleBefore,idleAfter,before::env.fg,after::env.fg);
}
'''
if __name__=='__main__':main()
