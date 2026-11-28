#include "turn_state.h"
#include "native_trajectory.h"
#ifndef QQT_UNIFIED_NATIVE_TRAJECTORY
#define QQT_UNIFIED_NATIVE_TRAJECTORY 1
#endif
#ifndef QQT_STRICT_THIRTY_AUTONOMY
#define QQT_STRICT_THIRTY_AUTONOMY 1
#endif

// Only presentation is predicted. The native secondary controller still owns
// actor coordinates, collision, damage and received host packets.
struct NativePath {uintptr_t reserved; unsigned char *begin,*end,*capacity;};
using Pathfind=int(QQT_ROUTE_CALL *)(uintptr_t,const unsigned char*,const unsigned char*,NativePath*);
using FreePath=void(__cdecl *)(void*);
using RemoteTick=void(QQT_ROUTE_CALL *)(uintptr_t,int);

static INLINE int cell(int q) {
    int d=q/(40*Q);
    return q<0 && q%(40*Q)?d-1:d;
}
static INLINE int center(int c) {return (c*40+20)*Q;}
static INLINE int clampOffset(int n,int limit) {
    return n < -limit ? -limit : n > limit ? limit : n;
}
static INLINE void fade(int& value,int amount) {
    if(value>0) value-=value<amount?value:amount;
    else if(value<0) value+=-value<amount?-value:amount;
}
// A bubble placement/explosion invalidates presentation routes only. The
// original handlers still own grid contents, collisions, damage and packets.
#define QQT_TURN_TOPOLOGY_REVISION 1
static INLINE void topologyChanged(uintptr_t game) {
    if(!eligible() || !game || state().scene!=game) return;
    if(!++state().routeRevision) ++state().routeRevision;
}
static INLINE void boundResumeVector(int& vx,int& vy) {
    const int maximum=100*Q/1000;
    const int square=vx*vx+vy*vy;
    if(square<=maximum*maximum) return;
    int length=maximum+1;
    while(length*length<square) ++length;
    vx=vx*maximum/length;vy=vy*maximum/length;
}
static INLINE void failedRoute(Track& t,uint32_t now) {
    t.routeFailureTick=now;t.routeFailureRevision=state().routeRevision;
    t.routeFailureSet=1;
}
// Both roots are bounded arithmetic, independent of native game routines.
// Normalization keeps the vector norm calculation in [1,2] on either ABI.
static INLINE double correctionLength(double x,double y) {
    if(x<0) x=-x;if(y<0) y=-y;
    if(x<y) {const double temp=x;x=y;y=temp;}
    if(!x) return 0;
    const double ratio=y/x,square=1+ratio*ratio;
    double root=1.5;
    for(unsigned n=0;n<5;++n) root=(root+square/root)*0.5;
    return x*root;
}
static INLINE void beginOrdinaryCorrection(Track& t,uint32_t now) {
    if(t.resuming) return;
    if(!t.catchingUp) {
        t.correctionVx=t.correctionVy=0;
        t.correctionFractionX=t.correctionFractionY=0;
        t.resumeVx=t.resumeVy=0;t.correctionStarted=now;
    }
    t.catchingUp=1;
}
static void ordinaryFade(Track& t,uint32_t dt) {
    // Additional display speed <=100px/s, vector acceleration <=500px/s^2.
    // Integrating at most100 one-ms steps retains subpixel acceleration even
    // on1ms draw cadence. Neither host packets nor a draw restart the motion.
    // A stationary correction vector of Euclidean length <=160px settles in
    // <=2s; a new error/route realignment is a new distance, never a hard snap.
    if(dt>100) return;
    double x=static_cast<double>(t.renderOffsetX)/Q+t.correctionFractionX;
    double y=static_cast<double>(t.renderOffsetY)/Q+t.correctionFractionY;
    double vx=t.correctionVx,vy=t.correctionVy;
    for(uint32_t step=0;step<dt;++step) {
        const double distance=correctionLength(x,y);
        if(distance<=0.5/Q && correctionLength(vx,vy)<=0.5) {
            // Less than half one Q10 unit and one acceleration quantum.
            // This is representational arrival, not a deadline teleport.
            x=y=vx=vy=0;t.catchingUp=0;break;
        }
        double wantedX=0,wantedY=0;
        if(distance>0) {
            double speed=100;
            if(distance<10) {
                // sqrt(2*A*remaining), for finite-distance braking. Twelve
                // fixed Newton steps avoid any dependency on game math/CRT.
                const double square=1000*distance;
                for(unsigned n=0;n<12;++n) speed=(speed+square/speed)*0.5;
            }
            wantedX=x/distance*speed;wantedY=y/distance*speed;
        }
        double dx=wantedX-vx,dy=wantedY-vy;
        const double acceleration=correctionLength(dx,dy);
        if(acceleration>0.5) {dx*=0.5/acceleration;dy*=0.5/acceleration;}
        const double nextX=vx+dx,nextY=vy+dy;
        x-=(vx+nextX)*0.0005;y-=(vy+nextY)*0.0005;
        vx=nextX;vy=nextY;
    }
    const double qx=x*Q,qy=y*Q;
    t.renderOffsetX=static_cast<int>(qx>=0?qx+0.5:qx-0.5);
    t.renderOffsetY=static_cast<int>(qy>=0?qy+0.5:qy-0.5);
    t.correctionFractionX=x-static_cast<double>(t.renderOffsetX)/Q;
    t.correctionFractionY=y-static_cast<double>(t.renderOffsetY)/Q;
    t.correctionVx=vx;t.correctionVy=vy;
    // Retain the existing Q10/ms diagnostic pair; actual integration above
    // uses its fractional velocity rather than truncating1ms acceleration.
    t.resumeVx=static_cast<int>(vx*Q/1000);
    t.resumeVy=static_cast<int>(vy*Q/1000);
}
static void resumeFade(Track& t,uint32_t dt) {
    if(t.catchingUp && !t.resuming) {ordinaryFade(t,dt);return;}
    // The old native speed is unchanged. Catch-up has a separate bounded
    // velocity, accelerated from zero after a witnessed hold -> move edge.
    // Q10: floor(100*Q/1000)=102 units/ms =99.609375 pixels/s.
    // Keep the original8 units/ms^2 acceleration; this cap is separate from
    // the ordinary host-chase integrator and never enables hostChasing.
    const int maximum=100*Q/1000, acceleration=8*static_cast<int>(dt);
    int vx=clampOffset(t.renderOffsetX/120,maximum);
    int vy=clampOffset(t.renderOffsetY/120,maximum);
    // Keep subpixel residuals moving through the same acceleration and vector
    // bound. Integer division must not strand a nonzero offset in resume mode.
    if(!vx && t.renderOffsetX) vx=t.renderOffsetX>0?1:-1;
    if(!vy && t.renderOffsetY) vy=t.renderOffsetY>0?1:-1;
    boundResumeVector(vx,vy);
    int* offsets[]={&t.renderOffsetX,&t.renderOffsetY};
    int* velocities[]={&t.resumeVx,&t.resumeVy};
    int wanted[]={vx,vy};
    for(unsigned i=0;i<2;++i)
        *velocities[i]+=clampOffset(wanted[i]-*velocities[i],acceleration);
    // Independently moving each axis toward a bounded desired vector can
    // cross the speed circle during a turn. Bound the applied pair as well.
    boundResumeVector(t.resumeVx,t.resumeVy);
    for(unsigned i=0;i<2;++i) {
        int& v=*velocities[i];int& offset=*offsets[i];
        // A new host sample can reverse the correction. Decelerate the old
        // velocity first; do not use abs(v) to reverse it instantaneously.
        int amount=0;
        if((v>0 && offset>0) || (v<0 && offset<0)) {
            amount=absint(v)*static_cast<int>(dt);
            if(!amount && offset && dt) amount=1;
        }
        fade(offset,amount);
        if(!offset) v=0;
    }
    if(!t.renderOffsetX && !t.renderOffsetY) t.resuming=t.catchingUp=0;
}
static bool displayResumeFallback(Track& t,uint32_t now,int* x,int* y) {
    uint32_t dt=now-t.predictTick;t.predictTick=now;
    if(dt<=100) resumeFade(t,dt);
    *x+=pixel(t.renderOffsetX);*y+=pixel(t.renderOffsetY);
    t.presentedX=static_cast<int>(field<float>(t.entity,0x338))*Q+t.renderOffsetX;
    t.presentedY=static_cast<int>(field<float>(t.entity,0x33c))*Q+t.renderOffsetY;
    t.presentedTick=now;t.hasPresentation=1;return true;
}
static void retainFallbackPose(Track& t) {
    // Losing the local route must not expose the host's older position for
    // one frame. Hand the current presentation to the existing bounded fade.
    const int nativeX=static_cast<int>(field<float>(t.entity,0x338))*Q;
    const int nativeY=static_cast<int>(field<float>(t.entity,0x33c))*Q;
    if(t.resuming || t.catchingUp) {
        t.renderOffsetX=clampOffset(t.predictedX+t.renderOffsetX-nativeX,1600*Q);
        t.renderOffsetY=clampOffset(t.predictedY+t.renderOffsetY-nativeY,1600*Q);
        t.offsetX=t.offsetY=0;
    } else {
        t.offsetX=clampOffset(t.predictedX+t.renderOffsetX-nativeX,160*Q);
        t.offsetY=clampOffset(t.predictedY+t.renderOffsetY-nativeY,160*Q);
    }
    t.predicting=0;
}
static bool liveMonster(uintptr_t entity) {
    if(!entity || field<unsigned short>(entity,0x328)<20000) return false;
    uintptr_t stats=field<uintptr_t>(entity,0x400);
    return stats && (field<int>(stats,0xe0)^0x1234)>0;
}
static bool localTarget(uintptr_t game,int& row,int& col) {
    uintptr_t player=field<uintptr_t>(game,0x4b34);
    if(!player) return false;
    float x=field<float>(player,0x338),y=field<float>(player,0x33c);
    if(!(x>=0 && x<1600 && y>=0 && y<1600)) return false;
    row=static_cast<int>(y)/40;col=static_cast<int>(x)/40;
    return true;
}
static bool executable(uintptr_t address) {
#ifdef QQT_TURN_TEST_GLOBALS
    return address!=0;
#else
    if(!address) return false;
    MEMORY_BASIC_INFORMATION m={};
    if(!VirtualQuery(reinterpret_cast<void*>(address),&m,sizeof(m)) || m.State!=MEM_COMMIT) return false;
    DWORD p=m.Protect&0xff;
    return p==PAGE_EXECUTE || p==PAGE_EXECUTE_READ || p==PAGE_EXECUTE_READWRITE || p==PAGE_EXECUTE_WRITECOPY;
#endif
}
static bool readable(uintptr_t address,unsigned length) {
    // Owned x86 tests use the same actual Win32 page predicate; a nonzero
    // sentinel alone cannot make an invalid decoded-queue address readable.
    MEMORY_BASIC_INFORMATION m={};
    if(!address || !length || length>UINT32_MAX-address ||
       !VirtualQuery(reinterpret_cast<void*>(address),&m,sizeof(m)) ||
       m.State!=MEM_COMMIT || (m.Protect&(PAGE_NOACCESS|PAGE_GUARD))) return false;
    uintptr_t end=reinterpret_cast<uintptr_t>(m.BaseAddress)+m.RegionSize;
    return end>=address && end-address>=length;
}
// The existing native page predicate also applies to the owned x86 fixtures.
// ReadProcessMemory only copies these exact current-process fields; it returns
// UNKNOWN on a race with an inaccessible page instead of dereferencing it.
template<class T> static bool observationRead(uintptr_t object,unsigned offset,T& out) {
    if(!object || (object&3) || object>UINT32_MAX-offset) return false;
    const uintptr_t address=object+offset;
    if(sizeof(T)>UINT32_MAX-address || !readable(address,unsigned(sizeof(T)))) return false;
    SIZE_T copied=0;
    return ReadProcessMemory(GetCurrentProcess(),reinterpret_cast<const void*>(address),
                             &out,sizeof(T),&copied)!=FALSE && copied==sizeof(T);
}
static bool tickObservationIdentity(uintptr_t controller,TickObservationIdentity& out) {
    out={};if(!eligible() || !controller) return false;
    out.controller=controller;out.game=field<uintptr_t>(0x80724c);
    if(!out.game || !observationRead(controller,4,out.entity) || !out.entity ||
       !observationRead(controller,0x3c,out.serial) || !observationRead(controller,0x1c,out.moving) ||
       !observationRead(controller,0x44,out.native44) || !observationRead(controller,0x20,out.direction) ||
       !observationRead(out.entity,0x31c,out.sprite) || !out.sprite ||
       !observationRead(out.game,0x4b48,out.now)) return false;
    unsigned short id=0;uintptr_t stats=0;int health=0;
    if(!observationRead(out.entity,0x328,id) || id<20000 ||
       !observationRead(out.entity,0x400,stats) || !observationRead(stats,0xe0,health) || (health^0x1234)<=0 ||
       !observationRead(out.entity,0x338,out.x) || !observationRead(out.entity,0x33c,out.y) ||
       !(out.x>=0 && out.x<1600 && out.y>=0 && out.y<1600)) return false;
    out.id=id;out.nativeX=static_cast<int>(out.x*Q);out.nativeY=static_cast<int>(out.y*Q);
    out.integerX=static_cast<int>(out.x)*Q;out.integerY=static_cast<int>(out.y)*Q;
    return true;
}
static INLINE bool sameTickObservationIdentity(const TickObservationIdentity& a,const TickObservationIdentity& b) {
    return a.game && a.entity && a.sprite && a.controller && a.game==b.game && a.entity==b.entity &&
        a.sprite==b.sprite && a.controller==b.controller && a.id==b.id && a.now==b.now;
}
enum class NativeSampleSource : unsigned char { Unknown,Normal,Explicit,Continuous,Alignment };
struct NextSourceObservation {
    // This is a scalar copy only. No queue/head/node/event pointer survives.
    TickObservationIdentity before;
    unsigned serial,explicitFlag,queueCount;
    unsigned ordinarySerial;
    unsigned char ready,empty,countKnown,ordinarySingle,ordinaryDirection,retainedMoving;
};
// Record the native normal receive branch before it calls back into the
// commit. The event prefix is copied now; no event pointer is retained. This
// witness is independent of the fresh-fallback commit observation, so it does
// not relax that window's mathematical contract.
static void noteNormalReceiveSource(uintptr_t controller,uintptr_t event,int dt) {
    (void)dt; // Source proof is the normal branch, independent of dt math.
    CommitObservationWindow* window=state().commitWindow;
    if(!window || window->invalidated || !window->before.game ||
       window->before.controller!=controller || window->before.native44<0 || window->before.native44>2) return;
    if(window->advanceCalls) {window->sourceInvalid=1;return;}
    if(window->sourceCalls) {
        // One native secondary tick consumes at most one normal packet.
        window->sourceCalls=2;window->sourceValid=0;window->sourceInvalid=1;return;
    }
    window->sourceCalls=1;
    unsigned serial=0,explicitFlag=0;int moving=0;unsigned char direction=0;
    if(!event ||
       !observationRead(event,4,serial) || !observationRead(event,8,moving) ||
       !observationRead(event,0xc,explicitFlag) ||
       !observationRead(event,0x10,direction) ||
       serial!=window->before.serial+1 || moving!=1 || explicitFlag || direction>=4) {
        window->sourceInvalid=1;return;
    }
    TickObservationIdentity current={};
    if(!tickObservationIdentity(controller,current) ||
       !sameTickObservationIdentity(window->before,current) ||
       current.serial!=window->before.serial || current.native44!=window->before.native44) {
        window->sourceInvalid=1;return;
    }
    window->sourceSerial=serial;window->sourceDirection=direction;
    int cornerX=0,cornerY=0;
    if(observationRead(event,0x14,cornerX) && observationRead(event,0x18,cornerY) &&
       cornerX>=0 && cornerX<1600 && cornerY>=0 && cornerY<1600) {
        window->sourceCornerX=cornerX*Q;window->sourceCornerY=cornerY*Q;
        window->sourceCornerValid=1;
    }
}
// Normal means a completed commit. Alignment is a separate, observed normal
// receive path: 5d0c4c/5d0d49 set +44=2 and +3c before the native aligner.
static void finishNormalReceiveSource(uintptr_t controller,unsigned serial,unsigned char direction) {
    CommitObservationWindow* window=state().commitWindow;
    if(!window || state().commitWindow!=window || window->invalidated ||
       window->sourceCalls!=1 || window->sourceInvalid || window->sourceValid) return;
    if(window->sourceSerial!=serial || window->sourceDirection!=direction ||
       window->before.controller!=controller) {
        window->sourceInvalid=1;return;
    }
    TickObservationIdentity after={};
    if(!tickObservationIdentity(controller,after) ||
       !sameTickObservationIdentity(window->before,after) ||
       after.serial!=serial || after.moving!=1) {
        window->sourceInvalid=1;return;
    }
    if(after.native44==2 &&
       (after.direction==direction || after.direction==window->before.direction)) {
        window->sourceAligned=1;return;
    }
    if(after.direction!=direction || after.native44) {window->sourceInvalid=1;return;}
    window->sourceValid=1;
}
static bool captureRetainedOrdinaryPair(const TickObservationIdentity& before,NextSourceObservation& out) {
    // 5d11bd retains the consumed current node. With exactly two nodes,
    // 5d110f skips that prefix and selects the sole new ordinary tail;
    // 5d1132 may also select that same tail directly. Do not walk larger
    // queues or infer consumption from a serial delta alone.
    struct Head {uintptr_t first,last;} h={},againHead={};
    struct Node {uintptr_t next,previous,event;} first={},last={},againFirst={},againLast={};
    struct EventPrefix {unsigned time,serial;int moving;unsigned explicitFlag;} prefix={},tail={},againPrefix={},againTail={};
    static_assert(sizeof(Head)==8 && sizeof(Node)==12 && sizeof(EventPrefix)==16,"native x86 retained queue ABI");
    uintptr_t head=0,againPointer=0;
    unsigned char firstDirection=0,lastDirection=0,againFirstDirection=0,againLastDirection=0;
    if(!observationRead(before.controller,0x10,head) || !observationRead(head,0,h) ||
       !h.first || !h.last || h.first==head || h.last==head || h.first==h.last ||
       !observationRead(h.first,0,first) || !observationRead(h.last,0,last) ||
       first.previous!=head || first.next!=h.last || last.previous!=h.first || last.next!=head ||
       !first.event || !last.event || first.event==last.event ||
       !observationRead(first.event,0,prefix) || !observationRead(last.event,0,tail) ||
       prefix.explicitFlag || tail.explicitFlag || prefix.moving!=1 || tail.moving!=1 ||
       prefix.serial!=before.serial ||
       !observationRead(first.event,0x10,firstDirection) || firstDirection>=4 ||
       !observationRead(last.event,0x10,lastDirection) || lastDirection>=4) return false;
    const uint32_t delta=tail.serial-before.serial;
    if(!delta || delta>=0x80000000u) return false;
    // Copy and compare the bounded pair a second time. Nothing from this
    // queue is dereferenced after the native owner call.
    unsigned againCount=0;
    TickObservationIdentity current={};
    if(!observationRead(before.controller,0x14,againCount) || againCount!=2 ||
       !observationRead(before.controller,0x10,againPointer) || againPointer!=head ||
       !observationRead(head,0,againHead) || std::memcmp(&h,&againHead,sizeof h) ||
       !observationRead(h.first,0,againFirst) || std::memcmp(&first,&againFirst,sizeof first) ||
       !observationRead(h.last,0,againLast) || std::memcmp(&last,&againLast,sizeof last) ||
       !observationRead(first.event,0,againPrefix) || std::memcmp(&prefix,&againPrefix,sizeof prefix) ||
       !observationRead(last.event,0,againTail) || std::memcmp(&tail,&againTail,sizeof tail) ||
       !observationRead(first.event,0x10,againFirstDirection) || againFirstDirection!=firstDirection ||
       !observationRead(last.event,0x10,againLastDirection) || againLastDirection!=lastDirection ||
       !tickObservationIdentity(before.controller,current) ||
       !sameTickObservationIdentity(before,current) || current.serial!=before.serial ||
       current.native44!=before.native44) return false;
    out.ordinarySerial=tail.serial;out.ordinaryDirection=lastDirection;
    // One unambiguous new candidate, with a proved current retained prefix.
    // The legacy count1 ready/+1 witness remains unset.
    out.ordinarySingle=1;return true;
}
static NextSourceObservation captureNextSource(const TickObservationIdentity& before,bool valid) {
    NextSourceObservation out={};out.before=before;
    if(!valid) return out;
    unsigned count=0;
    if(!observationRead(before.controller,0x14,count)) return out;
    out.countKnown=1;out.queueCount=count;
    if(count==0) {out.empty=1;return out;}
    if(count==2) {captureRetainedOrdinaryPair(before,out);return out;}
    // Only a sole new node or the separately proved current+new pair is
    // covered. Never walk larger lists or manufacture a source from a miss.
    if(count!=1) return out;
    uintptr_t head=0;
    struct Head {uintptr_t first,last;} h={};
    struct Node {uintptr_t next,previous,event;} n={};
    struct EventPrefix {unsigned time,serial;int moving;unsigned explicitFlag;} event={};
    static_assert(sizeof(Head)==8 && sizeof(Node)==12 && sizeof(EventPrefix)==16,"native x86 queue header ABI");
    if(!observationRead(before.controller,0x10,head) ||
       !observationRead(head,0,h) || !h.first || h.first==head || h.first!=h.last ||
       !observationRead(h.first,0,n) || n.next!=head || n.previous!=head ||
       !observationRead(n.event,0,event) ||
       (!event.explicitFlag && event.moving!=0 && event.moving!=1)) return out;
    // Preserve the legacy +1 witness. A separate sole ordinary candidate can
    // certify a completed gap commit without pretending that5d0a54 ran:
    // +2/+3 use5d1179 directly, >=5 may take5d1132 with this sole node.
    const bool legacyReady=event.serial==before.serial+1;
    const uint32_t delta=event.serial-before.serial;
    unsigned char direction=0;
    const bool ordinarySingle=!event.explicitFlag && event.moving==1 && delta && delta<0x80000000u &&
        observationRead(n.event,0x10,direction) && direction<4;
    const bool retainedMoving=!event.explicitFlag && event.moving==1 && event.serial==before.serial;
    if(!legacyReady && !ordinarySingle && !retainedMoving) return out;
    // Recheck only current controller/actor identity. The snapshot is useful
    // solely in this owner call; it is never cached on a Track or replayed.
    TickObservationIdentity current={};
    if(!tickObservationIdentity(before.controller,current) ||
       !sameTickObservationIdentity(before,current) || current.serial!=before.serial ||
       current.native44!=before.native44) return out;
    if(retainedMoving) out.retainedMoving=1;
    if(legacyReady) {out.serial=event.serial;out.explicitFlag=event.explicitFlag;out.ready=1;}
    if(ordinarySingle) {out.ordinarySerial=event.serial;out.ordinaryDirection=direction;out.ordinarySingle=1;}
    return out;
}
static bool completedOrdinarySingle(const NextSourceObservation& observed,
                                    const CommitObservationWindow& window,bool windowUsable,
                                    const TickObservationIdentity& after) {
    // No queue/event pointer is read after native. The independently proved
    // single-candidate selector must actually publish the captured forward serial
    // and ordinary state. Ambiguous/mixed callbacks or nested scopes cannot
    // turn a serial change alone into authority freshness.
    return windowUsable && !window.invalidated && observed.ordinarySingle &&
        !window.sourceCalls && !window.sourceInvalid && !window.advanceCalls && !window.advanceInvalid &&
        sameTickObservationIdentity(observed.before,window.before) &&
        observed.before.serial==window.before.serial &&
        sameTickObservationIdentity(observed.before,after) &&
        after.serial==observed.ordinarySerial && after.serial!=observed.before.serial &&
        after.moving==1 && after.direction==observed.ordinaryDirection && after.native44==0;
}
static NativeSampleSource consumedSource(const NextSourceObservation& observed,
                                         const CommitObservationWindow& window,bool windowUsable,
                                         const TickObservationIdentity& after) {
    // No decoded-event or list access occurs here, including after native
    // removal/free, nested ticks or a scene reset.
    if(!sameTickObservationIdentity(observed.before,after)) return NativeSampleSource::Unknown;
    // The executed no-commit native branch is positive evidence even while
    // 5d110f skips a retained same-serial queue node. It is not a packet
    // commit and never borrows a source from the unconsumed queue prefix.
    if(windowUsable && window.advanceCalls==1 && window.advanceValid &&
       !window.advanceInvalid && !window.sourceCalls &&
       after.serial==observed.before.serial && after.moving==observed.before.moving &&
       after.direction==observed.before.direction) {
        if(window.advanceKind==1 && !observed.before.native44 && !after.native44)
            return NativeSampleSource::Continuous;
        if(window.advanceKind==2 && observed.before.native44>=1 && observed.before.native44<=2 &&
           after.native44>=0 && after.native44<=2) return NativeSampleSource::Alignment;
    }
    if(windowUsable && window.sourceCalls==1 && !window.sourceInvalid &&
       window.sourceAligned && after.serial==window.sourceSerial && after.native44==2)
        return NativeSampleSource::Alignment;
    if(
       observed.before.serial+1!=after.serial || after.serial==observed.before.serial)
        return NativeSampleSource::Unknown;
    // A count==1 explicit event that was actually consumed stays explicit.
    // Same-serial explicit is not a normal source either; it is handled by the
    // conservative sourceBoundary below when it was not consumed.
    if(observed.ready && observed.explicitFlag)
        return after.serial==observed.serial?NativeSampleSource::Explicit:NativeSampleSource::Unknown;
    // The normal stop branch (event.moving==0) does not call the receive hook.
    // A single proven ordinary event consumed with serial+1 is its witness.
    if(observed.ready && observed.serial==after.serial && after.moving==0)
        return NativeSampleSource::Normal;
    // Moving ordinary packets: only the real 0x5d0a54 normal branch may
    // certify Normal. This is the count>=2 fix; a queue peek alone is not
    // enough because 0x5d0a65 may handle any explicit node and warp.
    if(windowUsable && window.sourceCalls==1 && window.sourceValid &&
       window.sourceSerial==after.serial && window.sourceDirection==after.direction)
        return NativeSampleSource::Normal;
    return NativeSampleSource::Unknown;
}
static void discardReplacedTickPresentation(const TickObservationIdentity& before) {
    for(auto& t:state().tracks) {
        if(t.game==before.game && t.entity==before.entity && t.sprite==before.sprite &&
           t.controller==before.controller && t.id==before.id) t={};
    }
}
static void discardUnobservedControllerPresentation(uintptr_t controller,
                                                     const TickObservationIdentity& current,bool validCurrent) {
    for(auto& t:state().tracks) {
        // Current identity is used only to withdraw presentation, never to
        // repair a missing entry witness or to label the event ordinary.
        if((controller && t.controller==controller) ||
           (validCurrent && t.game==current.game && t.entity==current.entity &&
            t.sprite==current.sprite && t.id==current.id)) t={};
    }
}

