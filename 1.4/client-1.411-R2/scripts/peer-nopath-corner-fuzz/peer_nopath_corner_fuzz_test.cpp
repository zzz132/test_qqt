// Bounded offline geometry fuzz for the peer NoPath corner continuation V2
// (peer-nopath-corner-fuzz-20261114).
//
// Scope: this harness compiles the real turn_receive.cpp / turn_draw.cpp /
// turn_predict.cpp / turn_autonomy.h product path from the tree given by -I.
// The native 64Hz tick, native pose advance, pathfinder and region-prepare
// entries are owned stand-ins. It is NOT a game, packet, map-collision,
// network or dual-client acceptance; no Client.exe and no real actor memory
// are involved.
//
// The independent wall oracle below uses only exact integer segment-vs-closed
// grid-cell rectangle math. It deliberately does not call the product's
// autonomyFrameSegment / chaseSegmentOpen / chaseFrameSegmentOpen helpers to
// decide whether the product is safe.
//
// The oracle checks, for every real kind1 draw chord:
//   * the private Q10 chord (previous published Q10 -> current Q10), and
//   * the actual integer pixel chord (previous visible integer -> current),
//     including half-pixel ties, grid edges/corners, L legs in one draw and
//     rounded endpoints.
// Any touched cell must be inside the rectangular stand-in region and not a
// solid stand-in obstacle. The oracle is intentionally stricter than a
// sampling wall test: closed cell rectangles mean that touching a grid edge
// or corner incident to a solid cell counts as contact.
//
// A deterministic witness case is always run first. It is a legal vertical-
// first L whose direct diagonal would cut a blocked corner. The V2 product
// stops at the waypoint; a temporary audit-only mutation (direct dual-axis
// target or removing the last-published chord proof) must fail this same
// witness, which proves the oracle can catch those regressions.
//
// Bounded: --cases, --max-failures and --time-limit-ms stop the run. Default
// 220 cases / 5 failures / 120000 ms. Raw logs and mutated headers live only
// under the task audit directory selected by the runner.

#define main HistoricalAnchorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main

#include <algorithm>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <chrono>
#include <string>

static const int kCols=40,kRows=40,kCellPx=40;
static const int kCellQ=kCellPx*real_turn::Q;

static int regionMinCol=8,regionMaxCol=15,regionMinRow=8,regionMaxRow=15;
static unsigned char fuzzRegionBytes[12]={8,8,0,15,8,0,15,15,0,8,15,0};
static unsigned char preparedRegion[64];
static bool obstacle[kRows][kCols];
static unsigned finderCalls,finderAllocations,finderReleases;
static unsigned testChecks,testFailures;
static unsigned maxFailures=5;
static uint64_t baseSeed=20261114;
static bool witnessOnly=false;
static char firstFailure[1024];

// Coverage is derived only from the public AutonomyEntry fields exposed by the
// product header. It is not a claim about real-engine pathfinder cost.
struct Coverage {
    unsigned positiveFrames,qualifiedFrames,dualAxisFrames,lWaypointFrames,localRouteFrames,budget64Frames,maxFinderCalls;
};
static Coverage totalCoverage;
static unsigned generatedCases,executedCases,generatedCategory[4],executedCategory[4];
static unsigned long long totalFinderCalls,totalFinderAllocations,totalFinderReleases,totalKind1Draws,totalDuplicateDraws;
static uintptr_t fuzzFinder[10];
static unsigned kind1Draws,duplicateDraws,nativeAloneOutside30,movedWhileAlreadyOutside,internalMoveEvents,rollbackEvents;

static void mergeCoverage(Coverage& dst,const Coverage& src) {
    dst.positiveFrames+=src.positiveFrames;dst.qualifiedFrames+=src.qualifiedFrames;
    dst.dualAxisFrames+=src.dualAxisFrames;dst.lWaypointFrames+=src.lWaypointFrames;
    dst.localRouteFrames+=src.localRouteFrames;dst.budget64Frames+=src.budget64Frames;
    if(src.maxFinderCalls>dst.maxFinderCalls) dst.maxFinderCalls=src.maxFinderCalls;
}

static uint64_t splitmix64(uint64_t& state) {
    uint64_t z=(state+=0x9e3779b97f4a7c15ULL);
    z=(z^(z>>30))*0xbf58476d1ce4e5b9ULL;
    z=(z^(z>>27))*0x94d049bb133111ebULL;
    return z^(z>>31);
}
struct Rng {
    uint64_t state;
    explicit Rng(uint64_t seed):state(seed) {}
    uint64_t next() {return splitmix64(state);}
    unsigned below(unsigned n) {return n?static_cast<unsigned>(next()%n):0;}
};

