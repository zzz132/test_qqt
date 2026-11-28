"""Exercise production native overflow selection in an isolated x86 fixture.

Native map occupancy/selector calls are explicit stand-ins; no game is opened.
Also retain the existing actual-header journal/landing/migration acceptance.
"""
import argparse
import importlib.util
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]

STAND_INS = r'''
static std::vector<uint32_t> supplyCells, ordinarySupply;
static unsigned supplyRandom = 0;
static void* supplyObject=nullptr;
static void* __thiscall supplyFactoryStub(void*,uint32_t id,uint32_t) {
    if(supplyObject)field<uint32_t>(supplyObject,0xc)=id;
    return supplyObject;
}
static void bindSupplyVector(void* vector, std::vector<uint32_t>& storage) {
    field<uint32_t*>(vector,4)=storage.data();
    field<uint32_t*>(vector,8)=storage.data()+storage.size();
    field<uint32_t*>(vector,12)=storage.data()+storage.size();
}
static void* __thiscall supplySelect(void*,void* result,int count,qqt_fixture_rect) {
    static std::array<unsigned char,16> empty;
    if(count) bindSupplyVector(result,supplyCells);
    else std::memcpy(result,empty.data(),empty.size());
    return result;
}
static void* __thiscall supplyErase(void* vector,uint32_t* at) {
    auto* end=field<uint32_t*>(vector,8);
    for(auto* p=at;p+1!=end;++p) *p=*(p+1);
    field<uint32_t*>(vector,8)=end-1;
    return at;
}
static uint32_t __thiscall supplyNext(void*) { return ++supplyRandom; }
'''

