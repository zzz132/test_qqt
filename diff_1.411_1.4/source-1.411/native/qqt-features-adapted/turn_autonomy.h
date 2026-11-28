#pragma once
// One private locomotion owner. Ordinary receive callbacks can update native
// authority and legacy Track fields, but cannot address this cursor/edge.
// Collision, damage and skills remain native. A fresh moving owner may retain
// display locomotion during an observed Stop, inside30px of current authority.
// This is not a skill classifier or a bound on total travel: even a long skill
// Stop may display motion inside that ball. Only authority moving away can
// enable the existing bounded catch-up outside it.
// Moving owners start catch-up only at a proved received ordinary sample,
// never because draw/native extrapolation walked away from an old reference.
// Native ticks bound owner liveness; a stale correction reference expires
// instead of steering the cursor from an old pose.
#define QQT_AUTONOMY_AUTHORITY_GATE 1
// When the local player cell is provably outside the native finder region,
// the private cursor may converge to the current native pose only while it is
// not ahead of the native along the observed heading. Each leg is proved by
// the same finder/edge contract and stays inside the existing30px ball. A
// cursor ahead of the native waits for the native to pass instead of leading
// it, translating a delta onto an offset pose, or reversing toward an older
// pose. No native pixel is assigned directly and no unproved delta is used.
#define QQT_NOPATH_NATIVE_CONTINUATION 1
enum class AutonomyReason : unsigned {
    Moving, Stopped, AtTarget, NoPath, NoTarget, BadSpeed, Stale, ClockGap, Explicit,
    StopGrace, SpatialStop, StopBoundary //9 is retained for old diagnostic readers only.
};
struct AutonomyEntry {
    uintptr_t game,entity,sprite,controller;
    unsigned id;
    uint32_t clock,nativeTick,authorityTick,revision,failedAt;
    int x,y,nextX,nextY,extraSpeed,travelCarry,publishedX,publishedY,publishedCarry;
    uint64_t regionSignature;
    int failedRow,failedCol,stopTargetRow,stopTargetCol;
    unsigned finderCalls,modeChanges;
    unsigned char active,moving,correcting,edge,direction,failed,drawAxis,drawDirection,regionKnown,stopOwner;
    uint64_t intentGeneration,intentLocalRevision,intentFenceRevision;
    uint32_t intentScene,intentIncarnation,intentSequence,intentSpeed;
    int intentX,intentY;
    unsigned char intentActive,intentCol,intentRow,intentTarget,intentDisabled;
    // Private continuation state. Not part of the 96-byte reader record.
    int lastNativeX,lastNativeY;
    uint32_t lastNativeClock;
    int regionMinCol,regionMaxCol,regionMinRow,regionMaxRow;
    int outsideRow,outsideCol;
    // Final native goal of the pending continuation and its consumed token.
    // A waypoint is only the next axis leg toward this exact goal; a zero
    // delta may keep walking it, never open a different one.
    int nativeGoalX,nativeGoalY;
    unsigned char regionBoundsKnown,targetOutside,nativeEdge,nativePending,nativeProved,native44;
    AutonomyReason reason;
};
struct AutonomyRecord {
    unsigned sequence,kind,id,serial;
    uintptr_t game,entity,sprite,controller;
    uint32_t tick;
    int nativeX,nativeY,x,y,nextX,nextY;
    unsigned mode,reason,direction,moving,extraSpeed,nativeTick,revision,finderCalls,modeChanges;
};
struct AutonomyDiagnostics {
    unsigned published,ticks,draws,entered,released,blocked,unsupported,resets;
    AutonomyRecord records[512];
};
static AutonomyEntry autonomyEntries[256];
static AutonomyDiagnostics autonomyDiagnostics;
static_assert(sizeof(AutonomyRecord)==96 && sizeof(AutonomyDiagnostics)==49184,"autonomy reader ABI");

