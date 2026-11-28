"""Execute ordinary bird cadence, recycling and landing recovery in x86.
Uses production headers plus explicit native/map stand-ins, never a game.
"""
import argparse,importlib.util,subprocess
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def module(name,path):
 s=importlib.util.spec_from_file_location(name,path);m=importlib.util.module_from_spec(s);s.loader.exec_module(m);return m
NATIVE=r"""
namespace qqt_workbook_dispatch { static bool __stdcall birdCanDrop(const unsigned char* target); }
static bool birdBlocked=false;
static unsigned birdExitTick=1;
static unsigned birdDropTick=0;
static bool birdDropAllowed=false;
static unsigned birdCopies=0,birdStarts=0,birdTicks=0,recoveryAdds=0,recoveryMoves=0;
static void* expectedMap=nullptr;
static void* __thiscall birdOccupancy(void*,int,int){return birdBlocked?reinterpret_cast<void*>(1):nullptr;}
static void __thiscall birdAppend(void* d,uint32_t id){ordinarySupply.push_back(id);bindSupplyVector(static_cast<unsigned char*>(d)+0x230,ordinarySupply);}
static void* __thiscall birdQueue(void* d){return static_cast<unsigned char*>(d)+0x230;}
static void* __thiscall birdClear(void* v,uint32_t*,uint32_t*){ordinarySupply.clear();bindSupplyVector(v,ordinarySupply);return v;}
static void* __thiscall birdErase(void* v,uint32_t* at){
 if(expectedMap && v==static_cast<unsigned char*>(expectedMap)-0xf10+0x3108+0x230){
  ordinarySupply.erase(ordinarySupply.begin()+(at-field<uint32_t*>(v,4)));bindSupplyVector(v,ordinarySupply);return v;
 }
 return supplyErase(v,at);
}
static void __thiscall birdCopy(void* d,int count,const void* targets){++birdCopies;field<int>(d,0x240)=count;std::memcpy(static_cast<unsigned char*>(d)+0x244,targets,unsigned(count)*6);}
static void __thiscall birdStart(void* d){++birdStarts;field<unsigned char>(d,4)=1;}
static void __thiscall birdTick(void* d,int){
 ++birdTicks;
 if(birdDropTick && birdTicks==birdDropTick){
  assert(field<int>(d,0x240)==1);
  birdDropAllowed=qqt_workbook_dispatch::birdCanDrop(static_cast<unsigned char*>(d)+0x244);
 }
 if(!birdDropTick || birdTicks>=birdDropTick) field<int>(d,0x240)=0;
 if(birdTicks==birdExitTick)field<unsigned char>(d,4)=0;
}
static void __thiscall recoveryPosition(void* o,short row,short col){assert(o==supplyObject&&row>=0&&row<13&&col>=0&&col<15);}
static void __thiscall recoveryAdd(void* map,void* o){assert(map==expectedMap&&o==supplyObject);++recoveryAdds;}
static void __thiscall recoveryMove(void* map,void* o,short,short,int ms,int flags){assert(map==expectedMap&&o==supplyObject&&ms==400&&!flags);++recoveryMoves;}
// Recreate the 5E2708 call. The native caller pushes full stack slots after
// writing only AX for each coordinate. The hook pops all five stack slots.
static void __attribute__((naked)) callBirdMove(void*,void*,uint32_t,uint32_t,uintptr_t) {
 __asm__ volatile(
  "pushl %ebp\n\t"
  "movl %esp,%ebp\n\t"
  "pushl $0\n\t"
  "pushl $400\n\t"
  "pushl 20(%ebp)\n\t"
  "pushl 16(%ebp)\n\t"
  "pushl 12(%ebp)\n\t"
  "movl 8(%ebp),%ecx\n\t"
  "call *24(%ebp)\n\t"
  "popl %ebp\n\t"
  "retl");
}
"""
CHECKS=r"""
    {
      qqt_boss_supply::Pool p;p.configure(0x2c9,2,123,true);
      int wallA=0,wallB=0;p.birth(&wallA,104,false);p.birth(&wallB,101,false);
      // Nothing was consumed/destroyed: each new wave must still get a kind.
      std::array<int,16> pickups{};
      for(auto& object:pickups){auto id=p.next();assert(p.allows(id));auto slot=p.reserve(id);assert(slot>=0);assert(p.birth(&object,id,true));p.landed(&object);}
      assert(p.count==18&&p.slots[0].object==&wallA&&p.slots[1].object==&wallB);
      qqt_boss_supply::Pool host,peer;host.configure(0x2c9,1,4,true);peer.configure(0x2c9,1,4,true);
      int h=0,q=0;host.birth(&h,104,false);peer.birth(&q,104,false);host.retire(&h,false);
      assert(host.reserve(104)>=0&&peer.reserve(104)>=0&&host.draw==peer.draw&&host.next()==peer.next());
      p.retire(&wallA,false);p.retire(&wallA,false);assert(p.next()==104);
      int reused=0;auto slot=p.reserve(104);auto old=p.generation(slot);assert(p.birth(&reused,104,true));p.landed(&reused);p.retire(&reused,true);
      auto fresh=p.next();slot=p.reserve(fresh);p.retireFlight(slot,false,old);assert(p.slots[unsigned(slot)].state==qqt_boss_supply::State::Flight);
    }
    const auto repeatPolicy=[](unsigned cursor,unsigned initial=0){qqt_delivery::Frame f;f.kind=qqt_delivery::Supply;f.game=7;f.epoch=1;f.count=uint16_t(initial);f.scene=0x2c9;f.due=30000;f.cursor=cursor;return f;};
    for(unsigned n:{0U,2U,259U})assert(repeatPolicy(2,n).valid());assert(!repeatPolicy(2,260).valid());
    {
      setup();expectedMap=static_cast<unsigned char*>(world())+0xf10;
      accept(epoch(1,1,9));accept(repeatPolicy(2));sync();
      ordinarySupply.clear();bindSupplyVector(static_cast<unsigned char*>(qqt_workbook_dispatch::round.dispatcher)+0x230,ordinarySupply);
      field<uint32_t>(world(),0x3838)=29999;assert(!deliveryReady());
      field<uint32_t>(world(),0x3838)=30000;assert(deliveryReady());assert(ordinarySupply.size()==1);
      assert(qqt_workbook_dispatch::round.transforms.allows(ordinarySupply[0]));
      field<uint32_t>(qqt_workbook_dispatch::round.dispatcher,0x3c4)=30000;
      field<uint32_t>(world(),0x3838)=59999;assert(!deliveryReady());
      field<uint32_t>(world(),0x3838)=60000;assert(deliveryReady());assert(ordinarySupply.size()==1); // no duplicate unsent offer
      clearOfferedTransformation();assert(ordinarySupply.empty());
    }
    // A recycled transformation outranks a random proposal; a pending initial
    // transformation gets the dedicated slot ahead of normal reserve items.
    {
      prepareSupply(1,1,0,3,false);expectedMap=static_cast<unsigned char*>(world())+0xf10;
      auto& r=qqt_workbook_dispatch::round;r.transforms.configure(0x2c9,1,r.itemSeed,true);
      int initial=0;r.transforms.birth(&initial,104,false);r.transforms.retire(&initial,false);
      birdAppend(r.dispatcher,101);birdAppend(r.dispatcher,104);
      prepareTransformation();assert(r.offeredTransform==104&&ordinarySupply.size()==2);
      std::array<unsigned char,16> out{};selectCells(world(),out.data(),2,{},0x60e400);
      assert(r.producer.ordinary.size()==2&&r.producer.ordinary[0]==104&&r.producer.ordinary[1]==3);
      prepareSupply(1,2,0,1,false);expectedMap=static_cast<unsigned char*>(world())+0xf10;
      r.transforms.configure(0x2c9,1,r.itemSeed,true);r.quotas={{104,60000,Status::Pending},{2,60000,Status::Pending}};rebuildDelayed();
      prepareTransformation();assert(!r.offeredTransform);
      selectCells(world(),out.data(),4,{},0x60e400);
      assert(r.producer.ordinary.empty()&&r.producer.delayed.size()==1&&r.producer.delayed[0].first==104);
      assert(r.quotas[0].status==Status::Pending&&ordinarySupply.size()==2);
      // Pending activity landings keep their coordinates; ordinary selection
      // cannot take their cells or consume their independent carrier queue.
      prepareSupply(1,1,0,2,false);expectedMap=static_cast<unsigned char*>(world())+0xf10;
      qqt_activity_pickups::carrierReservation=[](uint32_t,unsigned row,unsigned col){return row==0&&col==0;};
      selectCells(world(),out.data(),1,{},0x60e400);assert(r.producer.cells.size()==1&&r.producer.cells[0]==0x10000);
      qqt_activity_pickups::carrierReservation=nullptr;
    }
    {
      setup();
      auto& r=qqt_workbook_dispatch::round;
      std::array<unsigned char,16> rule{};
      field<int>(rule.data(),8)=4;
      field<void*>(game.data(),0x4ea4)=rule.data();
      field<unsigned>(game.data(),0x18)=1018;
      r.itemSeed=123;
      expectedMap=static_cast<unsigned char*>(world())+0xf10;
      ordinarySupply.clear();
      bindSupplyVector(static_cast<unsigned char*>(r.dispatcher)+0x230,ordinarySupply);
      r.quotas={{6,60000,Status::Pending}};rebuildDelayed();
      accept(epoch(1,1,9));
      qqt_delivery::Frame policy;
      policy.kind=qqt_delivery::Supply;policy.game=7;policy.epoch=1;
      policy.scene=qqt_brawl::Policy;policy.due=30000;policy.cursor=2;accept(policy);sync();
      auto& now=field<uint32_t>(world(),0x3838);
      now=29999;assert(!deliveryReady());
      now=30000;assert(deliveryReady() && ordinarySupply.size()==3);
      const auto firstDraw=ordinarySupply;
      supplyCells.clear();
      std::array<unsigned char,16> cells{};
      selectCells(world(),cells.data(),3,{},0x60e400);
      assert(!r.producer.valid);
      now=30001;assert(!deliveryReady());

      auto offer=[&](unsigned sequence) {
          std::array<unsigned char,BodySize> body{};
          assert(boundProducerBody(body.data()));
          incoming={r.generation,r.wireID,sequence,9,Source::Network,true};incomingBody=body.data();
          deliveryReceive(body.data());
          incoming={};incomingBody=nullptr;
          return delivery.offer;
      };
      now=60000;assert(deliveryReady() && ordinarySupply==firstDraw);
      supplyCells={0};
      selectCells(world(),cells.data(),4,{},0x60e400);
      auto partial=offer(1);
      assert(partial.size()==1 && partial[0].scene==firstDraw[0] && !partial[0].ordinal);
      auto f=partial[0];f.kind=qqt_delivery::Target;f.cursor=3;accept(f);
      qqt_delivery::Frame admitted;
      admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;
      admitted.author=9;admitted.sequence=1;admitted.count=1;admitted.cursor=4;accept(admitted);
      birdBlocked=true;birdStarts=0;
      delivery.haveSent=true;delivery.sentAt=GetTickCount();
      now=60100;deliveryTick(100);
      assert(birdStarts==0 && delivery.batches[f.key()].targets[0].proof.outcome==qqt_delivery::Returned);
      f.kind=qqt_delivery::Committed;f.outcome=qqt_delivery::Returned;f.time=now;f.cursor=5;accept(f);
      birdBlocked=false;
      now=89999;assert(!deliveryReady());
      now=90000;assert(deliveryReady() && ordinarySupply==firstDraw);
      supplyCells={0,1,2,3};
      selectCells(world(),cells.data(),4,{},0x60e400);
      auto retry=offer(2);
      assert(retry.size()==4 && retry[3].scene==6 && retry[3].ordinal==1);
      for(unsigned i=0;i<retry.size();++i) {
          auto t=retry[i];t.kind=qqt_delivery::Target;t.cursor=6+i;accept(t);
      }
      admitted.sequence=2;admitted.count=4;admitted.cursor=10;accept(admitted);
      delivery.haveSent=true;delivery.sentAt=GetTickCount();
      deliveryTick(100);
      assert(birdStarts==1 && field<int>(r.dispatcher,0x240)==4 && !deliveryReady());
      std::cout<<"PASS fixed brawl: no-cell slot, partial return, same three draws plus opening reserve on one next trip\n";
    }
    // An admitted treasure batch can return before the native bird starts.
    {
      setup();
      auto& r=qqt_workbook_dispatch::round;
      std::array<unsigned char,16> rule{};
      field<int>(rule.data(),8)=5;
      field<void*>(game.data(),0x4ea4)=rule.data();
      field<unsigned>(game.data(),0x18)=1112;
      r.itemSeed=123;
      expectedMap=static_cast<unsigned char*>(world())+0xf10;
      ordinarySupply.clear();
      bindSupplyVector(static_cast<unsigned char*>(r.dispatcher)+0x230,ordinarySupply);
      r.quotas={{3,60000,Status::Pending}};rebuildDelayed();
      accept(epoch(1,1,9));sync();
      field<uint32_t>(world(),0x3838)=60000;
      assert(deliveryReady());
      auto first=target(2,1,1,0);first.scene=3;first.due=first.time=60000;accept(first);
      qqt_delivery::Frame admitted;
      admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;
      admitted.author=9;admitted.sequence=1;admitted.count=1;admitted.cursor=3;accept(admitted);
      birdBlocked=true;birdStarts=0;
      delivery.haveSent=true;delivery.sentAt=GetTickCount();
      field<uint32_t>(world(),0x3838)=60080;
      deliveryTick(100);
      assert(birdStarts==0 && delivery.batches[first.key()].targets[0].proof.outcome==qqt_delivery::Returned);
      auto returned=first;
      returned.kind=qqt_delivery::Committed;returned.outcome=qqt_delivery::Returned;returned.time=60080;returned.cursor=4;accept(returned);
      assert(r.quotas[0].status==Status::Pending);

      birdBlocked=false;
      field<uint32_t>(world(),0x3838)=89999;
      assert(!deliveryReady());
      field<uint32_t>(world(),0x3838)=90000;
      assert(deliveryReady());
      supplyCells={0x10000};
      std::array<unsigned char,16> cells{};
      selectCells(world(),cells.data(),1,{},0x60e400);
      std::array<unsigned char,BodySize> body{};
      assert(boundProducerBody(body.data()));
      incoming={r.generation,r.wireID,2,9,Source::Network,true};incomingBody=body.data();
      deliveryReceive(body.data());
      incoming={};incomingBody=nullptr;
      assert(delivery.offer.size()==1);
      auto retry=delivery.offer.front();
      assert(retry.time==90000 && retry.ordinal==first.ordinal && retry.scene==first.scene && retry.col==1);
      retry.kind=qqt_delivery::Target;retry.cursor=5;accept(retry);
      admitted.sequence=2;admitted.cursor=6;accept(admitted);
      delivery.haveSent=true;delivery.sentAt=GetTickCount();
      deliveryTick(100);
      auto& retriedTarget=delivery.batches[retry.key()].targets[0];
      assert(birdStarts==1 && delivery.offer.empty() && retriedTarget.physical==Physical::Flying);
      std::array<unsigned char,0x80> landed{};
      void* methods[10]{};methods[9]=reinterpret_cast<void*>(&show);field<void**>(landed.data(),0)=methods;
      supplyOriginalFactory=&supplyFactoryStub;supplyObject=landed.data();
      birdTicks=visible=0;birdExitTick=1;
      field<uint32_t>(world(),0x3838)=90100;
      deliveryTick(100);assert(retriedTarget.physical==Physical::Falling);
      completeLanding(landed.data());assert(retriedTarget.proof.outcome==qqt_delivery::Created && visible==0);
      auto committed=retry;
      committed.kind=qqt_delivery::Committed;committed.outcome=qqt_delivery::Created;committed.cursor=7;accept(committed);
      assert(retriedTarget.physical==Physical::Visible && r.quotas[0].status==Status::Landed && visible==1);
      supplyOriginalFactory=nullptr;supplyObject=nullptr;
      std::cout<<"PASS treasure: blocked before takeoff, same item retried at the 30-second admission boundary and landed once\n";
    }
    // Execute production flight dispatch, missed-column recovery, actual map
    // insertion ABI, landing proof and server-commit visibility.
     for(unsigned scenario=0;scenario<5;++scenario){
      setup();expectedMap=static_cast<unsigned char*>(world())+0xf10;
      birdBlocked=false;birdCopies=birdStarts=birdTicks=recoveryAdds=recoveryMoves=0;
      birdExitTick=scenario==2?1:3;
      birdDropTick=scenario==1 || scenario>=3 ? 2 : 0;
      birdDropAllowed=false;
      ordinarySupply.clear();bindSupplyVector(static_cast<unsigned char*>(qqt_workbook_dispatch::round.dispatcher)+0x230,ordinarySupply);
      accept(epoch(1,1,9));accept(repeatPolicy(2));sync();
      auto f=target(3,1,1,0);f.ordinal=0;f.due=0;f.scene=104;accept(f);
      qqt_delivery::Frame admitted;admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;admitted.author=9;admitted.sequence=1;admitted.count=1;admitted.cursor=4;accept(admitted);
      std::array<unsigned char,0x80> recovered{};static void* methods[10]{};methods[9]=reinterpret_cast<void*>(&show);field<void**>(recovered.data(),0)=methods;
      supplyOriginalFactory=&supplyFactoryStub;supplyObject=scenario==2?nullptr:recovered.data();
      delivery.haveSent=true;delivery.sentAt=GetTickCount();
      deliveryTick(100);assert(birdStarts==1&&birdCopies==1);
      auto& t=delivery.batches[f.key()].targets[0];assert(t.physical==Physical::Flying);
      birdBlocked=scenario==1 || scenario==3;field<uint32_t>(world(),0x3838)+=100;deliveryTick(100);
      if(scenario!=2){
       auto* dispatcher=qqt_workbook_dispatch::round.dispatcher;
        assert(birdTicks==1&&field<unsigned char>(dispatcher,4)&&field<int>(dispatcher,0x240)==(birdDropTick?1:0));
        assert(t.physical==Physical::Flying&&!t.proof.kind);
        birdBlocked=scenario==1;
       field<uint32_t>(world(),0x3838)+=100;deliveryTick(100);
       assert(birdTicks==2&&field<unsigned char>(dispatcher,4));
        if(scenario==1)assert(!birdDropAllowed&&t.proof.outcome==qqt_delivery::Returned);
        if(scenario>=3){
         assert(birdDropAllowed&&t.physical==Physical::Flying);
         qqt_workbook_dispatch::round.creatingBird=true;
         assert(supplyFactory(nullptr,nullptr,f.scene,1)==recovered.data());
         qqt_workbook_dispatch::round.creatingBird=false;
         moveCreated(expectedMap,nullptr,recovered.data(),f.row,f.col,400,0);
         birdBlocked=scenario==4;
         completeLanding(recovered.data());
         assert(t.proof.outcome==(scenario==4?qqt_delivery::Returned:qqt_delivery::Created));
        }
       field<uint32_t>(world(),0x3838)+=100;deliveryTick(100);
       assert(birdTicks==3&&!field<unsigned char>(dispatcher,4));
      }
      if(scenario==0){
       assert(recoveryAdds==1&&recoveryMoves==1&&t.physical==Physical::Falling);
       completeLanding(recovered.data());assert(t.physical==Physical::Prepared&&t.proof.outcome==qqt_delivery::Created);
       auto committed=f;committed.kind=qqt_delivery::Committed;committed.outcome=qqt_delivery::Created;committed.cursor=5;accept(committed);
       assert(t.physical==Physical::Visible);
       field<uint32_t>(world(),0x3838)+=100;deliveryTick(100);assert(recoveryAdds==1&&birdStarts==1);
      }else if(scenario==3){
        assert(recoveryAdds==0&&t.proof.outcome==qqt_delivery::Created&&birdStarts==1);
        auto committed=f;committed.kind=qqt_delivery::Committed;committed.outcome=qqt_delivery::Created;committed.cursor=5;accept(committed);
        assert(t.physical==Physical::Visible);
      }else{
       assert(recoveryAdds==0&&t.proof.outcome==qqt_delivery::Returned&&!field<unsigned char>(qqt_workbook_dispatch::round.dispatcher,4));
       auto returned=f;returned.kind=qqt_delivery::Committed;returned.outcome=qqt_delivery::Returned;returned.cursor=5;accept(returned);
       assert(qqt_workbook_dispatch::round.transforms.next()==104); // same returned kind, not a fresh roll
      }
    }
     birdDropTick=0;
    for(bool consumed : {false,true}) {
      setup();expectedMap=static_cast<unsigned char*>(world())+0xf10;
      birdBlocked=false;birdStarts=recoveryAdds=visible=0;
      accept(epoch(1,1,4));accept(repeatPolicy(2));sync();assert(!deliveryWriter());
      auto f=target(3,1,1,0);f.ordinal=0;f.due=0;f.scene=104;f.row=2;f.col=3;accept(f);
      qqt_delivery::Frame admitted;admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;admitted.author=4;admitted.sequence=1;admitted.count=1;admitted.cursor=4;accept(admitted);
      auto& t=delivery.batches[f.key()].targets[0];t.physical=Physical::Flying;
      std::array<unsigned char,0x80> first{},duplicate{};
      supplyOriginalFactory=&supplyFactoryStub;supplyObject=first.data();
      qqt_workbook_dispatch::round.creatingBird=true;
      assert(supplyFactory(nullptr,nullptr,f.scene,12)==first.data());
      qqt_workbook_dispatch::round.creatingBird=false;
      deliveryMove(first.data(),f.row,f.col);assert(t.physical==Physical::Falling);
      if(consumed){
       completeLanding(first.data());assert(t.physical==Physical::Prepared);
       field<void*>(first.data(),0x2c)=actor.data();
      }
      destroyObject(nullptr,nullptr,first.data());assert(t.destroyed&&t.consumed==consumed);
      auto committed=f;committed.kind=qqt_delivery::Committed;committed.outcome=qqt_delivery::Created;committed.cursor=5;
      accept(committed);
      supplyObject=duplicate.data();delivery.haveSent=true;delivery.sentAt=GetTickCount();
      deliveryTick(100);
      assert(t.physical==Physical::Destroyed&&t.destroyed&&!t.object);
      assert(birdStarts==0&&recoveryAdds==0&&visible==0);
    }
    std::cout<<"PASS peer deletion before commit: destroyed in flight and consumed before confirmation stay gone\n";
    {
      setup();expectedMap=static_cast<unsigned char*>(world())+0xf10;
      auto& r=qqt_workbook_dispatch::round;
      birdBlocked=false;birdExitTick=1;birdStarts=birdTicks=recoveryAdds=visible=0;
      ordinarySupply.clear();bindSupplyVector(static_cast<unsigned char*>(r.dispatcher)+0x230,ordinarySupply);
      accept(epoch(1,1,9));sync();
      r.quotas.push_back({2,100,Status::Pending});
      auto f=target(2,1,1,0);f.row=2;f.col=3;accept(f);
      qqt_delivery::Frame admitted;admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;admitted.author=9;admitted.sequence=1;admitted.count=1;admitted.cursor=3;accept(admitted);
      auto& t=delivery.batches[f.key()].targets[0];
      delivery.haveSent=true;delivery.sentAt=GetTickCount();
      deliveryTick(100);assert(birdStarts==1&&t.physical==Physical::Flying);
      std::array<unsigned char,0x80> first{},duplicate{};
      static void* methods[10]{};methods[9]=reinterpret_cast<void*>(&show);
      field<void**>(first.data(),0)=field<void**>(duplicate.data(),0)=methods;
      field<uint32_t>(first.data(),0xc)=f.scene;
      supplyObject=first.data();
      callBirdMove(expectedMap,first.data(),0x12340000u|f.row,0x56780000u|f.col,reinterpret_cast<uintptr_t>(&moveCreated));
      field<int>(r.dispatcher,0x240)=0; // native tick removes the target after the callback
      auto committed=f;committed.kind=qqt_delivery::Committed;committed.outcome=qqt_delivery::Created;committed.cursor=4;
      completeLanding(first.data());
      if(t.proof.outcome==qqt_delivery::Created)accept(committed);
      assert(visible==1&&field<unsigned char>(r.dispatcher,4));
      field<void*>(first.data(),0x2c)=actor.data();
      destroyObject(nullptr,nullptr,first.data());
      supplyOriginalFactory=&supplyFactoryStub;supplyObject=duplicate.data();
      field<uint32_t>(world(),0x3838)+=100;deliveryTick(100);
      if(recoveryAdds){
       completeLanding(duplicate.data());accept(committed);
       std::cerr<<"FAIL pickup before bird exit: "<<recoveryAdds<<" fallback adds, "<<visible<<" visible calls\n";
       return 1;
      }
      assert(t.physical==Physical::Destroyed&&t.destroyed&&birdStarts==1&&visible==1);
      supplyOriginalFactory=nullptr;supplyObject=nullptr;
      std::cout<<"PASS x86 native-coordinate slots: pickup before bird exit stays gone\n";
    }
    {
      setup();delivery.enabled=false;
      auto& r=qqt_workbook_dispatch::round;
      expectedMap=static_cast<unsigned char*>(world())+0xf10;
      ordinarySupply.clear();bindSupplyVector(static_cast<unsigned char*>(r.dispatcher)+0x230,ordinarySupply);
      r.active.targets.push_back({});auto& t=r.active.targets.back();
      t.scene=2;t.status=Status::Flying;
      unsigned char target[6]={2,0,0,0,0,0};
      birdCopy(r.dispatcher,1,target);birdStart(r.dispatcher);
       birdBlocked=true;birdTicks=0;birdExitTick=3;birdDropTick=2;
      tickBird(r.dispatcher,nullptr,100);
       assert(birdTicks==1&&field<unsigned char>(r.dispatcher,4)&&field<int>(r.dispatcher,0x240)==1&&ordinarySupply.empty());
       field<uint32_t>(world(),0x3838)+=100;
       tickBird(r.dispatcher,nullptr,100);
       assert(birdTicks==2&&field<unsigned char>(r.dispatcher,4)&&field<int>(r.dispatcher,0x240)==0);
      assert(ordinarySupply.size()==1&&ordinarySupply[0]==2);
      field<uint32_t>(world(),0x3838)+=100;
      tickBird(r.dispatcher,nullptr,100);
       assert(birdTicks==3&&!field<unsigned char>(r.dispatcher,4)&&ordinarySupply.size()==1);
    }
     birdBlocked=false;birdDropTick=0;supplyOriginalFactory=nullptr;supplyObject=nullptr;visible=removed=0;
     std::cout<<"PASS bird column: transient occupancy, blocked and returned, blocked during descent, local return and missed-column recovery\n";
    std::cout<<"PASS periodic bird: 30/60s boundaries, 16 live transformations, recycled priority, initial reserve, one-cell priority, carrier isolation, native missed-column recovery, occupied-cell cancellation, failure return and no duplicate creation\n";
"""
def main():
 p=argparse.ArgumentParser();p.add_argument('--compiler',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args();a.output.mkdir(parents=True,exist_ok=True)
 old=module('overflow_fixture',ROOT/'scripts/test-overflow-item-supply.py');base=module('delivery_fixture',ROOT/'scripts/test-evening-native-gameplay-20261012.py')
 source=base.DELIVERY_HARNESS.replace('#include <windows.h>','#include <windows.h>\n#include "native/qqt-features/memory_patch_observer_win32_v2.h"')
 addresses={0x5cc57e:'removeObject',0x5b8574:'supplySelect',0x5bd6a1:'birdErase',0x40f722:'supplyNext',0x5e2b40:'birdAppend',0x5e2bec:'birdQueue',0x5e2c59:'birdClear',0x5d865c:'birdOccupancy',0x5e24b6:'birdCopy',0x5e24ef:'birdStart',0x5e259d:'birdTick',0x5cce0a:'recoveryPosition',0x5d9a79:'recoveryAdd',0x5d9bbf:'recoveryMove'}
 resolver=''.join(' if(at==0x%x) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&%s));\n'%(address,name) for address,name in addresses.items())
 source=source.replace('template<class T> T native(uintptr_t at) {','struct qqt_fixture_rect {int left,top,width,height;};\n'+old.STAND_INS+NATIVE+'\ntemplate<class T> T native(uintptr_t at) {\n'+resolver)
 source=source.replace('int main() {','int main() {\n'+old.CHECKS+CHECKS)
 cpp=a.output/'periodic_bird_fixture.cpp';exe=a.output/'periodic_bird_fixture.exe';cpp.write_text(source,'utf-8')
 for i,cmd in enumerate([[a.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-Wno-unused-function','-static','-iquote',ROOT,cpp,'-o',exe,'-lbcrypt'],[exe]]):
  r=subprocess.run(list(map(str,cmd)),cwd=ROOT,capture_output=True,timeout=120);(a.output/('%d.log'%i)).write_bytes(r.stdout+r.stderr);print((r.stdout+r.stderr).decode(errors='replace'))
  if r.returncode:raise SystemExit(r.returncode)
if __name__=='__main__':main()
