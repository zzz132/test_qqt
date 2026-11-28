#pragma once
#include <array>
#include <cstdint>

// Test-only fingerprints of supplied samples. No inference from wall
// contact, keyboard cadence, position, or server packet timing.
namespace QqtTabSampleTest {
struct Bytes {
    std::array<uint8_t,6> shoot{0x0f,0x84,0xba,2,0,0};
    std::array<uint8_t,6> gate{1,0x8b,0xcf,0xff,0x50,0x1c};
    std::array<uint8_t,2> wall{0x32,0xc0}, branch{0x74,0x4e};
    bool knownDinputWall=false;
};
struct Detector {
    uint32_t stage=0, aAt=0, bAt=0, lastReport=0;
    uint16_t player=0;
    bool a=false,b=false,reported=false;
    unsigned Observe(const Bytes& v,uint32_t wire,uint16_t actor,uint32_t now,bool supported) {
        if(!supported || !wire || !actor || actor>=20000) { *this=Detector{};return 0; }
        if(stage!=wire || player!=actor) { *this=Detector{};stage=wire;player=actor; }
        const Bytes normal;
        const bool aShoot=v.shoot==std::array<uint8_t,6>{0xeb,4,0x90,0x90,0x90,0x90};
        const bool bShoot=v.shoot==std::array<uint8_t,6>{0x0f,0x85,0xba,2,0,0} &&
            v.gate==std::array<uint8_t,6>{0,0x8b,0xcf,0xff,0x50,0x1c};
        const bool aWall=v.wall==std::array<uint8_t,2>{0x2c,2} && v.branch==std::array<uint8_t,2>{0x75,0x4e};
        const bool bWall=v.wall==std::array<uint8_t,2>{0x32,0xc1} && v.branch==normal.branch;
        if(aShoot && v.gate==normal.gate && v.wall==normal.wall && v.branch==normal.branch) { a=true;aAt=now; }
        if(bShoot && v.wall==normal.wall && v.branch==normal.branch) { b=true;bAt=now; }
        const unsigned hit=v.knownDinputWall?3:((v.shoot==normal.shoot && v.gate==normal.gate) ?
            ((a && now-aAt<=750 && aWall)?1:((b && now-bAt<=750 && bWall)?2:0)):0);
        if(!aShoot && !bShoot && !(v.shoot==normal.shoot && v.gate==normal.gate &&
            ((v.wall==normal.wall && v.branch==normal.branch)||aWall||bWall))) {a=false;b=false;}
        if(!hit || (reported && now-lastReport<15000)) return 0;
        a=b=false;reported=true;lastReport=now;return hit;
    }
};
}