class CommitObservationScope {
    CommitObservationWindow& window;
    bool installed;
public:
    CommitObservationScope(CommitObservationWindow& target,const TickObservationIdentity& before,bool valid)
        :window(target),installed(valid) {
        window={};window.before=before;
        window.previous=state().commitWindow;
        // A nested native tick cannot lend its commit to an outer tick. The
        // outer stack address is restored, but its evidence stays invalid.
        if(window.previous) window.previous->invalidated=1;
        // Even an invalid-identity nested tick still calls native. It must not
        // lend any inner receive/commit to a live outer observation window.
        if(!installed) return;
        if(state().scene==before.game && static_cast<int32_t>(before.now-state().sceneTick)>=0 &&
           before.moving==1 && !before.native44) {
            for(const auto& t:state().tracks) {
                if(t.game==before.game && t.entity==before.entity && t.sprite==before.sprite &&
                   t.controller==before.controller && t.id==before.id && t.serial==before.serial &&
                   t.hasPresentation && t.resuming && !t.predicting && !t.nativeAdjusting &&
                   static_cast<uint32_t>(before.now-t.presentedTick)<=250) {
                    window.active=1;break;
                }
            }
        }
        state().commitWindow=&window;
    }
    ~CommitObservationScope() {
        // track()/draw may clear State on a scene/clock boundary. Never
        // reinstall an old stack pointer after such a reset or replacement.
        if(installed && state().commitWindow==&window) state().commitWindow=window.previous;
    }
    CommitObservationScope(const CommitObservationScope&)=delete;
    CommitObservationScope& operator=(const CommitObservationScope&)=delete;
};
static CommitObservationCut beginCommitObservation(uintptr_t controller,unsigned serial,unsigned char direction) {
    CommitObservationCut cut={};CommitObservationWindow* window=state().commitWindow;
    if(!window || !window->active || window->invalidated || controller!=window->before.controller) return cut;
    if(window->attempted || direction>=4 || serial!=window->before.serial+1) {window->invalidated=1;return cut;}
    window->attempted=1;TickObservationIdentity before={};
    if(!tickObservationIdentity(controller,before) || !sameTickObservationIdentity(window->before,before) ||
       state().scene!=before.game || before.serial!=window->before.serial || before.moving!=1 || before.native44) {
        window->invalidated=1;return cut;
    }
    cut.window=window;cut.nativeX=before.nativeX;cut.nativeY=before.nativeY;
    cut.x=before.x;cut.y=before.y;cut.serial=serial;cut.direction=direction;cut.valid=1;return cut;
}
static void finishCommitObservation(const CommitObservationCut& cut,bool checkLastSetter) {
    if(!cut.valid || !cut.window || state().commitWindow!=cut.window) return;
    CommitObservationWindow& window=*cut.window;
    if(!window.active || window.invalidated || window.recorded) {window.invalidated=1;return;}
    TickObservationIdentity after={};
    if(!tickObservationIdentity(window.before.controller,after) || !sameTickObservationIdentity(window.before,after) ||
       state().scene!=after.game || after.serial!=cut.serial || after.direction!=cut.direction || after.moving!=1 || after.native44) {
        window.invalidated=1;return;
    }
    if(checkLastSetter) {
        float lastX=0,lastY=0;
        if(!observationRead(after.entity,0x3a8,lastX) || !observationRead(after.entity,0x3ac,lastY) ||
           lastX!=cut.x || lastY!=cut.y) {window.invalidated=1;return;}
    }
    window.commitX=after.nativeX-cut.nativeX;window.commitY=after.nativeY-cut.nativeY;
    window.serial=after.serial;window.recorded=1;
}
static bool observedNonCommitMotion(const CommitObservationWindow& window,const TickObservationIdentity& after,
                                    int& x,int& y) {
    x=y=0;
    if(!window.active || window.invalidated || !window.recorded || state().commitWindow!=&window ||
       state().scene!=after.game || !sameTickObservationIdentity(window.before,after) ||
       after.serial!=window.serial || after.serial!=window.before.serial+1 || after.native44) return false;
    // Actual current-tick native displacement minus only the observed commit.
    // No packet destination, decoded speed or elapsed-time estimate enters it.
    x=after.nativeX-window.before.nativeX-window.commitX;
    y=after.nativeY-window.before.nativeY-window.commitY;
    return true;
}