static bool regionAllow(int row,int col) {
    return row>=0 && row<kRows && col>=0 && col<kCols &&
        row>=regionMinRow && row<=regionMaxRow && col>=regionMinCol && col<=regionMaxCol &&
        !obstacle[row][col];
}
// Independent environment predicate for the oracle. It intentionally does not
// call regionAllow (the finder stand-in) or any product helper.
static bool oracleCellAllowed(int row,int col) {
    return row>=0 && row<kRows && col>=0 && col<kCols &&
        row>=regionMinRow && row<=regionMaxRow && col>=regionMinCol && col<=regionMaxCol &&
        !obstacle[row][col];
}
static int oracleFloorDiv(long long value,long long divisor) {
    long long q=value/divisor;
    if(value%divisor && ((value<0)!=(divisor<0))) --q;
    return static_cast<int>(q);
}
// Owned stand-in for the verified native finder. Point ABI is (column,row);
// directions are world right=0, up=1, left=2, down=3. It returns only the
// first edge of a BFS route, matching the product's path.begin[2] contract.
static int QQT_ROUTE_CALL ownedFinder(uintptr_t,const unsigned char* from,
                                      const unsigned char* to,real_turn::NativePath* path) {
    ++finderCalls;
    const int fromCol=from[0],fromRow=from[1],toCol=to[0],toRow=to[1];
    if(fromCol<0 || fromCol>=kCols || fromRow<0 || fromRow>=kRows ||
       toCol<0 || toCol>=kCols || toRow<0 || toRow>=kRows) return 0;
    if(!regionAllow(fromRow,fromCol) || !regionAllow(toRow,toCol)) return 0;
    if(fromCol==toCol && fromRow==toRow) return 0;
    int queue[kRows*kCols];unsigned char first[kRows*kCols]={};bool seen[kRows*kCols]={};
    unsigned head=0,tail=0;
    const int start=fromRow*kCols+fromCol,target=toRow*kCols+toCol;
    queue[tail++]=start;seen[start]=true;
    const int dr[]={0,-1,0,1},dc[]={1,0,-1,0};
    while(head<tail) {
        const int at=queue[head++],row=at/kCols,col=at%kCols;
        for(unsigned char direction=0;direction<4;++direction) {
            const int nextRow=row+dr[direction],nextCol=col+dc[direction];
            if(!regionAllow(nextRow,nextCol)) continue;
            const int next=nextRow*kCols+nextCol;
            if(seen[next]) continue;
            seen[next]=true;
            first[next]=at==start?direction:first[at];
            queue[tail++]=next;
            if(next==target) {
                path->begin=static_cast<unsigned char*>(std::malloc(3));
                if(!path->begin) return 0;
                ++finderAllocations;
                path->begin[0]=from[0];path->begin[1]=from[1];path->begin[2]=first[next];
                path->end=path->capacity=path->begin+3;return 1;
            }
        }
    }
    return 0;
}
static void __cdecl ownedFree(void* p) {if(p) ++finderReleases;std::free(p);}
// Owned stand-in for 5f0c8a. It copies the source polygon into finder+0x14.
static void QQT_ROUTE_CALL prepareRegionStandIn(uintptr_t object,const real_turn::NativePath* source) {
    auto& output=real_turn::field<real_turn::NativePath>(object,0x14);
    unsigned length=source->begin?unsigned(source->end-source->begin):0;
    if(length && length<=sizeof preparedRegion) std::memcpy(preparedRegion,source->begin,length);
    else if(!length) {
        const unsigned char gateRectangle[12]={0,0,0,39,0,0,39,39,0,0,39,0};
        std::memcpy(preparedRegion,gateRectangle,sizeof gateRectangle);length=12;
    } else length=0;
    output={};output.begin=preparedRegion;output.end=output.capacity=preparedRegion+length;
}
static void setRegion(int minCol,int maxCol,int minRow,int maxRow) {
    regionMinCol=minCol;regionMaxCol=maxCol;regionMinRow=minRow;regionMaxRow=maxRow;
    const unsigned char rectangle[12]={static_cast<unsigned char>(minCol),static_cast<unsigned char>(minRow),0,
        static_cast<unsigned char>(maxCol),static_cast<unsigned char>(minRow),0,
        static_cast<unsigned char>(maxCol),static_cast<unsigned char>(maxRow),0,
        static_cast<unsigned char>(minCol),static_cast<unsigned char>(maxRow),0};
    std::memcpy(fuzzRegionBytes,rectangle,sizeof rectangle);
}
static uintptr_t gameObject() {return reinterpret_cast<uintptr_t>(game);}
static void wire() {
    std::memset(preparedRegion,0,sizeof preparedRegion);
    finderCalls=finderAllocations=finderReleases=0;
    real_turn::testPathfind=reinterpret_cast<uintptr_t>(&ownedFinder);
    real_turn::testPathFree=reinterpret_cast<uintptr_t>(&ownedFree);
    real_turn::testPrepareRegion=reinterpret_cast<uintptr_t>(&prepareRegionStandIn);
    real_turn::testMapColumns=real_turn::testMapRows=40;
    vtable[1]=reinterpret_cast<uintptr_t>(&ownedFinder);
    std::memset(fuzzFinder,0,sizeof fuzzFinder);
    fuzzFinder[0]=reinterpret_cast<uintptr_t>(vtable);
    f<uintptr_t>(fuzzFinder,0x24)=gameObject()+0x1310;
    f<uintptr_t>(npc,0x8f8)=reinterpret_cast<uintptr_t>(fuzzFinder);
    auto& region=f<real_turn::NativePath>(npc,0x91c);
    region.begin=fuzzRegionBytes;region.end=region.capacity=fuzzRegionBytes+sizeof fuzzRegionBytes;
}
static void QQT_ROUTE_CALL holdNative(uintptr_t,int) {}
// The native pose is advanced by the owned stand-in before this entry. This
// entry only models the native secondary tick's clock/serial churn.
static void QQT_ROUTE_CALL nativeScriptTick(uintptr_t controller,int elapsed) {
    ++nativeAdvances;
    real_turn::field<unsigned>(controller,0x38)+=elapsed;
    real_turn::field<unsigned>(controller,0x3c)+=1;
    syncSprite();
}
static real_turn::Track* ownTrack() {
    for(auto& t:real_turn::state().tracks) if(t.entity==reinterpret_cast<uintptr_t>(npc)) return &t;
    return nullptr;
}
static real_turn::AutonomyEntry* privateEntry() {
    auto* t=ownTrack();
    return t?&real_turn::autonomyFor(*t):nullptr;
}

struct Leg {double vx,vy;unsigned ms;};
enum Category {Normal=0,WallSolid=1,Stopped=2,Native44=3};
struct FuzzCase {
    uint64_t seed;
    unsigned index;
    Category category;
    int minCol,maxCol,minRow,maxRow;
    bool obstacles[kRows][kCols];
    int startRow,startCol;
    int offsetQX,offsetQY;
    double residualX,residualY;
    double nativeStartX,nativeStartY;
    Leg legs[8];
    unsigned legCount;
    unsigned drawRate;
    unsigned simTicks;
    unsigned stopTick;
    unsigned native44Tick;
    unsigned firstSolidTick;
    unsigned endTime;
    int playerCol,playerRow;
    bool expectNativeAway;
    char label[160];
};
struct NativeState {
    double x,y;
    unsigned leg,elapsed,ticks,solidTicks;
    bool stopped;
};

static bool stepNative(const FuzzCase& c,NativeState& state,unsigned dt,bool allowSolid,unsigned& firstSolid) {
    if(state.stopped) return false;
    const NativeState before=state;
    unsigned remain=dt;
    while(remain>0 && state.leg<c.legCount) {
        const Leg& leg=c.legs[state.leg];
        const unsigned left=leg.ms-state.elapsed;
        const unsigned use=std::min(remain,left);
        state.x+=leg.vx*static_cast<double>(use)/1000.0;
        state.y+=leg.vy*static_cast<double>(use)/1000.0;
        state.elapsed+=use;remain-=use;
        if(state.elapsed==leg.ms) {++state.leg;state.elapsed=0;}
    }
    ++state.ticks;
    if(state.leg>=c.legCount) state.stopped=true;
    const int row=oracleFloorDiv(static_cast<long long>(std::floor(state.y)),kCellPx);
    const int col=oracleFloorDiv(static_cast<long long>(std::floor(state.x)),kCellPx);
    const bool solid=!oracleCellAllowed(row,col);
    if(!allowSolid && solid) {
        state.x=before.x;state.y=before.y;state.leg=before.leg;state.elapsed=before.elapsed;
        state.stopped=true;return false;
    }
    if(allowSolid && solid) {
        if(!state.solidTicks) firstSolid=state.ticks;
        ++state.solidTicks;
        if(state.solidTicks>=4) state.stopped=true;
    } else state.solidTicks=0;
    return true;
}
static NativeState initialState(const FuzzCase& c) {
    NativeState s={};s.x=c.nativeStartX;s.y=c.nativeStartY;return s;
}
static bool simulateCase(const FuzzCase& c,unsigned maxTicks,unsigned& ticks,unsigned& distance,
                         unsigned& maxLeg,unsigned& firstSolid) {
    NativeState state=initialState(c);
    const bool allowSolid=c.category==WallSolid;
    unsigned previousTime=0;
    ticks=0;firstSolid=0;maxLeg=0;
    for(unsigned k=1;k<=maxTicks;++k) {
        const unsigned now=static_cast<unsigned>((static_cast<uint64_t>(k)*1000)/64);
        const unsigned dt=now-previousTime;previousTime=now;
        stepNative(c,state,dt,allowSolid,firstSolid);
        if(state.leg>maxLeg) maxLeg=state.leg;
        ticks=k;
        if(state.stopped) break;
    }
    const double dx=state.x-c.nativeStartX,dy=state.y-c.nativeStartY;
    distance=static_cast<unsigned>(std::floor(std::sqrt(dx*dx+dy*dy)+0.5));
    return !state.stopped || ticks>=8;
}

