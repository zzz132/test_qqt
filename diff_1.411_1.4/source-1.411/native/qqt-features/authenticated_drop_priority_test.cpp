#include <cassert>
#include <cstdio>
#include "activity_pickups.h"

using namespace qqt_activity_pickups;
static bool authorize(uint32_t at,const std::vector<Item>& items,bool ground=true) {
    std::string text="QQTACTDROP"+std::string(ground?"2":"1")+"|77|"+std::to_string(at)+"|";
    std::array<unsigned char,0x286> body{};
    std::memcpy(body.data(),&at,4);body[4]=static_cast<unsigned char>(items.size());
    for(unsigned i=0;i<items.size();++i) {
        if(i)text+=';';
        const auto& item=items[i];
        text+=std::to_string(item.id)+","+std::to_string(item.row)+","+std::to_string(item.col);
        std::memcpy(body.data()+5+6*i,&item.id,4);
        body[9+6*i]=item.row;body[10+6*i]=item.col;
    }
    return acceptNotice(text)&&dispatch(77,body.data());
}
int main() {
    materialsLoaded=true;dynamicMaterials.fill(false);batches.clear();
    assert(authorize(1,{{32005,1,1}},false));
    assert(authorize(2,{{adventureGoldCoinID,2,2},{adventureCoinID,2,3}}));
    assert(authorize(3,{{34990,3,3}}));
    std::vector<uint32_t> actual;
    Batch out;
    for(unsigned priority:{0U,1U,2U})for(bool ground:{true,false})
        while(take(77,out,ground,priority))for(const auto& item:out.items)actual.push_back(item.id);
    assert((actual==std::vector<uint32_t>{34990,34992,34991,32005}));
    assert(!take(77,out,true)&&!take(78,out,true));
    // A mixed exact authorization keeps its original ledger order, while the
    // copy consumed by the renderer is ordered without losing any item.
    batches.clear();
    assert(authorize(4,{{32005,1,1},{34991,1,2},{34990,1,3},{32006,1,4}}));
    assert(take(77,out,true,0)&&out.items.size()==4);
    assert(out.items[0].id==34990&&out.items[1].id==34991&&out.items[2].id==32005&&out.items[3].id==32006);
    assert(batches[0].items[0].id==32005&&batches[0].items[1].id==34991&&batches[0].items[2].id==34990);
    assert(authorize(4,{{32005,1,1},{34991,1,2},{34990,1,3},{32006,1,4}})&&batches.size()==1);
    assert(!take(77,out,true,0));
    // Denominations are not accepted through the unauthorised legacy carrier.
    batches.clear();
    assert(acceptNotice("QQTACTDROP1|77|5|34992,1,1")&&batches.empty());
    assert(acceptNotice("QQTACTDROP3|77|5|short|34992,1,1")&&batches.empty());
    assert(authorize(6,{{34992,1,1}}));
    batches.front().received=GetTickCount()-30001;
    assert(authorize(7,{{34992,2,2}}));
    assert(take(77,out,true,1)&&out.time==7&&out.items[0].row==2);
    assert(!take(77,out,true,1));
    std::puts("PASS: authenticated egg/coin/material priority, exact ledger order, unchanged counts, duplicate/stale isolation, gold carrier denial");
}