static bool routeDirection(uintptr_t entity,int fromRow,int fromCol,int toRow,int toCol,unsigned char& direction) {
    if(fromRow<0 || fromRow>=40 || fromCol<0 || fromCol>=40 ||
       toRow<0 || toRow>=40 || toCol<0 || toCol>=40 ||
       (fromRow==toRow && fromCol==toCol)) return false;
    uintptr_t finder=field<uintptr_t>(entity,0x8f8);
    if(!readable(finder,sizeof(uintptr_t))) return false;
    uintptr_t table=field<uintptr_t>(finder);
    if(!readable(table,2*sizeof(uintptr_t))) return false;
    uintptr_t method=field<uintptr_t>(table,4);
    // +0x8f8 is not a pathfinder contract for every NPC/Boss class. An
    // executable virtual method may write scalar data into the output,
    // which must never be read or freed as a vector. Only the verified
    // 0x5f10d3 implementation returns the NativePath layout and ownership.
    if(method!=nativeAddress(0x5f10d3) || !executable(method)) return false;
    // Native 5f1643: +byte0 is world-right(0), -byte1 is world-up(1).
    // The finder point is (column,row), although our grid helpers use(row,col).
    unsigned char start[3]={static_cast<unsigned char>(fromCol),static_cast<unsigned char>(fromRow),0};
    unsigned char target[3]={static_cast<unsigned char>(toCol),static_cast<unsigned char>(toRow),0};
    NativePath path={};
    int result=reinterpret_cast<Pathfind>(method)(finder,start,target,&path);
    bool valid=false;
    if(result && path.begin && path.end>=path.begin && path.capacity>=path.end &&
       path.end-path.begin>=3 && path.end-path.begin<=1600*3 &&
       (path.end-path.begin)%3==0 && path.begin[2]<4) {
        // Native path nodes are (column, row, direction); the first node is
        // the current cell and its direction is the next edge of the path.
        direction=path.begin[2];
        valid=true;
    }
    if(path.begin) reinterpret_cast<FreePath>(nativeAddress(0x61fe7f))(path.begin);
    return valid;
}
// Client5bb5bf..5bb66f prepares finder.region from entity+91c immediately
// before the virtual query. On a secondary the native AI never does this:
// a valid finder can retain its constructor's empty polygon forever.
// Client5f0c8a: ECX=finder, one NativePath/vector argument, RET4; it copies
// the polygon into finder+14, or builds the default map rectangle if empty.
static bool autonomyRegionVector(uintptr_t object,unsigned offset,NativePath& path,unsigned& length) {
    if(!observationRead(object,offset,path)) return false;
    const uintptr_t begin=reinterpret_cast<uintptr_t>(path.begin);
    const uintptr_t end=reinterpret_cast<uintptr_t>(path.end);
    const uintptr_t capacity=reinterpret_cast<uintptr_t>(path.capacity);
    if(!begin) {length=0;return !end && !capacity;}
    if(end<begin || capacity<end || end-begin>1600*3 || (end-begin)%3) return false;
    length=static_cast<unsigned>(end-begin);return !length || readable(begin,length);
}
static bool autonomyRegionBytes(uintptr_t address,unsigned length,unsigned char* out) {
    if(!length) return true;
    SIZE_T copied=0;
    return length<=1600*3 && readable(address,length) &&
        ReadProcessMemory(GetCurrentProcess(),reinterpret_cast<const void*>(address),out,length,&copied)!=FALSE && copied==length;
}
static bool prepareAutonomyRegion(uintptr_t game,uintptr_t entity,uint64_t& signature) {
    uintptr_t finder=0,table=0,method=0,owner=0;
    if(game>UINT32_MAX-0x1310 ||
       !observationRead(entity,0x8f8,finder) || !observationRead(finder,0,table) ||
       !observationRead(table,4,method) || method!=nativeAddress(0x5f10d3) ||
       !observationRead(finder,0x24,owner) || owner!=game+0x1310) return false;
    NativePath source={},current={};unsigned sourceLength=0,currentLength=0;
    if(!autonomyRegionVector(entity,0x91c,source,sourceLength) ||
       !autonomyRegionVector(finder,0x14,current,currentLength)) return false;
    unsigned char desired[1600*3],prepared[1600*3];unsigned desiredLength=sourceLength;
    if(sourceLength) {
        if(!autonomyRegionBytes(reinterpret_cast<uintptr_t>(source.begin),sourceLength,desired)) return false;
    } else {
        // The native empty-source fallback (5f0cc4..5f0d0f), not a guessed
        // region origin. Adventure actors normally provide their own polygon.
        const unsigned columns=field<unsigned char>(0x7f6a7c),rows=field<unsigned char>(0x7f6a7d);
        if(!columns || columns>40 || !rows || rows>40) return false;
        const unsigned char rectangle[12]={0,0,0,static_cast<unsigned char>(columns-1),0,0,
            static_cast<unsigned char>(columns-1),static_cast<unsigned char>(rows-1),0,
            0,static_cast<unsigned char>(rows-1),0};
        for(unsigned i=0;i<12;++i) desired[i]=rectangle[i];desiredLength=12;
    }
    signature=14695981039346656037ULL;
    for(unsigned i=0;i<desiredLength;++i) {signature^=desired[i];signature*=1099511628211ULL;}
    const uint32_t identity[3]={static_cast<uint32_t>(finder),static_cast<uint32_t>(owner),desiredLength};
    for(unsigned word:identity) for(unsigned byte=0;byte<4;++byte) {
        signature^=(word>>(8*byte))&255;signature*=1099511628211ULL;
    }
    const auto matches=[&]() {
        if(currentLength!=desiredLength ||
           !autonomyRegionBytes(reinterpret_cast<uintptr_t>(current.begin),currentLength,prepared)) return false;
        for(unsigned i=0;i<desiredLength;++i) if(prepared[i]!=desired[i]) return false;
        return true;
    };
    // Compare real content every time. A same-address actor/region rebuild,
    // native polygon preparation, or in-place edit cannot revive a cache.
    if(matches()) return true;
    const uintptr_t prepare=nativeAddress(0x5f0c8a);
    if(!executable(prepare)) return false;
    NativePath input={};
    if(sourceLength) {input.begin=desired;input.end=input.capacity=desired+sourceLength;}
    using PrepareRegion=void(QQT_ROUTE_CALL *)(uintptr_t,const NativePath*);
    reinterpret_cast<PrepareRegion>(prepare)(finder,&input);
    if(!autonomyRegionVector(finder,0x14,current,currentLength)) return false;
    return matches();
}
static bool startNextCell(Track& t,int row,int col,bool boundedAlignment=false) {
    int hereRow=cell(t.predictedY),hereCol=cell(t.predictedX);
    unsigned char d=0;
    if(!routeDirection(t.entity,hereRow,hereCol,row,col,d)) {
        failedRoute(t,t.predictTick);++state().pathFailures;return false;
    }
    const int dx=d==0?1:d==2?-1:0;
    const int dy=d==3?1:d==1?-1:0;
    int nextRow=hereRow+dy,nextCol=hereCol+dx;
    if(nextRow<0 || nextRow>=40 || nextCol<0 || nextCol>=40) return false;
    // Keep the route on the grid's horizontal/vertical centre line. A host
    // correction may put the actor off-centre; absorb that alignment into the
    // visual offset so it never creates a diagonal step or a visible jump.
    if(dx) {
        const int line=center(hereRow);
        t.renderOffsetY+=t.predictedY-line;t.predictedY=line;
    } else {
        const int line=center(hereCol);
        t.renderOffsetX+=t.predictedX-line;t.predictedX=line;
    }
    // The previous correction may finish immediately before this new grid
    // alignment. Keep its replacement offset on the ordinary bounded path;
    // otherwise recovery could drop a13px residual into the old350Q/ms fade.
    if(boundedAlignment && (t.renderOffsetX || t.renderOffsetY))
        beginOrdinaryCorrection(t,t.predictTick);
    t.direction=d;t.nextX=center(nextCol);t.nextY=center(nextRow);
    t.routeRevision=state().routeRevision;
    t.routeFailureSet=0;
    t.atWaypoint=0;
    return true;
}
static INLINE void forgetTurns(Track& t) {
    t.turnCount=t.turnSegment=t.turnOverflow=0;
}
// Native fields are IEEE binary32. Compare their exact values to the drawn
// Q10 point without truncation, raster rounding, epsilon or FP environment.
// In units of2^-149, binary32 is mantissa<<(exponent-1) (subnormals:shift0)
// and a Q10 coordinate is visibleQ<<139. Five32-bit words hold either axis.
static INLINE bool ordinaryDisplayWithin30Bits(uint32_t nativeX,uint32_t nativeY,int visibleX,int visibleY) {
    const uint32_t bits[2]={nativeX,nativeY};const int visible[2]={visibleX,visibleY};
    uint32_t total[10]={};
    for(unsigned axis=0;axis<2;++axis) {
        uint32_t raw=bits[axis];
        if(!(raw&0x7fffffffU)) raw=0; // Both signed zeros are zero.
        if(raw>=0x44c80000U) return false; // Outside0<=native<1600, NaN or infinity.
        const int q=visible[axis];
        if(q<-30*Q || q>1630*Q) return false;
        const unsigned exponent=raw>>23;
        const uint32_t mantissa=(raw&0x7fffffU)|(exponent?0x800000U:0);
        const unsigned shift=exponent?exponent-1:0,word=shift/32,bit=shift%32;
        uint32_t delta[5]={};delta[word]=mantissa<<bit;
        if(bit && word+1<5) delta[word+1]=mantissa>>(32-bit);
        const uint32_t target=static_cast<uint32_t>(q<0?-q:q)<<11;
        if(q<0) delta[4]+=target;
        else if(delta[4]>=target) delta[4]-=target;
        else {
            uint64_t borrow=0;
            for(unsigned i=0;i<5;++i) {
                const uint64_t from=i==4?target:0;
                const uint64_t sub=static_cast<uint64_t>(delta[i])+borrow;
                delta[i]=static_cast<uint32_t>(from-sub);borrow=from<sub;
            }
        }
        // |axis|>30 already excludes the Euclidean ball. This also bounds
        // the two squares' sum below2^309, inside the ten-word accumulator.
        const uint32_t radius=30U<<21;
        if(delta[4]>radius) return false;
        if(delta[4]==radius && (delta[0]||delta[1]||delta[2]||delta[3])) return false;
        uint32_t square[10]={};
        for(unsigned i=0;i<5;++i) {
            uint64_t carry=0;
            for(unsigned j=0;j<5;++j) {
                const uint64_t value=static_cast<uint64_t>(delta[i])*delta[j]+square[i+j]+carry;
                square[i+j]=static_cast<uint32_t>(value);carry=value>>32;
            }
            square[i+5]=static_cast<uint32_t>(carry);
        }
        uint64_t carry=0;
        for(unsigned i=0;i<10;++i) {
            const uint64_t value=static_cast<uint64_t>(total[i])+square[i]+carry;
            total[i]=static_cast<uint32_t>(value);carry=value>>32;
        }
    }
    // 30^2 *2^298 = (900<<10) in word9, with all lower words zero.
    const uint32_t limit=900U<<10;
    if(total[9]!=limit) return total[9]<limit;
    for(unsigned i=0;i<9;++i) if(total[i]) return false;
    return true; // Exact equality is retained.
}

