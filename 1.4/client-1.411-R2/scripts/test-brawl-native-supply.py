"""Run the production rule-4 wave, dispatcher and receipt headers in x86.

Native occupancy, allocation and transport calls are explicit fixture stubs;
no installed game or server is started. Also run the existing overflow suite.
"""
import argparse
import pathlib
import runpy
import subprocess

ROOT = pathlib.Path(__file__).resolve().parents[1]
STUBS = r'''
static void __thiscall practiceBegin(void*, const void* data) {
    assert(static_cast<const unsigned char*>(data)[0x25b]==0);
}
static void* __thiscall brawlVector(void* d) { return static_cast<unsigned char*>(d)+0x230; }
static void* __thiscall brawlClear(void* v,uint32_t*,uint32_t*) {
    ordinarySupply.clear();bindSupplyVector(v,ordinarySupply);return v;
}
static void __thiscall brawlAppend(void* d,uint32_t id) {
    ordinarySupply.push_back(id);bindSupplyVector(static_cast<unsigned char*>(d)+0x230,ordinarySupply);
}
'''
CHECKS = r'''
    {
      setup();
      fixturePractice=true;
      auto& r=qqt_workbook_dispatch::round;
      void* dispatcher=r.dispatcher;
      std::array<unsigned char,16> rule{};
      field<void*>(game.data(),0x4ea4)=rule.data();
      field<int>(rule.data(),8)=4;
      field<void*>(dispatcher,0x14)=world();
      field<void*>(world(),0x37f8)=game.data();
      field<int>(clientLayer(),0x56ee0)=1;
      std::array<unsigned char,0x5ae> gameBegin{};
      field<uint32_t>(gameBegin.data(),0)=7;
      field<uint32_t>(gameBegin.data(),0x0c)=123;
      gameBegin[0x25b]=1;
      field<uint32_t>(gameBegin.data(),0x25c)=3;
      field<uint16_t>(gameBegin.data(),0x260)=1;
      gameBegin[0x33d]=1;
      field<uint32_t>(gameBegin.data(),0x33e)=109;
      field<uint16_t>(gameBegin.data(),0x342)=2;
      begin(dispatcher,nullptr,gameBegin.data());
      assert(!r.ended && !coordinated() && r.quotas.size()==1);
      const auto due=r.quotas[0].due;
      auto& now=field<uint32_t>(world(),0x3838);
      auto& last=field<uint32_t>(dispatcher,0x3c4);
      now=30000;
      assert(!ready(dispatcher) && ordinarySupply.empty());
      now=due-1;
      assert(!ready(dispatcher));
      supplyOriginalAppend=&brawlAppend;
      supplyOriginalFactory=&supplyFactoryStub;
      std::array<unsigned char,8> receiver{};
      field<void*>(receiver.data(),4)=r.game;
      for(bool recycled:{false,true}) {
        const uint32_t scene=recycled?109:3;
        now=recycled?due+30000:due;
        if(recycled) {
          supplyAppend(dispatcher,nullptr,scene);
          --now;
          assert(!ready(dispatcher));
          ++now;
        }
        assert(ready(dispatcher));
        supplyCells={0};
        std::array<unsigned char,16> selected{};
        selectCells(world(),selected.data(),1,{},0x60e400);
        assert(r.producer.valid && r.producer.cells.size()==1);
        std::array<unsigned char,BodySize> body{};
        field<uint32_t>(body.data(),0)=now;
        if(recycled) {
          assert(r.producer.ordinary.size()==1 && r.producer.ordinary[0]==scene && r.producer.delayed.empty());
          body[4]=1;
          field<uint32_t>(body.data(),5)=scene;
        } else {
          assert(r.producer.delayed.size()==1 && r.producer.delayed[0].first==scene && r.producer.ordinary.empty());
          body[0x185]=1;
          field<uint32_t>(body.data(),0x186)=scene;
          field<uint32_t>(body.data(),0x18a)=due;
        }
        incoming={r.generation,r.wireID,uint32_t(r.seen.size()+1),0,Source::Practice,true};
        incomingBody=body.data();
        assert(receive(receiver.data(),0xfae,body.data()) && r.deferred.size()==1);
        assert(receive(receiver.data(),0xfae,body.data()) && r.deferred.size()==1);
        r.active=std::move(r.deferred.front());
        r.deferred.clear();
        auto& drop=r.active.targets.front();
        assert(drop.scene==scene && drop.ordinal==(recycled?0U:1U));
        std::array<unsigned char,0x80> dropped{};
        void* methods[10]{};
        methods[9]=reinterpret_cast<void*>(&show);
        field<void**>(dropped.data(),0)=methods;
        supplyObject=dropped.data();
        r.creatingBird=true;
        drop.object=supplyFactory(nullptr,nullptr,scene,0);
        r.creatingBird=false;
        assert(drop.object==dropped.data());
        drop.status=Status::Falling;
        completeLanding(dropped.data());
        assert(drop.status==Status::Landed && r.quotas[0].status==Status::Landed);
        r.active={};
        last=now;
      }
      now+=90000;
      assert(!ready(dispatcher) && ordinarySupply.empty());
      visible=0;
      supplyObject=nullptr;
      fixturePractice=false;
      cancel(game.data());
      std::cout<<"PASS brawl practice GAME_BEGIN, authored reserve, native recycle, 30s spacing and no automatic drops\n";
    }
    {
      uint32_t seed=123,sum=0;
      for(unsigned i=0;i<128;++i)sum=sum*33+qqt_brawl::pendingDue(seed);
      assert(sum==0xb3534410U);
      setup();auto& r=qqt_workbook_dispatch::round;
      for(unsigned i=0;i<67;++i)r.quotas.push_back({1,60000+i*1000,Status::Pending});
      field<uint32_t>(r.dispatcher,0x230)=0xdeadbeefU;rebuildDelayed();
      assert(field<unsigned>(r.dispatcher,0x22c)==64 && field<uint32_t>(r.dispatcher,0x230)==0xdeadbeefU);
      for(unsigned i=0;i<3;++i)r.quotas[i].status=Status::Landed;
      rebuildDelayed();assert(field<unsigned>(r.dispatcher,0x22c)==64);
      assert(field<uint32_t>(r.dispatcher,0x30+63*8)==r.quotas[66].due);
      for(unsigned i=0;i<64;++i)r.quotas[i].status=Status::Landed;
      rebuildDelayed();assert(field<unsigned>(r.dispatcher,0x22c)==3);
      ordinarySupply.clear();bindSupplyVector(static_cast<unsigned char*>(r.dispatcher)+0x230,ordinarySupply);
      accept(epoch(1,1,9));sync();std::array<unsigned char,BodySize> body{};
      field<uint32_t>(body.data(),0)=150000;body[0x185]=1;
      field<uint32_t>(body.data(),0x186)=1;field<uint32_t>(body.data(),0x18a)=r.quotas[64].due;
      incoming={};incoming.valid=true;incoming.game=7;incoming.generation=1;incoming.player=9;incoming.sequence=1;incoming.source=Source::Network;
      incomingBody=body.data();assert(deliveryReceive(body.data()));
      assert(delivery.offer.size()==1 && delivery.offer[0].ordinal==65);
      std::cout<<"PASS brawl 67-item managed reserve, native 64-entry canary/window/tail refill, ordinal65 proposal, and original RNG checksum\n";
    }
    {
      uint32_t sum=0;
      for(uint32_t seed=1;seed<=64;++seed)for(uint32_t wave=1;wave<=100;++wave)for(int g=1;g<4;++g) {
        const auto id=qqt_brawl::choice(seed,wave,g);assert(qqt_brawl::group(id)==g);sum=sum*33+id;
      }
      assert(sum==0xef1e6c35U);
      setup();auto& r=qqt_workbook_dispatch::round;r.itemSeed=123;
      std::array<unsigned char,16> rule{};field<void*>(game.data(),0x4ea4)=rule.data();field<int>(rule.data(),8)=4;
      accept(epoch(1,1,9));qqt_delivery::Frame policy;policy.kind=qqt_delivery::Supply;
      policy.game=7;policy.epoch=1;policy.count=2;policy.scene=qqt_brawl::Policy|qqt_brawl::Mask;
      policy.due=30000;policy.cursor=2;accept(policy);sync();assert(r.brawl.enabled);
      supplyOriginalFactory=&supplyFactoryStub;supplyOriginalAppend=&brawlAppend;
      std::array<unsigned char,0x80> panda{},duck{};
      supplyObject=panda.data();assert(supplyFactory(nullptr,nullptr,109,0));
      supplyObject=duck.data();assert(supplyFactory(nullptr,nullptr,104,0));
      field<void*>(duck.data(),0x2c)=actor.data();destroyObject(nullptr,nullptr,duck.data());
      destroyObject(nullptr,nullptr,panda.data());assert(r.transforms.next()==109); // destroyed wins over eaten
      bindSupplyVector(static_cast<unsigned char*>(r.dispatcher)+0x230,ordinarySupply);
      field<void*>(r.dispatcher,0x14)=world();field<void*>(world(),0x37f8)=r.game;
      field<uint32_t>(world(),0x3838)=29999;assert(!ready(r.dispatcher));
      field<uint32_t>(world(),0x3838)=30000;assert(ready(r.dispatcher));
      assert(ordinarySupply.size()==4 && ordinarySupply[0]==109);
      for(int g=1;g<4;++g)assert(ordinarySupply[unsigned(g)]==qqt_brawl::choice(123,1,g));
      const auto before=ordinarySupply;supplyAppend(r.dispatcher,nullptr,6);assert(ordinarySupply==before);
      std::array<unsigned char,16> output{};supplyCells.clear();
      selectCells(world(),output.data(),4,{},0x60e400);
      assert(!r.producer.valid && r.brawl.held==0 && r.brawl.done==0 && ordinarySupply==before);
      supplyCells={0,1};selectCells(world(),output.data(),4,{},0x60e400);
      assert(r.producer.valid && r.producer.ordinary.size()==2 && r.producer.ordinary[0]==109);
      auto make=[](unsigned cursor,unsigned seq,unsigned count,unsigned slot,uint32_t scene) {
        auto f=target(cursor,seq,count,slot);f.ordinal=0;f.due=0;f.scene=scene;f.time=field<uint32_t>(world(),0x3838);return f;
      };
      auto a=make(3,1,2,0,109),b=make(4,1,2,1,qqt_brawl::choice(123,1,1));accept(a);accept(b);
      qqt_delivery::Frame admitted;admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;
      admitted.author=9;admitted.sequence=1;admitted.count=2;admitted.cursor=5;accept(admitted);
      auto result=a;result.kind=qqt_delivery::Committed;result.outcome=qqt_delivery::Returned;result.time=35000;result.cursor=6;accept(result);accept(result);
      result=b;result.kind=qqt_delivery::Committed;result.outcome=qqt_delivery::Created;result.time=35000;result.cursor=7;accept(result);
      assert(r.brawl.held==0 && r.brawl.done==2 && r.transforms.next()==109 && delivery.ordinaryDebt.empty());
      accept(epoch(8,2,9));sync();field<uint32_t>(world(),0x3838)=40000;assert(ready(r.dispatcher));
      assert(ordinarySupply.size()==3 && ordinarySupply[0]==109);
      const auto choices=ordinarySupply;
      for(unsigned i=0;i<3;++i)accept(make(9+i,2,3,i,choices[i]));
      admitted.epoch=2;admitted.sequence=2;admitted.count=3;admitted.cursor=12;accept(admitted);
      for(unsigned i=0;i<3;++i) {
        result=make(13+i,2,3,i,choices[i]);result.kind=qqt_delivery::Committed;result.outcome=qqt_delivery::Created;result.time=45000;accept(result);
      }
      assert(r.brawl.wave==2 && !r.brawl.held && !r.brawl.done);
      field<uint32_t>(world(),0x3838)=59999;assert(!ready(r.dispatcher));
      field<uint32_t>(world(),0x3838)=60000;assert(ready(r.dispatcher) && ordinarySupply.size()==4);
      r.quotas={{1,60000,Status::Pending},{2,60000,Status::Pending}};rebuildDelayed();
      supplyCells.clear();for(unsigned i=0;i<12;++i)supplyCells.push_back(i<<16);
      selectCells(world(),output.data(),6,{},0x60e400);
      assert(r.producer.valid && r.producer.ordinary.size()==4 && r.producer.delayed.size()==r.brawl.extra(60000));
      cancel(game.data());assert(delivery.closed && !ready(r.dispatcher));
      std::cout<<"PASS brawl: Go/C++ choices, 30s four groups, bombed-before-eaten transformation priority, no-cell/partial-cell retry, duplicate receipts, host migration, independent opening overflow, end cancellation\n";
    }
'''


