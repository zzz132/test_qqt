#pragma once
#include "spectator_roster.h"
#include <array>
#include <cstdlib>
#include <cmath>

// Positions and GBK names belong to the same JPEG, never to a later roster.
// The marker is optional: old peers ignore it and new viewers accept old JPEGs.
namespace QqtScreenNames {
inline constexpr char Signature[] = "QQTNAMES1\n";
inline constexpr size_t MaxSize = 512, Reserve = MaxSize + sizeof(Signature) + 3;
struct Name { unsigned id = 0; int x = 0, y = 0; std::string text; };
inline std::vector<Name> FullViewFit(const std::vector<Name>& cropped) {
    auto names=cropped;
    // Source anchors are relative to the old crop at 8,20. Project from the
    // full source into a centered 600x450 image within the 600x520 wire canvas.
    for(auto& name:names){name.x=int(std::lround((name.x+8)*.75));name.y=35+int(std::lround((name.y+20)*.75));}
    return names;
}
inline bool Parse(const std::string& wire, std::vector<Name>& names) {
    names.clear();
    if (wire.size() > MaxSize) return false;
    size_t start = 0;
    while (start < wire.size()) {
        if (names.size() == 8) return false;
        size_t end = wire.find(';', start);
        std::string row = wire.substr(start, end == std::string::npos ? end : end-start);
        std::array<std::string,4> fields;
        size_t at = 0;
        for (int i=0;i<3;++i) { size_t c=row.find(',',at); if(c==std::string::npos)return false; fields[i]=row.substr(at,c-at);at=c+1; }
        fields[3]=row.substr(at);
        uint64_t id=0,x=0,y=0;
        // Coordinates are biased by one to use the strict positive parser.
        if(!QqtScreenRoster::Number(fields[0],19999,id) || !QqtScreenRoster::Number(fields[1],600,x) ||
           !QqtScreenRoster::Number(fields[2],520,y))return false;
        Name name{unsigned(id),int(x)-1,int(y)-1,{}};
        for(const auto& old:names)if(old.id==name.id)return false;
        const auto& hex=fields[3]; if(hex.empty()||hex.size()>40||hex.size()%2)return false;
        for(size_t i=0;i<hex.size();i+=2) {
            int hi=QqtScreenRoster::Hex(hex[i]),lo=QqtScreenRoster::Hex(hex[i+1]);
            if(hi<0||lo<0||hi*16+lo<32||hi*16+lo==127)return false;
            name.text.push_back(char(hi*16+lo));
        }
        names.push_back(name);
        if(end==std::string::npos)return true;
        start=end+1;if(start==wire.size())return false;
    }
    return true;
}
inline std::string Serialize(const std::vector<Name>& names) {
    std::string result; const char* hex="0123456789abcdef";
    for(const auto& n:names) {
        if(!result.empty())result+=';';
        result+=std::to_string(n.id)+","+std::to_string(n.x+1)+","+std::to_string(n.y+1)+",";
        for(unsigned char c:n.text){result+=hex[c>>4];result+=hex[c&15];}
    }
    std::vector<Name> checked;return Parse(result,checked)?result:std::string{};
}
inline bool Attach(std::vector<unsigned char>& jpeg,const std::string& names) {
    std::vector<Name> checked;
    if(!Parse(names,checked)||jpeg.size()<2||jpeg[0]!=255||jpeg[1]!=216||jpeg.size()+names.size()+sizeof(Signature)+3>60000)return false;
    size_t length=names.size()+sizeof(Signature)+1;
    std::vector<unsigned char> marker{255,239,static_cast<unsigned char>(length>>8),static_cast<unsigned char>(length)};
    marker.insert(marker.end(),Signature,Signature+sizeof(Signature)-1);marker.insert(marker.end(),names.begin(),names.end());
    jpeg.insert(jpeg.begin()+2,marker.begin(),marker.end());return true;
}
inline std::string Read(const unsigned char* jpeg,size_t size) {
    if(!jpeg||size<2||size>60000||jpeg[0]!=255||jpeg[1]!=216)return {};
    bool found=false;std::string result;size_t at=2;
    while(at<size) {
        if(jpeg[at++]!=255)return {};
        while(at<size&&jpeg[at]==255)++at;
        if(at==size)return {};
        unsigned marker=jpeg[at++];if(marker==218||marker==217)return result;
        if(marker==1||(marker>=208&&marker<=215))continue;
        if(marker==0||marker==216||at+2>size)return {};
        size_t length=size_t(jpeg[at])*256+jpeg[at+1];if(length<2||length>size-at)return {};
        if(marker==239&&length>=sizeof(Signature)+1&&!memcmp(jpeg+at+2,Signature,sizeof(Signature)-1)) {
            if(found)return {};found=true;
            result.assign(reinterpret_cast<const char*>(jpeg+at+sizeof(Signature)+1),length-sizeof(Signature)-1);
            std::vector<Name> checked;if(!Parse(result,checked))return {};
        }
        at+=length;
    }
    return {};
}
}
