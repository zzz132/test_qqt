#pragma once
#include <stdint.h>

// One reference and one display cursor. Coordinates are Q10; times are the
// scene's millisecond clock, never a remote computer's wall clock. This code
// owns no actor, packet, route finder, collision or damage state.
namespace trajectory {
constexpr int Unit=1024, Capacity=32;
struct Point { int x,y; };
inline int magnitude(int n) { return n<0?-n:n; }
inline bool same(Point a,Point b) { return a.x==b.x && a.y==b.y; }
inline bool axis(Point a,Point b) { return a.x==b.x || a.y==b.y; }
inline int distance(Point a,Point b) { return magnitude(a.x-b.x)+magnitude(a.y-b.y); }
inline bool forward(Point a,Point b,unsigned direction) {
    return same(a,b) || (direction==0 && a.y==b.y && b.x>a.x) ||
        (direction==1 && a.x==b.x && b.y<a.y) ||
        (direction==2 && a.y==b.y && b.x<a.x) ||
        (direction==3 && a.x==b.x && b.y>a.y);
}
inline Point along(Point a,Point b,int amount) {
    const int length=distance(a,b);
    if(!length || amount>=length) return b;
    if(amount<=0) return a;
    return {a.x+static_cast<int>(static_cast<int64_t>(b.x-a.x)*amount/length),
            a.y+static_cast<int>(static_cast<int64_t>(b.y-a.y)*amount/length)};
}
enum class Cut : unsigned char { None, Explicit, UnknownCommit, MissingCorner, Gap, Overflow, ErrorBound };
struct Sample {
    uint32_t tick;
    Point position,corner;
    unsigned char hasCorner,cut,moving,canExtrapolate;
};
struct Input {
    uint32_t tick;
    Point position,corner;
    int speedQPerSecond;
    unsigned char moving,direction,previousDirection,hasCorner,canExtrapolate;
    Cut cut;
};
struct Result {
    Point position;
    unsigned delayMs,ageMs,queued;
    Cut cut;
    bool extrapolated,limited;
};
struct Cursor {
    Sample samples[Capacity];
    unsigned first,next,current;
    int progress,speedQPerSecond;
    Point visible;
    uint32_t lastInput,lastDraw,delayChanged,lastTarget;
    unsigned intervalQ8,delayMs;
    unsigned cuts,unknownCorners,overflows,limitedDraws,extrapolatedDraws;
    unsigned char initialized,hasDraw;
    Cut pendingCut;

