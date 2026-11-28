// NOT_RUN Windows x86 CURRENT-header regression. Stage the six CURRENT pinned
// source/fixture files, including turn_route_chase.h. Controlled routed states
// are not natural receive reachability; original finder/collision/GPU not run.
#define main OldAnchorMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static bool currentWalls[40][40];
static unsigned currentFinderCalls=0;
static bool freeCurrent(int r,int c){return r>=0&&r<40&&c>=0&&c<40&&!currentWalls[r][c];}
static bool freeCurrentPoint(double x,double y){return x>=0&&y>=0&&x<1600&&y<1600&&freeCurrent(int(y)/40,int(x)/40);}
static int QQT_ROUTE_CALL currentFinder(uintptr_t,const unsigned char* from,
                                       const unsigned char* to,real_turn::NativePath* path){
    ++currentFinderCalls;
    if(!freeCurrent(from[0],from[1])||!freeCurrent(to[0],to[1]))return 0;
    const int start=from[0]*40+from[1],target=to[0]*40+to[1];if(start==target)return 0;
    int queue[1600];bool seen[1600]={};unsigned char first[1600]={};unsigned head=0,tail=0;
    queue[tail++]=start;seen[start]=true;const int dr[]={0,-1,0,1},dc[]={1,0,-1,0};
    while(head<tail){const int at=queue[head++],r=at/40,c=at%40;
        for(unsigned char d=0;d<4;++d){const int rr=r+dr[d],cc=c+dc[d];if(!freeCurrent(rr,cc))continue;
            const int k=rr*40+cc;if(seen[k])continue;seen[k]=true;first[k]=at==start?d:first[at];queue[tail++]=k;
            if(k==target){path->begin=static_cast<unsigned char*>(std::malloc(3));
                if(!path->begin){need(false,"owned finder allocation failed");return 0;}
                path->begin[0]=from[0];path->begin[1]=from[1];path->begin[2]=first[k];
                path->end=path->capacity=path->begin+3;return 1;}
        }
    }return 0;
}
static real_turn::Track& seedCurrent(float hostX,float hostY,int shownX,int shownY,float decoded){
    setup(hostX,hostY);currentFinderCalls=0;
    vtable[1]=reinterpret_cast<uintptr_t>(&currentFinder);
    real_turn::testPathfind=reinterpret_cast<uintptr_t>(&currentFinder);
    f<float>(npc,0x3b0)=decoded;
    auto* t=real_turn::track(reinterpret_cast<uintptr_t>(game),reinterpret_cast<uintptr_t>(npc),
                           reinterpret_cast<uintptr_t>(sprite),20001,1000);
    need(t!=nullptr,"current Track allocation");if(!t)std::abort();
    t->presentedX=shownX*real_turn::Q;t->presentedY=shownY*real_turn::Q;
    t->moving=t->ordinaryRoute=t->hostChasing=t->catchingUp=t->hasPresentation=1;
    real_turn::beginRoutedChase(*t);return *t;
}
static void originalVectorCap(){
    scenario="E02_routed160_original_vector_cap";
    std::memset(currentWalls,0,sizeof currentWalls);currentWalls[15][16]=true;
    auto& t=seedCurrent(700,660,620,580,4);
    const float oldNX=f<float>(npc,0x338),oldNY=f<float>(npc,0x33c);
    f<float>(npc,0x33c)=662.56f;unsigned budget=64;
    real_turn::routedHostChase(t,1016,16,budget);
    const double dx=double(t.predictedX)/real_turn::Q-620,dy=double(t.predictedY)/real_turn::Q-580;
    const double extra=std::hypot(dx-(f<float>(npc,0x338)-oldNX),dy-(f<float>(npc,0x33c)-oldNY))*1000/16;
    need(freeCurrentPoint(double(t.predictedX)/real_turn::Q,double(t.predictedY)/real_turn::Q),"routed endpoint blocked");
    need(extra<=100+3.0*1000/(real_turn::Q*16),"routed mode silently changed the original100px/s vector metric");
    std::printf("E02_VECTOR,original_extra=%.12f,stored_scalar_extra=%.12f,dt=16,finder_calls=%u\n",extra,t.correctionVx,currentFinderCalls);
}
static void wholeFrameChord(){
    scenario="E02_current_whole_frame_chord_valid_speed_domain";
    std::memset(currentWalls,1,sizeof currentWalls);
    for(int c=13;c<=15;++c)currentWalls[15][c]=false;
    for(int r=15;r<=18;++r)currentWalls[r][15]=false;
    // decoded20 passes current (0.01,100) validation. This vector does NOT
    // establish that any retail NPC actually uses20; report that limit.
    auto& t=seedCurrent(620,700,575,620,20);
    t.atWaypoint=0;t.nextX=580*real_turn::Q;t.nextY=620*real_turn::Q;t.correctionVx=100;
    const int x0=t.predictedX,y0=t.predictedY;unsigned budget=64;
    real_turn::routedHostChase(t,1100,100,budget);
    const unsigned microCalls=currentFinderCalls;unsigned wholeBudget=64;
    const bool whole=real_turn::chaseSegmentOpen(t,x0,y0,t.predictedX,t.predictedY,wholeBudget);
    need(freeCurrentPoint(double(x0)/real_turn::Q,double(y0)/real_turn::Q)&&
         freeCurrentPoint(double(t.predictedX)/real_turn::Q,double(t.predictedY)/real_turn::Q),"test endpoints not free");
    need(real_turn::localState.pathFailures==0,"microstep path already failed");
    need(whole,"accepted microsteps do not certify the chord between displayed frame endpoints");
    std::printf("E02_CHORD,from=%d:%d,to=%d:%d,whole_open=%u,micro_finder_calls=%u\n",
                x0,y0,t.predictedX,t.predictedY,unsigned(whole),microCalls);
}
int main(){
    static_assert(sizeof(void*)==4,"requires unchanged x86 fixture layout");
    originalVectorCap();wholeFrameChord();
    std::fprintf(stderr,"E02_CURRENT_GEOMETRY checks=%u failures=%u; controlled core states, NOT native gameplay\n",checks,failures);
    return failures?44:0;
}