// ---------- independent exact closed-cell segment oracle ----------
static bool fractionLessEqual(long long n1,long long d1,long long n2,long long d2) {
    return n1*d2<=n2*d1; // both denominators positive
}
static void orderFractions(long long& n1,long long& d1,long long& n2,long long& d2) {
    if(!fractionLessEqual(n1,d1,n2,d2)) {
        std::swap(n1,n2);std::swap(d1,d2);
    }
}
static bool segmentClosedRect(long long x0,long long y0,long long x1,long long y1,
                              long long minX,long long maxX,long long minY,long long maxY) {
    long long exN=1,exD=1,enN=0,enD=1; // exit/enter parameter
    const long long dx=x1-x0,dy=y1-y0;
    if(!dx) {
        if(x0<minX || x0>maxX) return false;
    } else {
        long long n1=minX-x0,d1=dx,n2=maxX-x0,d2=dx;
        if(d1<0) {n1=-n1;d1=-d1;}
        if(d2<0) {n2=-n2;d2=-d2;}
        orderFractions(n1,d1,n2,d2);
        enN=n1;enD=d1;exN=n2;exD=d2;
    }
    if(!dy) {
        if(y0<minY || y0>maxY) return false;
    } else {
        long long n1=minY-y0,d1=dy,n2=maxY-y0,d2=dy;
        if(d1<0) {n1=-n1;d1=-d1;}
        if(d2<0) {n2=-n2;d2=-d2;}
        orderFractions(n1,d1,n2,d2);
        // enter=max(current,yEnter), exit=min(current,yExit).
        if(fractionLessEqual(enN,enD,n1,d1)) {enN=n1;enD=d1;}
        if(fractionLessEqual(n2,d2,exN,exD)) {exN=n2;exD=d2;}
    }
    // Intersect with 0 <= t <= 1.
    if(fractionLessEqual(enN,enD,0,1)) {enN=0;enD=1;}
    if(fractionLessEqual(1,1,exN,exD)) {exN=1;exD=1;}
    return fractionLessEqual(enN,enD,exN,exD);
}

// Independent closed-segment/rectangle algorithm used only by the oracle
// self-test. It uses orientation predicates instead of the slab fractions.
static long long orientation(long long ax,long long ay,long long bx,long long by,
                             long long cx,long long cy) {
    return (bx-ax)*(cy-ay)-(by-ay)*(cx-ax);
}
static bool onClosedSegment(long long ax,long long ay,long long bx,long long by,
                            long long px,long long py) {
    if(orientation(ax,ay,bx,by,px,py)!=0) return false;
    return px>=std::min(ax,bx) && px<=std::max(ax,bx) &&
           py>=std::min(ay,by) && py<=std::max(ay,by);
}
static bool closedSegmentsIntersect(long long ax,long long ay,long long bx,long long by,
                                    long long cx,long long cy,long long dx,long long dy) {
    const long long o1=orientation(ax,ay,bx,by,cx,cy);
    const long long o2=orientation(ax,ay,bx,by,dx,dy);
    const long long o3=orientation(cx,cy,dx,dy,ax,ay);
    const long long o4=orientation(cx,cy,dx,dy,bx,by);
    if(((o1>0 && o2<0)||(o1<0 && o2>0)) && ((o3>0 && o4<0)||(o3<0 && o4>0))) return true;
    if(o1==0 && onClosedSegment(ax,ay,bx,by,cx,cy)) return true;
    if(o2==0 && onClosedSegment(ax,ay,bx,by,dx,dy)) return true;
    if(o3==0 && onClosedSegment(cx,cy,dx,dy,ax,ay)) return true;
    if(o4==0 && onClosedSegment(cx,cy,dx,dy,bx,by)) return true;
    return false;
}
static bool pointInClosedRect(long long x,long long y,long long minX,long long maxX,
                              long long minY,long long maxY) {
    return x>=minX && x<=maxX && y>=minY && y<=maxY;
}
static bool segmentClosedRectIndependent(long long x0,long long y0,long long x1,long long y1,
                                         long long minX,long long maxX,long long minY,long long maxY) {
    if(pointInClosedRect(x0,y0,minX,maxX,minY,maxY) ||
       pointInClosedRect(x1,y1,minX,maxX,minY,maxY)) return true;
    return closedSegmentsIntersect(x0,y0,x1,y1,minX,minY,maxX,minY) ||
        closedSegmentsIntersect(x0,y0,x1,y1,maxX,minY,maxX,maxY) ||
        closedSegmentsIntersect(x0,y0,x1,y1,maxX,maxY,minX,maxY) ||
        closedSegmentsIntersect(x0,y0,x1,y1,minX,maxY,minX,minY);
}
static bool oracleSelfTest() {
    unsigned selfChecks=0,selfFailures=0;
    const auto check=[&](const char* name,bool expected,
                         long long x0,long long y0,long long x1,long long y1,
                         long long minX,long long maxX,long long minY,long long maxY) {
        ++selfChecks;
        const bool slab=segmentClosedRect(x0,y0,x1,y1,minX,maxX,minY,maxY);
        const bool independent=segmentClosedRectIndependent(x0,y0,x1,y1,minX,maxX,minY,maxY);
        if(slab!=expected || independent!=expected) {
            ++selfFailures;
            std::fprintf(stderr,
                "ORACLE FAIL %s expected=%d slab=%d independent=%d seg=(%lld,%lld)-(%lld,%lld) rect=[%lld,%lld]x[%lld,%lld]\n",
                name,expected?1:0,slab?1:0,independent?1:0,x0,y0,x1,y1,minX,maxX,minY,maxY);
        }
    };
    // Oblique segment whose AABB overlaps the rectangle but the line misses it.
    check("diagonal-aabb-overlap-miss",false,0,0,5,5,4,5,0,1);
    check("diagonal-swapped-miss",false,0,0,5,5,0,1,4,5);
    check("diagonal-reverse-miss",false,5,5,0,0,4,5,0,1);
    check("diagonal-reverse-hit",true,5,5,0,0,2,3,2,3);
    check("corner-touch",true,0,0,2,2,1,2,1,2);
    check("grid-line-parallel-hit",true,40,0,40,40,40,80,0,40);
    check("grid-line-parallel-miss",false,40,0,40,40,41,80,0,40);
    check("zero-length-inside",true,2,2,2,2,1,3,1,3);
    check("zero-length-boundary",true,1,2,1,2,1,3,1,3);
    check("zero-length-outside",false,0,0,0,0,1,3,1,3);
    check("negative-direction-hit",true,3,3,-1,-1,0,1,0,1);
    check("horizontal-on-boundary",true,0,1,4,1,1,3,1,3);
    check("vertical-on-boundary",true,3,0,3,4,1,3,1,3);
    check("diagonal-corner-touch-2",true,0,4,4,0,1,2,1,2);
    check("bbox-overlap-diagonal-miss-3",false,0,4,4,0,1,2,0,1);
    // Exhaustive small-integer cross-check. The two algorithms are distinct:
    // slab fractions versus orientation/closed-edge tests.
    for(long long x0=-3;x0<=3;++x0) for(long long y0=-3;y0<=3;++y0)
    for(long long x1=-3;x1<=3;++x1) for(long long y1=-3;y1<=3;++y1)
    for(long long minX=-2;minX<=2;++minX) for(long long maxX=minX;maxX<=2;++maxX)
    for(long long minY=-2;minY<=2;++minY) for(long long maxY=minY;maxY<=2;++maxY) {
        ++selfChecks;
        const bool slab=segmentClosedRect(x0,y0,x1,y1,minX,maxX,minY,maxY);
        const bool independent=segmentClosedRectIndependent(x0,y0,x1,y1,minX,maxX,minY,maxY);
        if(slab!=independent) {
            ++selfFailures;
            if(selfFailures<8) std::fprintf(stderr,
                "ORACLE CROSS FAIL slab=%d independent=%d seg=(%lld,%lld)-(%lld,%lld) rect=[%lld,%lld]x[%lld,%lld]\n",
                slab?1:0,independent?1:0,x0,y0,x1,y1,minX,maxX,minY,maxY);
        }
    }
    std::printf("ORACLE self checks=%u failures=%u\n",selfChecks,selfFailures);
    return selfFailures==0;
}