static INLINE bool ordinaryHostPosition(const Track& t,int& x,int& y) {
    const float nx=field<float>(t.entity,0x338),ny=field<float>(t.entity,0x33c);
    if(!(nx>=0 && nx<1600 && ny>=0 && ny<1600)) return false;
    x=static_cast<int>(nx*Q);y=static_cast<int>(ny*Q);return true;
}
#include "turn_route_chase.h"
static INLINE void restoreRoutedCorrectionVector(Track& t) {
    if(!t.routedChase) return;
    // Routed correctionVx is a speed, not an X velocity. Use the same
    // Cartesian handoff as routedHostChase; retain the sub-Q10 remainder.
    t.correctionVx=double(t.resumeVx)*1000/Q;
    t.correctionVy=double(t.resumeVy)*1000/Q;
}
#define QQT_TURN_PLAIN_ADVANCE_OBSERVATION 1
#define QQT_TURN_CONTINUOUS_SOURCE 1
struct EndpointRepairRecord {
    unsigned sequence;
    uintptr_t game,entity,controller;
    unsigned id,tick,serial,direction;
    int x,y,cornerX,cornerY,endX,endY,phaseBefore,phaseAfter;
};
struct EndpointRepairDiagnostics {
    unsigned published;
    EndpointRepairRecord records[64];
};
static EndpointRepairDiagnostics endpointRepairDiagnostics;

