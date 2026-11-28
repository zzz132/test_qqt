#pragma once
// Verified 2x/4x replacement planes for enlarged windowed output.
// The stretch index is a subset of the reviewed 1.5x master index: a record is
// keyed by the same source digest, must declare exactly twice or four times the
// master's logical frame and only that record replaces the master. Pixel files
// stay in the shared release pool (res/qqt-hd/pixels), so digests, plane buffers
// and the existing SHA256 authentication are reused unchanged.
// This header is file/CPU only: no GFX, D3D8 or Windows draw call.
#include <windows.h>
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>
#include <map>
#include <utility>
#include "scale_math.h"
#include "master_art_policy.h"

namespace QqtStretch {
using Digest=std::array<unsigned char,32>;
constexpr DWORD kHeaderBytes=12;
constexpr DWORD kRecordBytes=80;
constexpr DWORD kMaxRecords=65536;
constexpr uint64_t kReadLimit=kHeaderBytes+uint64_t(kMaxRecords)*kRecordBytes;
constexpr DWORD kMaxDimension=8192;
constexpr uint64_t kPlaneLimit=64*1024*1024;

struct Record {
    DWORD logicalWidth=0,logicalHeight=0,width=0,height=0;
    Digest pixels{};
};
using Index=std::map<Digest,Record>;

// Texture scale a fitted 4:3 content area wants. 1 keeps the existing 1.4
// presentation: the native 800x600 downscale, the reviewed 1200x900 master and
// every output that does not rasterize above the logical frame. A larger
// content area asks for the integer render scale it rasterizes at, so a genuine
// 2x/4x plane replaces a magnified master instead of adding another blur step.
inline unsigned WantedScale(ScaleArea fit,unsigned logicalWidth,unsigned logicalHeight) {
    if(!logicalWidth || !logicalHeight || fit.width<=0 || fit.height<=0)return 1;
    if(fit.width<=int(logicalWidth) || fit.height<=int(logicalHeight))return 1;
    if(fit.width==int(QqtMasterArt::MasterSize(logicalWidth)) &&
       fit.height==int(QqtMasterArt::MasterSize(logicalHeight)))return 1;
    const unsigned across=(unsigned(fit.width)+logicalWidth-1)/logicalWidth;
    const unsigned down=(unsigned(fit.height)+logicalHeight-1)/logicalHeight;
    const unsigned scale=(std::max)(across,down);
    return scale<2?2:scale;
}

inline unsigned WindowStretchScale(int clientWidth,int clientHeight,
                                   int logicalWidth,int logicalHeight) {
    return WantedScale(FitScaleArea(clientWidth,clientHeight,logicalWidth,logicalHeight),
                       logicalWidth>0?unsigned(logicalWidth):0,
                       logicalHeight>0?unsigned(logicalHeight):0);
}

// A record may replace its master only when both frames describe the same
// source: the declared logical size equals the master's, and the plane is a
// real 2x or 4x plane rather than a rescaled or mislabelled one.
inline bool Accept(const Digest& source,const Record& record,const Index& masters) {
    if(!record.logicalWidth || !record.logicalHeight ||
       record.logicalWidth>kMaxDimension || record.logicalHeight>kMaxDimension)return false;
    const bool twice=record.width==record.logicalWidth*2 && record.height==record.logicalHeight*2;
    const bool four=record.width==record.logicalWidth*4 && record.height==record.logicalHeight*4;
    if(!twice && !four)return false;
    if(record.width>kMaxDimension || record.height>kMaxDimension)return false;
    if(uint64_t(record.width)*record.height*4+16>kPlaneLimit)return false;
    auto master=masters.find(source);
    return master!=masters.end() &&
        master->second.logicalWidth==record.logicalWidth && master->second.logicalHeight==record.logicalHeight;
}

// The table keeps the master wire format (QQTHDIM1, 80-byte records). A
// structurally broken table disables the set; an individual record that does
// not describe a real 2x/4x plane for the current master is skipped, so that
// frame keeps its master. That mirrors a missing/corrupt pixel plane.
inline bool Parse(const unsigned char* bytes,size_t size,const Index& masters,Index& result) {
    Index parsed;
    if(!bytes || size<kHeaderBytes || std::memcmp(bytes,"QQTHDIM1",8))return false;
    DWORD count=0;std::memcpy(&count,bytes+8,4);
    if(!count || count>kMaxRecords || size!=size_t(kHeaderBytes)+size_t(count)*kRecordBytes)return false;
    for(DWORD i=0;i<count;++i) {
        const auto* entry=bytes+kHeaderBytes+size_t(i)*kRecordBytes;
        Digest source{};Record record{};
        std::memcpy(source.data(),entry,32);
        std::memcpy(&record.logicalWidth,entry+32,16);
        std::memcpy(record.pixels.data(),entry+48,32);
        if(!Accept(source,record,masters))continue;
        if(!parsed.emplace(source,record).second)return false;
    }
    parsed.swap(result);
    return true;
}

// One verified plane per source key. It is used for every enlarged content
// size; its own declared size drives the UV mapping.
inline const Record* Find(const Index& index,const Digest& source) {
    auto found=index.find(source);
    return found==index.end()?nullptr:&found->second;
}
} // namespace QqtStretch
