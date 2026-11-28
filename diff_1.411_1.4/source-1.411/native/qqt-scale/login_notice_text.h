#pragma once
#include "login_notice_state.h"

// A fixed 2x viewport is rasterized only on content/scroll changes. Text is
// measured independently of the viewport so the final line remains reachable.
inline bool LoginNoticeRaster(std::vector<unsigned char>& pixels) {
    using namespace LoginNotice;auto& s=state;
    HDC dc=CreateCompatibleDC(nullptr);if(!dc)return false;
    BITMAPINFO info{};info.bmiHeader.biSize=sizeof(BITMAPINFOHEADER);info.bmiHeader.biWidth=TextW*2;info.bmiHeader.biHeight=-TextH*2;info.bmiHeader.biPlanes=1;info.bmiHeader.biBitCount=32;
    void* bits=nullptr;HBITMAP bitmap=CreateDIBSection(dc,&info,DIB_RGB_COLORS,&bits,nullptr,0);
    if(!bitmap){DeleteDC(dc);return false;}auto old=SelectObject(dc,bitmap);
    HFONT normal=CreateFontW(-24,0,0,0,FW_NORMAL,FALSE,FALSE,FALSE,DEFAULT_CHARSET,OUT_DEFAULT_PRECIS,CLIP_DEFAULT_PRECIS,ANTIALIASED_QUALITY,DEFAULT_PITCH,L"Microsoft YaHei");
    HFONT bold=CreateFontW(-24,0,0,0,FW_BOLD,FALSE,FALSE,FALSE,DEFAULT_CHARSET,OUT_DEFAULT_PRECIS,CLIP_DEFAULT_PRECIS,ANTIALIASED_QUALITY,DEFAULT_PITCH,L"Microsoft YaHei");
    if(!normal || !bold){SelectObject(dc,old);DeleteObject(bitmap);if(normal)DeleteObject(normal);if(bold)DeleteObject(bold);DeleteDC(dc);return false;}
    auto oldFont=SelectObject(dc,normal);SetTextColor(dc,RGB(255,255,255));SetBkMode(dc,TRANSPARENT);
    constexpr UINT flags=DT_LEFT|DT_WORDBREAK|DT_NOPREFIX|DT_EDITCONTROL;
    RECT title{0,0,TextW*2,0};if(!s.doc.title.empty()){SelectObject(dc,bold);DrawTextW(dc,s.doc.title.c_str(),int(s.doc.title.size()),&title,flags|DT_CALCRECT);title.bottom+=8;}
    SelectObject(dc,normal);RECT body{0,0,TextW*2,0};DrawTextW(dc,s.doc.body.c_str(),int(s.doc.body.size()),&body,flags|DT_CALCRECT);
    s.maximum=std::max(0,int((title.bottom+body.bottom+1)/2)-TextH);s.scroll=std::max(0,std::min(s.maximum,s.scroll));
    std::memset(bits,0,TextW*TextH*16);
    if(!s.doc.title.empty()){SelectObject(dc,bold);RECT r{0,-s.scroll*2,TextW*2,title.bottom-s.scroll*2};DrawTextW(dc,s.doc.title.c_str(),int(s.doc.title.size()),&r,flags);}
    SelectObject(dc,normal);RECT r{0,title.bottom-s.scroll*2,TextW*2,title.bottom+body.bottom-s.scroll*2};DrawTextW(dc,s.doc.body.c_str(),int(s.doc.body.size()),&r,flags);
    GdiFlush();pixels.resize(TextW*TextH*16);auto* raw=static_cast<unsigned char*>(bits);
    for(size_t i=0;i<pixels.size();i+=4){unsigned char a=std::max({raw[i],raw[i+1],raw[i+2]});pixels[i]=92;pixels[i+1]=67;pixels[i+2]=38;pixels[i+3]=a;}
    SelectObject(dc,oldFont);SelectObject(dc,old);DeleteObject(normal);DeleteObject(bold);DeleteObject(bitmap);DeleteDC(dc);return true;
}

inline bool LoginNoticeButtonRaster(std::vector<unsigned char>& pixels,int& width,int& height) {
    auto r=LoginNotice::state.ButtonRect();width=(r.right-r.left)*2;height=(r.bottom-r.top)*2;
    HDC dc=CreateCompatibleDC(nullptr);if(!dc)return false;
    BITMAPINFO info{};info.bmiHeader.biSize=sizeof(BITMAPINFOHEADER);info.bmiHeader.biWidth=width;info.bmiHeader.biHeight=-height;info.bmiHeader.biPlanes=1;info.bmiHeader.biBitCount=32;
    void* bits=nullptr;HBITMAP bitmap=CreateDIBSection(dc,&info,DIB_RGB_COLORS,&bits,nullptr,0);if(!bitmap){DeleteDC(dc);return false;}
    auto old=SelectObject(dc,bitmap);std::memset(bits,0,size_t(width)*height*4);
    HBRUSH brush=CreateSolidBrush(RGB(22,111,160));HPEN pen=CreatePen(PS_SOLID,2,RGB(151,222,255));
    auto oldBrush=SelectObject(dc,brush),oldPen=SelectObject(dc,pen);RoundRect(dc,1,1,width-1,height-1,12,12);
    HFONT font=CreateFontW(-26,0,0,0,FW_BOLD,FALSE,FALSE,FALSE,DEFAULT_CHARSET,OUT_DEFAULT_PRECIS,CLIP_DEFAULT_PRECIS,ANTIALIASED_QUALITY,DEFAULT_PITCH,L"Microsoft YaHei");
    auto oldFont=SelectObject(dc,font);SetTextColor(dc,RGB(255,255,255));SetBkMode(dc,TRANSPARENT);RECT text{0,0,width,height};
    DrawTextW(dc,LoginNotice::state.expanded?L"\u00d7":L"\u516c\u544a",-1,&text,DT_CENTER|DT_VCENTER|DT_SINGLELINE|DT_NOPREFIX);GdiFlush();
    pixels.assign(static_cast<unsigned char*>(bits),static_cast<unsigned char*>(bits)+size_t(width)*height*4);
    for(size_t i=0;i<pixels.size();i+=4)pixels[i+3]=(pixels[i]||pixels[i+1]||pixels[i+2])?255:0;
    SelectObject(dc,oldFont);SelectObject(dc,oldBrush);SelectObject(dc,oldPen);SelectObject(dc,old);DeleteObject(font);DeleteObject(brush);DeleteObject(pen);DeleteObject(bitmap);DeleteDC(dc);return true;
}
