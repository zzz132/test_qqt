#include "team_steps.h"
#include <cassert>
#include <iostream>
#include <limits>

using QqtTeamSteps::Counter;
static Counter fresh() {
    Counter c;assert(c.Arm(std::string(32,'a'),77,333,1627,{30104}));
    c.Sample(1,2,333,1627,1,0,60,60);return c;
}
int main() {
    {
        auto c=fresh();c.Sample(1,2,333,1627,1,50,100,60);c.Sample(1,2,333,1627,1,100,60,60);
        c.Death(30104,123);auto frozen=c.Report(std::string(32,'a'),30104,123);
        assert(frozen.find(" 1 1 81920 ")!=std::string::npos); // 2 cells, zero net offset
        c.Sample(1,2,333,1627,1,150,260,60);c.Death(30104,123);assert(c.Report(std::string(32,'a'),30104,123)==frozen);
        assert(c.Report(std::string(32,'a'),30104,124).empty());assert(c.Report(std::string(32,'b'),30104,123).empty());
    }
    {
        auto c=fresh();c.Sample(1,2,333,1627,1,50,259.999,60);c.Death(30104,1);
        assert(c.cuts[0].distance==204799); // fractions retained, rounded up only once
        auto exact=fresh();exact.Sample(1,2,333,1627,1,50,260,60);exact.Death(30104,1);assert(exact.cuts[0].distance==QqtTeamSteps::ThresholdQ);
        auto over=fresh();over.Sample(1,2,333,1627,1,50,1260,60);over.Death(30104,1);assert(over.cuts[0].distance==QqtTeamSteps::ThresholdQ);
    }
    for(int variant=0;variant<6;++variant) {
        auto c=fresh();
        if(variant==0)c.Sample(1,2,333,1627,1,200,60,60);
        if(variant==1)c.Sample(1,3,333,1627,1,50,60,60);
        if(variant==2)c.Sample(1,2,333,1627,2,50,60,60);
        if(variant==3)c.Sample(1,2,333,1627,1,50,std::numeric_limits<double>::quiet_NaN(),60);
        if(variant==4){c.Sample(1,2,333,1627,1,50,60,60);c.Sample(1,2,333,1627,1,40,60,60);}
        if(variant==5){c=Counter{};assert(c.Arm(std::string(32,'a'),77,333,1627,{30104}));c.Sample(1,2,333,1627,1,50,60,60);}
        c.Death(30104,1);assert(!c.cuts[0].valid);
    }
    {
        auto c=fresh();c.Death(31001,1);assert(!c.cuts[0].used);
        assert(c.Arm(std::string(32,'a'),77,333,1627,{30104}));assert(c.started); // duplicate arm cannot reset
        assert(!c.Arm(std::string(32,'a'),77,334,1627,{30104}));
        assert(c.Arm(std::string(32,'b'),77,334,1626,{30104}));assert(!c.started);
        c.Sample(1,2,333,1627,1,0,60,60);c.Death(30104,1);assert(!c.cuts[0].valid);
    }
    {
        auto c=fresh();for(unsigned i=0;i<32;++i)c.Death(30104,i);auto first=c.cuts[0];c.Death(30104,33);assert(!c.valid);assert(c.cuts[0].death==first.death);
        QqtTeamSteps::Control("QQT_TEAM_STEPS|ARM|"+std::string(32,'a')+"|77|333|1627|30104");assert(QqtTeamSteps::Armed());
        QqtTeamSteps::Control("QQT_TEAM_STEPS|ARM|"+std::string(32,'b')+"|77|4294967296|1627|30104");assert(QqtTeamSteps::counter.nonce==std::string(32,'a'));
        QqtTeamSteps::Reset();assert(!QqtTeamSteps::Armed());
    }
    std::cout<<"team_steps: 10 groups PASS (synthetic counter, not a running game)\n";
}
