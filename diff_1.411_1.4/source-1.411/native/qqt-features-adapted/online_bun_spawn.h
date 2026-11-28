#pragma once
#include <cstdint>
#include <cstring>

namespace qqt_online_bun {
struct Cell { uint16_t row, col; };
struct Layout {
    unsigned count = 0, countA = 0, countB = 0;
    uint8_t teamA = 0, teamB = 0;
};
struct Plan : Layout {
    Cell cells[8] = {}, reserved[16] = {};
    unsigned reservedCount = 0;
};
inline uint16_t read16(const uint8_t* p) { uint16_t v; std::memcpy(&v,p,2);return v; }
inline uint32_t read32(const uint8_t* p) { uint32_t v; std::memcpy(&v,p,4);return v; }
inline bool same(Cell a, Cell b) { return a.row == b.row && a.col == b.col; }

// Packed decoded GAME_BEGIN rows; never pass network bytes to these helpers.
inline bool layout(const void* begin, Layout& out) {
    if (!begin) return false;
    const auto* b=static_cast<const uint8_t*>(begin);
    Layout next;next.count=b[0x12];
    if (next.count<2 || next.count>8) return false;
    uint16_t ids[8] = {};
    for (unsigned i=0;i<next.count;++i) {
        const auto* row=b+0x13+i*0x49;
        ids[i]=read16(row);
        if (!ids[i] || !row[3] || row[3]>8) return false;
        for (unsigned j=0;j<i;++j) if (ids[j]==ids[i]) return false;
        if (!next.teamA) next.teamA=row[3];
        if (row[3]==next.teamA) ++next.countA;
        else {
            if (!next.teamB) next.teamB=row[3];
            if (row[3]!=next.teamB) return false;
            ++next.countB;
        }
    }
    if (!next.teamB || !next.countA || !next.countB) return false;
    out=next;return true;
}

// Client 0x40F722 -> 0x4522F0: three wrapping LCG steps per result.
// Both camp samplers independently copy map+0x36A8 before their first draw.
inline uint32_t random(uint32_t& state) {
    const uint32_t a=state*0x41c64e6dU+0x3039U;
    const uint32_t b=a*0x41c64e6dU+0x3039U;
    state=b*0x41c64e6dU+0x3039U;
    return ((((a>>16)%0x800U)<<10)^((b>>16)%0x400U))<<10 ^ ((state>>16)%0x400U);
}
inline void select(const Cell* source,unsigned size,unsigned count,uint32_t seed,Cell* out) {
    Cell pool[8];std::memcpy(pool,source,size*sizeof(Cell));
    for (unsigned i=0;i<count;++i) {
        const unsigned chosen=random(seed)%size;
        out[i]=pool[chosen];pool[chosen]=pool[--size];
    }
}
inline bool makePlan(const void* begin,const void* map,Plan& out) {
    Layout teams;
    if (!map || !layout(begin,teams)) return false;
    const auto* m=static_cast<const uint8_t*>(map);
    if (read32(m+0x24)!=3) return false;
    const unsigned a=read32(m+0x363c),b=read32(m+0x3660);
    if (!a || a>8 || !b || b>8 || teams.count>a+b) return false;
    Cell original[16],selectedA[8],selectedB[8];
    std::memcpy(original,m+0x3640,a*sizeof(Cell));
    std::memcpy(original+a,m+0x3664,b*sizeof(Cell));
    for (unsigned i=0;i<a+b;++i) {
        if (original[i].row>255 || original[i].col>255) return false;
        for (unsigned j=0;j<i;++j) if (same(original[i],original[j])) return false;
    }
    Plan next;static_cast<Layout&>(next)=teams;
    const unsigned ownA=teams.countA<a?teams.countA:a;
    const unsigned ownB=teams.countB<b?teams.countB:b;
    select(original,a,ownA,read32(m+0x36a8),selectedA);
    select(original+a,b,ownB,read32(m+0x36a8),selectedB);
    // Borrow only unused real cells when a small map has fewer cells in
    // one camp than that team's population. The original camp/respawn
    // vectors remain unchanged after initial construction.
    Cell unused[8];unsigned unusedCount=0;
    if (ownA<teams.countA) {
        for (unsigned i=0;i<b;++i) {
            bool taken=false;for (unsigned j=0;j<ownB;++j) if (same(original[a+i],selectedB[j])) taken=true;
            if (!taken) unused[unusedCount++]=original[a+i];
        }
        if (teams.countA-ownA>unusedCount) return false;
        select(unused,unusedCount,teams.countA-ownA,read32(m+0x36a8),selectedA+ownA);
    }
    if (ownB<teams.countB) {
        unusedCount=0;
        for (unsigned i=0;i<a;++i) {
            bool taken=false;for (unsigned j=0;j<ownA;++j) if (same(original[i],selectedA[j])) taken=true;
            if (!taken) unused[unusedCount++]=original[i];
        }
        if (teams.countB-ownB>unusedCount) return false;
        select(unused,unusedCount,teams.countB-ownB,read32(m+0x36a8),selectedB+ownB);
    }
    unsigned indexA=0,indexB=0;
    const auto* wire=static_cast<const uint8_t*>(begin);
    for (unsigned i=0;i<teams.count;++i)
        next.cells[i]=wire[0x16+i*0x49]==teams.teamA?selectedA[indexA++]:selectedB[indexB++];
    // Preserve the original team's reserved-cell order and deduplication:
    // selected A, selected B, then the remaining original A/B cells.
    for (unsigned i=0;i<teams.countA;++i) next.reserved[next.reservedCount++]=selectedA[i];
    for (unsigned i=0;i<teams.countB;++i) next.reserved[next.reservedCount++]=selectedB[i];
    for (unsigned i=0;i<a+b;++i) {
        bool found=false;
        for (unsigned j=0;j<next.reservedCount;++j) if (same(original[i],next.reserved[j])) found=true;
        if (!found) next.reserved[next.reservedCount++]=original[i];
    }
    out=next;return true;
}
} // namespace qqt_online_bun
