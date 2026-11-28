// The native 5f1643 contract is independently executed by the instruction
// harness: (column+1,row)->0, (column,row-1)->1, left->2, down->3.
#define main EarlierCoordinateFixtureNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static unsigned seenFromCol,seenFromRow,seenToCol,seenToRow;
static int QQT_ROUTE_CALL xyFinder(uintptr_t,const unsigned char* from,
                                 const unsigned char* to,real_turn::NativePath* path) {
    seenFromCol=from[0];seenFromRow=from[1];seenToCol=to[0];seenToRow=to[1];
    // Owned rectangular20-column/13-row grid: an accidental transpose can
    // reject a perfectly legal destination in the wide part of the map.
    if(from[0]>=20 || to[0]>=20 || from[1]>=13 || to[1]>=13) return 0;
    const unsigned char d=from[0]<to[0]?0:from[0]>to[0]?2:from[1]>to[1]?1:3;
    path->begin=static_cast<unsigned char*>(std::malloc(3));
    path->begin[0]=from[0];path->begin[1]=from[1];path->begin[2]=d;
    path->end=path->capacity=path->begin+3;return 1;
}
static void axes(int row,int col,int tr,int tc,unsigned char wanted) {
    scenario="native_xy_point_abi";setup(300,140);
    real_turn::testPathfind=reinterpret_cast<uintptr_t>(&xyFinder);
    vtable[1]=real_turn::testPathfind;
    unsigned char result=9;
    need(real_turn::routeDirection(reinterpret_cast<uintptr_t>(npc),row,col,tr,tc,result),
         "verified XY finder was not called");
    need(seenFromCol==unsigned(col) && seenFromRow==unsigned(row) &&
         seenToCol==unsigned(tc) && seenToRow==unsigned(tr),"row/column were transposed at native ABI");
    need(result==wanted,"native world heading was transposed");
}
int main() {
    static_assert(sizeof(void*)==4,"coordinate contract requires x86");
    axes(3,7,3,8,0);axes(3,7,2,7,1);axes(3,7,3,6,2);axes(3,7,4,7,3);
    axes(3,7,3,15,0);axes(11,4,5,4,1);
    std::fprintf(stderr,"ROUTE_COORDINATES checks=%u failures=%u scope=owned_native_xy_abi\n",checks,failures);
    return failures?45:0;
}