CHECKS = r'''

    {
      setup();std::array<unsigned char,16> treasureRule{};
      field<void*>(game.data(),0x4ea4)=treasureRule.data();field<int>(treasureRule.data(),8)=5;
      field<unsigned>(game.data(),0x18)=1112;assert(workbookMap(game.data()));
      qqt_workbook_dispatch::round.managed=false;assert(missingRequiredBoundary(game.data()));
      qqt_workbook_dispatch::round.managed=true;
      accept(epoch(1,1,9));sync();
      qqt_workbook_dispatch::round.quotas.push_back({3,100,Status::Pending});
      auto f=target(2,1,1,0);f.scene=3;accept(f);
      qqt_delivery::Frame admitted;admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;
      admitted.author=9;admitted.sequence=1;admitted.count=1;admitted.cursor=3;accept(admitted);
      auto returned=f;returned.kind=qqt_delivery::Committed;returned.outcome=qqt_delivery::Returned;returned.cursor=4;
      accept(returned);accept(returned);
      assert(qqt_workbook_dispatch::round.quotas[0].status==Status::Pending);
      accept(epoch(5,2,9));sync();
      f=target(6,2,1,0);f.scene=3;accept(f);
      admitted.epoch=2;admitted.sequence=2;admitted.cursor=7;accept(admitted);
      auto created=f;created.kind=qqt_delivery::Committed;created.outcome=qqt_delivery::Created;created.cursor=8;
      accept(created);accept(created);assert(qqt_workbook_dispatch::round.quotas[0].status==Status::Landed);
      cancel(game.data());assert(delivery.closed);
      std::cout<<"PASS treasure rule-5 admission, missing-hook guard, shoes return/retry, migration, duplicate receipts and cancellation\n";
    }

    {
      qqt_boss_supply::Pool p;p.configure(0x63c9,3,123);
      int a=0,b=0,c=0,d=0;
      assert(p.next()==0);assert(p.birth(&a,109,false));assert(p.birth(&b,109,false));assert(p.birth(&c,104,false));assert(!p.birth(&d,104,false));
      p.retire(&a,false);p.retire(&a,false);assert(p.next()==109);int slot=p.reserve(109);assert(slot>=0);assert(p.next()==0);
      assert(p.birth(&d,109,true));p.landed(&d);p.retire(&d,false);assert(p.next()==109);
      slot=p.reserve(109);const auto oldGeneration=p.generation(slot);p.returned(slot);assert(p.next()==109);slot=p.reserve(109);assert(p.birth(&a,109,true));p.landed(&a);p.retireFlight(slot,true,oldGeneration);assert(p.slots[unsigned(slot)].object==&a);
      p.retire(&b,true);const auto fresh=p.next();assert(p.allows(fresh));assert(p.reserve(fresh)>=0);assert(p.next()==0);
      // A second destruction is one extra slot, never a doubling of both.
      p.retire(&c,false);assert(p.next()==104);assert(p.reserve(104)>=0);assert(p.next()==0);
      qqt_boss_supply::Pool restricted;restricted.configure(0x2c9,2,1);assert(!restricted.allows(109)&&!restricted.allows(114));
    }

    const auto policy=[](unsigned cursor) {qqt_delivery::Frame f;f.kind=qqt_delivery::Supply;f.game=7;f.epoch=1;f.count=2;f.scene=0x2c9;f.cursor=cursor;return f;};
    const auto transformTarget=[](unsigned cursor,unsigned seq,uint32_t id) {auto f=target(cursor,seq,1,0);f.ordinal=0;f.due=0;f.scene=id;return f;};
    {
        setup();accept(epoch(1,1,9));
        // Policy arriving after a real pickup adopts, rather than forgets,
        // the early object's exact consumed lifetime.
        std::array<unsigned char,0x80> first{},second{},replacement{};
        supplyOriginalFactory=&supplyFactoryStub;
        supplyObject=first.data();assert(supplyFactory(nullptr,nullptr,104,0)==first.data());
        field<void*>(first.data(),0x2c)=actor.data();destroyObject(nullptr,nullptr,first.data());
        accept(policy(2));sync();assert(qqt_workbook_dispatch::round.transforms.next()!=0);
        supplyObject=second.data();assert(supplyFactory(nullptr,nullptr,101,0)==second.data());
        // A third spontaneous native BOSS-skill item cannot grow the pool.
        supplyObject=replacement.data();assert(!supplyFactory(nullptr,nullptr,104,0));assert(!supplyFactory(nullptr,nullptr,109,0));
        const uint32_t chosen=qqt_workbook_dispatch::round.transforms.next();auto f=transformTarget(3,1,chosen);accept(f);
        auto admitted=f;admitted={};admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;admitted.author=9;admitted.sequence=1;admitted.count=1;admitted.cursor=4;accept(admitted);
        auto& t=delivery.batches[{9,1}].targets[0];assert(t.transformSlot>=0 && delivery.ordinaryDebt.empty());
        t.physical=Physical::Flying;qqt_workbook_dispatch::round.creatingBird=true;supplyObject=replacement.data();assert(supplyFactory(nullptr,nullptr,chosen,0)==replacement.data());qqt_workbook_dispatch::round.creatingBird=false;
        static void* methods[10]{};methods[9]=reinterpret_cast<void*>(&show);field<void**>(replacement.data(),0)=methods;
        deliveryMove(replacement.data(),0,0);assert(deliveryLanding(replacement.data()));
        auto created=f;created.kind=qqt_delivery::Committed;created.outcome=qqt_delivery::Created;created.cursor=5;accept(created);
        assert(qqt_workbook_dispatch::round.transforms.next()==0);
        field<void*>(replacement.data(),0x2c)=actor.data();destroyObject(nullptr,nullptr,replacement.data());
        assert(t.retirement.outcome==qqt_delivery::Consumed && qqt_workbook_dispatch::round.transforms.next()!=0);
        const uint32_t next=qqt_workbook_dispatch::round.transforms.next();destroyObject(nullptr,nullptr,replacement.data());assert(qqt_workbook_dispatch::round.transforms.next()==next);
        auto retired=f;retired.kind=qqt_delivery::Retired;retired.outcome=qqt_delivery::Consumed;retired.cursor=6;accept(retired);
        auto retry=transformTarget(7,2,next);accept(retry);admitted.sequence=2;admitted.cursor=8;accept(admitted);
        auto returned=retry;returned.kind=qqt_delivery::Committed;returned.outcome=qqt_delivery::Returned;returned.cursor=9;accept(returned);assert(qqt_workbook_dispatch::round.transforms.next()==next);
        accept(epoch(10,2,9));sync();assert(qqt_workbook_dispatch::round.transforms.next()==next);
        cancel(game.data());assert(!managedTransformation(next));
    }
    {
        setup();accept(epoch(1,1,4));accept(policy(2));sync();
        std::array<unsigned char,0x80> first{},second{};
        supplyObject=first.data();assert(supplyFactory(nullptr,nullptr,104,0));supplyObject=second.data();assert(supplyFactory(nullptr,nullptr,101,0));
        auto f=transformTarget(3,1,108);accept(f);
        qqt_delivery::Frame admitted;admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;admitted.author=4;admitted.sequence=1;admitted.count=1;admitted.cursor=4;accept(admitted);
        auto& t=delivery.batches[{4,1}].targets[0];assert(t.transformSlot<0 && !delivery.fault);
        auto created=f;created.kind=qqt_delivery::Committed;created.outcome=qqt_delivery::Created;created.cursor=5;accept(created);
        // Peer native collision arrives after the authenticated creation.
        field<void*>(first.data(),0x2c)=actor.data();destroyObject(nullptr,nullptr,first.data());deliveryBindTransformSlots();assert(t.transformSlot>=0);
        auto retired=f;retired.kind=qqt_delivery::Retired;retired.outcome=qqt_delivery::Consumed;retired.cursor=6;accept(retired);
        assert(qqt_workbook_dispatch::round.transforms.next()!=0 && qqt_workbook_dispatch::round.transforms.slots[1].object==second.data());
    }
    std::cout<<"PASS BOSS slots: real factory/destruction wrappers, initial policy delay, duplicate retirement, server journal, landing, collected-vs-destroyed, return retry, migration, peer event reordering\n";
    unsigned one=0,two=0;
    const auto prepareSupply=[](unsigned seed,unsigned ordinary,unsigned due,unsigned cells,bool box) {
        setup();
        auto& r=qqt_workbook_dispatch::round;
        r.itemSeed=seed;r.box=box;
        field<uint32_t>(world(),0x3838)=150000;
        ordinarySupply.assign(ordinary,3);
        bindSupplyVector(static_cast<unsigned char*>(r.dispatcher)+0x230,ordinarySupply);
        for(unsigned i=0;i<due;++i) r.quotas.push_back({2,60000,Status::Pending});
        rebuildDelayed();
        supplyCells.clear();
        for(unsigned i=0;i<cells;++i) supplyCells.push_back((i/15)|((i%15)<<16));
    };
    for(unsigned seed=1;seed<=128;++seed) {
        prepareSupply(seed,10,20,64,false);
        std::array<unsigned char,16> output{};
        assert(selectCells(world(),output.data(),30,{},0x60e400)==output.data());
        const auto& p=qqt_workbook_dispatch::round.producer;
        assert(p.valid && p.ordinary.size()==qqt_overflow_supply::perPass(seed,150000));
        assert(p.delayed.empty());
        assert(p.cells.size()==p.ordinary.size());
        if(p.ordinary.size()==1) ++one; else ++two;
        // Proposing a pass cannot consume either source. Admission owns that.
        assert(field<unsigned>(qqt_workbook_dispatch::round.dispatcher,0x22c)==20);
        uint32_t *first=nullptr,*end=nullptr;
        assert(vectorEntries(static_cast<unsigned char*>(qqt_workbook_dispatch::round.dispatcher)+0x230,first,end));
        assert(end-first==10);
        for(const auto& q:qqt_workbook_dispatch::round.quotas) assert(q.status==Status::Pending);
        // Validate the same packet layout that the real native producer emits.
        std::array<unsigned char,BodySize> body{};
        field<uint32_t>(body.data(),0)=p.time;body[4]=static_cast<unsigned char>(p.ordinary.size());
        body[0x185]=static_cast<unsigned char>(p.delayed.size());
        for(unsigned i=0;i<p.ordinary.size();++i) {
            field<uint32_t>(body.data(),5+i*6)=p.ordinary[i];
            body[9+i*6]=static_cast<unsigned char>(p.cells[i]&0xffff);
            body[10+i*6]=static_cast<unsigned char>(p.cells[i]>>16);
        }
        for(unsigned i=0;i<p.delayed.size();++i) {
            field<uint32_t>(body.data(),0x186+i*8)=p.delayed[i].first;
            field<uint32_t>(body.data(),0x18a+i*8)=p.delayed[i].second;
            body[0x286+i]=static_cast<unsigned char>(p.cells[p.ordinary.size()+i]&0xffff);
            body[0x2a6+i]=static_cast<unsigned char>(p.cells[p.ordinary.size()+i]>>16);
        }
        assert(producerBodyMatches(body.data()));
        std::memset(body.data(),0xff,body.size());assert(boundProducerBody(body.data()));assert(producerBodyMatches(body.data()));
    }
    assert(one && two);
    assert(qqt_overflow_supply::perPass(1,150000)==2);
    assert(qqt_overflow_supply::perPass(123,150000)==1);
    for(unsigned ordinary:{0U,40U,63U,64U}) {
        prepareSupply(1,ordinary,20,64,false);
        std::array<unsigned char,16> output{};
        selectCells(world(),output.data(),int(ordinary+20),{},0x60e3a6);
        const auto& p=qqt_workbook_dispatch::round.producer;
        assert(p.valid && p.ordinary.size()==std::min(ordinary,2U));
        assert(p.delayed.size()==2U-std::min(ordinary,2U));
    }
    // The seven-live box schedule is not wall overflow and keeps its budget.
    prepareSupply(1,0,20,64,true);
    std::array<unsigned char,16> boxOutput{};
    selectCells(world(),boxOutput.data(),20,{},0x60e400);
    assert(qqt_workbook_dispatch::round.producer.delayed.size()==2);
    for(unsigned cells:{0U,1U}) {
        prepareSupply(1,0,20,cells,false);
        std::array<unsigned char,16> output{};
        selectCells(world(),output.data(),20,{},0x60e400);
        assert(qqt_workbook_dispatch::round.producer.delayed.size()==cells);
        assert(field<unsigned>(qqt_workbook_dispatch::round.dispatcher,0x22c)==20);
    }
    std::cout<<"PASS combined 1..2, recycle priority with ordinary 0/10/40/63/64 retained, both native selectors, source retention, packet layout, no-cell retry, box combined budget within seven-live ceiling\n";
    visible=removed=0;
'''


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--compiler', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    spec = importlib.util.spec_from_file_location('existing_delivery_fixture', ROOT / 'scripts/test-evening-native-gameplay-20261012.py')
    fixture = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(fixture)
    source = fixture.DELIVERY_HARNESS.replace("#include <windows.h>", '#include <windows.h>\n#include "native/qqt-features/memory_patch_observer_win32_v2.h"')
    source = source.replace('template<class T> T native(uintptr_t at) {',
                            'struct qqt_fixture_rect {int left,top,width,height;};\n' + STAND_INS + '\n'
                            'template<class T> T native(uintptr_t at) {\n'
                            ' if(at==0x5cc57e) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&removeObject));\n'
                            ' if(at==0x5b8574) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&supplySelect));\n'
                            ' if(at==0x5bd6a1) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&supplyErase));\n'
                            ' if(at==0x40f722) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&supplyNext));')
    source = source.replace('int main() {', 'int main() {\n' + CHECKS)
    cpp = args.output / 'overflow_supply_fixture.cpp'
    exe = args.output / 'overflow_supply_fixture.exe'
    cpp.write_text(source, encoding='utf-8')
    commands = [
        [args.compiler, '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-Wno-unused-function', '-static', '-iquote', ROOT, cpp, '-o', exe, '-lbcrypt'],
        [exe],
    ]
    for i, command in enumerate(commands):
        result = subprocess.run(list(map(str, command)), cwd=ROOT, capture_output=True, timeout=120)
        (args.output / f'{i}.log').write_bytes(result.stdout + result.stderr)
        print((result.stdout + result.stderr).decode(errors='replace'))
        if result.returncode:
            raise SystemExit(result.returncode)


if __name__ == '__main__':
    main()