static bool segmentSafe(long long x0,long long y0,long long x1,long long y1,
                        long long cellSize,int& badRow,int& badCol) {
    badRow=badCol=-1;
    const long long minX=std::min(x0,x1),maxX=std::max(x0,x1);
    const long long minY=std::min(y0,y1),maxY=std::max(y0,y1);
    const int colStart=oracleFloorDiv(minX,cellSize)-1;
    const int colEnd=oracleFloorDiv(maxX,cellSize)+1;
    const int rowStart=oracleFloorDiv(minY,cellSize)-1;
    const int rowEnd=oracleFloorDiv(maxY,cellSize)+1;
    for(int row=rowStart;row<=rowEnd;++row) for(int col=colStart;col<=colEnd;++col) {
        const long long cellMinX=static_cast<long long>(col)*cellSize;
        const long long cellMaxX=cellMinX+cellSize;
        const long long cellMinY=static_cast<long long>(row)*cellSize;
        const long long cellMaxY=cellMinY+cellSize;
        if(!segmentClosedRect(x0,y0,x1,y1,cellMinX,cellMaxX,cellMinY,cellMaxY)) continue;
        if(row<0 || row>=kRows || col<0 || col>=kCols || !oracleCellAllowed(row,col)) {
            badRow=row;badCol=col;return false;
        }
    }
    return true;
}
static bool checkChord(int qx0,int qy0,int qx1,int qy1,int px0,int py0,int px1,int py1,
                       char* why,size_t whySize) {
    int badRow=0,badCol=0;
    if(!segmentSafe(qx0,qy0,qx1,qy1,static_cast<long long>(kCellPx)*real_turn::Q,badRow,badCol)) {
        std::snprintf(why,whySize,"private Q10 chord touches disallowed cell row=%d col=%d",badRow,badCol);
        return false;
    }
    if(!segmentSafe(px0,py0,px1,py1,kCellPx,badRow,badCol)) {
        std::snprintf(why,whySize,"integer pixel chord touches disallowed cell row=%d col=%d",badRow,badCol);
        return false;
    }
    return true;
}
static bool pointSafe(int qx,int qy,int px,int py,char* why,size_t whySize) {
    return checkChord(qx,qy,qx,qy,px,py,px,py,why,whySize);
}

static bool require(bool value,const char* message) {
    ++testChecks;
    if(value) return true;
    ++testFailures;
    std::fprintf(stderr,"FAIL %s\n",message);
    return false;
}
static std::string pointText(int x,int y) {
    char buffer[96];
    std::snprintf(buffer,sizeof buffer,"(%.3f,%.3f)",double(x)/real_turn::Q,double(y)/real_turn::Q);
    return buffer;
}
struct DrawPoint {int qx,qy,px,py;unsigned now;double nativeDistance;bool valid;};
static DrawPoint previousDraw;
static bool sawPreviousDraw=false;

static void recordCaseFailure(const FuzzCase& c,const char* message,unsigned now) {
    if(!firstFailure[0]) {
        ++testFailures;
        std::snprintf(firstFailure,sizeof firstFailure,
            "case=%u seed=0x%016llx cat=%u now=%u %s",
            c.index,static_cast<unsigned long long>(c.seed),unsigned(c.category),now,message);
    }
}

static DrawPoint drawFrame(const FuzzCase& c,unsigned now,bool& ok) {
    f<uint32_t>(game,0x4b48)=now;
    syncSprite();
    auto* a=privateEntry();
    if(!a) {ok=false;recordCaseFailure(c,"private owner missing before draw",now);return DrawPoint{};}
    int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    const bool drawn=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y);
    const int afterFirstX=a->x,afterFirstY=a->y;
    const int publishedFirstX=a->publishedX,publishedFirstY=a->publishedY;
    int againX=f<int>(sprite,0x260),againY=f<int>(sprite,0x264);
    const bool drawnAgain=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&againX,&againY);
    if(!drawn) {ok=false;recordCaseFailure(c,"draw returned no kind1 presentation",now);return DrawPoint{};}
    ++kind1Draws;
    if(!drawnAgain || againX!=x || againY!=y) {
        ok=false;recordCaseFailure(c,"same-clock duplicate draw advanced twice",now);return DrawPoint{};
    }
    if(a->x!=afterFirstX || a->y!=afterFirstY ||
       a->publishedX!=publishedFirstX || a->publishedY!=publishedFirstY) {
        ok=false;recordCaseFailure(c,"same-clock duplicate draw moved the private cursor",now);return DrawPoint{};
    }
    ++duplicateDraws;
    DrawPoint point{a->publishedX,a->publishedY,x,y,now,0.0,true};
    char why[256]={};
    if(!sawPreviousDraw) {
        if(!pointSafe(point.qx,point.qy,point.px,point.py,why,sizeof why)) {
            ok=false;recordCaseFailure(c,why,now);return point;
        }
    } else {
        if(!checkChord(previousDraw.qx,previousDraw.qy,point.qx,point.qy,
                       previousDraw.px,previousDraw.py,point.px,point.py,why,sizeof why)) {
            char message[512];
            std::snprintf(message,sizeof message,
                "draw chord %s->%s (pixel %d,%d->%d,%d): %s",
                pointText(previousDraw.qx,previousDraw.qy).c_str(),
                pointText(point.qx,point.qy).c_str(),
                previousDraw.px,previousDraw.py,point.px,point.py,why);
            ok=false;recordCaseFailure(c,message,now);return point;
        }
    }
    const bool moved=!sawPreviousDraw ||
        (point.qx!=previousDraw.qx || point.qy!=previousDraw.qy ||
         point.px!=previousDraw.px || point.py!=previousDraw.py);
    const double nx=f<float>(npc,0x338),ny=f<float>(npc,0x33c);
    const double distance=std::hypot(double(point.qx)/real_turn::Q-nx,double(point.qy)/real_turn::Q-ny);
    point.nativeDistance=distance;
    // A native-only move can legitimately leave an old display point beyond
    // 30px while the display waits at a wall/guard; that must not open a
    // correction. Only a NEW display movement that was inside the ball at the
    // previous draw and pushes the point outside is this property's failure.
    const bool wasInside=sawPreviousDraw && previousDraw.nativeDistance<=30.05;
    if(moved && distance>30.05) {
        if(wasInside) {
            char message[256];
            std::snprintf(message,sizeof message,"display movement pushed private pose outside the 30px ball: %.4f px",distance);
            ok=false;recordCaseFailure(c,message,now);return point;
        }
        ++movedWhileAlreadyOutside;
    }
    if(!moved && distance>30.05) ++nativeAloneOutside30;
    if(sawPreviousDraw) {
        const unsigned elapsed=now-previousDraw.now;
        const double basePxPerSecond=double(f<float>(npc,0x3b0))*40.0;
        const double baseQPerMs=basePxPerSecond*double(real_turn::Q)/1000.0;
        const double qdx=double(point.qx-previousDraw.qx),qdy=double(point.qy-previousDraw.qy);
        const double pdx=double(point.px-previousDraw.px),pdy=double(point.py-previousDraw.py);
        const double qDistance=std::hypot(qdx,qdy),pDistance=std::hypot(pdx,pdy);
        if(!elapsed) {
            if(point.qx!=previousDraw.qx || point.qy!=previousDraw.qy ||
               point.px!=previousDraw.px || point.py!=previousDraw.py) {
                ok=false;recordCaseFailure(c,"same-clock published chord moved",now);return point;
            }
        } else {
            // The product consumes at most floor(base*elapsed) Q10 units plus
            // the prior <1Q travel carry. A published private chord cannot be
            // longer than its integrated path, so this is a tight bound.
            const double qLimit=baseQPerMs*double(elapsed)+1.0;
            if(qDistance>qLimit+1e-6) {
                char message[256];
                std::snprintf(message,sizeof message,
                    "published Q10 chord %.4f > base bound %.4f in %ums",qDistance,qLimit,elapsed);
                ok=false;recordCaseFailure(c,message,now);return point;
            }
            // Integer display has at most sqrt(2) endpoint-rounding error for
            // the chord; +1.5 includes a tiny arithmetic margin, not 3px.
            const double pLimit=basePxPerSecond*double(elapsed)/1000.0+1.5;
            if(pDistance>pLimit) {
                char message[256];
                std::snprintf(message,sizeof message,
                    "published pixel chord %.4f > base bound %.4f in %ums",pDistance,pLimit,elapsed);
                ok=false;recordCaseFailure(c,message,now);return point;
            }
        }
        if(a->extraSpeed) {
            ok=false;recordCaseFailure(c,"extraSpeed nonzero without correction permission",now);return point;
        }
    }
    if(a->correcting && a->moving) {
        ok=false;recordCaseFailure(c,"moving owner opened correcting without an ordinary witness",now);return point;
    }
    previousDraw=point;sawPreviousDraw=true;
    return point;
}

