#include "activity_pickups.h"
#include <cassert>
using namespace qqt_activity_pickups;
static int mode=0,calls=0,pickups=0,landings=0;static std::string identity;
static bool send(int,const char* text){++calls;if(std::strstr(text," pickup ")){++pickups;if(identity.empty())identity=std::string(text).substr(16,32);else assert(identity==std::string(text).substr(16,32));return mode!=2;}++landings;return mode!=1;}
int main(){
 int object; auto attempt=[&](DWORD now){return sendRequest(&object,456,2,34991,100,140,60000,now,59999,&send);};
 mode=1;assert(!attempt(1000));assert(calls==1&&pickups==0);
 mode=2;assert(!attempt(1016));assert(calls==3&&pickups==1);
 mode=0;assert(attempt(1032));assert(landings==2);int before=calls;assert(!attempt(1048)&&calls==before);assert(!attempt(1281)&&calls==before);assert(attempt(1282));
 // Stationary peer waiting on authority: same object/cell/token over five real seconds.
 unsigned successes=0;for(DWORD ms=1298;ms<6300;ms+=16)if(attempt(ms))++successes;
 assert(successes>=18&&successes<=20);
 // No per-frame multiplier: polling 1024 times per second stays time bounded.
 attempts={};identity.clear();calls=pickups=0;unsigned fast=0;for(DWORD ms=1000;ms<6000;++ms)if(attempt(ms))++fast;assert(fast==20);
 // Saturated pickup queue must not flood the successful landing queue.
 attempts={};identity.clear();calls=pickups=landings=0;mode=2;
 for(DWORD ms=1000;ms<2000;++ms)assert(!attempt(ms));
 assert(pickups==1000&&landings==4);
 mode=0;assert(attempt(2000));assert(landings==5);
 before=calls;assert(!attempt(2016)&&calls==before);
 assert(attempt(2250));assert(landings==6);
 // An unavailable landing queue causes no pickup traffic and can recover.
 attempts={};identity.clear();calls=pickups=landings=0;mode=1;
 for(DWORD ms=1000;ms<2000;++ms)assert(!attempt(ms));
 assert(pickups==0);
 mode=0;assert(attempt(2000));assert(pickups==1);
 puts("PASS real activity header: failed landing/pickup retry, bounded landing during saturation, recovery, stable identity, stationary pending, 1024Hz polling");
}