// Native enqueue (5d0945, same serial) refreshes +24..+30 but leaves the
// completed middle-leg latch +34==1 unchanged. At the new corner this can
// send all later advances directly to the final leg, where its unchanged
// longitudinal endpoint clamps every step to zero. Resume only the proven
// exact-corner subdomain: no position, direction, serial or queue is changed.
static bool repairCompletedEndpoint(const TickObservationIdentity& before) {
    if(before.moving!=1 || before.native44 || before.direction>=4) return false;
    struct Waypoints {int cornerX,cornerY,endX,endY;} path={};
    int phase=0;
    if(!observationRead(before.controller,0x34,phase) || phase!=1 ||
       !observationRead(before.controller,0x24,path) ||
       path.cornerX<=0 || path.cornerY<=0 || path.cornerX>=1600 || path.cornerY>=1600 ||
       path.endX<0 || path.endY<0 || path.endX>=1600 || path.endY>=1600 ||
       before.x!=static_cast<float>(path.cornerX) || before.y!=static_cast<float>(path.cornerY)) return false;
    const bool horizontal=before.direction==0 || before.direction==2;
    if(horizontal?path.endY==path.cornerY:path.endX==path.cornerX) return false;
    field<int>(before.controller,0x34)=-1;
    auto& d=endpointRepairDiagnostics;
    const unsigned sequence=d.published+1;
    auto& r=d.records[(sequence-1)%64];r.sequence=0;
    r.game=before.game;r.entity=before.entity;r.controller=before.controller;
    r.id=before.id;r.tick=before.now;r.serial=before.serial;r.direction=before.direction;
    r.x=path.cornerX;r.y=path.cornerY;r.cornerX=path.cornerX;r.cornerY=path.cornerY;
    r.endX=path.endX;r.endY=path.endY;r.phaseBefore=phase;r.phaseAfter=-1;
    MemoryBarrier();r.sequence=sequence;MemoryBarrier();d.published=sequence;
    return true;
}
// Only the call at 0x5d0a5b is redirected here. The caller has already chosen
// plain 0x5d13c2 advance instead of a queue commit or +0x44 correction. Observe
// actual native displacement; do not infer it from a queue peek or speed*dt.
static void observeNativeStep(uintptr_t controller,int elapsed,unsigned char kind) {
    CommitObservationWindow* window=state().commitWindow;
    TickObservationIdentity before={};
    const bool owned=window && !window->invalidated &&
        window->before.controller==controller;
    bool valid=false;
    if(owned) {
        if(window->advanceCalls) {
            window->advanceCalls=2;window->advanceValid=0;window->advanceInvalid=1;
        } else {
            window->advanceCalls=1;
            window->advanceKind=kind;
            valid=!window->sourceCalls && tickObservationIdentity(controller,before) &&
                sameTickObservationIdentity(window->before,before) &&
                before.serial==window->before.serial &&
                before.moving==window->before.moving &&
                before.direction==window->before.direction &&
                (kind==1?!before.native44:(before.native44==1 || before.native44==2));
            if(!valid) window->advanceInvalid=1;
        }
    }
    if(QQT_UNIFIED_NATIVE_TRAJECTORY && valid && kind==1 && elapsed>0 && elapsed<=100)
        repairCompletedEndpoint(before);
    reinterpret_cast<Advance>(nativeAddress(kind==1?0x5d13c2:0x5d0f2b))(controller,elapsed);
    if(!valid || state().commitWindow!=window || window->invalidated ||
       window->advanceInvalid || window->sourceCalls) return;
    TickObservationIdentity after={};
    if(!tickObservationIdentity(controller,after) ||
       !sameTickObservationIdentity(before,after) || after.serial!=before.serial ||
       after.moving!=before.moving || after.direction!=before.direction ||
       (kind==1?after.native44!=0:(after.native44<0 || after.native44>2))) {
        window->advanceInvalid=1;return;
    }
    window->advanceX=after.nativeX-before.nativeX;
    window->advanceY=after.nativeY-before.nativeY;
    window->advanceValid=1;
}
__declspec(noinline)
void advanceRemoteOnly(uintptr_t controller,int elapsed) {observeNativeStep(controller,elapsed,1);}
// Exact 5d09ed -> 5d0f2b thiscall(elapsed), ret4; the native aligner still
// executes once. No queue, serial, collision or actor coordinates are written.
__declspec(noinline)
void adjustRemoteOnly(uintptr_t controller,int elapsed) {observeNativeStep(controller,elapsed,2);}
static void unknownSourceFallback(Track& t,const TickObservationIdentity& before,
                                  const TickObservationIdentity& after,
                                  int advanceX=0,int advanceY=0) {
    const uint32_t now=after.now;
    // Defensive: a competitive Boss must never enter the PVE Unknown-source
    // integrator even if a future call site bypasses the tick branch.
    if(competitiveBossEntity(t.entity)) {resetBossPresentation(t,now);return;}
    const bool hadFresh=t.resuming!=0;
    restoreRoutedCorrectionVector(t);
    const int visibleX=t.hasPresentation?t.presentedX:before.integerX;
    const int visibleY=t.hasPresentation?t.presentedY:before.integerY;
    t.renderOffsetX=clampOffset(visibleX-before.integerX,1600*Q);
    t.renderOffsetY=clampOffset(visibleY-before.integerY,1600*Q);
    if(hadFresh) {
        // Carry the existing bounded velocity across the conservative source
        // boundary. Repeated packets cannot restart it or its clock.
        t.correctionVx=static_cast<double>(t.resumeVx)*1000/Q;
        t.correctionVy=static_cast<double>(t.resumeVy)*1000/Q;
        t.correctionFractionX=t.correctionFractionY=0;t.correctionStarted=now;
        t.catchingUp=1;
    }
    t.resuming=0;
    if(!t.catchingUp && !t.sourceUnknown) beginOrdinaryCorrection(t,now);
    const uint32_t dt=now-t.predictTick;
    if(t.hasPresentation && dt<=100) ordinaryFade(t,dt);
    // A previous Unknown still forbids independent routing. It does not
    // erase a later, separately witnessed native walking step: doing so
    // replaces native locomotion with the <=100px/s correction speed alone.
    const int retainedX=before.integerX+t.renderOffsetX+advanceX;
    const int retainedY=before.integerY+t.renderOffsetY+advanceY;
    t.predictedX=after.integerX;t.predictedY=after.integerY;
    t.renderOffsetX=clampOffset(retainedX-after.integerX,1600*Q);
    t.renderOffsetY=clampOffset(retainedY-after.integerY,1600*Q);
    t.offsetX=t.offsetY=0;t.predicting=0;t.held=0;t.ordinaryRoute=0;
    t.hostChasing=t.routedChase=0;t.sourceUnknown=1;t.atWaypoint=1;
    t.catchingUp=(t.renderOffsetX || t.renderOffsetY)?1:0;
    t.predictTick=now;t.presentedX=retainedX;t.presentedY=retainedY;
    t.presentedTick=now;t.hasPresentation=1;
    // Source UNKNOWN is a presentation limitation, never a native correction
    // or an authority decision. No position/serial/queue native field is set.
}

