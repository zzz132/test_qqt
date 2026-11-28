// Included after the verified routeDirection/ordinaryHostPosition contracts.
// No map-memory or collision API is invented here.
#ifdef QQT_TURN_TEST_GLOBALS
static unsigned testLastChaseFinderCalls,testMaxChaseFinderCalls;
#endif
static bool chaseDirection(Track& t,int row,int col,int toRow,int toCol,
                           unsigned char& direction,unsigned& budget) {
    if(!budget) return false;
    --budget;
    return routeDirection(t.entity,row,col,toRow,toCol,direction);
}
static bool chaseEdge(Track& t,int row,int col,int toRow,int toCol,unsigned& budget) {
    const int dr=toRow-row,dc=toCol-col;
    if(absint(dr)+absint(dc)!=1) return false;
    const unsigned char wanted=dc==1?0:dc==-1?2:dr==-1?1:3;
    unsigned char actual=0;
    return chaseDirection(t,row,col,toRow,toCol,actual,budget) && actual==wanted;
}
static bool chaseHalfOpenSegment(Track& t,int x0,int y0,int x1,int y1,unsigned& budget) {
    if(x0<0 || y0<0 || x1<0 || y1<0 || x0>=1600*Q || y0>=1600*Q || x1>=1600*Q || y1>=1600*Q) return false;
    int row=cell(y0),col=cell(x0),endRow=cell(y1),endCol=cell(x1);
    const int sx=x1>x0?1:x1<x0?-1:0,sy=y1>y0?1:y1<y0?-1:0;
    const int64_t dx=absint(x1-x0),dy=absint(y1-y0);
    int64_t bx=sx>0?(col+1)*40*Q-x0:x0-col*40*Q;
    int64_t by=sy>0?(row+1)*40*Q-y0:y0-row*40*Q;
    for(unsigned n=0;n<64;++n) {
        if(row==endRow && col==endCol) return true;
        const int compare=!sx?1:!sy?-1:bx*dy<by*dx?-1:bx*dy>by*dx?1:0;
        if(compare<0) {
            if(!chaseEdge(t,row,col,row,col+sx,budget)) return false;
            col+=sx;bx+=40*Q;
        } else if(compare>0) {
            if(!chaseEdge(t,row,col,row+sy,col,budget)) return false;
            row+=sy;by+=40*Q;
        } else {
            // Both supercover orders must be walkable, not only endpoints.
            if(!chaseEdge(t,row,col,row,col+sx,budget) ||
               !chaseEdge(t,row,col,row+sy,col,budget) ||
               !chaseEdge(t,row,col+sx,row+sy,col+sx,budget) ||
               !chaseEdge(t,row+sy,col,row+sy,col+sx,budget)) return false;
            // At t=1 the four directed corner edges above are already proved.
            // A negative axis ends on its current floor cell: stepping both
            // axes again would overshoot it and never reach the end cell.
            if(bx==dx && by==dy) return true;
            row+=sy;col+=sx;bx+=40*Q;by+=40*Q;
        }
    }
    return false;
}
static bool chaseBoundaryPointOpen(Track& t,int x,int y,unsigned& budget) {
    const int row=cell(y),col=cell(x);
    const bool left=x>0 && x%(40*Q)==0,above=y>0 && y%(40*Q)==0;
    // floor() selects only one of the two/four cells whose closed rectangles
    // contain a grid-edge/corner point. Prove the other incident cells using
    // the existing directed-edge contract; never infer them from no budget.
    if(left && !chaseEdge(t,row,col,row,col-1,budget)) return false;
    if(above && !chaseEdge(t,row,col,row-1,col,budget)) return false;
    if(left && above &&
       (!chaseEdge(t,row,col-1,row-1,col-1,budget) ||
        !chaseEdge(t,row-1,col,row-1,col-1,budget))) return false;
    return true;
}
static bool chaseSegmentOpen(Track& t,int x0,int y0,int x1,int y1,unsigned& budget) {
    if(!budget || x0<0 || y0<0 || x1<0 || y1<0 ||
       x0>=1600*Q || y0>=1600*Q || x1>=1600*Q || y1>=1600*Q) return false;
    if(!chaseBoundaryPointOpen(t,x0,y0,budget) ||
       ((x0!=x1 || y0!=y1) && !chaseBoundaryPointOpen(t,x1,y1,budget)) ||
       !chaseHalfOpenSegment(t,x0,y0,x1,y1,budget)) return false;
    // A segment parallel to and on a grid line has an entire second strip
    // of touched cells. One Q10 unit selects that strip for the same exact
    // DDA, without changing the displayed segment or consulting a map API.
    if(x0==x1 && x0>0 && x0%(40*Q)==0 &&
       !chaseHalfOpenSegment(t,x0-1,y0,x1-1,y1,budget)) return false;
    if(y0==y1 && y0>0 && y0%(40*Q)==0 &&
       !chaseHalfOpenSegment(t,x0,y0-1,x1,y1-1,budget)) return false;
    return true;
}
static bool chaseFrameSegmentOpen(Track& t,int x0,int y0,int x1,int y1,unsigned& budget) {
    if(!chaseSegmentOpen(t,x0,y0,x1,y1,budget)) return false;
    // The retained presentation is Q10; draw adds a rounded signed offset to
    // an integer native base. Only an exact half-pixel tie can round either
    // way as that base moves. Prove every possible displayed integer chord
    // as well, using the same remaining finder budget and edge contract.
    const int loX0=(x0+Q/2-1)/Q,hiX0=(x0+Q/2)/Q;
    const int loY0=(y0+Q/2-1)/Q,hiY0=(y0+Q/2)/Q;
    const int loX1=(x1+Q/2-1)/Q,hiX1=(x1+Q/2)/Q;
    const int loY1=(y1+Q/2-1)/Q,hiY1=(y1+Q/2)/Q;
    for(int ax=loX0;ax<=hiX0;++ax) for(int ay=loY0;ay<=hiY0;++ay)
        for(int bx=loX1;bx<=hiX1;++bx) for(int by=loY1;by<=hiY1;++by) {
            if(ax*Q==x0 && ay*Q==y0 && bx*Q==x1 && by*Q==y1) continue;
            if(!chaseSegmentOpen(t,ax*Q,ay*Q,bx*Q,by*Q,budget)) return false;
        }
    return true;
}
static INLINE void routeChaseFailure(Track& t,uint32_t now) {
    if(!t.routeFailureSet || t.routeFailureTick!=now || t.routeFailureRevision!=state().routeRevision)
        ++state().pathFailures;
    failedRoute(t,now);
}
static void beginRoutedChase(Track& t) {
    const double speed=correctionLength(t.correctionVx,t.correctionVy);
    t.predictedX=t.presentedX;t.predictedY=t.presentedY;
    t.renderOffsetX=t.renderOffsetY=t.offsetX=t.offsetY=0;
    t.correctionVx=speed<100?speed:100;t.correctionVy=0;
    t.correctionFractionX=t.correctionFractionY=0;
    t.routedChase=1;t.atWaypoint=1;t.predicting=0;
    t.routeRevision=state().routeRevision;
}
static bool routedWaypoint(Track& t,int hostX,int hostY,unsigned& budget) {
    const int row=cell(t.predictedY),col=cell(t.predictedX);
    const int toRow=cell(hostY),toCol=cell(hostX);
    t.targetRow=toRow;t.targetCol=toCol;
    if(row==toRow && col==toCol) {t.nextX=hostX;t.nextY=hostY;t.atWaypoint=0;return true;}
    const int cx=center(col),cy=center(row);
    if(t.predictedX!=cx || t.predictedY!=cy) {
        // Within the already occupied cell; no new grid edge is entered.
        t.nextX=cx;t.nextY=cy;t.atWaypoint=0;return true;
    }
    unsigned char d=0;
    if(!chaseDirection(t,row,col,toRow,toCol,d,budget)) return false;
    const int nr=row+(d==3?1:d==1?-1:0),nc=col+(d==0?1:d==2?-1:0);
    if(nr<0 || nr>=40 || nc<0 || nc>=40 || !chaseEdge(t,row,col,nr,nc,budget)) return false;
    t.direction=d;t.nextX=center(nc);t.nextY=center(nr);t.atWaypoint=0;
    return true;
}
static void routedHostChase(Track& t,uint32_t now,uint32_t dt,unsigned& budget) {
    int hostX,hostY;
    const float decoded=field<float>(t.entity,0x3b0);
    if(!ordinaryHostPosition(t,hostX,hostY) || !(decoded>0.01f && decoded<100.0f)) {routeChaseFailure(t,now);return;}
    if(t.routeRevision!=state().routeRevision) {t.routeRevision=state().routeRevision;t.atWaypoint=1;}
    // A receive/tick may advance this cursor before draw. Keep the actual last
    // presentation as the origin until draw publishes a new frame endpoint.
    const int frameX=t.hasPresentation?t.presentedX:t.predictedX;
    const int frameY=t.hasPresentation?t.presentedY:t.predictedY;
    double x=double(t.predictedX)/Q+t.correctionFractionX;
    double y=double(t.predictedY)/Q+t.correctionFractionY;
    double extra=t.correctionVx;
    bool blocked=false,arrived=false,frameLimited=false;
    for(uint32_t step=0;step<dt && !blocked && !arrived && !frameLimited;++step) {
        const double nextExtra=extra+0.5<100?extra+0.5:100;
        double remaining=(double(decoded)*40+(extra+nextExtra)*0.5)*0.001;
        extra=nextExtra;
        for(unsigned pass=0;pass<4 && remaining>0;++pass) {
            if(!budget) {frameLimited=true;break;}
            if(correctionLength(x-double(hostX)/Q,y-double(hostY)/Q)<=1) {arrived=true;break;}
            if(cell(int(x*Q))==cell(hostX) && cell(int(y*Q))==cell(hostY)) {
                t.nextX=hostX;t.nextY=hostY;t.atWaypoint=0;
            }
            if(t.atWaypoint && !routedWaypoint(t,hostX,hostY,budget)) {blocked=budget!=0;frameLimited=!blocked;break;}
            const double dx=double(t.nextX)/Q-x,dy=double(t.nextY)/Q-y;
            const double distance=correctionLength(dx,dy);
            if(distance<=0.5/Q) {
                if(!chaseFrameSegmentOpen(t,frameX,frameY,t.nextX,t.nextY,budget)) {frameLimited=true;break;}
                x=double(t.nextX)/Q;y=double(t.nextY)/Q;t.predictedX=t.nextX;t.predictedY=t.nextY;t.atWaypoint=1;continue;
            }
            const double move=remaining<distance?remaining:distance;
            const double nx=x+dx/distance*move,ny=y+dy/distance*move;
            const int qx=int(nx*Q>=0?nx*Q+0.5:nx*Q-0.5),qy=int(ny*Q>=0?ny*Q+0.5:ny*Q-0.5);
            if(!chaseSegmentOpen(t,int(x*Q),int(y*Q),qx,qy,budget)) {blocked=budget!=0;frameLimited=!blocked;if(blocked)t.atWaypoint=1;break;}
            // A sequence of open one-ms legs can still cut an L-corner when
            // drawn as one frame. Stop at the last proved endpoint; retain the
            // current waypoint so the next displayed frame can continue.
            if(!chaseFrameSegmentOpen(t,frameX,frameY,qx,qy,budget)) {frameLimited=true;break;}
            t.resumeVx=int(-dx/distance*extra*Q/1000);t.resumeVy=int(-dy/distance*extra*Q/1000);
            x=nx;y=ny;remaining-=move;
            t.predictedX=int(x*Q>=0?x*Q+0.5:x*Q-0.5);
            t.predictedY=int(y*Q>=0?y*Q+0.5:y*Q-0.5);
            if(move==distance) {x=double(t.nextX)/Q;y=double(t.nextY)/Q;t.predictedX=t.nextX;t.predictedY=t.nextY;t.atWaypoint=1;}
        }
    }
    t.predictedX=int(x*Q>=0?x*Q+0.5:x*Q-0.5);t.predictedY=int(y*Q>=0?y*Q+0.5:y*Q-0.5);
    t.correctionFractionX=x-double(t.predictedX)/Q;t.correctionFractionY=y-double(t.predictedY)/Q;
    t.correctionVx=extra;t.correctionVy=0;
    if(blocked) routeChaseFailure(t,now);
    if(arrived || correctionLength(x-double(hostX)/Q,y-double(hostY)/Q)<=1) {
        const int baseX=int(field<float>(t.entity,0x338))*Q,baseY=int(field<float>(t.entity,0x33c))*Q;
        t.renderOffsetX=t.predictedX-baseX;t.renderOffsetY=t.predictedY-baseY;
        t.predictedX=baseX;t.predictedY=baseY;
        t.correctionVx=double(t.resumeVx)*1000/Q;t.correctionVy=double(t.resumeVy)*1000/Q;
        t.routedChase=t.hostChasing=0;t.predicting=0;t.atWaypoint=1;
        t.offsetX=t.offsetY=0;
    }
}
static INLINE void finishChaseBudget(unsigned budget) {
#ifdef QQT_TURN_TEST_GLOBALS
    testLastChaseFinderCalls=64-budget;
    if(testLastChaseFinderCalls>testMaxChaseFinderCalls)testMaxChaseFinderCalls=testLastChaseFinderCalls;
#else
    (void)budget;
#endif
}
