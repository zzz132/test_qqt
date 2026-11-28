#pragma once
// The optional labels are painted only into a viewer-owned decoded copy.
// Source-player pixels, game objects and nameplate settings are untouched.
namespace QqtScreenNamePainter {
inline bool Draw(uint32_t* pixels,const std::string& wire) {
    std::vector<QqtScreenNames::Name> names;
    if(!QqtScreenNames::Parse(wire,names)||names.empty())return false;
    HDC dc=CreateCompatibleDC(nullptr);if(!dc)return false;
    BITMAPINFO info{};info.bmiHeader.biSize=sizeof(BITMAPINFOHEADER);
    info.bmiHeader.biWidth=600;info.bmiHeader.biHeight=-520;info.bmiHeader.biPlanes=1;info.bmiHeader.biBitCount=32;
    void* data=nullptr;HBITMAP bitmap=CreateDIBSection(dc,&info,DIB_RGB_COLORS,&data,nullptr,0);
    HFONT font=CreateFontW(-16,0,0,0,FW_BOLD,FALSE,FALSE,FALSE,GB2312_CHARSET,OUT_DEFAULT_PRECIS,CLIP_DEFAULT_PRECIS,NONANTIALIASED_QUALITY,DEFAULT_PITCH,L"Microsoft YaHei");
    if(!bitmap||!font){if(bitmap)DeleteObject(bitmap);if(font)DeleteObject(font);DeleteDC(dc);return false;}
    HGDIOBJ oldBitmap=SelectObject(dc,bitmap),oldFont=SelectObject(dc,font);
    memcpy(data,pixels,600*520*4);SetBkMode(dc,TRANSPARENT);
    for(const auto& name:names) {
        wchar_t text[24]{};int count=MultiByteToWideChar(936,MB_ERR_INVALID_CHARS,name.text.data(),int(name.text.size()),text,24);
        if(!count)continue;
        SIZE size{};GetTextExtentPoint32W(dc,text,count,&size);
        int x=std::max(1,std::min(599-int(size.cx),name.x-int(size.cx)/2));
        int y=std::max(1,std::min(519-int(size.cy),name.y));
        SetTextColor(dc,RGB(0,0,0));
        for(int dy=-1;dy<=1;++dy)for(int dx=-1;dx<=1;++dx)if(dx||dy)TextOutW(dc,x+dx,y+dy,text,count);
        SetTextColor(dc,RGB(255,255,255));TextOutW(dc,x,y,text,count);
    }
    GdiFlush();memcpy(pixels,data,600*520*4);
    SelectObject(dc,oldFont);SelectObject(dc,oldBitmap);DeleteObject(font);DeleteObject(bitmap);DeleteDC(dc);return true;
}
}
