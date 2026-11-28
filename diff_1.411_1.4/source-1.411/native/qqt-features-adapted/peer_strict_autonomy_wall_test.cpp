#include <algorithm>
#define main HistoricalAnchorNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static bool obstacle[40][40];
static unsigned rotation,calls,allocated,released;
static bool reflectAxis;
struct Point {double x,y;};
static Point transform(double x,double y) {
    x-=620;y-=620;if(reflectAxis)y=-y;
    for(unsigned n=0;n<rotation;++n) {const double old=x;x=-y;y=old;}
    return {x+620,y+620};
}
static bool allowed(int row,int col) {return row>=0 && row<40 && col>=0 && col<40 && !obstacle[row][col];}
static void place(double x,double y) {const Point p=transform(x,y);obstacle[int(p.y)/40][int(p.x)/40]=true;}
static bool allowedSegment(Point a,Point b) {
    const unsigned steps=std::max(1u,unsigned(std::ceil(std::hypot(b.x-a.x,b.y-a.y)*4)));
    for(unsigned n=0;n<=steps;++n) {
        const double t=double(n)/steps,x=a.x+(b.x-a.x)*t,y=a.y+(b.y-a.y)*t;
        if(x<0 || y<0 || x>=1600 || y>=1600 || !allowed(int(y)/40,int(x)/40)) return false;
    }
    return true;
}
static int QQT_ROUTE_CALL ownedFinder(uintptr_t,const unsigned char* from,const unsigned char* to,real_turn::NativePath* path) {
    ++calls;
    if(!allowed(from[1],from[0]) || !allowed(to[1],to[0])) return 0;
    const int start=from[1]*40+from[0],target=to[1]*40+to[0];if(start==target)return 0;
    int queue[1600];unsigned char first[1600]={};bool seen[1600]={};unsigned begin=0,end=0;
    queue[end++]=start;seen[start]=true;
    const int dr[]={0,-1,0,1},dc[]={1,0,-1,0};
    while(begin<end) {
        const int at=queue[begin++],row=at/40,col=at%40;
        for(unsigned char d=0;d<4;++d) {
            const int nr=row+dr[d],nc=col+dc[d];if(!allowed(nr,nc))continue;
            const int next=nr*40+nc;if(seen[next])continue;
            seen[next]=true;first[next]=at==start?d:first[at];queue[end++]=next;
            if(next==target) {
                path->begin=static_cast<unsigned char*>(std::malloc(3));++allocated;
                path->begin[0]=from[0];path->begin[1]=from[1];path->begin[2]=first[next];
                path->end=path->capacity=path->begin+3;return 1;
            }
        }
    }
    return 0;
}
static void __cdecl ownedFree(void* p) {if(p)++released;std::free(p);}
static real_turn::Track* actorTrack() {
    for(auto& t:real_turn::state().tracks)if(t.entity==reinterpret_cast<uintptr_t>(npc))return &t;
    return nullptr;
}
static void QQT_ROUTE_CALL holdNative(uintptr_t,int) {}
static bool nativePosePending;
static Point nextNativePose;
static void QQT_ROUTE_CALL oneNative(uintptr_t controller,int dt) {
    if(nativePosePending) {
        // The wall fixture needs a proved new ordinary receive, rather than
        // treating a locally assigned XY/serial as a received sample. Use the
        // existing scalar normal-commit contract (+1, no explicit, dt0).
        alignas(4) unsigned char packet[0x40]={};
        f<unsigned>(packet,0)=f<unsigned>(game,0x4b48);
        f<unsigned>(packet,4)=real_turn::field<unsigned>(controller,0x3c)+1;
        f<int>(packet,8)=1;
        f<unsigned char>(packet,0x10)=real_turn::field<unsigned char>(controller,0x20);
        f<unsigned char>(packet,0x11)=4;
        for(unsigned offset:{0x14u,0x1cu,0x24u,0x2cu}) {
            f<int>(packet,offset)=int(nextNativePose.x);f<int>(packet,offset+4)=int(nextNativePose.y);
        }
        real_turn::receiveTurn(controller,reinterpret_cast<uintptr_t>(packet),0);
        nativePosePending=false;
    } else real_turn::advanceRemoteOnly(controller,dt);
}
static real_turn::AutonomyEntry& privateActor() {return real_turn::autonomyFor(*actorTrack());}
static Point publish() {
    syncSprite();int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    need(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y),"private drawing missing");
    return {double(x),double(y)};
}
static void casePrivate(unsigned drawMs,bool correction) {
    char label[128];std::snprintf(label,sizeof label,"private_wall_r%u_ref%u_draw%u_chase%u",rotation,unsigned(reflectAxis),drawMs,unsigned(correction));scenario=label;
    setup(620,620);std::memset(obstacle,0,sizeof obstacle);calls=allocated=released=0;nativePosePending=false;
    place(660,620);place(700,620);
    const Point target=transform(correction?1500:820,620);
    f<float>(player,0x338)=float(target.x);f<float>(player,0x33c)=float(target.y);
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&oneNative);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&holdNative);
    real_turn::testPathfind=vtable[1]=reinterpret_cast<uintptr_t>(&ownedFinder);
    real_turn::testPathFree=reinterpret_cast<uintptr_t>(&ownedFree);
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    Point previous=publish();unsigned lastDraw=0,nextDraw=drawMs,maxCalls=0;
    bool sawCorrection=false,sawRelease=false;
    for(unsigned elapsed=4;elapsed<=4000;elapsed+=4) {
        auto& a=privateActor();
        const Point host=correction?transform(780+0.08*elapsed,620):Point{double(a.x)/real_turn::Q,double(a.y)/real_turn::Q};
        // Supply an owned proved ordinary receive. Local XY displacement
        // alone intentionally no longer supplies correction permission.
        nextNativePose=host;nativePosePending=true;
        f<unsigned>(ctl,0x3c)=elapsed*3;f<unsigned char>(ctl,0x20)=static_cast<unsigned char>(elapsed%4);
        f<int>(ctl,0x44)=elapsed%28==0?2:0;f<uint32_t>(game,0x4b48)=1000+elapsed;
        const unsigned before=calls;
        real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),4);
        sawCorrection=sawCorrection||a.correcting;
        sawRelease=sawRelease||(sawCorrection&&!a.correcting);
        if(elapsed>=nextDraw) {
            const Point current=publish();
            need(allowedSegment(previous,current),"actual published integer chord cut a wall across native ticks");
            const double distance=std::hypot(current.x-previous.x,current.y-previous.y);
            need(distance<=0.260*(elapsed-lastDraw)+1.5,"actual draw exceeded locomotion speed bound");
            previous=current;lastDraw=elapsed;nextDraw+=drawMs;
        }
        maxCalls=std::max(maxCalls,calls-before);
    }
    need(allocated==released,"private path allocation leaked");
    need(maxCalls<=128,"tick+draw exceeded independent64-call budgets");
    need(correction?(sawCorrection&&sawRelease):!sawCorrection,"correction did not enter/release at real distance");
    need(std::hypot(previous.x-620,previous.y-620)>80,"private route stalled permanently at wall corner");
    std::printf("%s calls=%u max_tick_draw=%u allocations=%u frees=%u\n",label,calls,maxCalls,allocated,released);
}
int main() {
    for(rotation=0;rotation<4;++rotation)for(unsigned mirror=0;mirror<2;++mirror) {
        reflectAxis=mirror!=0;
        for(unsigned cadence:{16u,33u,100u}) for(bool correction:{false,true}) casePrivate(cadence,correction);
    }
    std::printf("checks=%u failures=%u\n",checks,failures);return failures?1:0;
}