static bool zeroMovement(int beforeX,int beforeY,int afterX,int afterY,const char* where) {
    return require(afterX==beforeX && afterY==beforeY,where);
}
static void recordInternal(bool beforeUnpublished,int beforeX,int beforeY,
                           int beforePublishedX,int beforePublishedY,
                           const real_turn::AutonomyEntry& after) {
    if(after.x!=beforeX || after.y!=beforeY) ++internalMoveEvents;
    if(beforeUnpublished && (beforeX!=beforePublishedX || beforeY!=beforePublishedY) &&
       after.x==beforePublishedX && after.y==beforePublishedY &&
       after.publishedX==beforePublishedX && after.publishedY==beforePublishedY)
        ++rollbackEvents;
}

static void noteCoverage(Coverage& cov,const real_turn::AutonomyEntry& before,
                         const real_turn::AutonomyEntry& after,unsigned dt,unsigned calls) {
    if(!dt) return;
    ++cov.positiveFrames;
    if(before.nativePending || after.nativePending ||
       before.nativeGoalX || before.nativeGoalY || after.nativeGoalX || after.nativeGoalY)
        ++cov.qualifiedFrames;
    const bool beforeDual=before.nativePending && before.nativeGoalX!=before.x && before.nativeGoalY!=before.y;
    const bool afterDual=after.nativePending && after.nativeGoalX!=after.x && after.nativeGoalY!=after.y;
    // A goal that differs on both axes from the event-start private pose is
    // the L fallback, even when the same event already consumed the waypoint.
    const bool goalDualFromStart=after.nativeProved && after.nativePending &&
        after.nativeGoalX!=before.x && after.nativeGoalY!=before.y;
    if(beforeDual || afterDual || goalDualFromStart) ++cov.dualAxisFrames;
    if(goalDualFromStart) ++cov.lWaypointFrames;
    if((after.edge && !after.nativeEdge) ||
       (after.reason==real_turn::AutonomyReason::NoPath && !after.nativePending && !after.nativeEdge))
        ++cov.localRouteFrames;
    if(calls>=64) ++cov.budget64Frames;
    if(calls>cov.maxFinderCalls) cov.maxFinderCalls=calls;
}

static bool runCase(const FuzzCase& c) {
    std::memset(obstacle,0,sizeof obstacle);
    for(int row=0;row<kRows;++row) for(int col=0;col<kCols;++col) obstacle[row][col]=c.obstacles[row][col];
    setup(static_cast<float>(c.nativeStartX),static_cast<float>(c.nativeStartY));
    wire();
    setRegion(c.minCol,c.maxCol,c.minRow,c.maxRow);
    f<float>(player,0x338)=static_cast<float>(c.playerCol*kCellPx+20);
    f<float>(player,0x33c)=static_cast<float>(c.playerRow*kCellPx+20);
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&nativeScriptTick);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&holdNative);
    f<float>(npc,0x338)=static_cast<float>(c.nativeStartX);
    f<float>(npc,0x33c)=static_cast<float>(c.nativeStartY);
    f<float>(npc,0x3b0)=4.0f;
    f<int>(ctl,0x1c)=1;
    f<unsigned char>(ctl,0x44)=0;
    f<uint32_t>(game,0x4b48)=0;
    syncSprite();
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    auto* a=privateEntry();
    if(!a || !a->active) {recordCaseFailure(c,"private owner was not initialized",0);return false;}
    Coverage caseCoverage{};
    const unsigned caseStartFinder=finderCalls,caseStartAlloc=finderAllocations,caseStartFree=finderReleases;
    const unsigned caseStartDraws=kind1Draws,caseStartDuplicates=duplicateDraws;
    const unsigned caseStartNativeAlone=nativeAloneOutside30;
    ++executedCases;++executedCategory[static_cast<unsigned>(c.category)];
    a->x=a->publishedX=c.startCol*kCellQ+20*real_turn::Q+c.offsetQX;
    a->y=a->publishedY=c.startRow*kCellQ+20*real_turn::Q+c.offsetQY;
    a->publishedCarry=a->travelCarry;
    a->edge=a->nativeEdge=0;a->nativePending=a->nativeProved=0;
    a->nativeGoalX=a->nativeGoalY=0;a->failed=0;a->drawAxis=a->drawDirection=0;

    bool ok=true;
    sawPreviousDraw=false;
    drawFrame(c,0,ok);
    if(!ok) return false;
    NativeState state=initialState(c);
    unsigned lastNativeTime=0,nextNative=1,nextDraw=1;
    const bool allowSolid=c.category==WallSolid;
    unsigned duplicateTick=c.stopTick?c.stopTick:5;
    unsigned firstSolid=0;
    unsigned eventGuard=0;
    bool clearNative44AfterDraw=false;
    while(ok && eventGuard++<20000) {
        const unsigned nativeTime=static_cast<unsigned>((static_cast<uint64_t>(nextNative)*1000)/64);
        const unsigned drawTime=static_cast<unsigned>((static_cast<uint64_t>(nextDraw)*1000)/c.drawRate);
        const unsigned now=std::min(nativeTime,drawTime);
        if(now>c.endTime) break;
        if(now==nativeTime) {
            const unsigned dt=now-lastNativeTime;
            const int beforeX=a->x,beforeY=a->y;
            const int beforePublishedX=a->publishedX,beforePublishedY=a->publishedY;
            const bool beforeUnpublished=(beforeX!=beforePublishedX || beforeY!=beforePublishedY);
            const unsigned callsBefore=finderCalls;
            const real_turn::AutonomyEntry beforeEntry=*a;
            const bool native44Tick=c.category==Native44 && nextNative==c.native44Tick;
            if(c.category==Stopped && nextNative>=c.stopTick) {
                state.stopped=true;f<int>(ctl,0x1c)=0;
            }
            if(native44Tick) {
                f<unsigned char>(ctl,0x44)=1;
                clearNative44AfterDraw=(drawTime==now);
            } else if(!state.stopped) {
                stepNative(c,state,dt,allowSolid,firstSolid);
                f<float>(npc,0x338)=static_cast<float>(state.x);
                f<float>(npc,0x33c)=static_cast<float>(state.y);
                f<int>(ctl,0x1c)=state.stopped?0:1;
            }
            f<uint32_t>(game,0x4b48)=now;
            real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),static_cast<int>(dt));
            if(native44Tick && (a->x!=beforeX || a->y!=beforeY)) {
                ok=false;recordCaseFailure(c,"native44 tick moved the private cursor",now);break;
            }
            if(c.category==Stopped && nextNative==c.stopTick && (a->x!=beforeX || a->y!=beforeY)) {
                ok=false;recordCaseFailure(c,"observed Stop tick moved the private cursor",now);break;
            }
            if(c.category==WallSolid && firstSolid && nextNative>=firstSolid &&
               (a->x!=beforeX || a->y!=beforeY)) {
                ok=false;recordCaseFailure(c,"native solid-cell tick moved the private cursor",now);break;
            }
            recordInternal(beforeUnpublished,beforeX,beforeY,beforePublishedX,beforePublishedY,*a);
            if(finderCalls-callsBefore>128) {
                ok=false;recordCaseFailure(c,"finder budget exceeded 128 calls in one tick",now);break;
            }
            if(a->correcting && a->moving) {
                ok=false;recordCaseFailure(c,"moving owner opened correcting on a non-witness native tick",now);break;
            }
            if(nextNative==duplicateTick) {
                const int dupX=a->x,dupY=a->y;
                f<uint32_t>(game,0x4b48)=now;
                real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
                if(!zeroMovement(dupX,dupY,a->x,a->y,"same-clock duplicate tick moved the cursor")) {
                    ok=false;recordCaseFailure(c,"same-clock duplicate tick moved the cursor",now);break;
                }
            }
            if(!clearNative44AfterDraw && native44Tick) f<unsigned char>(ctl,0x44)=0;
            noteCoverage(caseCoverage,beforeEntry,*a,dt,finderCalls-callsBefore);
            lastNativeTime=now;++nextNative;
        }
        if(now==drawTime && ok) {
            const int beforeX=a->x,beforeY=a->y;
            const int beforePublishedX=a->publishedX,beforePublishedY=a->publishedY;
            const bool beforeUnpublished=(beforeX!=beforePublishedX || beforeY!=beforePublishedY);
            const unsigned callsBefore=finderCalls;
            const unsigned dt=now-previousDraw.now;
            const real_turn::AutonomyEntry beforeEntry=*a;
            drawFrame(c,now,ok);
            if(!ok) break;
            recordInternal(beforeUnpublished,beforeX,beforeY,beforePublishedX,beforePublishedY,*a);
            if(finderCalls-callsBefore>128) {
                ok=false;recordCaseFailure(c,"finder budget exceeded 128 calls in one draw",now);break;
            }
            if(clearNative44AfterDraw) {f<unsigned char>(ctl,0x44)=0;clearNative44AfterDraw=false;}
            noteCoverage(caseCoverage,beforeEntry,*a,dt,finderCalls-callsBefore);
            ++nextDraw;
        }
    }
    if(ok) {
        if(finderAllocations!=finderReleases) {
            ok=false;recordCaseFailure(c,"finder allocation/release mismatch",0);
        }
        if(c.category==Normal && finderCalls==0) {
            ok=false;recordCaseFailure(c,"normal case never called the finder",0);
        }
    }
    if(ok && c.expectNativeAway && nativeAloneOutside30==caseStartNativeAlone) {
        ok=false;recordCaseFailure(c,"native-away case never produced a native-only >30px wait",0);
    }
    mergeCoverage(totalCoverage,caseCoverage);
    const unsigned caseFinder=finderCalls-caseStartFinder;
    const unsigned caseAlloc=finderAllocations-caseStartAlloc;
    const unsigned caseFree=finderReleases-caseStartFree;
    const unsigned caseDraws=kind1Draws-caseStartDraws;
    const unsigned caseDuplicates=duplicateDraws-caseStartDuplicates;
    totalFinderCalls+=caseFinder;
    totalFinderAllocations+=caseAlloc;totalFinderReleases+=caseFree;
    totalKind1Draws+=caseDraws;
    totalDuplicateDraws+=caseDuplicates;
    std::printf("COVER case=%u seed=0x%016llx cat=%u frames=%u draws=%u dup_draws=%u qualified=%u dual=%u ledge=%u local=%u finder=%u max_pos_finder=%u alloc=%u free=%u budget64=%u\n",
        c.index,static_cast<unsigned long long>(c.seed),unsigned(c.category),
        caseCoverage.positiveFrames,caseDraws,caseDuplicates,caseCoverage.qualifiedFrames,
        caseCoverage.dualAxisFrames,caseCoverage.lWaypointFrames,caseCoverage.localRouteFrames,
        caseFinder,caseCoverage.maxFinderCalls,caseAlloc,caseFree,caseCoverage.budget64Frames);
    if(!ok) std::fprintf(stderr,"case-detail %s\n",c.label);
    return ok;
}

