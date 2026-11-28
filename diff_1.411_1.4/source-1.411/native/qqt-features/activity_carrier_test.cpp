#include <cassert>
#include <cstdio>
#include "activity_carrier.h"
int main(){
 using namespace qqt_activity_carrier;using qqt_activity_pickups::Batch;
 for(bool legacyShort:{false,true}) {
  State s;s.reset(10);Batch b;b.game=10;b.time=100;b.shortFlight=legacyShort;
  b.items={{32005,3,2},{32006,3,12},{32005,8,5}};
  assert(s.enqueue(b,1600)&&!s.enqueue(b,1600));assert(s.flights.size()==2);
  assert(s.reserved(3,2)&&s.reserved(8,5)&&!s.reserved(0,0));
  const auto first=s.flights[0];assert(first.left()==-164&&first.right()==1764&&first.x()==-164);
  assert(first.duration()==3000&&first.y()==3*40+20-64&&s.flights[1].y()==8*40+20-64);
  assert(first.due(0)<first.due(1));unsigned count=0;
  s.advance(first.due(0)-1,[&](const auto&){++count;return true;});assert(count==0);
  s.advance(1,[&](const auto& item){assert(item.row==3&&item.col==2);++count;return true;});assert(count==1);
  assert(s.flights[0].x()>=2*40+20);
  int oldX=s.flights[0].x();s.advance(100,[&](const auto&){++count;return true;});assert(s.flights[0].x()>oldX);
  s.advance(3000,[&](const auto&){++count;return true;});assert(count==3&&s.flights.empty());
  assert(!s.reserved(3,2)&&!s.reserved(8,5));
 }
 State s;s.reset(10);Batch b;b.game=10;b.time=102;b.items={{32005,39,38},{32006,39,39}};
 assert(s.enqueue(b,1600));assert(s.flights[0].right()==1764);
 unsigned attempts=0;s.advance(3000,[&](const auto&){++attempts;return false;});assert(attempts==2);
 s.advance(100,[&](const auto&){++attempts;return true;});assert(attempts==4&&s.flights.empty());
 s.advance(2000,[&](const auto&){assert(false);return true;}); // no regeneration after success
 assert(s.enqueue(b));s.reset(11);s.advance(3000,[&](const auto&){assert(false);return true;});
 assert(!s.enqueue(b));
 State coins;coins.reset(10);Batch money;money.game=10;money.time=200;money.ground=true;
 money.items={{34991,3,2},{34991,4,3}};
 assert(coins.enqueue(money,1600));unsigned coinCount=0;
 coins.advance(1,[&](const auto& item){assert(item.id==34991);++coinCount;return true;});
 assert(coinCount==2&&coins.flights.empty()); // Direct ground loot, no carrier delay.
 std::puts("PASS: full left-to-right map crossing for every source, exact row/column landings, large maps, replay/scene isolation, landing retries");
}