    void reset(const Input& in,Cut reason) {
        const unsigned previousCuts=cuts,previousUnknown=unknownCorners,previousOverflows=overflows;
        *this={};
        cuts=previousCuts+(reason!=Cut::None);unknownCorners=previousUnknown;
        overflows=previousOverflows;
        samples[0]={in.tick,in.position,{},0,0,in.moving,0};
        first=current=0;next=1;visible=in.position;
        lastInput=lastDraw=lastTarget=delayChanged=in.tick;
        speedQPerSecond=in.speedQPerSecond;
        initialized=1;pendingCut=reason;
    }
    static int length(const Sample& a,const Sample& b) {
        return b.hasCorner?distance(a.position,b.corner)+distance(b.corner,b.position):distance(a.position,b.position);
    }
    static Point at(const Sample& a,const Sample& b,int amount) {
        if(!b.hasCorner) return along(a.position,b.position,amount);
        const int firstLength=distance(a.position,b.corner);
        return amount<=firstLength?along(a.position,b.corner,amount):along(b.corner,b.position,amount-firstLength);
    }
    void push(const Input& in) {
        if(!initialized) {reset(in,Cut::None);return;}
        const uint32_t dt=in.tick-lastInput;
        if(in.cut!=Cut::None || static_cast<int32_t>(dt)<0 || dt>250) {
            reset(in,in.cut!=Cut::None?in.cut:Cut::Gap);return;
        }
        speedQPerSecond=in.speedQPerSecond;
        Sample previous=samples[(next-1)%Capacity];
        if(!dt && same(previous.position,in.position)) {
            samples[(next-1)%Capacity].moving=in.moving;
            samples[(next-1)%Capacity].canExtrapolate=in.canExtrapolate && in.moving;
            return;
        }
        // A normal tick typically arrives every 3/4, 7/8 or 15/16ms. Delay is
        // one measured tick, capped at16ms. Its slow adjustment cannot rewind
        // the playback cursor. No assumed host-clock offset enters this value.
        if(dt && dt<=32) {
            intervalQ8=intervalQ8?(intervalQ8*7+dt*256)/8:dt*256;
            unsigned desired=(intervalQ8+128)/256;
            if(desired<1) desired=1;if(desired>16) desired=16;
            if(!delayMs) delayMs=desired;
            else if(in.tick-delayChanged>=64 && desired!=delayMs) {
                if(desired>delayMs) ++delayMs;else --delayMs;delayChanged=in.tick;
            }
        }
        Sample added={in.tick,in.position,{},0,0,in.moving,in.canExtrapolate};
        // Preserve a witnessed180-degree turn as well as a90-degree turn.
        // Endpoints on the same axis do not imply that the corner was between
        // them; dropping a turn beyond both endpoints changes the route.
        if(in.hasCorner && forward(previous.position,in.corner,in.previousDirection) &&
           forward(in.corner,in.position,in.direction)) {
            added.corner=in.corner;added.hasCorner=1;
        } else if(!axis(previous.position,in.position)) {
            added.cut=1;added.canExtrapolate=0;++unknownCorners;
        }
        // A same-clock coordinate change has no observed traversal duration.
        if(!dt && !same(previous.position,in.position)) {added.cut=1;added.canExtrapolate=0;}
        if(next-first==Capacity) {
            if(current==first) {++overflows;reset(in,Cut::Overflow);return;}
            ++first;
        }
        samples[next%Capacity]=added;++next;lastInput=in.tick;
    }
    Result draw(uint32_t now) {
        Result out={visible,delayMs,now-lastInput,next-current-1,pendingCut,false,false};
        pendingCut=Cut::None;
        if(!initialized) return out;
        if(hasDraw && now==lastDraw) return out;
        const uint32_t dt=now-lastDraw;lastDraw=now;hasDraw=1;
        if(static_cast<int32_t>(dt)<0 || now-lastInput>250) return out;
        uint32_t target=now-delayMs;
        if(static_cast<int32_t>(target-lastTarget)<0) target=lastTarget;
        lastTarget=target;
        // The ordinary catch-up budget is native locomotion +100px/s, across
        // the whole polyline (not separately on both axes). It cannot freeze
        // waiting for a finder or another NPC. The queue is bounded.
        int budget=static_cast<int>(static_cast<int64_t>(speedQPerSecond+100*Unit)*(dt>100?100:dt)/1000);
        int frameDirection=-1;
        for(unsigned pass=0;pass<Capacity && current+1<next;++pass) {
            const Sample& a=samples[current%Capacity];
            const Sample& b=samples[(current+1)%Capacity];
            const int32_t span=static_cast<int32_t>(b.tick-a.tick);
            const int32_t age=static_cast<int32_t>(target-a.tick);
            if(age<0) break;
            if(b.cut) {
                if(static_cast<int32_t>(target-b.tick)<0) break;
                ++current;progress=0;visible=b.position;++cuts;
                out.cut=Cut::MissingCorner;continue;
            }
            const int total=length(a,b);
            const int permitted=span<=0 || age>=span?total:
                static_cast<int>(static_cast<int64_t>(total)*age/span);
            if(permitted>progress) {
                int step=permitted-progress;
                if(step>budget) {step=budget;out.limited=true;}
                // Publish the real corner in a frame before entering the next
                // leg. Neither a90-degree nor a180-degree turn is skipped by
                // one long draw interval or a catch-up budget.
                if(b.hasCorner) {
                    const int cornerDistance=distance(a.position,b.corner);
                    if(progress<cornerDistance && progress+step>cornerDistance) {
                        step=cornerDistance-progress;out.limited=true;
                    }
                }
                const Point nextPoint=at(a,b,progress+step);
                if(frameDirection>=0 && !forward(visible,nextPoint,static_cast<unsigned>(frameDirection))) break;
                if(frameDirection<0 && !same(visible,nextPoint))
                    frameDirection=nextPoint.x>visible.x?0:nextPoint.x<visible.x?2:nextPoint.y<visible.y?1:3;
                progress+=step;budget-=step;visible=at(a,b,progress);
            }
            if(progress<total || static_cast<int32_t>(target-b.tick)<0) break;
            ++current;progress=0;visible=b.position;
        }
        const Sample& latest=samples[(next-1)%Capacity];
        if(current+1==next) visible=latest.position;
        // The native endpoint contract is not yet verified. A continuous
        // direction alone does not prove the next cell/stop is clear. Do not
        // extrapolate beyond the newest observed endpoint in this candidate.
        // This also avoids speculative2px motion later being pulled backward.
        // Never grow a seconds-long visual/physical separation. This bound is
        // a reported discontinuity, not an unbounded slow chase through walls.
        if(distance(visible,latest.position)>32*Unit+speedQPerSecond*16/1000) {
            visible=latest.position;current=next-1;progress=0;
            out.cut=Cut::ErrorBound;++cuts;
        }
        if(out.limited) ++limitedDraws;if(out.extrapolated) ++extrapolatedDraws;
        out.position=visible;out.queued=next-current-1;return out;
    }
};
}
