#pragma once
#include <algorithm>
#include <map>
#include <tuple>
#include <utility>
#include <cstddef>
#include <cstdint>
#include <vector>

namespace qqt_self_placed_fields {
class State {
    struct Entry {
        uint16_t owner;
        int row, col;
        uint32_t item, tick;
        const void* object;
    };
    const void* game_ = nullptr;
    uint32_t wire_ = 0;
    std::vector<Entry> entries_;
    std::map<uint16_t,std::pair<int,int>> cells_;
    std::map<std::tuple<uint16_t,int,int>,uint32_t> departed_;
    // One retirement watermark per occupied cell and field type suffices to
    // discard repeated confirmations without keeping a per-drop history.
    std::map<std::tuple<int,int,uint32_t>,uint32_t> retired_;
    void retire(const Entry& entry) {
        auto result = retired_.try_emplace({entry.row,entry.col,entry.item},entry.tick);
        if (int32_t(entry.tick - result.first->second) > 0) result.first->second = entry.tick;
    }
    static uint32_t be(const unsigned char* p, unsigned n) {
        uint32_t value = 0;
        while (n--) value = (value << 8) | *p++;
        return value;
    }
public:
    void scene(const void* game, uint32_t wire) {
        if (game_ != game || wire_ != wire) {
            entries_.clear();
            retired_.clear();
            cells_.clear();
            departed_.clear();
        }
        game_ = game;
        wire_ = wire;
    }
    void observe(uint32_t schema, const unsigned char* body, size_t length) {
        if (!game_ || schema != 0xfb0 || !body || length != 30) return;
        const auto owner = static_cast<uint16_t>(be(body,2));
        const auto tick = be(body+2,4), item = be(body+6,4);
        if (!owner || owner >= 20000 || (item != 42 && item != 43)) return;
        const int row = be(body+12,2)/40, col = be(body+10,2)/40;
        if (row >= 256 || col >= 256) return;
        unsigned inCell = 0;
        for (auto iter = entries_.begin(); iter != entries_.end(); ++iter) {
            const auto& entry = *iter;
            if (entry.row == row && entry.col == col) ++inCell;
            if (entry.row == row && entry.col == col && entry.item == item && entry.tick == tick) {
                if (entry.owner != owner) {
                    retire(entry);
                    entries_.erase(iter);
                }
                return;
            }
        }
        const auto left = departed_.find({owner,row,col});
        const bool active = left == departed_.end() || int32_t(left->second - tick) < 0;
        const auto prior = retired_.find({row,col,item});
        if (active && inCell < 64 && (prior == retired_.end() || int32_t(tick - prior->second) > 0))
            entries_.push_back({owner,row,col,item,tick,nullptr});
    }
    void walk(uint16_t owner, int row, int col, uint32_t now = 0) {
        if (!owner || owner >= 20000 || row < 0 || row >= 256 || col < 0 || col >= 256) return;
        auto inserted = cells_.try_emplace(owner,row,col);
        auto location = inserted.first;
        if (!inserted.second && location->second == std::make_pair(row,col)) return;
        const auto previous = location->second;
        if (previous != std::make_pair(row,col)) {
            departed_[{owner,previous.first,previous.second}] = now;
            location->second = {row,col};
        }
        entries_.erase(std::remove_if(entries_.begin(),entries_.end(),[&](const Entry& entry) {
            if (entry.owner != owner || (entry.row == row && entry.col == col)) return false;
            retire(entry);
            return true;
        }),entries_.end());
    }
    void removed(const void* object) {
        if (!object) return;
        entries_.erase(std::remove_if(entries_.begin(),entries_.end(),[&](const Entry& entry) {
            if (entry.object != object) return false;
            retire(entry);
            return true;
        }),entries_.end());
    }
    bool blocks(uint16_t owner, int row, int col, uint32_t item, uint32_t tick, const void* object) {
        if (!object || (item != 42 && item != 43)) return false;
        for (auto& entry : entries_)
            if (entry.owner == owner && entry.row == row && entry.col == col &&
                entry.tick == tick && entry.item == item) {
                if (!entry.object) entry.object = object;
                return entry.object == object;
            }
        return false;
    }
};
}
