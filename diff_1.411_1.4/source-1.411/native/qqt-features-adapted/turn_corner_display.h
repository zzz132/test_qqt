#pragma once
// Included after the 1.31 continuation. The 1.4 owner observes a complete
// native remote tick and can publish a display position only outside the
// ordinary NPC's activity region. It never substitutes a receive or move.
static bool cornerPlayerOutside(uintptr_t game,uintptr_t entity) {
    int row,col,minCol,maxCol,minRow,maxRow;
    return localTarget(game,row,col) &&
        autonomyRegionBounds(entity,minCol,maxCol,minRow,maxRow) &&
        (col<minCol || col>maxCol || row<minRow || row>maxRow);
}

static void releaseNativeCorner(Track& t) {
    autonomyFor(t)={};
    t.hasPresentation=0;
}

// A retained current moving node is common between packets. Mixed or
// explicit batches have no continuity proof and use the original position.
static bool cornerContinuousQueue(const NextSourceObservation& queue,unsigned serial) {
    return (queue.empty && serial-queue.before.serial<=1) ||
        (queue.retainedMoving && serial==queue.before.serial) ||
        (queue.ordinarySingle && (serial==queue.before.serial || serial==queue.ordinarySerial));
}

static bool cornerWithinNative(const AutonomyEntry& a) {
    return autonomyNativePoseValid(a.entity) &&
        ordinaryDisplayWithin30Bits(field<uint32_t>(a.entity,0x338),field<uint32_t>(a.entity,0x33c),a.x,a.y);
}

static void tickNativeCorner(uintptr_t controller,int elapsed,bool adventure) {
    TickObservationIdentity before={},after={};
    uintptr_t entity=0,actorClass=0;
    const bool ordinary=adventure && eligible() && observationRead(controller,4,entity) &&
        observationRead(entity,0,actorClass) && actorClass==0x7a1f54; // CNPCActor
    const uintptr_t game=ordinary?field<uintptr_t>(0x80724c):0;
    const bool observed=game && cornerPlayerOutside(game,entity) && tickObservationIdentity(controller,before);
    const auto queue=captureNextSource(before,observed && before.moving && !before.native44);
    reinterpret_cast<RemoteTick>(nativeAddress(0x5d09d6))(controller,elapsed);
    if(!observed || !tickObservationIdentity(controller,after) || !sameTickObservationIdentity(before,after)) {
        if(state().scene) discardUnobservedControllerPresentation(controller,after,false);
        return;
    }
    Track* t=track(after.game,after.entity,after.sprite,after.id,after.now);
    if(!t) return;
    const bool sameController=t->controller==controller;
    t->controller=controller;
    auto& a=autonomyFor(*t);
    if(elapsed<0 || elapsed>100 || !before.moving || !after.moving || before.native44 || after.native44 ||
       !cornerContinuousQueue(queue,after.serial) || field<uintptr_t>(after.entity,0)!=0x7a1f54 ||
       !cornerPlayerOutside(after.game,after.entity) || !autonomyFinder(after.entity)) {
        releaseNativeCorner(*t);
        return;
    }
    if(!sameController || !autonomyIdentity(a,*t) || after.now-a.nativeTick>100 || !cornerWithinNative(a)) {
        // Seed from the native position actually reached. Prior frames,
        // other controllers and discontinuities cannot supply travel.
        autonomyReset(a,*t,after.now,after.nativeX,after.nativeY);
        t->hasPresentation=0;
        return;
    }
    a.nativeTick=after.now;
    a.moving=1;
    t->serial=after.serial;
    t->hasPresentation=1;
    advanceAutonomy(a,after.now,true);
}

static bool drawNativeCorner(Track& t,uint32_t now,int* x,int* y) {
    auto& a=autonomyFor(t);
    if(!autonomyIdentity(a,t) || now-a.nativeTick>250 || now-a.clock>100 ||
       field<uintptr_t>(t.entity,0)!=0x7a1f54 || !cornerWithinNative(a) ||
       !cornerPlayerOutside(t.game,t.entity)) {
        releaseNativeCorner(t);
        return false;
    }
    return strictAutonomyDraw(t,now,x,y,true);
}