// Deterministic witness: legal vertical-first L, direct diagonal cuts the
// blocked upper-right cell. Cursor and native target are deliberately near
// half-pixel Q10 positions and the visible endpoints round across a corner.
static bool makeWitness(FuzzCase& c) {
    std::memset(&c,0,sizeof c);
    c.seed=baseSeed;c.index=0;c.category=Normal;
    c.minCol=20;c.maxCol=26;c.minRow=0;c.maxRow=6;
    std::memset(c.obstacles,0,sizeof c.obstacles);
    c.obstacles[1][23]=true;
    c.startRow=1;c.startCol=22;
    c.offsetQX=19866;c.offsetQY=19866; // 19.400390625px from cell centre; visible start rounds to 919,79
    c.residualX=0;c.residualY=0;
    c.nativeStartX=919.400390625;c.nativeStartY=79.400390625;
    c.legs[0]={1.2/0.016,1.2/0.016,16}; // 1.2px on both axes in 16ms
    c.legs[1]={0.0,0.0,200}; // keep the moving owner alive for zero-delta draws
    c.legCount=2;c.drawRate=64;c.simTicks=4;c.stopTick=0;c.native44Tick=0;
    c.firstSolidTick=0;c.endTime=250;
    c.playerCol=10;c.playerRow=3;
    std::snprintf(c.label,sizeof c.label,
        "witness legal-L vertical-first; obstacle row1 col23; cursor 919.4,79.4 -> native 920.6,80.6");
    return true;
}

