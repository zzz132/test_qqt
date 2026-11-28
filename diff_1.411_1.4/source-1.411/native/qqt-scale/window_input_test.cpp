#include "window.h"
#include "scale_math.h"
#include <cstdio>
#include <cstdlib>
#include <initializer_list>
#include <vector>

static UINT messageSeen;
static WPARAM flagsSeen;
static LPARAM positionSeen;
static void Check(bool ok, const char* name) {
    if (!ok) { fprintf(stderr,"FAIL: %s\n",name); std::exit(1); }
}
static LRESULT CALLBACK Observe(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    messageSeen=msg; flagsSeen=wp; positionSeen=lp;
    if ((msg>=WM_MOUSEFIRST && msg<=WM_MOUSELAST) || msg==WM_MOUSEHOVER) return 42;
    if (msg==WM_CLOSE) return 0; // Client.exe hides its window instead of destroying it.
    return DefWindowProcW(hwnd,msg,wp,lp);
}
int main() {
    SetProcessDPIAware();
    WNDCLASSW wc{}; wc.lpfnWndProc=Observe; wc.hInstance=GetModuleHandleW(nullptr); wc.lpszClassName=L"QQTang.InputOnly.Test";
    Check(RegisterClassW(&wc)!=0,"register");
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"input test",WS_POPUP,-200,-100,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    Check(hwnd!=nullptr,"hidden window");
    ScaleWindow state;
    Check(AttachScaleWindow(state,hwnd,800,600,true),"attach");
    MINMAXINFO limits{};
    SendMessageW(hwnd,WM_GETMINMAXINFO,0,reinterpret_cast<LPARAM>(&limits));
    RECT initial{}; GetClientRect(hwnd,&initial);
    RECT frame{}; AdjustWindowRectEx(&frame,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,0);
    LONG fw=frame.right-frame.left, fh=frame.bottom-frame.top;
    int maximum=(limits.ptMaxTrackSize.x-fw)/4;
    Check(initial.right==std::min(300,maximum)*4 && initial.bottom==std::min(300,maximum)*3,"default 4:3 client fits the work area");
    Check(limits.ptMinTrackSize.x==800+fw && limits.ptMinTrackSize.y==600+fh,"native minimum client size plus frame");
    Check((limits.ptMaxSize.x-fw)*3==(limits.ptMaxSize.y-fh)*4,"maximized client remains exactly 4:3");
    MONITORINFO monitor{};monitor.cbSize=sizeof(monitor);
    Check(GetMonitorInfoW(MonitorFromWindow(hwnd,MONITOR_DEFAULTTONEAREST),&monitor)!=FALSE,"monitor work area");
    if(monitor.rcWork.right-monitor.rcWork.left>=800+fw && monitor.rcWork.bottom-monitor.rcWork.top>=600+fh) {
        Check(limits.ptMaxSize.x<=monitor.rcWork.right-monitor.rcWork.left &&
              limits.ptMaxSize.y<=monitor.rcWork.bottom-monitor.rcWork.top,"maximized outer window fits available screen including caption");
        Check(monitor.rcMonitor.left+limits.ptMaxPosition.x>=monitor.rcWork.left &&
              monitor.rcMonitor.top+limits.ptMaxPosition.y>=monitor.rcWork.top,"maximized position respects work area origin");
    }
    // Exercise maximized non-client calculations without showing this window.
    LONG_PTR normalStyle=GetWindowLongPtrW(hwnd,GWL_STYLE);
    SetWindowLongPtrW(hwnd,GWL_STYLE,normalStyle|WS_MAXIMIZE);
    SetWindowPos(hwnd,nullptr,monitor.rcMonitor.left+limits.ptMaxPosition.x,
                 monitor.rcMonitor.top+limits.ptMaxPosition.y,limits.ptMaxSize.x,limits.ptMaxSize.y,
                 SWP_NOZORDER|SWP_NOACTIVATE|SWP_FRAMECHANGED);
    RECT maximized{};GetClientRect(hwnd,&maximized);
    Check(maximized.right*3==maximized.bottom*4,"maximized window style retains actual 4:3 client geometry");
    Check(maximized.right>=800 && maximized.bottom>=600,"maximized style preserves the minimum");
    RECT maximizedOuter{};GetWindowRect(hwnd,&maximizedOuter);
    const int savedNormalWidth=state.userWidth,savedNormalHeight=state.userHeight;
    // Opening a legacy toolbar panel may request its logical 800x600 outer
    // window and position again. This must preserve the zoomed geometry, even
    // when the stored normal size happens to equal the maximized size.
    for (int attempt=0;attempt<4;++attempt) {
        const UINT flags=SWP_NOZORDER|SWP_NOACTIVATE|((attempt&1)?SWP_NOMOVE:0);
        SetWindowPos(hwnd,nullptr,maximizedOuter.left+37,maximizedOuter.top+29,800,600,flags);
        RECT afterClient{},afterOuter{};
        GetClientRect(hwnd,&afterClient);GetWindowRect(hwnd,&afterOuter);
        Check(IsZoomed(hwnd)!=FALSE,"legacy toolbar reset keeps maximized state");
        Check(EqualRect(&maximized,&afterClient) && EqualRect(&maximizedOuter,&afterOuter),
              "legacy toolbar reset preserves maximized size and position");
        Check(state.userWidth==savedNormalWidth && state.userHeight==savedNormalHeight,
              "legacy toolbar reset does not replace the saved normal size");
    }
    SetWindowLongPtrW(hwnd,GWL_STYLE,normalStyle);
    SetWindowPos(hwnd,nullptr,monitor.rcWork.left,monitor.rcWork.top,initial.right+fw,initial.bottom+fh,
                 SWP_NOZORDER|SWP_NOACTIVATE|SWP_FRAMECHANGED);
    RECT restoredClient{};GetClientRect(hwnd,&restoredClient);
    Check(!IsZoomed(hwnd) && EqualRect(&initial,&restoredClient),
          "leaving maximized state can still restore the normal client size");
    if(initial.right>800)for(WPARAM edge : {WPARAM(WMSZ_TOPLEFT),WPARAM(WMSZ_TOPRIGHT),WPARAM(WMSZ_BOTTOMLEFT),WPARAM(WMSZ_BOTTOMRIGHT)}) {
        for(bool widthDriven : {false,true}) {
            RECT proposal{monitor.rcWork.left,monitor.rcWork.top,
                monitor.rcWork.left+initial.right+fw-(widthDriven?4:0),
                monitor.rcWork.top+initial.bottom+fh-(widthDriven?0:3)};
            SendMessageW(hwnd,WM_SIZING,edge,reinterpret_cast<LPARAM>(&proposal));
            Check(proposal.right-proposal.left-fw==initial.right-4 &&
                  proposal.bottom-proposal.top-fh==initial.bottom-3,"corner dragging responds along either axis without requiring diagonal movement");
        }
    }
    const LONG_PTR controls=WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_MAXIMIZEBOX|WS_THICKFRAME;
    Check((GetWindowLongPtrW(hwnd,GWL_STYLE)&controls)==controls,"native title bar and all controls");
    for (WPARAM edge : {WPARAM(WMSZ_LEFT),WPARAM(WMSZ_RIGHT),WPARAM(WMSZ_TOP),WPARAM(WMSZ_BOTTOM),WPARAM(WMSZ_TOPLEFT),WPARAM(WMSZ_TOPRIGHT),WPARAM(WMSZ_BOTTOMLEFT),WPARAM(WMSZ_BOTTOMRIGHT)}) {
        RECT proposed{100,100,500,400};
        SendMessageW(hwnd,WM_SIZING,edge,reinterpret_cast<LPARAM>(&proposed));
        Check(proposed.right-proposed.left==800+fw && proposed.bottom-proposed.top==600+fh,"all resize edges enforce 800x600");
        for (POINT size : {POINT{1590,1061},POINT{1920,1080},POINT{1000,1000},POINT{800,1200}}) {
            RECT proposedSize{100,100,100+size.x+fw,100+size.y+fh};
            RECT original=proposedSize;
            SendMessageW(hwnd,WM_SIZING,edge,reinterpret_cast<LPARAM>(&proposedSize));
            LONG width=proposedSize.right-proposedSize.left-fw,height=proposedSize.bottom-proposedSize.top-fh;
            Check(width*3==height*4 && width>=800 && height>=600,"all drag edges retain exact 4:3 and minimum");
            Check(width<=limits.ptMaxTrackSize.x-fw && height<=limits.ptMaxTrackSize.y-fh,"drag cannot force the client taller than the available screen");
            bool left=edge==WMSZ_LEFT || edge==WMSZ_TOPLEFT || edge==WMSZ_BOTTOMLEFT;
            bool top=edge==WMSZ_TOP || edge==WMSZ_TOPLEFT || edge==WMSZ_TOPRIGHT;
            Check((left?proposedSize.right:proposedSize.left)==(left?original.right:original.left) &&
                  (top?proposedSize.bottom:proposedSize.top)==(top?original.bottom:original.top),"drag keeps the opposite edges anchored");
        }
        RECT narrow{100,100,500,100+1000+fh};
        SendMessageW(hwnd,WM_SIZING,edge,reinterpret_cast<LPARAM>(&narrow));
        Check((narrow.right-narrow.left-fw)*3==(narrow.bottom-narrow.top-fh)*4 && narrow.right-narrow.left>=800+fw,"narrow proposal keeps aspect and minimum");
        RECT shortWindow{100,100,100+1600+fw,400};
        SendMessageW(hwnd,WM_SIZING,edge,reinterpret_cast<LPARAM>(&shortWindow));
        Check((shortWindow.right-shortWindow.left-fw)*3==(shortWindow.bottom-shortWindow.top-fh)*4 && shortWindow.bottom-shortWindow.top>=600+fh,"short proposal keeps aspect and minimum");
    }
    RECT horizontal{monitor.rcWork.left,monitor.rcWork.top,monitor.rcWork.left+8192,monitor.rcWork.top+600+fh};
    SendMessageW(hwnd,WM_SIZING,WMSZ_RIGHT,reinterpret_cast<LPARAM>(&horizontal));
    Check(horizontal.right-horizontal.left==limits.ptMaxTrackSize.x &&
          horizontal.bottom-horizontal.top==limits.ptMaxTrackSize.y,"horizontal enlargement stops at the largest fitting 4:3 rectangle");
    if(monitor.rcWork.bottom-monitor.rcWork.top>=600+fh)
        Check(horizontal.bottom<=monitor.rcWork.bottom,"horizontal drag cannot push the caption and client below the work area");
    state.userWidth=state.userHeight=0;
    SetWindowPos(hwnd,nullptr,0,0,400,300,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
    RECT minimum{}; GetClientRect(hwnd,&minimum);
    Check(minimum.right>=800 && minimum.bottom>=600,"programmatic resize also enforces minimum");
    Check(minimum.right*3==minimum.bottom*4,"programmatic minimum retains exact 4:3");
    SetWindowPos(hwnd,nullptr,0,0,1000+fw,750+fh,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
    RECT chosen{};GetClientRect(hwnd,&chosen);
    SetWindowPos(hwnd,nullptr,0,0,800,600,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
    RECT afterLegacyResize{};GetClientRect(hwnd,&afterLegacyResize);
    Check(EqualRect(&chosen,&afterLegacyResize),"legacy scene transition preserves the player's chosen 4:3 size");
    int checks=0;
    for (POINT size : {POINT{400,300},POINT{800,600},POINT{973,730},POINT{1200,900},POINT{1590,1061},POINT{1600,1200},POINT{1920,1080},POINT{1000,1000}}) {
        SetWindowPos(hwnd,nullptr,-200,-100,size.x+fw,size.y+fh,SWP_NOZORDER|SWP_NOACTIVATE);
        // Windows may cap tracking size to the current remote desktop extent.
        RECT actualSize{}; GetClientRect(hwnd,&actualSize);
        size={actualSize.right,actualSize.bottom};
        Check(size.x*3==size.y*4,"programmatic resizing retains exact 4:3");
        auto area=FitScaleArea(size.x,size.y,800,600);
        Check(area.width<=size.x&&area.height<=size.y&&abs(area.width*600-area.height*800)<800,"mouse mapping follows the fitted 4:3 scene");
        for (UINT msg : {WM_MOUSEMOVE,WM_LBUTTONDOWN,WM_LBUTTONUP,WM_LBUTTONDBLCLK,WM_RBUTTONDOWN,WM_RBUTTONUP,WM_RBUTTONDBLCLK,WM_MBUTTONDOWN,WM_MBUTTONUP,WM_MBUTTONDBLCLK,WM_XBUTTONDOWN,WM_XBUTTONUP,WM_XBUTTONDBLCLK,WM_MOUSEHOVER}) {
            for (POINT point : {POINT{12,12},POINT{size.x/2,size.y/2},POINT{size.x-12,size.y-12},POINT{-1,-1},POINT{size.x,size.y}}) {
                Check(SendMessageW(hwnd,msg,MK_SHIFT,MAKELPARAM(point.x,point.y))==42,"original return");
                Check(messageSeen==msg && flagsSeen==MK_SHIFT,"type and flags unchanged");
                if (short(LOWORD(positionSeen))!=ScaleCoordinate(point.x-area.x,800,area.width) || short(HIWORD(positionSeen))!=ScaleCoordinate(point.y-area.y,600,area.height)) {
                    RECT actual{}; GetClientRect(hwnd,&actual);
                    printf("size=%ld,%ld actual=%ld,%ld msg=%u point=%ld,%ld got=%d,%d expected=%d,%d\n",size.x,size.y,actual.right,actual.bottom,msg,point.x,point.y,short(LOWORD(positionSeen)),short(HIWORD(positionSeen)),ScaleCoordinate(point.x-area.x,800,area.width),ScaleCoordinate(point.y-area.y,600,area.height));
                    Check(false,"all client positions mapped once");
                }
                ++checks;
            }
        }
        for (UINT msg : {WM_MOUSEWHEEL,WM_MOUSEHWHEEL}) {
            POINT p{size.x-12,size.y-12}; ClientToScreen(hwnd,&p);
            SendMessageW(hwnd,msg,MAKEWPARAM(MK_CONTROL,120),MAKELPARAM(p.x,p.y));
            POINT result{short(LOWORD(positionSeen)),short(HIWORD(positionSeen))}; ScreenToClient(hwnd,&result);
            Check(result.x==ScaleCoordinate(size.x-12-area.x,800,area.width) && result.y==ScaleCoordinate(size.y-12-area.y,600,area.height),"screen wheel origin incl negative screen coordinates");
            Check(flagsSeen==MAKEWPARAM(MK_CONTROL,120),"wheel delta unchanged");
        }
        Check(SendMessageW(hwnd,WM_NCHITTEST,0,MAKELPARAM(-199,-100+size.y/2))==HTLEFT,"physical border unchanged");
    }
    int boundaryChecks=0;
    for(POINT wanted : {POINT{1590,1061},POINT{1920,1080},POINT{1000,1000}}) {
        // Simulate a size imposed outside our resize procedure. Rendering and
        // input still fit the scene when Windows or another component leaves bars.
        WNDPROC wrapper=reinterpret_cast<WNDPROC>(GetWindowLongPtrW(hwnd,GWLP_WNDPROC));
        SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(Observe));
        SetWindowPos(hwnd,nullptr,-200,-100,wanted.x+fw,wanted.y+fh,SWP_NOZORDER|SWP_NOACTIVATE);
        SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(wrapper));
        RECT client{};GetClientRect(hwnd,&client);
        auto area=FitScaleArea(client.right,client.bottom,800,600);
        std::vector<POINT> edges={{area.x-1,area.y+area.height/2},{area.x,area.y+area.height/2},
            {area.x+area.width-1,area.y+area.height/2},{area.x+area.width,area.y+area.height/2},
            {area.x+area.width/2,area.y-1},{area.x+area.width/2,area.y},
            {area.x+area.width/2,area.y+area.height-1},{area.x+area.width/2,area.y+area.height}};
        for(size_t index=0;index<edges.size();++index) {
            const POINT point=edges[index];
            Check(SendMessageW(hwnd,WM_LBUTTONDOWN,0,MAKELPARAM(point.x,point.y))==42,"boundary click forwards the original return");
            int x=short(LOWORD(positionSeen)),y=short(HIWORD(positionSeen));
            Check(x==ScaleCoordinate(point.x-area.x,800,area.width) &&
                  y==ScaleCoordinate(point.y-area.y,600,area.height),"scene boundary maps exactly once");
            if(index==0)Check(x<0,"left bar cannot click logical pixel zero");
            if(index==3)Check(x>=800,"right bar cannot click the scene");
            if(index==4)Check(y<0,"top bar cannot click logical pixel zero");
            if(index==7)Check(y>=600,"bottom bar cannot click the scene");
            if(index==1 || index==2 || index==5 || index==6)
                Check(x>=0 && x<800 && y>=0 && y<600,"first and last scene pixels remain clickable");
            ++boundaryChecks;
        }
    }
    Check(AttachScaleWindow(state,hwnd,800,600,false),"fullscreen bypass");
    SendMessageW(hwnd,WM_MOUSEMOVE,0,MAKELPARAM(900,700));
    Check(short(LOWORD(positionSeen))==900 && short(HIWORD(positionSeen))==700,"fullscreen not scaled");
    Check(AttachScaleWindow(state,hwnd,800,600,true),"windowed close test");
    // Caption native-size control: hidden-window click path, exact 1:1 client,
    // 1:1 mouse mapping, legacy resize preservation and detach cleanup.
    {
        HWND button=state.sizeButton.Handle();
        Check(button!=nullptr && IsWindow(button),"caption native-size control present");
        Check((GetWindowLongPtrW(button,GWL_EXSTYLE)&WS_EX_NOACTIVATE)!=0,
              "caption control never activates");
        RECT buttonClient{};
        GetClientRect(button,&buttonClient);
        // The hidden strip is never placed on screen. Give it four equal
        // sub-buttons and click the second one: restore 800x600.
        if(buttonClient.right<=8 || buttonClient.bottom<=8)
            SetWindowPos(button,nullptr,0,0,188,30,SWP_NOZORDER|SWP_NOACTIVATE|SWP_NOMOVE);
        SendMessageW(button,WM_LBUTTONDOWN,MK_LBUTTON,MAKELPARAM(70,15));
        SendMessageW(button,WM_LBUTTONUP,0,MAKELPARAM(70,15));
        RECT exact{};
        GetClientRect(hwnd,&exact);
        Check(exact.right==800 && exact.bottom==600,"caption control restores exact 800x600 client");
        SendMessageW(hwnd,WM_MOUSEMOVE,0,MAKELPARAM(400,300));
        Check(messageSeen==WM_MOUSEMOVE && short(LOWORD(positionSeen))==400 &&
              short(HIWORD(positionSeen))==300,"caption control leaves 1:1 mouse mapping");
        RECT restoredOuter{};
        GetWindowRect(hwnd,&restoredOuter);
        SetWindowPos(hwnd,nullptr,restoredOuter.left,restoredOuter.top,800,600,
                     SWP_NOZORDER|SWP_NOACTIVATE);
        RECT afterLegacyRequest{};
        GetClientRect(hwnd,&afterLegacyRequest);
        Check(afterLegacyRequest.right==800 && afterLegacyRequest.bottom==600,
              "caption control size survives a legacy 800x600 outer request");
        DetachScaleWindow(state);
        Check(IsWindow(button)==FALSE,"detach destroys the caption control");
        Check(AttachScaleWindow(state,hwnd,800,600,true),"reattach after caption control check");
        Check(state.sizeButton.Handle()!=nullptr,"caption control recreated after reattach");
    }
    messageSeen=0;
    SendMessageW(hwnd,WM_SYSCOMMAND,SC_CLOSE,0);
    Check(messageSeen==WM_CLOSE,"close preserves native cleanup");
    MSG quit{};
    bool quitting=false;
    while(PeekMessageW(&quit,nullptr,0,0,PM_REMOVE)) {
        if(quit.message==WM_QUIT) { quitting=true;break; }
    }
    Check(quitting,"caption close ends message loop");
    DetachScaleWindow(state);
    SendMessageW(hwnd,WM_MOUSEMOVE,0,MAKELPARAM(900,700));
    Check(short(LOWORD(positionSeen))==900 && short(HIWORD(positionSeen))==700,"detach restores original");
    DestroyWindow(hwnd);
    printf("PASS: %d mouse cases, %d fitted-edge cases, exact 4:3 dragging/programmatic/maximize limits, wheel screen space, border, caption 800x600 control, fullscreen, close and detach\n",checks,boundaryChecks);
}
