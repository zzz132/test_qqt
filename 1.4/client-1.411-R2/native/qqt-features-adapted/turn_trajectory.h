#pragma once
// Included after the native observation contracts in turn_predict.cpp.
// Competitive Boss retains its separately proved presenter. All PVE actors
// sharing the verified secondary tick use this single owner, without reading
// their pathfinder/AI target or invoking another route.
struct TrajectoryEntry {
    uintptr_t game,entity,sprite,controller;
    unsigned id,revision;
    uint32_t tick;
    trajectory::Cursor cursor;
};
struct TrajectoryRecord {
    unsigned sequence,kind,id,serial;
    uintptr_t game,entity,sprite,controller;
    uint32_t tick;
    int nativeX,nativeY,drawX,drawY;
    unsigned source,delay,age,queued,cut,flags;
};
struct TrajectoryDiagnostics {
    unsigned published,ticks,draws,cuts,unknownCommits,cornerCuts,extrapolations,limited;
    TrajectoryRecord records[1024];
};
static TrajectoryEntry trajectoryEntries[256];
static TrajectoryDiagnostics trajectoryDiagnostics;
static void recordTrajectory(const Track& t,unsigned kind,unsigned source,
                             const trajectory::Result& result,int nativeX,int nativeY) {
    auto& d=trajectoryDiagnostics;
    const unsigned sequence=d.published+1;
    auto& r=d.records[(sequence-1)%1024];
    r.sequence=0;
    r.kind=kind;r.id=t.id;r.serial=t.serial;r.tick=t.presentedTick;
    r.game=t.game;r.entity=t.entity;r.sprite=t.sprite;r.controller=t.controller;
    r.nativeX=nativeX;r.nativeY=nativeY;r.drawX=result.position.x;r.drawY=result.position.y;
    r.source=source;r.delay=result.delayMs;r.age=result.ageMs;r.queued=result.queued;
    r.cut=static_cast<unsigned>(result.cut);
    r.flags=(result.extrapolated?1u:0u)|(result.limited?2u:0u)|(t.moving?4u:0u);
    MemoryBarrier();r.sequence=sequence;MemoryBarrier();d.published=sequence;
}
static TrajectoryEntry& trajectoryFor(Track& t,uint32_t now) {
    const unsigned index=static_cast<unsigned>(&t-state().tracks);
    auto& entry=trajectoryEntries[index];
    if(!t.hasPresentation || entry.game!=t.game || entry.entity!=t.entity ||
       entry.sprite!=t.sprite || entry.controller!=t.controller || entry.id!=t.id ||
       static_cast<int32_t>(now-entry.tick)<0 || now-entry.tick>250) {
        entry={};entry.game=t.game;entry.entity=t.entity;entry.sprite=t.sprite;
        entry.controller=t.controller;entry.id=t.id;
    }
    entry.tick=now;return entry;
}
static void unifiedTrajectoryTick(Track& t,const TickObservationIdentity& before,
                                  const TickObservationIdentity& after,
                                  const CommitObservationWindow& observation,
                                  NativeSampleSource source,bool windowUsable) {
    auto& entry=trajectoryFor(t,after.now);
    trajectory::Input in={};in.tick=after.now;
    in.position={after.nativeX,after.nativeY};
    const float speed=field<float>(after.entity,0x3b0);
    in.speedQPerSecond=speed>=0 && speed<100?static_cast<int>(speed*40*Q):0;
    in.moving=after.moving!=0;in.direction=after.direction;in.previousDirection=before.direction;
    if(source==NativeSampleSource::Explicit ||
       (t.discontinuitySet && t.discontinuitySerial==after.serial)) in.cut=trajectory::Cut::Explicit;
    else if(!windowUsable || (source==NativeSampleSource::Unknown && after.serial!=before.serial)) {
        in.cut=trajectory::Cut::UnknownCommit;++trajectoryDiagnostics.unknownCommits;
    }
    if(source==NativeSampleSource::Normal && observation.sourceCornerValid &&
       observation.sourceValid && !observation.sourceInvalid && observation.sourceCalls==1) {
        in.corner={observation.sourceCornerX,observation.sourceCornerY};in.hasCorner=1;
    }
    in.canExtrapolate=source==NativeSampleSource::Continuous && after.moving &&
        !after.native44 && after.direction<4 && entry.revision==state().routeRevision;
    entry.revision=state().routeRevision;
    entry.cursor.push(in);
    // Old state is diagnostic only in this mode. No legacy offset, held pose,
    // failed finder or >30px chase can regain ownership in a later draw.
    t.serial=after.serial;t.direction=after.direction;t.moving=in.moving;
    t.offsetX=t.offsetY=t.renderOffsetX=t.renderOffsetY=0;
    t.predicting=t.held=t.resuming=t.nativeAdjusting=t.catchingUp=0;
    t.ordinaryRoute=t.hostChasing=t.sourceUnknown=t.routedChase=0;
    t.turnCount=t.turnSegment=t.turnOverflow=t.discontinuitySet=t.routeFailureSet=0;
    t.predictedX=after.nativeX;t.predictedY=after.nativeY;
    t.presentedX=entry.cursor.visible.x;t.presentedY=entry.cursor.visible.y;
    t.presentedTick=after.now;t.predictTick=after.now;t.hasPresentation=1;
    ++trajectoryDiagnostics.ticks;
    const trajectory::Result sample={entry.cursor.visible,entry.cursor.delayMs,0,
        entry.cursor.next-entry.cursor.current-1,in.cut,false,false};
    recordTrajectory(t,0,static_cast<unsigned>(source),sample,after.nativeX,after.nativeY);
}
static bool unifiedTrajectoryDraw(Track& t,uint32_t now,int* x,int* y) {
    auto& entry=trajectoryFor(t,now);
    if(!entry.cursor.initialized) return false;
    if(entry.revision!=state().routeRevision) {
        entry.cursor.samples[(entry.cursor.next-1)%trajectory::Capacity].canExtrapolate=0;
        entry.revision=state().routeRevision;
    }
    const auto result=entry.cursor.draw(now);
    const int nativeX=static_cast<int>(field<float>(t.entity,0x338)*Q);
    const int nativeY=static_cast<int>(field<float>(t.entity,0x33c)*Q);
    // Preserve the sprite's existing artwork anchor; only the actor-origin
    // delta is substituted. Draw calls never set native coordinates.
    *x+=pixel(result.position.x)-static_cast<int>(field<float>(t.entity,0x338));
    *y+=pixel(result.position.y)-static_cast<int>(field<float>(t.entity,0x33c));
    t.presentedX=result.position.x;t.presentedY=result.position.y;t.presentedTick=now;
    auto& d=trajectoryDiagnostics;++d.draws;
    if(result.cut!=trajectory::Cut::None) ++d.cuts;
    if(result.cut==trajectory::Cut::MissingCorner) ++d.cornerCuts;
    if(result.extrapolated) ++d.extrapolations;if(result.limited) ++d.limited;
    recordTrajectory(t,1,0,result,nativeX,nativeY);
    ++state().predicted;return true;
}