static bool makeRandomCase(FuzzCase& c,unsigned index,uint64_t caseSeed,Category forced) {
    Rng rng(caseSeed);
    std::memset(&c,0,sizeof c);
    c.seed=caseSeed;c.index=index;
    c.category=forced;
    const int width=6+static_cast<int>(rng.below(4));
    const int height=6+static_cast<int>(rng.below(4));
    c.minCol=2+static_cast<int>(rng.below(static_cast<unsigned>(40-width-3)));
    c.minRow=2+static_cast<int>(rng.below(static_cast<unsigned>(40-height-3)));
    c.maxCol=c.minCol+width-1;c.maxRow=c.minRow+height-1;
    for(int row=c.minRow;row<=c.maxRow;++row) for(int col=c.minCol;col<=c.maxCol;++col)
        c.obstacles[row][col]=rng.below(100)<8;
    bool found=false;
    for(unsigned phase=0;phase<2 && !found;++phase) {
        for(unsigned attempt=0;attempt<200 && !found;++attempt) {
            const int row=c.minRow+static_cast<int>(rng.below(static_cast<unsigned>(c.maxRow-c.minRow+1)));
            const int col=c.minCol+static_cast<int>(rng.below(static_cast<unsigned>(c.maxCol-c.minCol+1)));
            if(c.obstacles[row][col]) continue;
            if(phase==0 && (row<c.minRow+2 || row>c.maxRow-2 || col<c.minCol+2 || col>c.maxCol-2)) continue;
            unsigned freeNeighbours=0;
            if(row>c.minRow && !c.obstacles[row-1][col]) ++freeNeighbours;
            if(row<c.maxRow && !c.obstacles[row+1][col]) ++freeNeighbours;
            if(col>c.minCol && !c.obstacles[row][col-1]) ++freeNeighbours;
            if(col<c.maxCol && !c.obstacles[row][col+1]) ++freeNeighbours;
            if(freeNeighbours>=2) {c.startRow=row;c.startCol=col;found=true;}
        }
    }
    if(!found) {
        c.startRow=(c.minRow+c.maxRow)>>1;c.startCol=(c.minCol+c.maxCol)>>1;
        c.obstacles[c.startRow][c.startCol]=false;
    }
    c.playerRow=c.startRow;
    c.playerCol=(rng.below(2)||c.minCol<3)?c.minCol-1:c.maxCol+1;
    if(c.playerCol<0 || c.playerCol>=kCols) c.playerCol=c.maxCol+1;
    const int mags[5]={512,1536,2560,4608,8704};
    const int signX=rng.below(2)?1:-1,signY=rng.below(2)?1:-1;
    c.offsetQX=signX*mags[rng.below(5)];
    c.offsetQY=signY*mags[rng.below(5)];
    const double residuals[9]={-1.0,-0.5,-0.24,-0.1,0.0,0.1,0.24,0.5,1.0};
    c.residualX=residuals[rng.below(9)];
    c.residualY=residuals[rng.below(9)];
    c.nativeStartX=c.startCol*kCellPx+20.0+c.residualX;
    c.nativeStartY=c.startRow*kCellPx+20.0+c.residualY;
    c.drawRate=(index%3==0)?64:(index%3==1)?128:256;
    if(c.category==WallSolid) {
        const int dirs[4][2]={{-1,0},{1,0},{0,-1},{0,1}};
        int chosen=-1;
        for(unsigned attempt=0;attempt<4;++attempt) {
            const int d=static_cast<int>(rng.below(4));
            const int nr=c.startRow+dirs[d][0],nc=c.startCol+dirs[d][1];
            if(nr>=c.minRow && nr<=c.maxRow && nc>=c.minCol && nc<=c.maxCol) {chosen=d;break;}
        }
        if(chosen<0) chosen=0;
        const int nr=c.startRow+dirs[chosen][0],nc=c.startCol+dirs[chosen][1];
        if(nr<c.minRow || nr>c.maxRow || nc<c.minCol || nc>c.maxCol) return false;
        c.obstacles[nr][nc]=true;
        const double vx=dirs[chosen][1]? (dirs[chosen][1]>0?80.0:-80.0):0.0;
        const double vy=dirs[chosen][0]? (dirs[chosen][0]>0?80.0:-80.0):0.0;
        c.legs[0]={vx,vy,500};c.legCount=1;
        c.offsetQX=signX*512;c.offsetQY=signY*512;
        c.playerCol=(c.startCol>c.minCol+2)?c.minCol-1:c.maxCol+1;
        if(c.playerCol<0 || c.playerCol>=kCols) c.playerCol=c.maxCol+1;
    } else {
        const unsigned count=3+rng.below(4);
        int lastAxis=-1;
        for(unsigned i=0;i<count;++i) {
            int axis=static_cast<int>(rng.below(2));
            if(i && axis==lastAxis) axis=1-axis;
            lastAxis=axis;
            const int sign=rng.below(2)?1:-1;
            const double driftSet[4]={0.0,6.4,15.36,64.0};
            double main=55.0+static_cast<double>(rng.below(55));
            const double drift=driftSet[rng.below(4)];
            if(main+drift>128.0) main=128.0-drift;
            if(main<50.0) main=50.0;
            const double perpSign=rng.below(2)?1.0:-1.0;
            Leg leg{};
            if(axis==0) {leg.vx=sign*main;leg.vy=perpSign*drift;}
            else {leg.vy=sign*main;leg.vx=perpSign*drift;}
            leg.ms=60+rng.below(120);
            c.legs[i]=leg;
        }
        c.legCount=count;
    }
    unsigned ticks=0,distance=0,maxLeg=0,firstSolid=0;
    const bool acceptable=simulateCase(c,80,ticks,distance,maxLeg,firstSolid);
    c.simTicks=ticks;c.firstSolidTick=firstSolid;
    if(c.category==WallSolid) {
        if(!firstSolid || firstSolid>50) return false;
        c.stopTick=0;c.native44Tick=0;
        c.endTime=static_cast<unsigned>((static_cast<uint64_t>(firstSolid+6)*1000)/64);
    } else if(c.category==Stopped || c.category==Native44) {
        if(!acceptable || ticks<10 || distance<3 || maxLeg<1) return false;
        const unsigned at=5+rng.below(std::max(1u,ticks/2));
        if(c.category==Stopped) c.stopTick=at;else c.native44Tick=at;
        c.endTime=static_cast<unsigned>((static_cast<uint64_t>(ticks+4)*1000)/64);
    } else {
        if(!acceptable || ticks<8 || distance<3 || maxLeg<1) return false;
        c.endTime=static_cast<unsigned>((static_cast<uint64_t>(ticks+4)*1000)/64);
    }
    std::snprintf(c.label,sizeof c.label,
        "cat=%u region=[%d..%d]x[%d..%d] start=(%d,%d) off=(%.3f,%.3f) res=(%.2f,%.2f) legs=%u rate=%u ticks=%u",
        unsigned(c.category),c.minCol,c.maxCol,c.minRow,c.maxRow,c.startRow,c.startCol,
        double(c.offsetQX)/real_turn::Q,double(c.offsetQY)/real_turn::Q,
        c.residualX,c.residualY,c.legCount,c.drawRate,c.simTicks);
    return true;
}

static bool makeFallback(FuzzCase& c,unsigned index,uint64_t caseSeed) {
    std::memset(&c,0,sizeof c);
    c.seed=caseSeed;c.index=index;c.category=Normal;
    c.minCol=6;c.maxCol=15;c.minRow=6;c.maxRow=15;
    c.startRow=10;c.startCol=10;
    c.offsetQX=-2560;c.offsetQY=1536;
    c.residualX=0.24;c.residualY=-0.1;
    c.nativeStartX=c.startCol*kCellPx+20.0+c.residualX;
    c.nativeStartY=c.startRow*kCellPx+20.0+c.residualY;
    c.legs[0]={80.0,6.4,200};c.legs[1]={6.4,70.0,200};
    c.legCount=2;c.drawRate=64;c.simTicks=25;c.endTime=500;
    c.playerCol=4;c.playerRow=10;
    std::snprintf(c.label,sizeof c.label,"fallback normal region 6..15");
    return true;
}

static bool runStraightCadence(unsigned seedOffset) {
    const unsigned rates[3]={64,128,256};
    DrawPoint finals[3]={};
    for(unsigned k=0;k<3;++k) {
        FuzzCase c;std::memset(&c,0,sizeof c);
        c.seed=baseSeed+seedOffset+k;c.index=1000+k;c.category=Normal;
        c.minCol=5;c.maxCol=25;c.minRow=5;c.maxRow=25;
        c.startRow=10;c.startCol=10;
        c.offsetQX=-3584;c.offsetQY=2560;
        c.residualX=0.24;c.residualY=0.1;
        c.nativeStartX=c.startCol*kCellPx+20.0+c.residualX;
        c.nativeStartY=c.startRow*kCellPx+20.0+c.residualY;
        c.legs[0]={80.0,8.0,1500};c.legCount=1;
        c.drawRate=rates[k];c.simTicks=96;c.endTime=1500;
        c.playerCol=4;c.playerRow=10;
        std::snprintf(c.label,sizeof c.label,"straight rate=%u",rates[k]);
        std::printf("STRAIGHT rate=%u seed=0x%016llx\n",rates[k],
            static_cast<unsigned long long>(c.seed));
        if(!runCase(c)) return false;
        finals[k]=previousDraw;
        std::printf("STRAIGHT rate=%u final_q=%s pixel=(%d,%d) native=(%.3f,%.3f)\n",rates[k],
            pointText(finals[k].qx,finals[k].qy).c_str(),finals[k].px,finals[k].py,
            double(f<float>(npc,0x338)),double(f<float>(npc,0x33c)));
    }
    for(unsigned k=1;k<3;++k) {
        const int dx=std::abs(finals[k].qx-finals[0].qx),dy=std::abs(finals[k].qy-finals[0].qy);
        const int px=std::abs(finals[k].px-finals[0].px),py=std::abs(finals[k].py-finals[0].py);
        std::printf("STRAIGHT cadence_delta rate=%u q=(%d,%d) px=(%d,%d)\n",rates[k],dx,dy,px,py);
        if(!require(dx<=2*real_turn::Q && dy<=2*real_turn::Q,
                    "straight path final Q10 differs across draw cadence by >2px")) return false;
        if(!require(px<=2 && py<=2,"straight path final pixel differs across draw cadence by >2px")) return false;
    }
    return true;
}

