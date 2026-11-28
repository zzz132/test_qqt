#include <algorithm>
#define main EarlierHostAnchorMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static bool obstacle[40][40];
static unsigned rotation;
static bool reflectAxis,driftPackets;
static unsigned calls,allocated,released;
static bool allowed(int r,int c) {return r>=0 && r<40 && c>=0 && c<40 && !obstacle[r][c];}
struct Point {double x,y;};
static Point transform(double x,double y) {
    x-=620;y-=620;if(reflectAxis)y=-y;
    for(unsigned i=0;i<rotation;++i){const double old=x;x=-y;y=old;}
    return {x+620,y+620};
}
static unsigned char transformDir(unsigned char d) {
    const int dx[]={1,0,-1,0},dy[]={0,-1,0,1};
    Point p=transform(620+dx[d],620+dy[d]);
    return p.x>620?0:p.x<620?2:p.y<620?1:3;
}
static bool allowedPoint(double x,double y) {return x>=0 && x<1600 && y>=0 && y<1600 && allowed(int(y)/40,int(x)/40);}
static bool allowedSegment(Point a,Point b) {
    // Independent segment sampler, not just endpoint legality. Quarter-pixel
    // spacing also witnesses a narrow diagonal cut across a tile corner.
    const unsigned steps=std::max(1u,unsigned(std::ceil(std::hypot(b.x-a.x,b.y-a.y)*4)));
    for(unsigned n=0;n<=steps;++n) {
        const double t=double(n)/steps;
        if(!allowedPoint(a.x+(b.x-a.x)*t,a.y+(b.y-a.y)*t))return false;
    }
    return true;
}
static void place(double x,double y) {const Point p=transform(x,y);obstacle[int(p.y)/40][int(p.x)/40]=true;}
static int QQT_ROUTE_CALL ownedFinder(uintptr_t,const unsigned char* from,const unsigned char* to,real_turn::NativePath* path) {
    ++calls;
    if(routeUnavailable || !allowed(from[1],from[0]) || !allowed(to[1],to[0]))return 0;
    const int start=from[1]*40+from[0],target=to[1]*40+to[0];
    if(start==target)return 0;
    int q[1600];unsigned char first[1600]={};bool seen[1600]={};unsigned begin=0,end=0;
    q[end++]=start;seen[start]=true;
    const int dr[]={0,-1,0,1},dc[]={1,0,-1,0};
    while(begin<end) {
        const int at=q[begin++],r=at/40,c=at%40;
        for(unsigned char base=0;base<4;++base) {
            const unsigned char d=transformDir(base);const int nr=r+dr[d],nc=c+dc[d];
            if(!allowed(nr,nc))continue;const int next=nr*40+nc;if(seen[next])continue;
            seen[next]=true;first[next]=at==start?d:first[at];q[end++]=next;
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
    for(auto& t:real_turn::localState.tracks)if(t.entity==reinterpret_cast<uintptr_t>(npc))return &t;
    return nullptr;
}
static Point displayed() {auto* t=actorTrack();return t?Point{double(t->presentedX)/real_turn::Q,double(t->presentedY)/real_turn::Q}:Point{0,0};}
static void hostPacket(unsigned serial,double x,double y,unsigned char direction,unsigned now) {
    const Point p=transform(x,y);const Point before=displayed();
    enqueue(serial,int(std::lround(p.x)),int(std::lround(p.y)),transformDir(direction));frame(now,0);
    const Point after=displayed();
    need(std::hypot(after.x-before.x,after.y-before.y)<=2.0/real_turn::Q,"normal same-clock packet jumped display");
}
static void oneCase(unsigned cadence,unsigned shape,unsigned transient) {
    char label[120];std::snprintf(label,sizeof label,"route_wall_r%u_reflect%u_dt%u_shape%u_transient%u_drift%u",rotation,unsigned(reflectAxis),cadence,shape,transient,unsigned(driftPackets));scenario=label;
    setup(620,620);std::memset(obstacle,0,sizeof obstacle);calls=allocated=released=0;
    place(660,620);if(shape)place(700,620);
    const Point target=transform(shape?860:820,620);
    f<float>(player,0x338)=float(target.x);f<float>(player,0x33c)=float(target.y);
    f<unsigned char>(ctl,0x20)=transformDir(0);
    vtable[1]=reinterpret_cast<uintptr_t>(&ownedFinder);real_turn::testPathfind=reinterpret_cast<uintptr_t>(&ownedFinder);real_turn::testPathFree=reinterpret_cast<uintptr_t>(&ownedFree);
    frame(1000,0);hostPacket(1,620,620,3,1000);
    Point previous=displayed();unsigned now=1000;
    while(now<1250) {
        const unsigned dt=std::min(cadence,1250-now);now+=dt;frame(now,int(dt));
        Point current=displayed();need(allowedSegment(previous,current),"independent source route crossed obstacle before chase");previous=current;
    }
    const Point host=transform(620,660);
    const double initial=std::hypot(previous.x-host.x,previous.y-host.y);
    need(initial>30 && initial<=160,"two legal routes failed to establish finite ordinary chase input");
    hostPacket(2,620,660,0,1250);previous=displayed();
    unsigned elapsed=0,serial=2,nextPacket=64,blocked=0,maxCalls=0;bool changed=false;
    while(elapsed<1000) {
        const unsigned dt=std::min(cadence,1000-elapsed);elapsed+=dt;now=1250+elapsed;
        if(transient==1 && !changed && elapsed>=128) {
            const Point block=transform(700,580);
            const bool actorInside=int(previous.x)/40==int(block.x)/40 && int(previous.y)/40==int(block.y)/40;
            need(!actorInside,"dynamic obstacle fixture would overwrite occupied presentation cell");
            if(!actorInside)place(700,580);
            real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));changed=true;
        }
        routeUnavailable=transient==2 && elapsed>=160 && elapsed<320;
        const unsigned beforeCalls=calls;
        frame(now,int(dt));Point current=displayed();maxCalls=std::max(maxCalls,calls-beforeCalls);
        const bool legal=allowedSegment(previous,current);
        if(!legal && blocked++<3)std::fprintf(stderr,"WALL %s t%u previous=%.6f,%.6f current=%.6f,%.6f\n",label,now,previous.x,previous.y,current.x,current.y);
        need(legal,"inter-frame displayed segment cut through a blocked cell");
        need(allowedPoint(f<float>(npc,0x338),f<float>(npc,0x33c)),"owned native path itself touched blocked cell");
        const double displacement=std::hypot(current.x-previous.x,current.y-previous.y);
        need(displacement<=0.260*dt+4.0/real_turn::Q,"total display displacement exceeded native160 plus extra100 speed budget");
        previous=current;
        if(elapsed>=nextPacket) {
            const float nx=f<float>(npc,0x338),ny=f<float>(npc,0x33c);
            const Point p=displayed();
            const Point drift=transform(driftPackets?623:620,620);
            enqueue(++serial,int(std::lround(nx+drift.x-620)),int(std::lround(ny+drift.y-620)),transformDir(0));frame(now,0);
            const Point after=displayed();need(std::hypot(after.x-p.x,after.y-p.y)<=2.0/real_turn::Q,"normal sample restarted chase with a visible jump");
            previous=after;nextPacket+=64;
        }
    }
    need(allocated==released,"path vector allocation survived case end");
    // This is an observation, not a fabricated limit on real native finder cost.
    std::fprintf(stderr,"CASE %s initial=%.6f checks=%u failures=%u calls=%u max_frame_calls=%u malloc=%u free=%u\n",label,initial,checks,failures,calls,maxCalls,allocated,released);
}
int main() {
    static_assert(sizeof(void*)==4,"owned x86 scalar/native ABI boundary");
    std::freopen("NUL","w",stdout);
    //192 cases: eight symmetries, three cadences, two wall shapes,
    // stable/transient topology, and absent/present3px source drift.
    for(unsigned driftCase=0;driftCase<2;++driftCase)for(unsigned transient=0;transient<2;++transient) {
        driftPackets=driftCase!=0;
        for(rotation=0;rotation<4;++rotation)for(unsigned mirror=0;mirror<2;++mirror) {
            reflectAxis=mirror!=0;
            for(unsigned cadence:{16u,33u,100u})for(unsigned shape=0;shape<2;++shape)
                oneCase(cadence,shape,transient?((shape%2)+1):0);
        }
    }
    std::fprintf(stderr,"ROUTE_WALL_FINAL checks=%u failures=%u\n",checks,failures);
    return failures?47:0;
}
