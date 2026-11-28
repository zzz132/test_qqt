#pragma once
#include <windows.h>
#include <algorithm>
#include <fstream>
#include <string>
#include <vector>

namespace LoginNotice {
inline constexpr int X=492,Y=8,W=288,H=248,TextX=X+18,TextY=Y+82,TextW=215,TextH=124;
// Seven physical pixels at 1200x900, scaled with the 800x600 UI thereafter.
inline constexpr float ThumbX=X+246.0f-14.0f/3.0f;
inline constexpr const char* Cache="object/ui/login/qqt_login_notice.txt";
struct Document { bool enabled=false;std::wstring title,body; };
inline bool Parse(const std::string& raw,Document& result) {
    if(raw.size()>128*1024 || raw.size()<3 || (raw[0]!='0' && raw[0]!='1') || raw[1]!='\n' || raw.find('\0')!=std::string::npos)return false;
    auto end=raw.find('\n',2);if(end==std::string::npos || end-2>512 || raw.size()-end-1>96*1024 || raw.substr(2,end-2).find('\r')!=std::string::npos)return false;
    int n=MultiByteToWideChar(CP_UTF8,MB_ERR_INVALID_CHARS,raw.data(),int(raw.size()),nullptr,0);if(!n)return false;
    std::wstring wide(n,L'\0');MultiByteToWideChar(CP_UTF8,MB_ERR_INVALID_CHARS,raw.data(),int(raw.size()),wide.data(),n);
    auto split=wide.find(L'\n',2);result={raw[0]=='1',wide.substr(2,split-2),wide.substr(split+1)};return true;
}
struct State {
    bool active=false,dirty=true,dragging=false,expanded=false,buttonPressed=false;
    Document doc;int scroll=0,maximum=0,wheel=0,dragOffset=0;unsigned revision=0;
    HANDLE changes=INVALID_HANDLE_VALUE;
    ~State(){if(changes!=INVALID_HANDLE_VALUE)FindCloseChangeNotification(changes);}
    bool EntryVisible()const{return active && doc.enabled;}
    bool Visible()const{return EntryVisible() && expanded;}
    RECT ButtonRect()const{return expanded?RECT{760,10,780,30}:RECT{710,10,782,38};}
    bool OnButton(int x,int y)const{auto r=ButtonRect();return x>=r.left && x<r.right && y>=r.top && y<r.bottom;}
    bool Inside(int x,int y)const{return x>=X && x<X+W && y>=Y && y<Y+H;}
    void Reload(){std::ifstream f(Cache,std::ios::binary);if(!f)return;std::string raw;char block[4096];while(f && raw.size()<=128*1024){f.read(block,sizeof block);raw.append(block,size_t(f.gcount()));}Document next;if(!Parse(raw,next))return;if(next.enabled==doc.enabled && next.title==doc.title && next.body==doc.body)return;doc=std::move(next);scroll=0;maximum=0;dirty=true;++revision;}
    void Activate(bool value){if(value && !active){Reload();expanded=false;buttonPressed=false;scroll=0;dirty=true;if(changes==INVALID_HANDLE_VALUE)changes=FindFirstChangeNotificationA("object/ui/login",FALSE,FILE_NOTIFY_CHANGE_LAST_WRITE|FILE_NOTIFY_CHANGE_FILE_NAME);}active=value;if(!value){if((dragging || buttonPressed) && GetCapture())ReleaseCapture();dragging=false;buttonPressed=false;}}
    void Refresh(){if(active && changes!=INVALID_HANDLE_VALUE && WaitForSingleObject(changes,0)==WAIT_OBJECT_0){Reload();FindNextChangeNotification(changes);}}
    void Scroll(int value){int next=std::max(0,std::min(maximum,value));if(next!=scroll){scroll=next;dirty=true;}}
    int ThumbY()const{return Y+108+(maximum?scroll*68/maximum:0);}
    bool OnThumb(int x,int y)const{return x>=ThumbX && x<ThumbX+25 && y>=ThumbY() && y<ThumbY()+22;}
    bool Input(UINT msg,WPARAM wp,int x,int y){
        if(msg==WM_CAPTURECHANGED || msg==WM_CANCELMODE){dragging=false;buttonPressed=false;return false;}
        if(!EntryVisible())return false;
        if(msg==WM_LBUTTONUP && buttonPressed){buttonPressed=false;if(OnButton(x,y)){expanded=!expanded;dragging=false;dirty=true;}return true;}
        if(OnButton(x,y)){
            if(msg==WM_LBUTTONDOWN){buttonPressed=true;return true;}
            if(msg==WM_MOUSEMOVE || msg==WM_LBUTTONUP || msg==WM_LBUTTONDBLCLK)return true;
        }
        if(!Visible())return false;
        if(msg==WM_MOUSEMOVE && dragging){const auto offset=std::max<int64_t>(0,std::min<int64_t>(68,int64_t(y)-dragOffset-(Y+108)));Scroll(int(int64_t(maximum)*offset/68));return true;}
        if(msg==WM_LBUTTONUP && dragging){dragging=false;return true;}
        if(!Inside(x,y))return false;
        if(msg==WM_MOUSEWHEEL){wheel+=GET_WHEEL_DELTA_WPARAM(wp);while(wheel>=WHEEL_DELTA){Scroll(scroll-36);wheel-=WHEEL_DELTA;}while(wheel<=-WHEEL_DELTA){Scroll(scroll+36);wheel+=WHEEL_DELTA;}return true;}
        if(msg==WM_LBUTTONDOWN){if(OnThumb(x,y)){dragging=maximum>0;dragOffset=y-ThumbY();}else if(x>=X+244 && x<X+278){if(y<Y+105)Scroll(scroll-24);else if(y>=Y+198)Scroll(scroll+24);else Scroll(scroll+(y<ThumbY()?-TextH:TextH));}return true;}
        return msg==WM_LBUTTONUP || msg==WM_MOUSEMOVE || msg==WM_LBUTTONDBLCLK;
    }
};
inline State state;
}
