#pragma once
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <vector>

namespace QqtScreenContentRect {
inline constexpr char Signature[] = "QQTVIEW1\n";
inline constexpr size_t Reserve = sizeof(Signature)-1+8+4;
struct Rect { int x=0,y=0,width=600,height=520; };
enum ParseStatus { Invalid=-1,Missing=0,Valid=1 };
inline Rect Legacy(){return {0,0,600,520};}
inline Rect FullView(){return {0,35,600,450};}
inline bool IsValid(const Rect& rect){
    return rect.x>=0 && rect.y>=0 && rect.width>0 && rect.height>0 &&
        rect.x<=600 && rect.y<=520 && rect.width<=600-rect.x && rect.height<=520-rect.y;
}
// Optional metadata belongs to this one decoded JPEG. Missing or malformed
// metadata never licenses cropping; no pixel/black-bar heuristic is used.
inline ParseStatus Read(const unsigned char* jpeg,size_t size,Rect& result){
    result=Legacy();
    if(!jpeg || size<4 || size>60000 || jpeg[0]!=255 || jpeg[1]!=216)return Invalid;
    bool found=false;Rect candidate=Legacy();size_t at=2;
    while(at<size){
        if(jpeg[at++]!=255)return Invalid;
        while(at<size && jpeg[at]==255)++at;
        if(at==size)return Invalid;
        const unsigned marker=jpeg[at++];
        if(marker==218 || marker==217){if(found)result=candidate;return found?Valid:Missing;}
        if(marker==1 || (marker>=208 && marker<=215))continue;
        if(marker==0 || marker==216 || at+2>size)return Invalid;
        const size_t length=size_t(jpeg[at])*256+jpeg[at+1];
        if(length<2 || length>size-at)return Invalid;
        if(marker==239 && length>=sizeof(Signature)+1 &&
            std::memcmp(jpeg+at+2,Signature,sizeof(Signature)-1)==0){
            if(found || length!=Reserve-2)return Invalid;
            found=true;const unsigned char* p=jpeg+at+sizeof(Signature)+1;
            auto value=[&](unsigned index){return int(p[index])|(int(p[index+1])<<8);};
            candidate={value(0),value(2),value(4),value(6)};
            if(!IsValid(candidate))return Invalid;
        }
        at+=length;
    }
    return Invalid;
}
inline bool Attach(std::vector<unsigned char>& jpeg,const Rect& rect){
    if(!IsValid(rect) || jpeg.size()>60000-Reserve)return false;
    Rect previous;if(Read(jpeg.data(),jpeg.size(),previous)!=Missing)return false;
    const size_t length=Reserve-2;
    std::vector<unsigned char> marker{255,239,static_cast<unsigned char>(length>>8),static_cast<unsigned char>(length)};
    marker.insert(marker.end(),Signature,Signature+sizeof(Signature)-1);
    for(int value:{rect.x,rect.y,rect.width,rect.height}){marker.push_back(static_cast<unsigned char>(value));marker.push_back(static_cast<unsigned char>(value>>8));}
    jpeg.insert(jpeg.begin()+2,marker.begin(),marker.end());return true;
}
}