static bool runNativeAwayCase() {
    FuzzCase c;std::memset(&c,0,sizeof c);
    c.seed=baseSeed+7000;c.index=2000;c.category=Normal;
    c.minCol=5;c.maxCol=30;c.minRow=5;c.maxRow=30;
    c.startRow=10;c.startCol=10;
    c.offsetQX=0;c.offsetQY=0;c.residualX=0;c.residualY=0;
    c.nativeStartX=c.startCol*kCellPx+20.0;
    c.nativeStartY=c.startRow*kCellPx+20.0;
    c.legs[0]={200.0,0.0,2000};c.legCount=1;
    c.drawRate=64;c.simTicks=57;c.endTime=900;
    c.playerCol=4;c.playerRow=10;c.expectNativeAway=true;
    std::snprintf(c.label,sizeof c.label,"native-away straight; display must freeze without correction");
    std::printf("NATIVE_AWAY seed=0x%016llx\n",static_cast<unsigned long long>(c.seed));
    const bool ok=runCase(c);
    const double nx=f<float>(npc,0x338),ny=f<float>(npc,0x33c);
    const double px=double(previousDraw.qx)/real_turn::Q,py=double(previousDraw.qy)/real_turn::Q;
    std::printf("NATIVE_AWAY final private=(%.3f,%.3f) native=(%.3f,%.3f) distance=%.3f native_alone=%u\n",
        px,py,nx,ny,std::hypot(px-nx,py-ny),nativeAloneOutside30);
    return ok;
}

int main(int argc,char**argv) {
    unsigned cases=220,timeLimitMs=120000;
    for(int i=1;i<argc;++i) {
        if(std::strcmp(argv[i],"--witness-only")==0) witnessOnly=true;
        else if(std::strncmp(argv[i],"--seed=",7)==0) baseSeed=std::strtoull(argv[i]+7,nullptr,0);
        else if(std::strncmp(argv[i],"--cases=",8)==0) cases=static_cast<unsigned>(std::strtoul(argv[i]+8,nullptr,0));
        else if(std::strncmp(argv[i],"--max-failures=",15)==0) maxFailures=static_cast<unsigned>(std::strtoul(argv[i]+15,nullptr,0));
        else if(std::strncmp(argv[i],"--time-limit-ms=",16)==0) timeLimitMs=static_cast<unsigned>(std::strtoul(argv[i]+16,nullptr,0));
        else {std::fprintf(stderr,"unknown argument: %s\n",argv[i]);return 2;}
    }
    const auto started=std::chrono::steady_clock::now();
    std::printf("FUZZ seed=0x%016llx cases=%u max_failures=%u time_limit_ms=%u\n",
        static_cast<unsigned long long>(baseSeed),cases,maxFailures,timeLimitMs);
    if(!oracleSelfTest()) {
        std::printf("SUMMARY oracle=SELFTEST_FAIL\n");
        return 1;
    }
    FuzzCase witness;makeWitness(witness);
    const bool witnessPass=runCase(witness);
    std::printf("WITNESS %s %s\n",witnessPass?"PASS":"FAIL",witness.label);
    if(!witnessPass) {
        std::fprintf(stderr,"first_failure %s\n",firstFailure);
        std::printf("SUMMARY witness=FAIL cases=0 testChecks=%u testFailures=%u\n",testChecks,testFailures);
        return 1;
    }
    if(witnessOnly) {
        std::printf("SUMMARY witness=PASS cases=0 testChecks=%u testFailures=%u\n",testChecks,testFailures);
        return testFailures?1:0;
    }
    if(!runStraightCadence(1)) {
        std::fprintf(stderr,"first_failure %s\n",firstFailure[0]?firstFailure:"straight cadence");
        std::printf("SUMMARY witness=PASS straight=FAIL testChecks=%u testFailures=%u\n",testChecks,testFailures);
        return 1;
    }
    if(!runNativeAwayCase()) {
        std::fprintf(stderr,"first_failure %s\n",firstFailure[0]?firstFailure:"native-away");
        std::printf("SUMMARY witness=PASS straight=PASS native_away=FAIL testChecks=%u testFailures=%u\n",testChecks,testFailures);
        return 1;
    }
    unsigned completed=0;
    for(unsigned index=1;index<=cases;++index) {
        const auto now=std::chrono::steady_clock::now();
        const unsigned elapsed=static_cast<unsigned>(
            std::chrono::duration_cast<std::chrono::milliseconds>(now-started).count());
        if(elapsed>=timeLimitMs) {
            std::printf("STOP time_limit elapsed_ms=%u completed=%u\n",elapsed,completed);
            break;
        }
        uint64_t caseSeed=baseSeed+0x9e3779b97f4a7c15ULL*(static_cast<uint64_t>(index)+1);
        caseSeed=splitmix64(caseSeed);
        FuzzCase c;bool built=false;
        uint64_t attemptSeed=caseSeed;
        Rng categoryRng(caseSeed^0xd1b54a32d192ed03ULL);
        const unsigned categoryRoll=categoryRng.below(100);
        const Category forced=categoryRoll<80?Normal:categoryRoll<90?WallSolid:categoryRoll<95?Stopped:Native44;
        for(unsigned attempt=0;attempt<40 && !built;++attempt) {
            built=makeRandomCase(c,index,attemptSeed,forced);
            if(!built) attemptSeed=splitmix64(attemptSeed);
        }
        if(!built) {
            makeFallback(c,index,attemptSeed);
            std::printf("CASE %u fallback seed=0x%016llx\n",index,
                static_cast<unsigned long long>(attemptSeed));
        } else {
            std::printf("CASE %u seed=0x%016llx %s\n",index,
                static_cast<unsigned long long>(caseSeed),c.label);
        }
        ++generatedCases;++generatedCategory[static_cast<unsigned>(c.category)];
        const bool ok=runCase(c);
        ++completed;
        if(!ok) {
            std::fprintf(stderr,"first_failure %s\n",firstFailure);
            if(testFailures>=maxFailures) break;
        }
    }
    const auto finished=std::chrono::steady_clock::now();
    const unsigned elapsed=static_cast<unsigned>(
        std::chrono::duration_cast<std::chrono::milliseconds>(finished-started).count());
    std::printf("SUMMARY witness=PASS straight=PASS cases=%u testChecks=%u testFailures=%u elapsed_ms=%u\n",
        completed,testChecks,testFailures,elapsed);
    std::printf("COVERAGE kind1_draws=%llu duplicate_draws=%llu positive_frames=%u qualified=%u dual_axis=%u l_waypoint=%u local_route=%u budget64_frames=%u max_case_pos_finder=%u native_alone_outside30=%u moved_while_already_outside=%u internal_moves=%u rollbacks=%u\n",
        totalKind1Draws,totalDuplicateDraws,totalCoverage.positiveFrames,totalCoverage.qualifiedFrames,
        totalCoverage.dualAxisFrames,totalCoverage.lWaypointFrames,totalCoverage.localRouteFrames,
        totalCoverage.budget64Frames,totalCoverage.maxFinderCalls,nativeAloneOutside30,movedWhileAlreadyOutside,internalMoveEvents,rollbackEvents);
    std::printf("FINDER calls=%llu allocations=%llu releases=%llu generated_cat=[%u,%u,%u,%u] executed_cat=[%u,%u,%u,%u]\n",
        totalFinderCalls,totalFinderAllocations,totalFinderReleases,
        generatedCategory[0],generatedCategory[1],generatedCategory[2],generatedCategory[3],
        executedCategory[0],executedCategory[1],executedCategory[2],executedCategory[3]);
    std::printf("SUMMARY witness=PASS straight=PASS cases=%u generated=%u executed=%u testChecks=%u testFailures=%u elapsed_ms=%u\n",
        completed,generatedCases,executedCases,testChecks,testFailures,elapsed);
    return testFailures?1:0;
}