static void advancePrediction(Track& t,uint32_t now) {
    uint32_t dt=now-t.predictTick;t.predictTick=now;
    const bool boundedAlignment=t.ordinaryRoute || t.catchingUp;
    const bool skippedInterval=dt>100;
    if(skippedInterval) {
        t.atWaypoint=1;forgetTurns(t);
        if(!t.hostChasing) return;
        // Observe the current base/cursor without integrating the skipped time.
        dt=0;
    }
    if(t.hostChasing) {
        unsigned edgeBudget=64;
        if(t.routedChase) {routedHostChase(t,now,dt,edgeBudget);finishChaseBudget(edgeBudget);return;}
        if((dt || skippedInterval) && t.hasPresentation) {
            Track preview=t;
            if(!ordinaryHostPosition(preview,preview.predictedX,preview.predictedY)) {beginRoutedChase(t);finishChaseBudget(edgeBudget);return;}
            resumeFade(preview,dt);
            if(!chaseFrameSegmentOpen(t,t.presentedX,t.presentedY,preview.predictedX+preview.renderOffsetX,
                                  preview.predictedY+preview.renderOffsetY,edgeBudget)) {
                beginRoutedChase(t);routedHostChase(t,now,dt,edgeBudget);finishChaseBudget(edgeBudget);return;
            }
        }
        finishChaseBudget(edgeBudget);
        // During a real>30px chase only, use the native controller's continuous
        // motion as the base. An independent route going the other way cannot
        // outrun the100px/s correction and falsely report convergence.
        if(!ordinaryHostPosition(t,t.predictedX,t.predictedY)) {
            t.hostChasing=t.catchingUp=t.predicting=0;return;
        }
        resumeFade(t,dt);
        // Integer host packets can perturb the destination by a fraction of
        // one pixel forever. Inside one display pixel, hand the exact pose,
        // residual and velocity back to the independent bounded aligner.
        // Nothing is snapped or zeroed, and subsequent draws may route freely.
        const double errorX=static_cast<double>(t.renderOffsetX)/Q+t.correctionFractionX;
        const double errorY=static_cast<double>(t.renderOffsetY)/Q+t.correctionFractionY;
        if(!t.catchingUp || correctionLength(errorX,errorY)<=1) {
            const int gridBaseX=static_cast<int>(field<float>(t.entity,0x338))*Q;
            const int gridBaseY=static_cast<int>(field<float>(t.entity,0x33c))*Q;
            t.renderOffsetX+=t.predictedX-gridBaseX;
            t.renderOffsetY+=t.predictedY-gridBaseY;
            t.predictedX=gridBaseX;t.predictedY=gridBaseY;
            t.hostChasing=0;t.predicting=0;t.atWaypoint=1;
            t.offsetX=t.offsetY=0;
            if(t.renderOffsetX || t.renderOffsetY) beginOrdinaryCorrection(t,now);
        }
        return;
    }
    // Recheck at most once per topology revision, including an edge that is
    // already in progress. Waiting for its next centre can draw through a new
    // bubble before falling back to the host's earlier position.
    if(t.predicting && t.moving && dt && t.routeRevision!=state().routeRevision) {
        t.routeRevision=state().routeRevision;
        int row,col;
        if(localTarget(t.game,row,col) && !t.atWaypoint) {
            int fromRow=cell(t.nextY)-(t.direction==3?1:t.direction==1?-1:0);
            int fromCol=cell(t.nextX)-(t.direction==0?1:t.direction==2?-1:0);
            unsigned char direction=0;
            if(!routeDirection(t.entity,fromRow,fromCol,row,col,direction) || direction!=t.direction) {
                failedRoute(t,now);
                ++state().pathFailures;
                retainFallbackPose(t);return;
            }
        }
    }
    if(t.resuming || t.catchingUp) resumeFade(t,dt);
    else {
        fadePresentationOffset(t.renderOffsetX,t.renderOffsetY,dt);
    }
    if(!t.predicting || !t.moving || !dt) return;
    int row,col;
    if(!localTarget(t.game,row,col)) return;
    t.targetRow=row;t.targetCol=col;
    float speed=field<float>(t.entity,0x3b0);
    if(!(speed>0.01f && speed<100.0f)) return;
    int remaining=static_cast<int>(speed*static_cast<float>(dt)*0.04f*Q);
    if(remaining<=0) return;
    for(int pass=0;pass<8 && remaining>0;++pass) {
        if(t.atWaypoint) {
            if(cell(t.predictedY)==row && cell(t.predictedX)==col) return;
            if(!startNextCell(t,row,col,boundedAlignment)) {retainFallbackPose(t);return;}
        }
        const bool horizontal=t.direction==0 || t.direction==2;
        int distance=horizontal?absint(t.nextX-t.predictedX):absint(t.nextY-t.predictedY);
        if(!distance) {t.atWaypoint=1;continue;}
        int move=remaining<distance?remaining:distance;
        int direction=horizontal?(t.nextX>t.predictedX?1:-1):(t.nextY>t.predictedY?1:-1);
        if(horizontal) t.predictedX+=direction*move;
        else t.predictedY+=direction*move;
        remaining-=move;
        if(move==distance) t.atWaypoint=1;
    }
}
static bool activatePrediction(Track& t,uint32_t now) {
    // A competitive Boss has no verified PVE finder and must not be predicted
    // toward the local player. Its presentation comes only from real turns.
    if(competitiveBossEntity(t.entity)) return false;
    if(t.sourceUnknown) return false;
    if(t.predicting) return true;
    if(t.nativeAdjusting || t.resuming) return false;
    // Multiple draw passes in one simulation tick must share a failed query.
    // A new tick, topology revision or accepted host serial permits retry.
    if(t.routeFailureSet && t.routeFailureTick==now &&
       t.routeFailureRevision==state().routeRevision) return false;
    if(!liveMonster(t.entity)) return false;
    int row,col;
    if(!localTarget(t.game,row,col)) return false;
    int x=static_cast<int>(field<float>(t.entity,0x338));
    int y=static_cast<int>(field<float>(t.entity,0x33c));
    if(x<0 || x>=1600 || y<0 || y>=1600) return false;
    unsigned char direction=0;
    if((y/40!=row || x/40!=col) &&
       !routeDirection(t.entity,y/40,x/40,row,col,direction)) {
        failedRoute(t,now);return false;
    }
    // First activation and route recovery continue from the fallback's
    // visible pose; clearing it would undo the previous frame's correction.
    decay(t,now);
    t.predictedX=x*Q;t.predictedY=y*Q;
    // An ordinary catch-up may recover its finder before the offset reaches
    // zero. Keep that bounded correction, rather than blocking route recovery.
    if(!t.catchingUp) {t.renderOffsetX=t.offsetX;t.renderOffsetY=t.offsetY;}
    t.offsetX=t.offsetY=0;
    t.targetRow=row;t.targetCol=col;t.atWaypoint=1;t.predictTick=now;
    t.routeRevision=state().routeRevision;
    t.routeFailureSet=0;
    t.predicting=1;
    return true;
}
static bool recoverVisibleRoute(Track& t,uint32_t now) {
    int row,col;
    const int x=t.presentedX,y=t.presentedY;
    if(x<0 || y<0 || x>=1600*Q || y>=1600*Q || !localTarget(t.game,row,col)) return false;
    unsigned char direction=0;
    if((cell(y)!=row || cell(x)!=col) &&
       !routeDirection(t.entity,cell(y),cell(x),row,col,direction)) {
        failedRoute(t,now);return false;
    }
    // Recover from the last published pose, not an old host base plus a
    // fading offset. The ordinary grid aligner retains any sub-cell residual.
    t.predictedX=x;t.predictedY=y;t.renderOffsetX=t.renderOffsetY=t.offsetX=t.offsetY=0;
    t.catchingUp=t.hostChasing=t.routedChase=0;t.resumeVx=t.resumeVy=0;
    t.correctionVx=t.correctionVy=t.correctionFractionX=t.correctionFractionY=0;
    t.targetRow=row;t.targetCol=col;t.atWaypoint=1;t.predictTick=now;
    t.routeRevision=state().routeRevision;t.routeFailureSet=0;t.predicting=1;
    return true;
}
static void continuousMovingTick(Track& t,uint32_t now,bool aligning) {
    t.sourceUnknown=t.nativeAdjusting=0;t.ordinaryRoute=1;
    if(t.hostChasing) {
        // Native alignment is not locomotion. Keep the last displayed cursor
        // on the routed, speed-bounded chase instead of inheriting its base.
        if(aligning && !t.routedChase) beginRoutedChase(t);
        advancePrediction(t,now);return;
    }
    if(t.predicting) advancePrediction(t,now);
    if(!t.hasPresentation) return;
    const int x=t.predicting?t.predictedX+t.renderOffsetX:t.presentedX;
    const int y=t.predicting?t.predictedY+t.renderOffsetY:t.presentedY;
    const uint32_t previousTick=t.predictTick;
    if(ordinaryDisplayWithin30Bits(field<uint32_t>(t.entity,0x338),field<uint32_t>(t.entity,0x33c),x,y)) {
        if(!t.predicting && !recoverVisibleRoute(t,previousTick)) {
            // Retry the finder next tick without exposing the host pose or
            // turning a failed route into a new Unknown-source latch.
            t.predictedX=static_cast<int>(field<float>(t.entity,0x338))*Q;
            t.predictedY=static_cast<int>(field<float>(t.entity,0x33c))*Q;
            t.renderOffsetX=x-t.predictedX;t.renderOffsetY=y-t.predictedY;
            t.offsetX=t.offsetY=0;beginOrdinaryCorrection(t,now);t.predictTick=now;
        } else if(t.predicting) advancePrediction(t,now);
        return;
    }
    // Only >30px starts catch-up. Its cursor remains the visible pose; the
    // existing routed integrator caps extra speed/acceleration at100/500.
    t.presentedX=x;t.presentedY=y;t.presentedTick=now;
    beginOrdinaryCorrection(t,now);t.hostChasing=1;beginRoutedChase(t);
    t.predictTick=previousTick;advancePrediction(t,now);forgetTurns(t);++state().corrected;
}
static void bossSecondaryTick(const TickObservationIdentity& before,
                             const TickObservationIdentity& after) {
    const uint32_t now=after.now;
    Track* t=track(before.game,before.entity,before.sprite,before.id,now);
    if(!t) return;
    const float dx=after.x-before.x,dy=after.y-before.y;
    bool warp=before.native44||after.native44;
    if(t->discontinuitySet && t->discontinuitySerial==after.serial) warp=true;
    if(after.serial<before.serial) warp=true;
    if(after.serial!=before.serial && after.serial!=before.serial+1) warp=true;
    if(dx*dx+dy*dy>160.0f*160.0f) warp=true;
    t->controller=before.controller;
    t->serial=after.serial;
    t->moving=after.moving;
    t->discontinuitySet=0;
    t->routeFailureSet=0;
    if(warp) {
        resetBossPresentation(*t,now);
        t->serial=after.serial;t->moving=after.moving;
        return;
    }
    t->predictedX=after.integerX;t->predictedY=after.integerY;
    t->predicting=t->catchingUp=t->hostChasing=t->routedChase=0;
    t->sourceUnknown=t->held=t->resuming=t->ordinaryRoute=0;
    t->atWaypoint=0;t->targetRow=t->targetCol=-1;
    t->turnCount=t->turnSegment=t->turnOverflow=0;
    t->predictTick=now;
    if(!t->hasPresentation) {
        t->presentedX=after.integerX;t->presentedY=after.integerY;
        t->presentedTick=now;t->hasPresentation=1;
    }
    t->offsetX=clampBossQ10(t->offsetX);t->offsetY=clampBossQ10(t->offsetY);
    t->renderOffsetX=t->renderOffsetY=0;
}
#include "turn_trajectory.h"
#include "turn_autonomy.h"
#include "turn_corner_display.h"
__declspec(noinline)
void tickRemote(uintptr_t controller,int elapsed) {
    TickObservationIdentity beforeIdentity={};
    const bool valid=tickObservationIdentity(controller,beforeIdentity);
    const uintptr_t game=beforeIdentity.game,entity=beforeIdentity.entity;
    const unsigned before=beforeIdentity.serial;
    const int beforeNativeX=beforeIdentity.integerX,beforeNativeY=beforeIdentity.integerY;
    // Competitive Boss: one native secondary tick, then only the received
    // turn residual.  Do not capture a PVE next-source, do not read +0x8F8,
    // do not enter unknownSourceFallback/activatePrediction.
    if(valid && competitiveBossEntity(entity)) {
        reinterpret_cast<RemoteTick>(nativeAddress(0x5d09d6))(controller,elapsed);
        TickObservationIdentity afterBoss={};
        if(!tickObservationIdentity(controller,afterBoss) ||
           !sameTickObservationIdentity(beforeIdentity,afterBoss)) {
            discardReplacedTickPresentation(beforeIdentity);return;
        }
        bossSecondaryTick(beforeIdentity,afterBoss);
        ++bossDiag.tickCalls;
        bossDiag.lastId=afterBoss.id;
        return;
    }

    // Establish the current scene/clock boundary before installing any new
    // source or commit observation. The first native tick can precede the
    // first draw, so State.scene is still empty; track() would otherwise clear
    // the freshly installed commit window and lose a certifiable ordinary
    // source for the whole first turn. Reuse the same reset as track()/draw;
    // never revive a window this boundary revoked.
    if(valid && beforeIdentity.game &&
       (state().scene!=beforeIdentity.game ||
        static_cast<int32_t>(beforeIdentity.now-state().sceneTick)<0)) {
        state()={};state().scene=beforeIdentity.game;state().sceneTick=beforeIdentity.now;
    }
    const NextSourceObservation sourceObservation=captureNextSource(beforeIdentity,valid);
    CommitObservationWindow observation={};
    CommitObservationScope observationScope(observation,beforeIdentity,valid);
    reinterpret_cast<RemoteTick>(nativeAddress(0x5d09d6))(controller,elapsed);
    if(!valid) {
        // An entry read failure must not leave an old fresh/ordinary proof
        // alive when native restored the actor and consumed a packet anyway.
        // A post-only identity is enough to discard, never to certify source.
        TickObservationIdentity current={};
        const bool validCurrent=tickObservationIdentity(controller,current);
        discardUnobservedControllerPresentation(controller,current,validCurrent);
        return;
    }
    // Native may have removed/replaced the actor or scene. No old actor/event
    // pointer is dereferenced after a failed current identity observation.
    TickObservationIdentity afterIdentity={};
    if(!tickObservationIdentity(controller,afterIdentity) ||
       !sameTickObservationIdentity(beforeIdentity,afterIdentity)) {
        discardReplacedTickPresentation(beforeIdentity);return;
    }
    // State reset or a nested tick revokes the outer call's source window as
    // well as its commit evidence. Matching scalar addresses cannot revive it.
    const bool windowUsable=state().commitWindow==&observation && !observation.invalidated;
    const NativeSampleSource source=windowUsable
        ? consumedSource(sourceObservation,observation,true,afterIdentity)
        : NativeSampleSource::Unknown;
    const uintptr_t sprite=afterIdentity.sprite;
    const uint32_t now=afterIdentity.now;
    Track* t=track(game,entity,sprite,afterIdentity.id,now);
    if(!t) return;
    t->controller=controller;
    if(QQT_STRICT_THIRTY_AUTONOMY && strictAutonomyTick(*t,beforeIdentity,afterIdentity,source,
        completedOrdinarySingle(sourceObservation,observation,windowUsable,afterIdentity))) return;
    if(QQT_UNIFIED_NATIVE_TRAJECTORY) {
        unifiedTrajectoryTick(*t,beforeIdentity,afterIdentity,observation,source,windowUsable);
        return;
    }
    const bool wasMoving=t->moving!=0;
    t->moving=field<int>(controller,0x1c)!=0;
    if((source==NativeSampleSource::Continuous || source==NativeSampleSource::Alignment ||
        (source==NativeSampleSource::Normal && beforeIdentity.native44)) &&
       t->moving && !t->held && !t->resuming && afterIdentity.direction<4) {
        t->serial=afterIdentity.serial;t->discontinuitySet=0;
        continuousMovingTick(*t,now,source==NativeSampleSource::Alignment || beforeIdentity.native44!=0);return;
    }
    // +0x44 selects native correction (5d0f2b). Its entry value is part of
    // this call's source even when oldMove cleared the field before return.
    // Keep the previously approved C02 handling for either observed boundary.
    if(beforeIdentity.native44 || afterIdentity.native44) {
        if(t->hasPresentation) {
            // Native correction can change its base even after a previous
            // source boundary already put us in the bounded fallback. Merely
            // keeping that old relative offset exposes the new base as a jump.
            // Reuse the pose/velocity handoff, without certifying a source or
            // enabling a finder while +0x44 is (or was) active.
            const unsigned char previousUnknown=t->sourceUnknown;
            unknownSourceFallback(*t,beforeIdentity,afterIdentity);
            t->sourceUnknown=previousUnknown;
        } else if(t->predicting || t->routedChase) retainFallbackPose(*t);
        restoreRoutedCorrectionVector(*t);
        forgetTurns(*t);t->nativeAdjusting=1;t->moving=0;t->held=0;t->ordinaryRoute=0;t->hostChasing=t->routedChase=0;
        t->serial=field<unsigned>(controller,0x3c);
        return;
    }
    t->nativeAdjusting=0;
    const unsigned after=afterIdentity.serial;
    // A queued-but-unconsumed ordinary packet is not a source boundary. Only
    // an actual serial/moving/direction change, a captured explicit event, or
    // an unverified non-empty queue that produced Unknown may stop prediction.
    const bool serialChanged=after!=before;
    const bool movingChanged=beforeIdentity.moving!=afterIdentity.moving;
    const bool directionChanged=beforeIdentity.direction!=afterIdentity.direction;
    const bool explicitQueued=sourceObservation.ready && sourceObservation.explicitFlag;
    // A failed controller+0x14 read, a revoked/invalidated owner window and a
    // non-empty but unverified queue are all fail-closed. The single benign
    // exception is a well-formed ordinary pending event whose owner window is
    // still live and whose native consumer provably did nothing this tick.
    const bool queueUnreadable=valid && !sourceObservation.countKnown;
    const bool queueUnverified=sourceObservation.countKnown && sourceObservation.queueCount!=0 &&
        !sourceObservation.ready;
    const bool sourceBoundary=serialChanged || movingChanged || directionChanged || explicitQueued ||
        queueUnreadable || !windowUsable ||
        (queueUnverified && source==NativeSampleSource::Unknown);
    // Explicit is a consumed discontinuity, not a normal source. It must use
    // the same conservative pose fallback; otherwise the old route would keep
    // advancing after the native warp.
    if((source==NativeSampleSource::Unknown || source==NativeSampleSource::Explicit) &&
       (sourceBoundary || t->sourceUnknown)) {
        t->serial=after;t->discontinuitySet=0;t->routeFailureSet=0;forgetTurns(*t);
        const bool plainAdvance=windowUsable && observation.advanceCalls==1 &&
            observation.advanceValid && !observation.advanceInvalid && !observation.sourceCalls &&
            !serialChanged && !movingChanged && !directionChanged;
        unknownSourceFallback(*t,beforeIdentity,afterIdentity,
            plainAdvance?observation.advanceX:0,plainAdvance?observation.advanceY:0);return;
    }
    if(source!=NativeSampleSource::Unknown) t->sourceUnknown=0;
    if(!t->moving && t->hasPresentation) t->held=1;
    const bool changed=after!=before && after!=t->serial;
    if(!changed && !(wasMoving && !t->moving)) return;
    if(changed) {
        t->serial=after;t->routeFailureSet=0;
    }
    const unsigned consumed=after-before;
    bool witnessed=consumed && consumed<=t->turnCount;
    if(witnessed) for(unsigned i=0;i<consumed;++i)
        if(t->turns[t->turnCount-consumed+i].serial!=before+i+1) witnessed=false;
    const bool discontinuity=changed && (source==NativeSampleSource::Explicit ||
        (after!=before+1 && !witnessed) || (t->discontinuitySet && t->discontinuitySerial==after));
    t->discontinuitySet=0;
    // Retain the source boundary through a failed finder and completed fade.
    // Native correction, stop and unobserved/explicit warp cannot opt in.
    t->ordinaryRoute=!discontinuity && t->moving;
    int hostX=static_cast<int>(field<float>(entity,0x338))*Q;
    int hostY=static_cast<int>(field<float>(entity,0x33c))*Q;
    // The bounded receive observations prove serial continuity only. A host
    // corner never selects the independently predicted presentation route.
    // Keep stop/warp/native-correction/hold-resume handling ahead of deadband.
    forgetTurns(*t);
    if(!discontinuity && t->hasPresentation && !t->moving) {
        restoreRoutedCorrectionVector(*t);
        t->hostChasing=t->routedChase=0;
        // A native stop is a state boundary, even inside the ordinary 30px
        // moving deadband. Keep this frame's pose but converge to the stop.
        int visibleX=t->presentedX,visibleY=t->presentedY;
        if(!wasMoving && (t->predicting || t->resuming || t->catchingUp)) {
            // Repeated stationary samples must not restart the fade each
            // frame and pin an earlier prediction ahead of the native stop.
            advancePrediction(*t,now);
            visibleX=t->predictedX+t->renderOffsetX;
            visibleY=t->predictedY+t->renderOffsetY;
        }
        t->predictedX=hostX;t->predictedY=hostY;
        const int limit=(t->resuming || t->catchingUp)?1600*Q:160*Q;
        t->renderOffsetX=clampOffset(visibleX-hostX,limit);
        t->renderOffsetY=clampOffset(visibleY-hostY,limit);
        t->offsetX=t->offsetY=0;t->predicting=1;
        if(!t->resuming && !t->catchingUp) t->resumeVx=t->resumeVy=0;
        t->predictTick=now;t->atWaypoint=1;
        return;
    }
    if(!discontinuity && !t->resuming && t->held && t->moving && t->hasPresentation &&
       static_cast<uint32_t>(now-t->presentedTick)<=250 &&
       hostX>=0 && hostY>=0 && hostX<1600*Q && hostY<1600*Q &&
       t->presentedX>=0 && t->presentedY>=0 &&
       t->presentedX<1600*Q && t->presentedY<1600*Q) {
        // This is an observed ordinary hold -> move transition, not a new
        // spawn or a native forced/discontinuous event. Retain the exact last
        // presentation; the global 160px/30px moving policy stays unchanged.
        t->predictedX=hostX;t->predictedY=hostY;
        t->renderOffsetX=t->presentedX-hostX;
        t->renderOffsetY=t->presentedY-hostY;
        t->resuming=1;t->catchingUp=t->hostChasing=t->routedChase=0;t->resumeVx=t->resumeVy=0;t->held=0;
        t->predicting=1;t->predictTick=now;t->atWaypoint=1;
        ++state().corrected;
        return;
    }
    if(discontinuity) {t->held=0;t->resuming=t->catchingUp=t->hostChasing=t->routedChase=0;t->resumeVx=t->resumeVy=0;}
    if(!t->predicting && !t->resuming && !t->catchingUp) return;
    // Ordinary moving samples preserve the independent finder route through
    // the inclusive 30px deadband, even when native heading/corner differs.
    if(t->hostChasing) {
        // receiveTurn compensated only the verified discrete commit. Native
        // advance is retained; a new packet never resets velocity/deadline.
        advancePrediction(*t,now);return;
    }
    const bool catchupFallback=t->catchingUp && !t->predicting;
    const bool freshFallback=t->resuming && !t->predicting && observation.active;
    advancePrediction(*t,now);
    if(freshFallback) {
        int nativeAdvanceX=0,nativeAdvanceY=0;
        const bool commitObserved=observedNonCommitMotion(observation,afterIdentity,nativeAdvanceX,nativeAdvanceY);
        // The fallback offset is relative to the integer native sprite base,
        // while real non-commit motion is measured in native Q10. This retains
        // subpixel advance without inventing a fractional-base jump at dt0.
        // UNKNOWN deliberately preserves only the earlier visible base plus
        // bounded fade; it does not claim all native advance was separable.
        const int visibleX=beforeNativeX+t->renderOffsetX+(commitObserved?nativeAdvanceX:0);
        const int visibleY=beforeNativeY+t->renderOffsetY+(commitObserved?nativeAdvanceY:0);
        t->predictedX=hostX;t->predictedY=hostY;
        t->renderOffsetX=clampOffset(visibleX-hostX,1600*Q);
        t->renderOffsetY=clampOffset(visibleY-hostY,1600*Q);
        t->offsetX=t->offsetY=0;
        t->resuming=(t->renderOffsetX || t->renderOffsetY)?1:0;
        t->atWaypoint=1;return;
    }
    if(catchupFallback) {
        // A failed finder stores offset relative to the previous native pose.
        // Preserve the integrated visible point across this new native sample.
        const int visibleX=beforeNativeX+t->renderOffsetX;
        const int visibleY=beforeNativeY+t->renderOffsetY;
        t->predictedX=hostX;t->predictedY=hostY;
        t->renderOffsetX=clampOffset(visibleX-hostX,1600*Q);
        t->renderOffsetY=clampOffset(visibleY-hostY,1600*Q);
        t->catchingUp=(t->renderOffsetX || t->renderOffsetY)?1:0;
        t->atWaypoint=1;return;
    }
    if(t->resuming) {
        // Further ordinary packets update the catch-up destination without
        // reapplying the unrelated 160px moving-offset clamp or acceleration.
        const int visibleX=t->predictedX+t->renderOffsetX;
        const int visibleY=t->predictedY+t->renderOffsetY;
        t->predictedX=hostX;t->predictedY=hostY;
        t->renderOffsetX=clampOffset(visibleX-hostX,1600*Q);
        t->renderOffsetY=clampOffset(visibleY-hostY,1600*Q);
        t->atWaypoint=1;return;
    }
    // Compare the Q10 presentation, including its retained grid alignment.
    // correctionFraction is integration carry; displayTurn does not draw it.
    int visibleX=t->predictedX+t->renderOffsetX;
    int visibleY=t->predictedY+t->renderOffsetY;
    int dx=hostX-visibleX,dy=hostY-visibleY;
    // Only ordinary moving samples use the full native binary32 reference.
    // Keep existing held/discontinuity fallback semantics outside this task.
    const bool keepRoute=(!discontinuity && !t->held && t->moving)
        ? ordinaryDisplayWithin30Bits(field<uint32_t>(entity,0x338),field<uint32_t>(entity,0x33c),visibleX,visibleY)
        : static_cast<int64_t>(dx)*dx+static_cast<int64_t>(dy)*dy <= static_cast<int64_t>(30*Q)*(30*Q);
    if(keepRoute) return;
    forgetTurns(*t);
    t->predictedX=hostX;t->predictedY=hostY;
    // A held pose which failed the explicit<=250ms resume contract is not
    // an ordinary moving correction. Keep its original160px fallback bound.
    const bool ordinaryCorrection=!discontinuity && !t->held;
    const int correctionLimit=ordinaryCorrection?1600*Q:160*Q;
    t->renderOffsetX=clampOffset(visibleX-hostX,correctionLimit);
    t->renderOffsetY=clampOffset(visibleY-hostY,correctionLimit);
    if(ordinaryCorrection) {
        // Start ordinary catch-up once; later samples keep its actual bounded
        // velocity. Inclusive <=30px samples above never rebind this route.
        int nativeX,nativeY;
        if(ordinaryHostPosition(*t,nativeX,nativeY)) {
            t->predictedX=nativeX;t->predictedY=nativeY;
            t->renderOffsetX=clampOffset(visibleX-nativeX,1600*Q);
            t->renderOffsetY=clampOffset(visibleY-nativeY,1600*Q);
            t->offsetX=t->offsetY=0;
            beginOrdinaryCorrection(*t,now);
            t->hostChasing=1;t->predicting=0;
        }
    } else {
        t->held=0;t->catchingUp=t->hostChasing=t->routedChase=t->ordinaryRoute=0;
        t->resumeVx=t->resumeVy=0;
    }
    t->atWaypoint=1;
    ++state().corrected;
}
__declspec(noinline)
bool displayTurn(uintptr_t sprite,int* x,int* y,bool cornersOnly=false) {
    if(!eligible() || !sprite || !x || !y) return false;
    uintptr_t game=field<uintptr_t>(0x80724c);
    if(!game) return false;
    uintptr_t begin=field<uintptr_t>(game,0x264c),end=field<uintptr_t>(game,0x2650);
    if(!begin || end<begin || end-begin>256*4 || (end-begin)%4) return false;
    const uint32_t drawNow=field<uint32_t>(game,0x4b48);
    // Apply the existing scene-clock boundary even when draw precedes track().
    if(state().scene!=game || static_cast<int32_t>(drawNow-state().sceneTick)<0) {
        state()={};state().scene=game;state().sceneTick=drawNow;
        return false;
    }
    state().sceneTick=drawNow;
    for(auto& t:state().tracks) {
        if(t.game!=game || t.sprite!=sprite || !t.entity) continue;
        if(cornersOnly && !t.hasPresentation) continue;
        bool valid=false;
        for(uintptr_t it=begin;it!=end;it+=4) {
            uintptr_t e=field<uintptr_t>(it);
            if(e==t.entity && field<unsigned short>(e,0x328)==t.id && field<uintptr_t>(e,0x31c)==sprite) {valid=true;break;}
        }
        if(!valid) {t={};continue;}
        if(!liveMonster(t.entity)) {
            if(QQT_STRICT_THIRTY_AUTONOMY) {autonomyFor(t)={};t={};}
            break;
        }
        if(cornersOnly) return drawNativeCorner(t,drawNow,x,y);
        int verifiedNativeX,verifiedNativeY;
        // Validate native input before any tracked draw branch can cast it.
        if(!ordinaryHostPosition(t,verifiedNativeX,verifiedNativeY)) {
            if(t.hostChasing || t.routedChase)
                t.hostChasing=t.routedChase=t.catchingUp=t.predicting=0;
            return false;
        }
        uint32_t now=field<uint32_t>(game,0x4b48);
        const uintptr_t bossEntity=t.entity;
        if(competitiveBossEntity(bossEntity)) {
            // Reuse the existing bounded legacy offset fade (100px/s), but
            // never call activatePrediction/routeDirection for this class.
            const unsigned bossId=t.id;
            const int nativeSpriteX=field<int>(sprite,0x260);
            const int nativeSpriteY=field<int>(sprite,0x264);
            const bool drawn=displayLegacyTurn(sprite,x,y);
            if(drawn) ++bossDiag.drawCalls; else ++bossDiag.drawNative;
            bossDiag.lastId=bossId;
            bossDiag.lastNativeX=nativeSpriteX;bossDiag.lastNativeY=nativeSpriteY;
            bossDiag.lastDrawX=*x;bossDiag.lastDrawY=*y;
            bossDiag.lastOffsetX=t.offsetX;bossDiag.lastOffsetY=t.offsetY;
            bossDiag.lastClock=now;
            if(t.entity==bossEntity && t.sprite==sprite) {
                t.presentedX=verifiedNativeX+t.offsetX;
                t.presentedY=verifiedNativeY+t.offsetY;
                t.presentedTick=now;t.hasPresentation=1;
            }
            return drawn;
        }
        if(QQT_STRICT_THIRTY_AUTONOMY && strictAutonomyDraw(t,now,x,y)) return true;
        if(QQT_UNIFIED_NATIVE_TRAJECTORY) return unifiedTrajectoryDraw(t,now,x,y);
        if(t.hostChasing) {
            advancePrediction(t,now);
            // On arrival, recover an available finder at this exact native
            // pose. A fresh grid alignment remains an independent bounded
            // fade; it never sets hostChasing and cannot create a chase loop.
            if(!t.hostChasing) activatePrediction(t,now);
            const int nativeX=static_cast<int>(field<float>(t.entity,0x338))*Q;
            const int nativeY=static_cast<int>(field<float>(t.entity,0x33c))*Q;
            *x+=pixel(t.predictedX+t.renderOffsetX-nativeX);
            *y+=pixel(t.predictedY+t.renderOffsetY-nativeY);
            t.presentedX=t.predictedX+t.renderOffsetX;
            t.presentedY=t.predictedY+t.renderOffsetY;t.presentedTick=now;t.hasPresentation=1;
            ++state().predicted;return true;
        }
        if(!activatePrediction(t,now)) {
            if(t.resuming || t.catchingUp) return displayResumeFallback(t,now,x,y);
            break;
        }
        advancePrediction(t,now);
        if(!t.predicting) {
            if(t.resuming || t.catchingUp) return displayResumeFallback(t,now,x,y);
            break;
        }
        const int nativeX=static_cast<int>(field<float>(t.entity,0x338))*Q;
        const int nativeY=static_cast<int>(field<float>(t.entity,0x33c))*Q;
        *x+=pixel(t.predictedX+t.renderOffsetX-nativeX);
        *y+=pixel(t.predictedY+t.renderOffsetY-nativeY);
        t.presentedX=t.predictedX+t.renderOffsetX;
        t.presentedY=t.predictedY+t.renderOffsetY;t.presentedTick=now;t.hasPresentation=1;
        ++state().predicted;
        return true;
    }
    const bool result=displayLegacyTurn(sprite,x,y);
    for(auto& t:state().tracks) {
        if(t.game!=game || t.sprite!=sprite || !t.entity) continue;
        bool valid=false;
        for(uintptr_t it=begin;it!=end;it+=4) {
            uintptr_t e=field<uintptr_t>(it);
            if(e==t.entity && field<unsigned short>(e,0x328)==t.id && field<uintptr_t>(e,0x31c)==sprite) {valid=true;break;}
        }
        if(!valid) {t={};continue;}
        if(!liveMonster(t.entity)) continue;
        t.presentedX=static_cast<int>(field<float>(t.entity,0x338))*Q+t.offsetX;
        t.presentedY=static_cast<int>(field<float>(t.entity,0x33c))*Q+t.offsetY;
        t.presentedTick=field<uint32_t>(game,0x4b48);t.hasPresentation=1;break;
    }
    return result;
}
