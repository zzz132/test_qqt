"""Compile production x86 delivery headers against isolated native-call fixtures.

Requires vectors exported by TestBoxNativeScheduleVectors. Never starts the
game, connects to a server, changes client resources, or touches account data.
"""
import argparse
import importlib.util
import json
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
EXTRA = r'''
static std::vector<uint32_t> selectedCells;
static void vectorFields(void* result) {
 field<uint32_t*>(result,4)=selectedCells.data();
 field<uint32_t*>(result,8)=selectedCells.data()+selectedCells.size();
 field<uint32_t*>(result,12)=selectedCells.data()+selectedCells.capacity();
}
static void* __thiscall selectFixture(void*,void* result,int count,Rect) {
 selectedCells.clear();for(int i=0;i<std::min(count,20);++i)selectedCells.push_back(uint32_t((i%15)<<16)|(i/15));
 vectorFields(result);return result;
}
static void* __thiscall eraseFixture(void* result,uint32_t* at) {
 const auto index=at-selectedCells.data();selectedCells.erase(selectedCells.begin()+index);vectorFields(result);return result;
}
static uint32_t __thiscall randomFixture(void*) {return 1;}
static void* __thiscall ordinaryFixture(void* dispatcher) {return static_cast<unsigned char*>(dispatcher)+0x230;}
static void* __thiscall clearFixture(void* vector,uint32_t*,uint32_t*) {return vector;}
static void __thiscall beginFixture(void* dispatcher,const void* data) {
 unsigned count=0;
 for(unsigned i=0;i<read<unsigned char>(data,0x25b);++i) for(int n=0;n<read<int16_t>(data,0x260+i*6);++n) {
  field<uint32_t>(dispatcher,0x2c+count*8)=read<uint32_t>(data,0x25c+i*6);
  field<uint32_t>(dispatcher,0x30+count*8)=99999;++count;
 }
 field<unsigned>(dispatcher,0x22c)=count;
}
static std::array<unsigned char,16> boxRule;
static void checkPractice() {
 std::array<uint8_t,188> raw{};std::memcpy(raw.data(),"QPR1",4);
 field<uint32_t>(raw.data(),4)=1;field<uint32_t>(raw.data(),8)=1401;
 field<uint32_t>(raw.data(),12)=8;field<uint32_t>(raw.data(),16)=123;
 std::memset(raw.data()+20,'A',32);std::strcpy(reinterpret_cast<char*>(raw.data()+84),"box01_8.map");
 field<uint16_t>(raw.data(),148)=6;
 const uint32_t ids[]={1,2,23,25,27,115};
 for(unsigned i=0;i<6;++i){field<uint32_t>(raw.data(),152+i*6)=ids[i];field<uint16_t>(raw.data(),156+i*6)=i<2?2:1;}
 qqt_practice::Recipe recipe;assert(qqt_practice::parseRecipe(raw.data(),unsigned(raw.size()),1401,recipe));
 std::array<uint8_t,qqt_practice::beginSize> begin{};begin[qqt_practice::playerCount]=1;field<uint32_t>(begin.data(),4)=1401;
 assert(qqt_practice::applyRecipe(begin.data(),recipe));
 assert(begin[qqt_practice::sceneCount]==0 && begin[0x25b]==6 && qqt_practice::read32(begin.data()+12)==123);
 assert(!std::memcmp(begin.data()+0x25c,raw.data()+152,36));
 field<uint32_t>(raw.data(),152)=807;assert(!qqt_practice::parseRecipe(raw.data(),unsigned(raw.size()),1401,recipe));
}
static void checkBegin(uint32_t seed,const std::vector<uint32_t>& scenes,const std::vector<qqt_box_pickups::Item>& expected) {
 setup();boxRule.fill(0);field<int>(boxRule.data(),8)=8;
 field<void*>(game.data(),0x4ea4)=boxRule.data();field<unsigned>(game.data(),0x18)=1401;
 field<void*>(world(),0x37f8)=game.data();field<void*>(qqt_workbook_dispatch::round.dispatcher,0x14)=world();
 std::array<unsigned char,0x400> packet{};field<uint32_t>(packet.data(),0)=7;field<uint32_t>(packet.data(),0xc)=seed;
 std::map<uint32_t,int16_t> counts;for(auto id:scenes)++counts[id];unsigned i=0;
 for(const auto& pair:counts){field<uint32_t>(packet.data(),0x25c+i*6)=pair.first;field<int16_t>(packet.data(),0x260+i*6)=pair.second;++i;}
 packet[0x25b]=static_cast<unsigned char>(i);
 begin(qqt_workbook_dispatch::round.dispatcher,nullptr,packet.data());
 assert(qqt_workbook_dispatch::round.box && !qqt_workbook_dispatch::round.ended);
 assert(qqt_workbook_dispatch::round.quotas.size()==expected.size());
 for(i=0;i<expected.size();++i){assert(qqt_workbook_dispatch::round.quotas[i].scene==expected[i].scene);assert(qqt_workbook_dispatch::round.quotas[i].due==expected[i].due);}
}
static void checkBox() {
 setup();qqt_workbook_dispatch::round.box=true;accept(epoch(1,1,9));sync();
 for(unsigned i=0;i<39;++i)qqt_workbook_dispatch::round.quotas.push_back({2,0,Status::Pending});
 rebuildDelayed();field<uint32_t>(world(),0x3838)=5000;
 assert(!deliveryReady());field<uint32_t>(world(),0x3838)=30000;assert(deliveryReady());
 std::array<unsigned char,16> result{};
 selectCells(world(),result.data(),39,{0,0,15,13},0x60e400);
 assert(selectedCells.size()==qqt_overflow_supply::perPass(qqt_workbook_dispatch::round.itemSeed,30000) && qqt_workbook_dispatch::round.producer.delayed.size()==selectedCells.size());
 auto& batch=delivery.batches[{9,99}];batch.admitted=true;batch.targets.resize(7);
 for(auto& t:batch.targets){t.present=true;t.outcome=qqt_delivery::Created;t.physical=Physical::Visible;}
 assert(deliveryLive()==7 && !deliveryReady());
 selectCells(world(),result.data(),39,{0,0,15,13},0x60e400);assert(selectedCells.empty());
 // Local destruction alone does not free an online slot until journaled.
 batch.targets[0].destroyed=true;assert(deliveryLive()==7);
 batch.targets[0].retired=true;assert(deliveryLive()==6 && deliveryReady());
 selectCells(world(),result.data(),39,{0,0,15,13},0x60e400);assert(selectedCells.size()==1);
 field<uint32_t>(qqt_workbook_dispatch::round.dispatcher,0x3c4)=90000;
 field<uint32_t>(world(),0x3838)=110000;assert(!deliveryReady());
 field<uint32_t>(world(),0x3838)=120000;assert(deliveryReady());
 field<uint32_t>(qqt_workbook_dispatch::round.dispatcher,0x3c4)=120000;
 field<uint32_t>(world(),0x3838)=129999;assert(!deliveryReady());
 field<uint32_t>(world(),0x3838)=130000;assert(!deliveryReady());
 field<uint32_t>(world(),0x3838)=150000;assert(deliveryReady());
 field<uint32_t>(world(),0x3838)=240000;assert(!deliveryReady());
 field<int>(game.data(),8)=2;sceneTick(game.data());assert(qqt_workbook_dispatch::round.ended && delivery.closed);
 for(const auto& q:qqt_workbook_dispatch::round.quotas)assert(q.status==Status::Cancelled);
 // Offline/practice uses the same cap, freed by actual object destruction.
 setup();delivery.enabled=false;qqt_workbook_dispatch::round.box=true;
 for(unsigned i=0;i<7;++i)qqt_workbook_dispatch::round.boxVisible[game.data()+i]=2;
 assert(boxLive()==7);destroyObject(nullptr,nullptr,game.data());assert(boxLive()==6);
}
'''


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--compiler', required=True)
    parser.add_argument('--vectors', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    spec = importlib.util.spec_from_file_location('delivery_fixture_source', ROOT/'scripts/test-evening-native-gameplay-20261012.py')
    source = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(source)
    harness = source.DELIVERY_HARNESS.replace('#include <windows.h>','#include <windows.h>\n#include "native/qqt-features/memory_patch_observer_win32_v2.h"')
    declarations = '''struct FixtureRect {int left,top,width,height;};
static void* __thiscall selectFixture(void*,void*,int,FixtureRect);
static void* __thiscall eraseFixture(void*,uint32_t*);
static uint32_t __thiscall randomFixture(void*);
static void* __thiscall ordinaryFixture(void*);
static void* __thiscall clearFixture(void*,uint32_t*,uint32_t*);
static void __thiscall beginFixture(void*,const void*);
'''
    harness = harness.replace('template<class T> T native(uintptr_t at) {', declarations+'\ntemplate<class T> T native(uintptr_t at) {\n'+'''
 if(at==0x5b8574) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&selectFixture));
 if(at==0x5bd6a1) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&eraseFixture));
 if(at==0x40f722) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&randomFixture));
 if(at==0x5e2bec) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&ordinaryFixture));
 if(at==0x5e2c59) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&clearFixture));
 if(at==0x5e2975) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&beginFixture));
 if(at==0x5cc57e) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&removeObject));
''')
    extra = EXTRA.replace('int count,Rect)', 'int count,FixtureRect)')
    checks = []
    rows = json.loads(args.vectors.read_text(encoding='utf-8'))
    for row in rows:
        scenes = ','.join(map(str,row['Scenes']))
        expected = ','.join('{%d,%d}' % (p['scene_id'],p['due_ms']) for p in row['Pending'])
        checks.append('checkBegin(%du,{%s},{%s});' % (row['Seed'],scenes,expected))
    harness = harness.replace('int main() {', '#include "native/qqt-features-adapted/practice_rules.h"\n'+extra+'\nint main() {\n'+'\n'.join(checks)+'\ncheckBox();checkPractice();\n')
    cpp = args.output/'box_fixture.cpp'
    exe = args.output/'box_fixture.exe'
    cpp.write_text(harness,encoding='utf-8')
    subprocess.run([args.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-Wno-unused-function','-static','-iquote',str(ROOT),str(cpp),'-o',str(exe),'-lbcrypt'],check=True)
    subprocess.run([str(exe.resolve())],check=True)
    print('PASS box: %d Go/x86 schedules, decoded GAME_BEGIN seed, shared live cap, retirement, fixed 30-second cadence, timeout and practice destruction' % len(rows))


if __name__ == '__main__':
    main()
