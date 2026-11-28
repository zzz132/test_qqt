#pragma once
#include "activity_pickups.h"

// A presentation/landing queue owned exclusively by authenticated activities.
// It has no pointer to the ordinary dispatcher and never consumes its RNG,
// cooldown, recycled inventory, transformation slots or workbook receipts.
namespace qqt_activity_carrier {
struct Flight {
    qqt_activity_pickups::Batch batch;
    int mapWidth=600;
    uint32_t age=0;
    std::array<bool,32> placed{};
    // Ground batches land on the next tick. Activity carriers cross the map
    // in three seconds without extending the Boss collection window.
    uint32_t duration() const { return batch.ground ? 1 : 3000; }
    int left() const { return -164; }
    int right() const { return mapWidth+164; }
    int x() const { return left()+int(uint64_t(right()-left())*std::min(age,duration())/duration()); }
    int y() const { return int(batch.items.front().row)*40+20-64; }
    unsigned frame() const { return (age/100)%6; }
    uint32_t due(unsigned i) const { return uint32_t((uint64_t(int(batch.items[i].col)*40+20-left())*duration()+unsigned(right()-left())-1)/unsigned(right()-left())); }
};
struct State {
    uint32_t game=0;
    std::vector<Flight> flights;
    void reset(uint32_t id=0) { game=id;flights.clear(); }
    bool reserved(unsigned row,unsigned col) const {
        for(const auto& f:flights)for(unsigned i=0;i<f.batch.items.size();++i)
            if(!f.placed[i]&&f.batch.items[i].row==row&&f.batch.items[i].col==col)return true;
        return false;
    }
    bool enqueue(const qqt_activity_pickups::Batch& b,int worldWidth=600) {
        if(!b.game||b.game!=game||b.items.empty()||b.items.size()>32||flights.size()>=64)return false;
        for(const auto& f:flights)if(f.batch.time==b.time)return false;
        // Separate lanes preserve the actual drop row, rather than drawing one
        // bird at an unrelated average height between widely separated items.
        std::vector<Flight> lanes;
        for(const auto& item:b.items) {
            worldWidth=std::max(worldWidth,(int(item.col)+1)*40);
            auto lane=std::find_if(lanes.begin(),lanes.end(),[&](const Flight& f){return f.batch.items.front().row==item.row;});
            if(lane==lanes.end()) { Flight f;f.batch=b;f.batch.items.clear();f.batch.items.push_back(item);lanes.push_back(f); }
            else lane->batch.items.push_back(item);
        }
        if(flights.size()+lanes.size()>64)return false;
        for(auto& f:lanes){f.mapWidth=worldWidth;flights.push_back(f);}
        return true;
    }
    template<class Create> void advance(uint32_t delta,Create create) {
        for(auto& f:flights) {
            f.age=std::min<uint32_t>(60000,f.age+std::min<uint32_t>(delta,60000));
            for(unsigned i=0;i<f.batch.items.size();++i)
                if(!f.placed[i]&&f.age>=f.due(i))f.placed[i]=create(f.batch.items[i]);
        }
        flights.erase(std::remove_if(flights.begin(),flights.end(),[](const Flight& f) {
            bool done=true;for(unsigned i=0;i<f.batch.items.size();++i)done=done&&f.placed[i];
            return f.age>=f.duration()&&(done||f.age>=f.duration()+2000);
        }),flights.end());
    }
};
inline State state;
}
