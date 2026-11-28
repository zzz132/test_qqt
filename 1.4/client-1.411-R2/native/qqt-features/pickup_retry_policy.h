#pragma once
#include <cstdint>

namespace QqtPickupRetryPolicy {
// Reviewed pickups from sceneelement/catalog.go and the current competitive
// wall tables. These are scene IDs: unused electric-net/banana/glue pickups
// are 21/23/25, while their deployed fields are 41/42/43. Projectile IDs and
// unresolved special factory objects are deliberately absent.
inline bool nativePickup(uint32_t id) {
    if((id>=1&&id<=8)||(id>=81&&id<=89)||id==93||id==94||
       (id>=150&&id<=152))return true;
    switch(id) {
    case 21: case 23: case 24: case 25: case 26: case 27: case 28:
    case 47: case 61: case 62:
    case 101: case 104: case 107: case 108: case 109: case 110: case 114: case 115:
        return true;
    default: break;
    }
    // The retail factory routes these ranges to inventory/egg/card pickup
    // classes. Native eligibility and server authorization still decide
    // whether the actual item can be collected.
    return (id>=402&&id<=1000)||(id>=9001&&id<=9010)||
        (id>=24001&&id<=24499)||(id>=25001&&id<=29000)||(id>=30001&&id<=31999);
}
}