static bool autonomyFinder(uintptr_t entity) {
    uintptr_t finder=0,table=0,method=0;
    return observationRead(entity,0x8f8,finder) && observationRead(finder,0,table) &&
        observationRead(table,4,method) && method==nativeAddress(0x5f10d3) && executable(method);
}
// Native coordinates are binary32. A finite in-map value is converted only
// after this guard; NaN, infinity and out-of-map values must not be cast to
// int (undefined behaviour) or become a presentation target.
static INLINE bool autonomyQ10InRange(float value) {
    return value>=0.0f && value<1600.0f;
}
static INLINE bool autonomyNativePoseValid(uintptr_t entity) {
    return autonomyQ10InRange(field<float>(entity,0x338)) &&
        autonomyQ10InRange(field<float>(entity,0x33c));
}
static INLINE int autonomyQ10(float value) {
    return autonomyQ10InRange(value)?static_cast<int>(value*Q):0;
}
static INLINE int autonomyPixel(float value) {
    return autonomyQ10InRange(value)?static_cast<int>(value):0;
}
static AutonomyEntry& autonomyFor(const Track& t) {
    return autonomyEntries[static_cast<unsigned>(&t-state().tracks)];
}
static bool autonomyIdentity(const AutonomyEntry& a,const Track& t) {
    return a.active && a.game==t.game && a.entity==t.entity && a.sprite==t.sprite &&
        a.controller==t.controller && a.id==t.id;
}
static void autonomyReset(AutonomyEntry& a,const Track& t,uint32_t now,int x,int y) {
    a={};a.game=t.game;a.entity=t.entity;a.sprite=t.sprite;a.controller=t.controller;a.id=t.id;
    a.clock=a.nativeTick=a.authorityTick=now;a.x=x;a.y=y;a.active=1;a.revision=state().routeRevision;
    a.publishedX=x;a.publishedY=y;
    a.lastNativeX=x;a.lastNativeY=y;a.lastNativeClock=now;
    a.outsideRow=a.outsideCol=-1;
    a.failedRow=a.failedCol=a.stopTargetRow=a.stopTargetCol=-1;++autonomyDiagnostics.resets;
}
static void autonomyReference(const AutonomyEntry& a,uint32_t& x,uint32_t& y) {
    if(!a.intentActive)return;
    const float fx=float(a.intentX)/Q,fy=float(a.intentY)/Q;
    std::memcpy(&x,&fx,4);std::memcpy(&y,&fy,4);
}
// The native finder region is a (column,row) polygon copied by 5f0c8a.
// Only a target outside its axis-aligned vertex bounds is treated as
// provably outside. A bounding box deliberately cannot claim that an
// inside-looking target is unreachable; concavities stay conservative.
static bool autonomyRegionBounds(uintptr_t entity,int& minCol,int& maxCol,int& minRow,int& maxRow) {
    NativePath source={};unsigned length=0;
    if(!autonomyRegionVector(entity,0x91c,source,length)) return false;
    if(!length) {
        // Mirror prepareAutonomyRegion's native empty-source fallback.
        const unsigned columns=field<unsigned char>(0x7f6a7c),rows=field<unsigned char>(0x7f6a7d);
        if(!columns || columns>40 || !rows || rows>40) return false;
        minCol=minRow=0;maxCol=static_cast<int>(columns)-1;maxRow=static_cast<int>(rows)-1;
        return true;
    }
    unsigned char bytes[1600*3];
    if(!autonomyRegionBytes(reinterpret_cast<uintptr_t>(source.begin),length,bytes)) return false;
    int loCol=256,hiCol=-1,loRow=256,hiRow=-1;
    for(unsigned i=0;i+2<length;i+=3) {
        const int col=bytes[i],row=bytes[i+1];
        // The verified grid contract is40x40; an unexpected coordinate is
        // not interpreted as an outside-region proof.
        if(col>=40 || row>=40) return false;
        if(col<loCol) loCol=col;if(col>hiCol) hiCol=col;
        if(row<loRow) loRow=row;if(row>hiRow) hiRow=row;
    }
    if(hiCol<0 || hiRow<0) return false;
    minCol=loCol;maxCol=hiCol;minRow=loRow;maxRow=hiRow;return true;
}
static bool autonomyProveTargetOutside(AutonomyEntry& a,int row,int col) {
    if(a.targetOutside && a.outsideRow==row && a.outsideCol==col) return true;
    int minCol=0,maxCol=0,minRow=0,maxRow=0;
    if(!autonomyRegionBounds(a.entity,minCol,maxCol,minRow,maxRow)) {
        a.regionBoundsKnown=0;a.targetOutside=0;return false;
    }
    a.regionMinCol=minCol;a.regionMaxCol=maxCol;a.regionMinRow=minRow;a.regionMaxRow=maxRow;
    a.regionBoundsKnown=1;a.outsideRow=row;a.outsideCol=col;
    const bool outside=col<minCol || col>maxCol || row<minRow || row>maxRow;
    a.targetOutside=outside?1:0;
    return outside;
}
// A pending native-pose leg is only a proof for the exact accepted motion that
// created it. Any boundary/rejection drops it so a later zero-delta frame
// cannot silently re-use the old permission.
static INLINE void autonomyDropNativeEdge(AutonomyEntry& a) {
    if(a.nativeEdge) {a.edge=0;a.nativeEdge=0;a.failed=0;}
    a.nativePending=0;a.nativeProved=0;a.nativeGoalX=a.nativeGoalY=0;
}
static void autonomyMode(AutonomyEntry& a,uint32_t nativeX,uint32_t nativeY,bool observed=false) {
    autonomyReference(a,nativeX,nativeY);
    const bool outside=!ordinaryDisplayWithin30Bits(nativeX,nativeY,a.x,a.y);
    // Only a witnessed sample may open a correction. A draw or a native tick
    // that merely advanced its own pose cannot grant the permission.
    const bool mayEnter=a.moving?observed:a.stopOwner!=0;
    const bool correcting=outside && (a.correcting || mayEnter);
    if(correcting==bool(a.correcting)) return;
    autonomyDropNativeEdge(a);
    a.correcting=correcting;a.edge=0;a.failed=0;++a.modeChanges;
    if(correcting) ++autonomyDiagnostics.entered;else ++autonomyDiagnostics.released;
    // Release immediately at <=30. Preserve scalar extra speed and decay it
    // continuously; neither host direction nor a1px chase latch survives.
    // A moving owner decides on its observation, not on a later draw.
}
static void autonomyReleaseCorrection(AutonomyEntry& a) {
    if(!a.correcting) return;
    a.correcting=0;a.edge=a.failed=0;a.nativeEdge=0;++a.modeChanges;++autonomyDiagnostics.released;
    a.nativePending=0;a.nativeProved=0;a.nativeGoalX=a.nativeGoalY=0;
}
static bool autonomyFrameSegment(AutonomyEntry& a,int x0,int y0,int x1,int y1,unsigned& budget) {
    Track geometry={};geometry.entity=a.entity;
    const unsigned before=budget;
    const bool open=chaseFrameSegmentOpen(geometry,x0,y0,x1,y1,budget);
    a.finderCalls+=before-budget;return open;
}
static void autonomyRevokeUnpublished(AutonomyEntry& a) {
    if(a.x!=a.publishedX || a.y!=a.publishedY) {
        a.x=a.publishedX;a.y=a.publishedY;a.travelCarry=a.publishedCarry;
    }
    a.edge=a.failed=a.drawAxis=a.drawDirection=0;a.nativeEdge=0;
    // An unpublished leg is revoked with the whole continuation token. Its
    // pending goal/proof must not survive a region-prepare failure and be
    // re-consumed by a later zero-delta frame.
    autonomyDropNativeEdge(a);
}
static bool autonomyValidateRegion(AutonomyEntry& a,unsigned& budget) {
    uint64_t signature=0;
    if(!prepareAutonomyRegion(a.game,a.entity,signature)) {
        a.regionKnown=0;a.regionBoundsKnown=0;a.targetOutside=0;
        autonomyRevokeUnpublished(a);return false;
    }
    const bool changed=!a.regionKnown || a.regionSignature!=signature || a.revision!=state().routeRevision;
    a.regionKnown=1;a.regionSignature=signature;
    if(!changed) return true;
    a.revision=state().routeRevision;a.failed=0;
    // A region rebuild invalidates any earlier outside-target proof even
    // when native has already copied the new polygon. A pending native
    // continuation was granted under the old polygon and must not be
    // re-consumed by a later zero-delta frame.
    autonomyDropNativeEdge(a);
    a.regionBoundsKnown=0;a.targetOutside=0;
    // Native may already have copied an edited polygon. Its current content
    // matching the source cannot certify edges proved under our old version.
    if((a.x!=a.publishedX || a.y!=a.publishedY) &&
       !autonomyFrameSegment(a,a.publishedX,a.publishedY,a.x,a.y,budget)) {
        // These coordinates were never drawn: revoke only unpublished motion,
        // restoring the last real draw and its fractional distance remainder.
        autonomyRevokeUnpublished(a);return false;
    }
    if(a.edge && !autonomyFrameSegment(a,a.x,a.y,a.nextX,a.nextY,budget)) a.edge=0;
    return true;
}
static void autonomyDecay(AutonomyEntry& a,uint32_t elapsed) {
    const int amount=elapsed>=200?100*Q:static_cast<int>(elapsed)*Q/2;
    a.extraSpeed=a.extraSpeed>amount?a.extraSpeed-amount:0;
}
static bool autonomyStopWithin30(uint32_t nativeX,uint32_t nativeY,int x,int y) {
    return ordinaryDisplayWithin30Bits(nativeX,nativeY,x,y) &&
        ordinaryDisplayWithin30Bits(nativeX,nativeY,pixel(x)*Q,pixel(y)*Q);
}
static bool autonomyWaypoint(AutonomyEntry& a,int targetX,int targetY,unsigned& budget) {
    const int row=cell(a.y),col=cell(a.x),toRow=cell(targetY),toCol=cell(targetX);
    int x=a.x,y=a.y;
    if(row==toRow && col==toCol) {
        // A synchronized destination is a waypoint, not a nearby player to
        // bite. Crossing its cell boundary can be20px short of its center;
        // stopping there adds a visible wait at every one-cell turn.
        if(!a.correcting && (!a.intentActive || (x==targetX && y==targetY))) {
            a.reason=AutonomyReason::AtTarget;return false;
        }
        // An axis-aligned path within the occupied cell, never a diagonal
        // through a corner. No incoming host heading selects this axis.
        if(x!=targetX) x=targetX;else y=targetY;
    } else {
        unsigned char direction=0;
        if(!budget || !autonomyFinder(a.entity)) {a.reason=AutonomyReason::NoPath;return false;}
        --budget;++a.finderCalls;
        if(!routeDirection(a.entity,row,col,toRow,toCol,direction)) {
            a.reason=AutonomyReason::NoPath;return false;
        }
        const bool horizontal=direction==0 || direction==2;
        // An off-centre private pose walks to its perpendicular grid line.
        // It is never snapped to a native base or to a cell centre.
        if(horizontal && y!=center(row)) y=center(row);
        else if(!horizontal && x!=center(col)) x=center(col);
        else if(horizontal) x=center(col+(direction==0?1:-1));
        else y=center(row+(direction==3?1:-1));
    }
    if(x==a.x && y==a.y) {a.reason=AutonomyReason::AtTarget;return false;}
    if(!autonomyFrameSegment(a,a.x,a.y,x,y,budget)) {a.reason=AutonomyReason::NoPath;return false;}
    a.nextX=x;a.nextY=y;a.edge=1;a.nativeEdge=0;a.failed=0;return true;
}
static void autonomyMirror(Track& t,const AutonomyEntry& a,uint32_t now) {
    t.presentedX=a.x;t.presentedY=a.y;t.presentedTick=now;t.hasPresentation=1;
    t.predictedX=a.x;t.predictedY=a.y;t.direction=a.direction;t.moving=a.moving;
    t.offsetX=t.offsetY=t.renderOffsetX=t.renderOffsetY=0;
    t.predicting=t.held=t.resuming=t.nativeAdjusting=t.catchingUp=0;
    t.ordinaryRoute=t.hostChasing=t.sourceUnknown=t.routedChase=0;
    t.turnCount=t.turnSegment=t.turnOverflow=t.discontinuitySet=t.routeFailureSet=0;
}
static void recordAutonomy(const Track& t,const AutonomyEntry& a,unsigned kind,uint32_t now) {
    auto& d=autonomyDiagnostics;const unsigned sequence=d.published+1;
    auto& r=d.records[(sequence-1)%512];r.sequence=0;
    r.kind=kind;r.id=a.id;r.serial=t.serial;r.game=a.game;r.entity=a.entity;
    r.sprite=a.sprite;r.controller=a.controller;r.tick=now;
    r.nativeX=autonomyQ10(field<float>(a.entity,0x338));
    r.nativeY=autonomyQ10(field<float>(a.entity,0x33c));
    r.x=a.x;r.y=a.y;r.nextX=a.nextX;r.nextY=a.nextY;
    r.mode=a.correcting;r.reason=static_cast<unsigned>(a.reason);r.direction=a.direction;
    r.moving=a.moving;r.extraSpeed=a.extraSpeed;r.nativeTick=a.nativeTick;
    r.revision=a.revision;r.finderCalls=a.finderCalls;r.modeChanges=a.modeChanges;
    MemoryBarrier();r.sequence=sequence;MemoryBarrier();d.published=sequence;
    if(kind) ++d.draws;else ++d.ticks;
}
static void advanceAutonomy(AutonomyEntry& a,uint32_t now,bool cornerOnly=false) {
    const uint32_t previousClock=a.clock,elapsed=now-previousClock;a.clock=now;
    uint32_t nativeX=field<uint32_t>(a.entity,0x338),nativeY=field<uint32_t>(a.entity,0x33c);
    const float nativeFx=field<float>(a.entity,0x338),nativeFy=field<float>(a.entity,0x33c);
    const int nativeQX=autonomyQ10(nativeFx),nativeQY=autonomyQ10(nativeFy);
    const bool nativeQValid=autonomyQ10InRange(nativeFx) && autonomyQ10InRange(nativeFy);
    int nativeDeltaX=0,nativeDeltaY=0;
    if(nativeQValid) {
        nativeDeltaX=nativeQX-a.lastNativeX;nativeDeltaY=nativeQY-a.lastNativeY;
    }
    // A same-clock call must not consume this displacement: the next positive
    // elapsed call still needs the target. lastNative is committed only after
    // the zero-clock early return, or at an explicit settlement boundary
    // (gap, stale, stop, native44, region failure). no authority is granted.
    const uint32_t nativeSpan=now-a.lastNativeClock;
    const auto settleNative=[&]() {
        if(nativeQValid) {a.lastNativeX=nativeQX;a.lastNativeY=nativeQY;a.lastNativeClock=now;}
    };
    const bool nativeCorrection=a.native44!=0;
    if(nativeCorrection) {
        // A native44 correction is its own discontinuity. Settle the pending
        // local continuation; it must not select a follow target after the
        // native correction branch takes over.
        settleNative();
        autonomyDropNativeEdge(a);
    }
    if(!nativeQValid) {
        // A non-finite/out-of-map native pose has no authority coordinate.
        // The autonomyQ10 0 fallback must not become a correction target at
        // (0,0): hold the private pose, drop pending proofs, and grant no
        // new permission. Consume the elapsed catch-up decay exactly like a
        // blocked BadSpeed/ClockGap/Stale interval (a 0ms call decays
        // nothing), so a long invalid period cannot bank the old catch-up
        // speed. lastNative/authorityTick are not updated; a later valid
        // ordinary witness recovers through the normal rules.
        autonomyDropNativeEdge(a);
        a.edge=0;a.failed=0;
        autonomyDecay(a,elapsed);
        return;
    }
    autonomyReference(a,nativeX,nativeY);
    if(a.moving && a.correcting && now-a.authorityTick>250) {
        // An uncertified/quiet receive path cannot keep chasing an old pose.
        // Return the live moving owner to its local route without inventing
        // a new observation, snapping its cursor or carrying the host edge.
        autonomyReleaseCorrection(a);
    }
    autonomyMode(a,nativeX,nativeY);
    const bool spatialStop=!a.moving && a.stopOwner;
    unsigned budget=64;
    const bool unpublished=a.x!=a.publishedX || a.y!=a.publishedY;
    // A same-clock draw (including after a stop/stale tick) can publish prior
    // ticks' movement. Revalidate its region before every early return.
    if(unpublished && !autonomyValidateRegion(a,budget)) {
        settleNative();
        autonomyMode(a,nativeX,nativeY);a.reason=AutonomyReason::NoPath;autonomyDecay(a,elapsed);return;
    }
    if(elapsed>100) {
        settleNative();a.reason=AutonomyReason::ClockGap;autonomyDropNativeEdge(a);a.edge=0;
        autonomyDecay(a,elapsed);return;
    }
    if(now-a.nativeTick>250) {
        settleNative();a.reason=AutonomyReason::Stale;autonomyDropNativeEdge(a);
        autonomyDecay(a,elapsed);return;
    }
    if(!a.moving) {
        // A stopped owner has no moving continuation to preserve. Settle the
        // pending native displacement before the existing stop policy.
        settleNative();
        autonomyDropNativeEdge(a);
        if(!spatialStop) {
            a.reason=AutonomyReason::Stopped;autonomyDecay(a,elapsed);return;
        }
        if(a.correcting) {
            if(a.reason==AutonomyReason::SpatialStop || a.reason==AutonomyReason::StopBoundary ||
               a.reason==AutonomyReason::Stopped) a.reason=AutonomyReason::Moving;
        }
        else if(!autonomyStopWithin30(nativeX,nativeY,a.x,a.y)) a.reason=AutonomyReason::StopBoundary;
        else if(a.reason==AutonomyReason::Moving || a.reason==AutonomyReason::Stopped)
            a.reason=AutonomyReason::SpatialStop;
    }
    const float speed=a.intentActive && a.intentSpeed?float(a.intentSpeed)/(40*Q):field<float>(a.entity,0x3b0);
    if(!(speed>0.01f && speed<100.0f)) {
        // A zero-clock call with an invalid speed must not consume the pending
        // displacement; only a positive interval or an explicit boundary does.
        if(elapsed) settleNative();
        autonomyDropNativeEdge(a);
        a.reason=AutonomyReason::BadSpeed;autonomyDecay(a,elapsed);return;
    }
    int localRow=0,localCol=0;
    const bool targetValid=a.intentActive?(localRow=a.intentRow,localCol=a.intentCol,a.intentTarget!=0):localTarget(a.game,localRow,localCol);
    if(spatialStop && targetValid) {
        // A boundary can interrupt an edge before its endpoint. A changed
        // local target must be allowed to select an inward edge; unchanged
        // targets keep the proof instead of querying every stopped draw.
        if(!a.correcting && a.reason==AutonomyReason::StopBoundary && a.stopTargetRow>=0 &&
           (a.stopTargetRow!=localRow || a.stopTargetCol!=localCol)) a.edge=a.failed=0;
        a.stopTargetRow=localRow;a.stopTargetCol=localCol;
    } else if(spatialStop && !a.correcting) {
        // NoTarget replaces the boundary reason. Revoke its local edge now
        // so a target recovering in another cell cannot inherit that edge.
        // Keep the actual draw origin and unpublished-leg geometry intact.
        a.edge=a.failed=0;
    }
    const int hostX=a.intentActive?a.intentX:nativeQX,hostY=a.intentActive?a.intentY:nativeQY;
    // A zero-clock call cannot consume native displacement. Keep it pending
    // for the next positive interval; repeated same-clock draws must not
    // erase the target before the cursor has had a chance to move. It must
    // still apply the same continuation-invalidating boundaries as a
    // positive interval: a NoTarget, invalid native coordinate or failed
    // region prepare observed between two draws drops the pending goal, so a
    // later zero-delta frame cannot revive it after the state recovers.
    if(!elapsed) {
        bool invalid=!nativeQValid || (!a.correcting && !targetValid) || !a.regionKnown;
        if(!invalid && a.nativePending && !unpublished) {
            unsigned regionBudget=64;
            invalid=!autonomyValidateRegion(a,regionBudget);
        }
        if(invalid) autonomyDropNativeEdge(a);
        return;
    }
    // This call now owns the pending displacement. Commit it before any
    // return from the region/edge processing so it is neither replayed nor
    // banked across a later blocked interval.
    settleNative();
    if(!unpublished && !autonomyValidateRegion(a,budget)) {
        autonomyMode(a,nativeX,nativeY);a.reason=AutonomyReason::NoPath;autonomyDecay(a,elapsed);return;
    }
    // The player cell can lie outside the actor's native activity polygon.
    // The finder then has no legal first edge, so the old local target would
    // freeze every draw while native keeps moving. Converge to the current
    // native pose only when the cursor is not ahead of the native along the
    // observed heading; when it is ahead, wait for the native to pass. The
    // target is the native pose itself, not a native delta transplanted onto
    // the offset cursor. Every leg still goes through the same finder/edge
    // proof below; a wall, region edge, explicit warp, ambiguous larger
    // displacement or a distance outside the existing30px ball rejects it
    // without a snap. No extra speed is granted and the local target is
    // unchanged.
    bool nativeContinuation=false;
    int nativeTargetX=a.x,nativeTargetY=a.y;
    const bool nativePermitted=QQT_NOPATH_NATIVE_CONTINUATION && !a.intentActive && nativeQValid && a.regionKnown &&
        !a.correcting && !spatialStop && a.moving && targetValid && !nativeCorrection;
    if(nativePermitted) {
        if(autonomyProveTargetOutside(a,localRow,localCol)) {
            const int64_t dx=static_cast<int64_t>(nativeDeltaX);
            const int64_t dy=static_cast<int64_t>(nativeDeltaY);
            const int64_t offsetX=static_cast<int64_t>(a.x)-nativeQX;
            const int64_t offsetY=static_cast<int64_t>(a.y)-nativeQY;
            const int64_t along=offsetX*dx+offsetY*dy;
            const uint32_t span=nativeSpan?nativeSpan:elapsed;
            const int64_t expected=static_cast<int64_t>(speed*40*Q)*span/1000;
            int64_t limit=expected+4*Q;
            if(limit>30*Q) limit=30*Q;
            const int targetCol=cell(hostX),targetRow=cell(hostY);
            const bool targetInRegion=hostX>=0 && hostX<1600*Q && hostY>=0 && hostY<1600*Q &&
                targetCol>=a.regionMinCol && targetCol<=a.regionMaxCol &&
                targetRow>=a.regionMinRow && targetRow<=a.regionMaxRow;
            // along>0 means the cursor is on the far side of the native in
            // the direction the native is moving. Moving toward that pose
            // would either lead the authority or reverse the visible motion;
            // waiting is the only non-fabricating option for that tick. A
            // zero delta may only continue an already proved nativeEdge that
            // still targets this exact native pose; it must not open a new
            // follow target after a rejected large/forward motion. Any
            // rejected motion invalidates the old nativeEdge so the next
            // 4ms zero-delta frame cannot bypass the size/heading guard.
            const bool movingDelta=(dx!=0 || dy!=0);
            bool accepted=false;
            if(movingDelta) {
                accepted=dx*dx+dy*dy<=limit*limit && along<=0;
            } else {
                // Only the exact final native goal of an already qualified
                // continuation may be continued by a zero-delta frame. A leg
                // must already have been proved and its proof may currently
                // point at an intermediate waypoint; compare the goal, not
                // next. An accepted moving delta that failed its first leg is
                // dropped by prepareNativeEdge and cannot be revived here.
                accepted=a.nativePending && a.nativeProved &&
                    a.nativeGoalX==hostX && a.nativeGoalY==hostY;
            }
            accepted=accepted &&
                ordinaryDisplayWithin30Bits(nativeX,nativeY,a.x,a.y) && targetInRegion;
            if(!accepted) {
                autonomyDropNativeEdge(a);
            } else {
                if(movingDelta) {
                    // A new qualified displacement owns a fresh goal. Drop an
                    // older pending leg; already consumed travel is kept.
                    autonomyDropNativeEdge(a);
                    a.nativeGoalX=hostX;a.nativeGoalY=hostY;a.nativePending=1;
                }
                nativeContinuation=true;nativeTargetX=hostX;nativeTargetY=hostY;
            }
        } else autonomyDropNativeEdge(a);
    } else autonomyDropNativeEdge(a);
    if(cornerOnly && !nativeContinuation) {
        a.reason=AutonomyReason::NoPath;autonomyDecay(a,elapsed);return;
    }
    // Tick is not a publication. Keep the last actual draw as the origin
    // across any number of native ticks and duplicate sprite calls.
    const int frameX=a.publishedX,frameY=a.publishedY;
    const auto prepareEdge=[&](int targetX,int targetY) {
        if(a.edge && !a.nativeEdge) return true;
        // A target that becomes reachable again must replace, not continue, a
        // pending native-pose segment from the previous fallback state.
        autonomyDropNativeEdge(a);
        if(a.failed && now-a.failedAt<32 && a.failedRow==cell(targetY) && a.failedCol==cell(targetX)) {
            a.reason=AutonomyReason::NoPath;return false;
        }
        if(autonomyWaypoint(a,targetX,targetY,budget)) return true;
        if(a.reason==AutonomyReason::NoPath) {
            a.failed=1;a.failedAt=now;a.failedRow=cell(targetY);a.failedCol=cell(targetX);
            ++autonomyDiagnostics.blocked;
        }
        return false;
    };
    const auto prepareNativeEdge=[&](int targetX,int targetY) {
        // The continuation may only walk toward the exact final goal that
        // was qualified for this pending continuation. A stale leg from a
        // previous native pose must never be consumed.
        if(!a.nativePending || a.nativeGoalX!=targetX || a.nativeGoalY!=targetY) {
            autonomyDropNativeEdge(a);a.reason=AutonomyReason::NoPath;return false;
        }
        if(a.edge && a.nativeEdge) return true;
        if(targetX==a.x && targetY==a.y) {
            autonomyDropNativeEdge(a);a.reason=AutonomyReason::AtTarget;return false;
        }
        if(a.failed && now-a.failedAt<32 && a.failedRow==cell(targetY) && a.failedCol==cell(targetX)) {
            autonomyDropNativeEdge(a);a.reason=AutonomyReason::NoPath;return false;
        }
        // The legacy integrator subtracts one step from |dx|+|dy| but adds it
        // to both axes. A native target that differs on both axes is walked
        // as an L: one proved axis leg to a waypoint, then the other axis to
        // the final native goal. Both legs are proved before the first is
        // consumed, so a blocked corner moves nothing. The frame-level
        // last-published chord supercover below also proves the turn when
        // both legs happen between the same two actual draws.
        int nextX=targetX,nextY=targetY;
        const int dx=targetX-a.x,dy=targetY-a.y;
        if(dx && dy) {
            bool proved=false,horizontalFirst=absint(dx)>=absint(dy);
            for(unsigned order=0;order<2 && !proved;++order) {
                const int waypointX=horizontalFirst?targetX:a.x;
                const int waypointY=horizontalFirst?a.y:targetY;
                if(autonomyFrameSegment(a,a.x,a.y,waypointX,waypointY,budget) &&
                   autonomyFrameSegment(a,waypointX,waypointY,targetX,targetY,budget)) {
                    nextX=waypointX;nextY=waypointY;proved=true;
                }
                horizontalFirst=!horizontalFirst;
            }
            if(!proved) {
                // A finder/geometry/budget failure owns the whole pending
                // goal. Keeping it would let a later zero-delta frame retry
                // an unproved target after the failure.
                autonomyDropNativeEdge(a);
                a.reason=AutonomyReason::NoPath;a.failed=1;a.failedAt=now;
                a.failedRow=cell(targetY);a.failedCol=cell(targetX);
                ++autonomyDiagnostics.blocked;return false;
            }
        } else if(!autonomyFrameSegment(a,a.x,a.y,targetX,targetY,budget)) {
            autonomyDropNativeEdge(a);
            a.reason=AutonomyReason::NoPath;a.failed=1;a.failedAt=now;
            a.failedRow=cell(targetY);a.failedCol=cell(targetX);
            ++autonomyDiagnostics.blocked;return false;
        }
        a.nextX=nextX;a.nextY=nextY;a.edge=1;a.nativeEdge=1;a.nativeProved=1;a.failed=0;return true;
    };
    for(uint32_t ms=0;ms<elapsed;++ms) {
        autonomyMode(a,nativeX,nativeY);
        if(!a.correcting && !targetValid) {
            a.reason=AutonomyReason::NoTarget;autonomyDropNativeEdge(a);
            autonomyDecay(a,elapsed-ms);break;
        }
        // A blocked interval is wall-clock deceleration, including a1ms
        // call with too little base speed to produce one Q10 movement unit.
        if(nativeContinuation) {
            if(!prepareNativeEdge(nativeTargetX,nativeTargetY)) {autonomyDecay(a,elapsed-ms);return;}
        } else if(!prepareEdge(a.correcting?hostX:center(localCol),a.correcting?hostY:center(localRow))) {
            autonomyDecay(a,elapsed-ms);return;
        }
        const int beforeExtra=a.extraSpeed;
        const int beforeCarry=a.travelCarry;
        bool movedThisMs=false;
        const auto pauseRemaining=[&]() {
            if(!movedThisMs) {
                // No motion consumed this speed step or its fractional
                // distance. Retain the last real-motion carry, never bank
                // time spent blocked for the eventual finder recovery.
                a.extraSpeed=beforeExtra;a.travelCarry=beforeCarry;
                autonomyDecay(a,elapsed-ms);
            } else autonomyDecay(a,elapsed-ms-1);
        };
        if(a.correcting) a.extraSpeed=a.extraSpeed+Q/2<100*Q?a.extraSpeed+Q/2:100*Q;
        else a.extraSpeed=a.extraSpeed>Q/2?a.extraSpeed-Q/2:0;
        const int amount=static_cast<int>(speed*40*Q)+(beforeExtra+a.extraSpeed)/2+a.travelCarry;
        int remaining=amount/1000;a.travelCarry=amount%1000;
        for(unsigned pass=0;pass<4 && remaining>0;++pass) {
            const int targetX=a.correcting?hostX:center(localCol),targetY=a.correcting?hostY:center(localRow);
            if(!a.correcting && !targetValid) {
                a.reason=AutonomyReason::NoTarget;autonomyDropNativeEdge(a);
                pauseRemaining();return;
            }
            if(nativeContinuation) {
                if(!prepareNativeEdge(nativeTargetX,nativeTargetY)) {pauseRemaining();return;}
            } else if(!prepareEdge(targetX,targetY)) {pauseRemaining();return;}
            const int dx=a.nextX-a.x,dy=a.nextY-a.y;
            const int length=absint(dx)+absint(dy);
            if(!length) {a.edge=0;a.nativeEdge=0;continue;}
            int step=remaining<length?remaining:length;
            if(spatialStop && a.correcting) {
                // Split a catch-up leg at its first exact Q10 entry into the
                // ball. Even a same-ms remainder must prove a NEW local edge;
                // rounded pixels never extend the host chase to an inner29px.
                const int sign=dx>0 || dy>0?1:-1;
                const int from=dx?a.x:a.y,host=dx?hostX:hostY;
                int closest=(host-from)*sign;
                if(closest<0) closest=0;if(closest>step) closest=step;
                const auto inside=[&](int distance) {
                    return ordinaryDisplayWithin30Bits(nativeX,nativeY,
                        a.x+(dx?sign*distance:0),a.y+(dy?sign*distance:0));
                };
                // The observed binary32 coordinate can lie between Q10 units.
                // Check both nearest units before searching the first entry.
                if(!inside(closest) && closest+sign>=0 && closest+sign<=step) closest+=sign;
                if(inside(closest)) {
                    int outside=0,within=closest;
                    while(within-outside>1) {
                        const int middle=outside+(within-outside)/2;
                        if(inside(middle)) within=middle;else outside=middle;
                    }
                    if(within<step) step=within;
                }
            }
            const int nx=a.x+(dx>0?step:dx<0?-step:0),ny=a.y+(dy>0?step:dy<0?-step:0);
            const int direction=dx>0?0:dx<0?2:dy<0?1:3;
            const unsigned char axis=dx?1:2;
            if(spatialStop && !a.correcting && !autonomyStopWithin30(nativeX,nativeY,nx,ny)) {
                // An autonomous candidate cannot manufacture the condition
                // for catch-up. Consume this wall time, retaining real-motion
                // carry only; neither a serial change nor resume replays it.
                a.reason=AutonomyReason::StopBoundary;pauseRemaining();return;
            }
            // A180-degree reversal cannot cancel an unseen outgoing leg.
            // Publish its turning point before walking back over that leg.
            if(a.drawDirection && direction==((a.drawDirection-1)^2) &&
               (a.x!=frameX || a.y!=frameY)) {
                pauseRemaining();return;
            }
            // Axis legs (including every possible rounded endpoint) were
            // proved at creation. A non-axis chord may cross a different
            // cell after several ticks; prove it from the last actual draw.
            if(a.drawAxis && a.drawAxis!=axis &&
               !autonomyFrameSegment(a,frameX,frameY,nx,ny,budget)) {
                pauseRemaining();return;
            }
            a.drawAxis=!a.drawAxis?axis:a.drawAxis==axis?axis:3;
            a.drawDirection=static_cast<unsigned char>(direction+1);
            a.x=nx;a.y=ny;a.direction=static_cast<unsigned char>(direction);
            movedThisMs=true;
            remaining-=step;if(step==length) {a.edge=0;a.nativeEdge=0;}
            if(nativeContinuation && step==length && a.x==nativeTargetX && a.y==nativeTargetY) {
                // The final native-pose goal is reached. The rest of this
                // interval must not invent a new target or replay the pending
                // native displacement; the next positive call re-evaluates.
                a.nativePending=0;a.nativeProved=0;a.nativeGoalX=a.nativeGoalY=0;
                a.reason=AutonomyReason::Moving;autonomyDecay(a,elapsed-ms-1);return;
            }
            // A completed waypoint leg keeps nativePending set and keeps the
            // remaining base-speed budget. The next pass proves and walks the
            // second axis leg; it is not replayed and not banked.
            autonomyMode(a,nativeX,nativeY);
            a.reason=spatialStop && !a.correcting?
                (autonomyStopWithin30(nativeX,nativeY,a.x,a.y)?AutonomyReason::SpatialStop:AutonomyReason::StopBoundary):
                AutonomyReason::Moving;
        }
    }
}
static bool strictAutonomyTick(Track& t,const TickObservationIdentity& before,
                               const TickObservationIdentity& after,NativeSampleSource source,
                               bool completedOrdinary=false) {
    auto& a=autonomyFor(t);
    const uint32_t previousNativeTick=a.nativeTick;
    const bool retained=autonomyIdentity(a,t) && t.hasPresentation && static_cast<int32_t>(after.now-a.clock)>=0;
    if(!retained) {
        if(!autonomyFinder(t.entity)) {a={};++autonomyDiagnostics.unsupported;return false;}
        autonomyReset(a,t,after.now,after.nativeX,after.nativeY);
    }
    // An observed explicit in the middle of a batch remains a discontinuity
    // even when a later ordinary Stop changes the final serial again.
    const bool explicitMove=source==NativeSampleSource::Explicit || t.discontinuitySet;
    if(explicitMove) {
        const auto fence=a.intentLocalRevision;
        autonomyReset(a,t,after.now,after.nativeX,after.nativeY);a.reason=AutonomyReason::Explicit;
        // A native warp wins immediately. Require a fresh nonce handshake
        // and a nearby authoritative pose before rearming, rather than
        // leaving this actor permanently degraded until a scene/restart.
        a.intentDisabled=1;a.intentFenceRevision=fence;
        if(invalidateRouteIntent)invalidateRouteIntent(t.game,t.entity,t.id);
    }
    RouteIntent intent={};
    bool hasIntent=!explicitMove && readRouteIntent && readRouteIntent(t.game,t.entity,t.id,intent);
    if(hasIntent && a.intentDisabled) {
        hasIntent=intent.localRevision && intent.localRevision!=a.intentFenceRevision &&
            ordinaryDisplayWithin30Bits(field<uint32_t>(a.entity,0x338),field<uint32_t>(a.entity,0x33c),intent.x,intent.y);
        if(hasIntent)a.intentDisabled=0;
    }
    bool intentObservation=false;
    if(hasIntent) {
        const bool same=a.intentGeneration==intent.generation && a.intentScene==intent.scene && a.intentIncarnation==intent.incarnation;
        intentObservation=!same || int32_t(intent.sequence-a.intentSequence)>0;
        if(!a.intentActive || !same || a.intentCol!=intent.col || a.intentRow!=intent.row || a.intentTarget!=intent.hasTarget) {
            autonomyDropNativeEdge(a);a.edge=a.failed=0;
        }
        a.intentActive=1;a.intentGeneration=intent.generation;a.intentScene=intent.scene;a.intentIncarnation=intent.incarnation;
        a.intentLocalRevision=intent.localRevision;
        a.intentSequence=intent.sequence;a.intentX=intent.x;a.intentY=intent.y;a.intentSpeed=intent.speed;
        a.intentCol=intent.col;a.intentRow=intent.row;a.intentTarget=intent.hasTarget;
    } else if(a.intentActive) {
        // An expired optional sideband hands back a continuous private point,
        // never an old target edge or an accumulated stalled interval.
        a.intentActive=0;autonomyDropNativeEdge(a);a.edge=a.failed=0;autonomyReleaseCorrection(a);
    }
    // Store the tick's native44 latch for the following draws. This is the
    // already-read observation, not a new native delta or an authority grant;
    // it only suppresses the local continuation while native correction owns
    // the pose.
    a.native44=after.native44!=0?1:0;
    // Snapshot freshness before publishing this tick. A newly read Stop
    // cannot certify that our preceding moving-owner observation was fresh.
    const bool fresh=retained && after.now-previousNativeTick<=100;
    const bool nextMoving=hasIntent?intent.moving!=0:after.moving!=0;
    // Native ticks, serial churn and native XY changes do not prove receipt.
    // Plain/align advance can change XY while executing the SAME old sample;
    // using that displacement here reopens correction at every native tick.
    // Only a proved ordinary receive branch or the independent completed
    // ordinary candidate qualifies as a witness.
    const bool expiredReference=after.now-a.authorityTick>250;
    const bool authorityObservation=!explicitMove && retained && sameTickObservationIdentity(before,after) && autonomyNativePoseValid(a.entity) &&
        (hasIntent?intentObservation:(completedOrdinary || source==NativeSampleSource::Normal));
    if(authorityObservation) {
        // Settle the old reference before granting this sample permission.
        // Moving owners may keep their local route; stopped owners consume
        // any expired interval without replaying it after the new sample.
        if(expiredReference) {
            // A live moving owner has no paused interval to consume. Release
            // its expired reference WITHOUT moving before this sample makes
            // its one decision; otherwise an inside receipt can manufacture
            // an outside error by integrating its own unconsumed interval.
            if(a.moving) autonomyReleaseCorrection(a);
            // Old Stop/native-stale time is still consumed under its old
            // policy. First Stop always settles in its stopped branch below.
            if(!(a.moving && !nextMoving) &&
               (!a.moving || after.now-previousNativeTick>250))
                advanceAutonomy(a,after.now);
        }
        a.authorityTick=after.now;
    }
    a.nativeTick=after.now;
    if(!explicitMove) {
        if(a.moving && !nextMoving) {
            a.stopOwner=fresh && sameTickObservationIdentity(before,after);
            // Set the stopped policy BEFORE settling the old private clock.
            // Only its unconsumed interval is eligible, with the same spatial
            // arbitration as later draws. An invalid witness just consumes it.
            a.moving=0;
            if(authorityObservation)
                autonomyMode(a,field<uint32_t>(a.entity,0x338),field<uint32_t>(a.entity,0x33c),true);
            advanceAutonomy(a,after.now);
        } else if(!a.moving && nextMoving && retained) {
            // Settle the old stopped policy before resuming. Paused boundary,
            // missing-path or stale elapsed never becomes moving catch-up.
            advanceAutonomy(a,after.now);a.stopOwner=0;a.moving=1;
            if(expiredReference) autonomyReleaseCorrection(a);
            if(authorityObservation)
                autonomyMode(a,field<uint32_t>(a.entity,0x338),field<uint32_t>(a.entity,0x33c),true);
            if(a.reason==AutonomyReason::Stopped || a.reason==AutonomyReason::SpatialStop ||
               a.reason==AutonomyReason::StopBoundary)
                a.reason=AutonomyReason::Moving;
        } else {
            a.moving=nextMoving;
            if(nextMoving) a.stopOwner=0;
            if(authorityObservation)
                autonomyMode(a,field<uint32_t>(a.entity,0x338),field<uint32_t>(a.entity,0x33c),true);
            advanceAutonomy(a,after.now);
        }
    } else a.moving=after.moving!=0;
    t.serial=after.serial;autonomyMirror(t,a,after.now);recordAutonomy(t,a,0,after.now);
    return true;
}
static bool strictAutonomyDraw(Track& t,uint32_t now,int* x,int* y,bool cornerOnly=false) {
    auto& a=autonomyFor(t);if(!autonomyIdentity(a,t)) return false;
    advanceAutonomy(a,now,cornerOnly);
    *x+=pixel(a.x)-autonomyPixel(field<float>(t.entity,0x338));
    *y+=pixel(a.y)-autonomyPixel(field<float>(t.entity,0x33c));
    a.publishedX=a.x;a.publishedY=a.y;a.publishedCarry=a.travelCarry;a.drawAxis=a.drawDirection=0;
    autonomyMirror(t,a,now);recordAutonomy(t,a,1,now);++state().predicted;
    return true;
}