def main():
    p = argparse.ArgumentParser()
    p.add_argument('--compiler', type=pathlib.Path, required=True)
    p.add_argument('--output', type=pathlib.Path, required=True)
    args = p.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    old = runpy.run_path(str(ROOT / 'scripts/test-overflow-item-supply.py'))
    fixture = runpy.run_path(str(ROOT / 'scripts/test-evening-native-gameplay-20261012.py'))
    source = fixture['DELIVERY_HARNESS'].replace('#include <windows.h>',
        '#include <windows.h>\n#include "native/qqt-features/memory_patch_observer_win32_v2.h"')
    source = source.replace('static bool inPractice() { return false; }',
        'static bool fixturePractice=false;\nstatic bool inPractice() { return fixturePractice; }')
    overrides = '''
 if(at==0x5e2975) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&practiceBegin));
 if(at==0x5cc57e) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&removeObject));
 if(at==0x5b8574) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&supplySelect));
 if(at==0x5bd6a1) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&supplyErase));
 if(at==0x40f722) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&supplyNext));
 if(at==0x5e2bec) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&brawlVector));
 if(at==0x5e2c59) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&brawlClear));
 if(at==0x5e2b40) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&brawlAppend));
'''
    source = source.replace('template<class T> T native(uintptr_t at) {',
        'struct qqt_fixture_rect {int left,top,width,height;};\n' + old['STAND_INS'] + STUBS +
        '\ntemplate<class T> T native(uintptr_t at) {\n' + overrides)
    source = source.replace('int main() {', 'int main() {\n_set_error_mode(_OUT_TO_STDERR);\n_set_abort_behavior(0,_WRITE_ABORT_MSG|_CALL_REPORTFAULT);\n' + CHECKS + old['CHECKS'])
    cpp, exe = args.output / 'brawl_supply_fixture.cpp', args.output / 'brawl_supply_fixture.exe'
    cpp.write_text(source, encoding='utf-8')
    for i, cmd in enumerate([
        [args.compiler, '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-Wno-unused-function',
         '-static', '-iquote', ROOT, cpp, '-o', exe, '-lbcrypt'], [exe]
    ]):
        result = subprocess.run(list(map(str, cmd)), cwd=ROOT, capture_output=True, timeout=240)
        (args.output / f'{i}.log').write_bytes(result.stdout + result.stderr)
        print((result.stdout + result.stderr).decode(errors='replace'), flush=True)
        if result.returncode:
            raise SystemExit(result.returncode)


if __name__ == '__main__':
    main()
