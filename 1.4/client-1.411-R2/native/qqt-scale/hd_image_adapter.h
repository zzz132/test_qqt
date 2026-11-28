#pragma once
// Version-pinned, opt-in GFX adapter. DIMG metadata remains in logical pixels;
// only an exactly matched upload uses the separately supplied HD pixel plane.
// Enabled by config/HDUI.ini only. Unknown engines and unmatched pixels retain
// the original upload. The original image metadata and UI coordinates stay intact.
#include <windows.h>
#include <bcrypt.h>
#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <map>
#include <mutex>
#include <new>
#include <string>
#include <vector>
#include "flame_image_pins.h"
#include "hero_floor_pins.h"
#include "map_pixel_pins.h"
#include "room_tab_planes.h"
#include "display_options.h"
#include "map_pixel_edges.h"
#include "hd_pixel_cache.h"
#include "master_art_policy.h"
#include "master_downsample.h"
#include "stretch_art.h"

#include "../qqt-features/memory_patch_observer_win32_v2.h"

namespace QqtHD {
// Capacity for the complete client artwork index. The record layout and all
// existing geometry/digest/duplicate checks are unchanged; only the count cap
// and the exact byte budget grow together.
constexpr DWORD kHdIndexMaxRecords=131072;
constexpr DWORD kHdIndexRecordBytes=80;
constexpr DWORD kHdIndexHeaderBytes=12;
constexpr DWORD kHdIndexReadLimit=kHdIndexHeaderBytes+kHdIndexMaxRecords*kHdIndexRecordBytes;
using Digest=std::array<unsigned char,32>;
using Upload=DWORD(__thiscall*)(void*,DWORD*);
using WrapCache=DWORD(__thiscall*)(void*,DWORD,DWORD,DWORD,DWORD);
using ReleaseCache=void(__thiscall*)(void*,DWORD,DWORD,DWORD);
using Release=void(__thiscall*)(void*,DWORD);
using Draw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,int);
using ColorDraw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,DWORD);
using Quad=DWORD(__thiscall*)(void*,float*,DWORD,DWORD,DWORD);
using Polygon=DWORD(__thiscall*)(void*,float*,DWORD,DWORD,DWORD,DWORD);
using Destroy=void*(__thiscall*)(void*,DWORD);
using Record=QqtStretch::Record;
struct Geometry {
    DWORD logicalWidth,logicalHeight,width,height;
    bool seamlessFlame=false;
    DWORD originalImage=0,uploadMode=0;
    unsigned roomTab=0;
    const Record* master=nullptr;
    uint64_t generation=0;
    DWORD smallImage=0;
    bool smallAttempted=false;
    const Record* stretch=nullptr;
    DWORD stretchImage=0;
    bool stretchAttempted=false;
    DWORD flameBorder=1; // Physical texels per side. Original flame planes use one.
};
static Upload originalUpload=nullptr;
static Upload originalPreload=nullptr;
static WrapCache originalWrapCache=nullptr;
static ReleaseCache originalReleaseCache=nullptr;
static Release originalRelease=nullptr;
static Draw originalDraw=nullptr;
static ColorDraw originalColorDraw=nullptr;
static Quad originalQuad=nullptr;
static Polygon originalPolygon=nullptr;
static Destroy originalDestroy=nullptr;
static std::map<Digest,Record> assets;
static QqtStretch::Index stretchAssets;
using GeometryMap=std::map<std::pair<uintptr_t,DWORD>,Geometry>;
static GeometryMap images;
// Slot 73 returns a texture array, not an image handle. Slot 72 consumes that
// array and transfers its textures to an image; slot 74 frees unused arrays.
static GeometryMap flameCaches;
static std::mutex imageMutex;
static uint64_t nextGeneration=0; // protected by imageMutex
static std::mutex installMutex;
static std::wstring root;
static bool installed=false;
static unsigned heroFloorLift=0;
static bool mapPixelEdges=false;
static bool (*fractionalMapScale)(IDirect3DDevice8*)=nullptr;
static bool (*nativeArtSize)(IDirect3DDevice8*)=nullptr;
static bool (*stretchArtSize)(IDirect3DDevice8*)=nullptr;
static void (*protectRoomTab)(IDirect3DDevice8*,unsigned,const RECT&)=nullptr;
static QqtHDPixels::Cache pixelCache;

class Hash {
    BCRYPT_ALG_HANDLE algorithm_=nullptr;
    BCRYPT_HASH_HANDLE hash_=nullptr;
    std::vector<unsigned char> object_;
public:
    Hash() {
        DWORD length=0,returned=0;
        if(BCryptOpenAlgorithmProvider(&algorithm_,BCRYPT_SHA256_ALGORITHM,nullptr,0)<0)return;
        if(BCryptGetProperty(algorithm_,BCRYPT_OBJECT_LENGTH,reinterpret_cast<PUCHAR>(&length),4,&returned,0)<0)return;
        try { object_.resize(length); }
        catch(const std::bad_alloc&) { BCryptCloseAlgorithmProvider(algorithm_,0);algorithm_=nullptr;return; }
        if(BCryptCreateHash(algorithm_,&hash_,object_.data(),length,nullptr,0,0)<0)hash_=nullptr;
    }
    ~Hash() { if(hash_)BCryptDestroyHash(hash_);if(algorithm_)BCryptCloseAlgorithmProvider(algorithm_,0); }
    bool Add(const void* data,size_t length) {
        return hash_ && length<=0xffffffffu && BCryptHashData(hash_,
            const_cast<PUCHAR>(static_cast<const unsigned char*>(data)),static_cast<ULONG>(length),0)>=0;
    }
    bool Finish(Digest& result) { return hash_ && BCryptFinishHash(hash_,result.data(),32,0)>=0; }
};
static bool ReadFile(const std::wstring& path,std::vector<unsigned char>& data,size_t limit) {
    HANDLE file=CreateFileW(path.c_str(),GENERIC_READ,FILE_SHARE_READ,nullptr,OPEN_EXISTING,FILE_ATTRIBUTE_NORMAL,nullptr);
    if(file==INVALID_HANDLE_VALUE)return false;
    struct Close {HANDLE file;~Close() {CloseHandle(file);}} close{file};
    LARGE_INTEGER size{};
    bool valid=GetFileSizeEx(file,&size) && size.QuadPart>0 && static_cast<uint64_t>(size.QuadPart)<=limit;
    DWORD read=0;
    if(valid) {
        data.resize(static_cast<size_t>(size.QuadPart));
        valid=::ReadFile(file,data.data(),static_cast<DWORD>(data.size()),&read,nullptr) && read==data.size();
    }
    return valid;
}
static std::wstring Hex(const Digest& value) {
    static const wchar_t* digits=L"0123456789abcdef";
    std::wstring result;result.reserve(64);
    for(unsigned char byte:value){result+=digits[byte>>4];result+=digits[byte&15];}
    return result;
}
static bool FileHash(const std::vector<unsigned char>& bytes,Digest& value) {
    Hash hash;return hash.Add(bytes.data(),bytes.size()) && hash.Finish(value);
}
static bool LoadPixelPlane(const std::wstring& folder,const QqtHDPixels::Key& key,
                           std::vector<unsigned char>& pixels) {
    Digest actual{};
    return key.width && key.height && key.width<=8192 && key.height<=8192 &&
        key.Length()<=64*1024*1024 &&
        ReadFile(folder+L"\\pixels\\"+Hex(key.digest)+L".bin",pixels,64*1024*1024) &&
        pixels.size()==key.Length() && !std::memcmp(pixels.data(),"QTHDPIX1",8) &&
        !std::memcmp(pixels.data()+8,&key.width,4) && !std::memcmp(pixels.data()+12,&key.height,4) &&
        FileHash(pixels,actual) && actual==key.digest;
}
static bool SourceHash(const DWORD* descriptor,Digest& value) {
    if(!descriptor)return false;
    DWORD mode=descriptor[0],width=descriptor[1],height=descriptor[2],stride=descriptor[3];
    if((mode!=3 && mode!=8 && mode!=16) || !width || !height || width>8192 || height>8192)return false;
    DWORD bpp=mode==3?2:mode==8?4:3;
    if(stride<width*bpp || stride>65536 || (mode==3 && stride%2))return false;
    const auto* plane=reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[mode==3?4:6]));
    const auto* alpha=reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[5]));
    if(!plane || (mode==3 && !alpha))return false;
    Hash hash;const char magic[8]={'Q','Q','T','H','D','S','0','1'};
    const DWORD dimensions[3]={mode,width,height};
    if(!hash.Add(magic,8) || !hash.Add(dimensions,12))return false;
    for(DWORD y=0;y<height;++y)if(!hash.Add(plane+size_t(y)*stride,width*bpp))return false;
    if(mode==3)for(DWORD y=0;y<height;++y)if(!hash.Add(alpha+size_t(y)*(stride/2),width))return false;
    return hash.Finish(value);
}
static bool Lookup(void* api,DWORD image,Geometry& geometry) {
    std::lock_guard<std::mutex> lock(imageMutex);
    auto found=images.find({reinterpret_cast<uintptr_t>(api),image});
    if(found==images.end())return false;
    geometry=found->second;return true;
}
static void Forget(void* api,DWORD image) {
    std::lock_guard<std::mutex> lock(imageMutex);
    images.erase({reinterpret_cast<uintptr_t>(api),image});
}
static void ForgetAPI(void* api) {
    const uintptr_t owner=reinterpret_cast<uintptr_t>(api);
    GeometryMap retired;
    {
        std::lock_guard<std::mutex> lock(imageMutex);
        auto entry=images.lower_bound({owner,0});
        while(entry!=images.end() && entry->first.first==owner)retired.insert(images.extract(entry++));
        auto cache=flameCaches.lower_bound({owner,0});
        while(cache!=flameCaches.end() && cache->first.first==owner)cache=flameCaches.erase(cache);
    }
    for(const auto& item:retired) {
        if(item.second.smallImage)originalRelease(api,item.second.smallImage);
        if(item.second.stretchImage)originalRelease(api,item.second.stretchImage);
    }
}
static void ForgetCache(void* api,DWORD cache) {
    std::lock_guard<std::mutex> lock(imageMutex);
    flameCaches.erase({reinterpret_cast<uintptr_t>(api),cache});
}
static GeometryMap::node_type TakeFlameCache(void* api,DWORD cache) {
    std::lock_guard<std::mutex> lock(imageMutex);
    return flameCaches.extract({reinterpret_cast<uintptr_t>(api),cache});
}
// Keep the centre and each crop at its original logical coordinates while
// extending the edge by one logical pixel, also for odd-sized HD interiors.
static float FlameUV(float logical,DWORD extent,DWORD logicalExtent,DWORD border) {
    return float(border)+logical*(float(extent-2*border)/float(logicalExtent));
}
static void MapVertices(const Geometry& geometry,const float* original,float* mapped,size_t count) {
    std::memcpy(mapped,original,count*5*sizeof(float));
    if(geometry.seamlessFlame) {
        // A clamped texture border surrounds the verified interior.
        // Crops address the interior of that plane without changing their bounds.
        int corners[4]={-1,-1,-1,-1};
        bool rectangle=count==4;
        for(size_t i=0;i<count;++i) {
            float u=original[i*5+3],v=original[i*5+4];
            if(std::fabs(u+0.5f)<0.00001f)u=0;
            if(std::fabs(v+0.5f)<0.00001f)v=0;
            if(std::fabs(u-(geometry.logicalWidth+0.5f))<0.00001f)u=float(geometry.logicalWidth);
            if(std::fabs(v-(geometry.logicalHeight+0.5f))<0.00001f)v=float(geometry.logicalHeight);
            mapped[i*5+3]=FlameUV(u,geometry.width,geometry.logicalWidth,geometry.flameBorder);
            mapped[i*5+4]=FlameUV(v,geometry.height,geometry.logicalHeight,geometry.flameBorder);
            const int cu=u==0?0:u==geometry.logicalWidth?1:-1;
            const int cv=v==0?0:v==geometry.logicalHeight?1:-1;
            if(cu<0 || cv<0 || corners[cu+cv*2]>=0)rectangle=false;
            else corners[cu+cv*2]=static_cast<int>(i);
        }
        if(!rectangle)return;
        const float* origin=original+corners[0]*5;
        const float* horizontal=original+corners[1]*5;
        const float* vertical=original+corners[2]*5;
        const float* opposite=original+corners[3]*5;
        // Only a flat, complete image rectangle grows. Perspective/distorted
        // quads and partial polygons keep their supplied geometry and clipping.
        for(int axis=0;axis<3;++axis)if(std::fabs(
            opposite[axis]-(horizontal[axis]+vertical[axis]-origin[axis]))>0.0001f)return;
        if(origin[2]!=horizontal[2] || origin[2]!=vertical[2])return;
        for(int corner=0;corner<4;++corner) {
            const size_t i=static_cast<size_t>(corners[corner]);
            const float du=(corner&1)?1.0f:-1.0f,dv=(corner&2)?1.0f:-1.0f;
            for(int axis=0;axis<2;++axis)mapped[i*5+axis]+=du*(horizontal[axis]-origin[axis])/geometry.logicalWidth+
                dv*(vertical[axis]-origin[axis])/geometry.logicalHeight;
            mapped[i*5+3]=FlameUV((corner&1)?float(geometry.logicalWidth+1):-1.f,
                                   geometry.width,geometry.logicalWidth,geometry.flameBorder);
            mapped[i*5+4]=FlameUV((corner&2)?float(geometry.logicalHeight+1):-1.f,
                                   geometry.height,geometry.logicalHeight,geometry.flameBorder);
        }
        return;
    }
    const float sx=float(geometry.width)/geometry.logicalWidth,sy=float(geometry.height)/geometry.logicalHeight;
    for(size_t i=0;i<count;++i) {
        const float u=original[i*5+3],v=original[i*5+4];
        // The verified GameUI path adds half a texel to the far edge only.
        // Preserve that half texel in physical units rather than scaling it.
        // A cropped polygon's maximum UV is not necessarily this far edge.
        mapped[i*5+3]=u*sx-(std::fabs(u-(geometry.logicalWidth+0.5f))<0.00001f?(sx-1)*0.5f:0);
        mapped[i*5+4]=v*sy-(std::fabs(v-(geometry.logicalHeight+0.5f))<0.00001f?(sy-1)*0.5f:0);
    }
}
static void MapQuad(const Geometry& geometry,const float* original,float* mapped) {
    MapVertices(geometry,original,mapped,4);
}
static DWORD UploadOriginal(void* api,DWORD* descriptor) {
    DWORD image=originalUpload(api,descriptor);
    // The native image table can reuse a released handle. A fallback upload
    // must not inherit geometry left by a previous HD image.
    if(image)Forget(api,image);
    return image;
}
static void PadFlame(const DWORD* descriptor,std::vector<unsigned char>& rgb,
                     std::vector<unsigned char>& alpha,DWORD* padded) {
    const DWORD w=descriptor[1],h=descriptor[2],sourceStride=descriptor[3];
    const DWORD width=w+2,height=h+2,stride=(width*2+7)&~7u;
    const auto* source=reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[4]));
    const auto* sourceAlpha=reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[5]));
    rgb.resize(size_t(stride)*height);alpha.resize(size_t(stride/2)*height);
    for(DWORD y=0;y<height;++y)for(DWORD x=0;x<width;++x) {
        const DWORD sx=x==0?0:std::min(x-1,w-1),sy=y==0?0:std::min(y-1,h-1);
        std::memcpy(rgb.data()+size_t(y)*stride+x*2,source+size_t(sy)*sourceStride+sx*2,2);
        alpha[size_t(y)*(stride/2)+x]=sourceAlpha[size_t(sy)*(sourceStride/2)+sx];
    }
    const DWORD result[7]={3,width,height,stride,DWORD(uintptr_t(rgb.data())),DWORD(uintptr_t(alpha.data())),0};
    std::memcpy(padded,result,sizeof(result));
}
static DWORD UploadFlame(void* api,DWORD* descriptor) {
    std::vector<unsigned char> rgb,alpha;DWORD padded[7]{};
    PadFlame(descriptor,rgb,alpha,padded);
    DWORD image=UploadOriginal(api,padded);
    if(!image)return UploadOriginal(api,descriptor);
    try {
        std::lock_guard<std::mutex> lock(imageMutex);
        images[{reinterpret_cast<uintptr_t>(api),image}]={descriptor[1],descriptor[2],padded[1],padded[2],true};
    }
    catch(const std::bad_alloc&) { originalRelease(api,image);throw; }
    return image;
}
static void GradeHeroFloor(DWORD* descriptor,std::vector<unsigned char>& pixels,DWORD* adjusted) {
    const DWORD width=descriptor[1],height=descriptor[2],stride=descriptor[3];
    const auto* source=reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[4]));
    const auto* alpha=reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[5]));
    uint64_t totals[3]={},weight=0;
    unsigned maxima[3]={},offsets[3]={};
    for(DWORD y=0;y<height;++y)for(DWORD x=0;x<width;++x) {
        uint16_t rgb=0;std::memcpy(&rgb,source+size_t(y)*stride+x*2,2);
        const unsigned channels[3]={((rgb&31u)*255+15)/31,(((rgb>>5)&63u)*255+31)/63,((unsigned(rgb)>>11)*255+15)/31};
        const unsigned coverage=std::min(unsigned(alpha[size_t(y)*(stride/2)+x]),32u);
        weight+=coverage;
        for(unsigned c=0;c<3;++c) {
            totals[c]+=uint64_t(channels[c])*coverage;
            if(coverage)maxima[c]=std::max(maxima[c],channels[c]);
        }
    }
    // Lift each channel by a constant based on this tile's visible mean.
    // Mixing every texel toward white flattened texture differences. This
    // keeps the mean lift but retains those differences without clipping.
    if(weight)for(unsigned c=0;c<3;++c)offsets[c]=std::min(
        unsigned(((255*weight-totals[c])*heroFloorLift+50*weight)/(100*weight)),255-maxima[c]);
    pixels.resize(size_t(width)*height*4);
    for(DWORD y=0;y<height;++y)for(DWORD x=0;x<width;++x) {
        uint16_t rgb=0;std::memcpy(&rgb,source+size_t(y)*stride+x*2,2);
        unsigned b=((rgb&31)*255+15)/31,g=(((rgb>>5)&63)*255+31)/63,r=((rgb>>11)*255+15)/31;
        auto* out=pixels.data()+(size_t(y)*width+x)*4;
        out[0]=static_cast<unsigned char>(std::min(b+offsets[0],255u));
        out[1]=static_cast<unsigned char>(std::min(g+offsets[1],255u));
        out[2]=static_cast<unsigned char>(std::min(r+offsets[2],255u));
        out[3]=static_cast<unsigned char>((std::min(unsigned(alpha[size_t(y)*(stride/2)+x]),32u)*255+16)/32);
    }
    const DWORD result[7]={8,width,height,width*4,0,0,DWORD(uintptr_t(pixels.data()))};
    std::memcpy(adjusted,result,sizeof(result));
}
static DWORD UploadHeroFloor(void* api,DWORD* descriptor) {
    std::vector<unsigned char> pixels;DWORD adjusted[7]{};
    GradeHeroFloor(descriptor,pixels,adjusted);
    DWORD image=UploadOriginal(api,adjusted);
    return image?image:UploadOriginal(api,descriptor);
}
static DWORD UploadMapPixelEdges(void* api,DWORD* descriptor,bool heroFloor) {
    const DWORD w=descriptor[1],h=descriptor[2];
    // Bound temporary planes like HD sidecars. Unsupported uploads retain the
    // original texture, including its existing hero-floor grading if requested.
    auto native=[&]() {return heroFloor?UploadHeroFloor(api,descriptor):UploadOriginal(api,descriptor);};
    if(w>8192/3 || h>8192/3 || uint64_t(w)*h*27>64*1024*1024)return native();
    const DWORD width=w*3,height=h*3,stride=(width*2+7)&~7u;
    std::vector<unsigned char> rgb,alpha;
    BuildMapPixelEdges3x(reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[4])),
        reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[5])),w,h,descriptor[3],rgb,alpha);
    DWORD expanded[7]={3,width,height,stride,DWORD(uintptr_t(rgb.data())),DWORD(uintptr_t(alpha.data())),0};
    DWORD original=native();if(!original)return UploadOriginal(api,descriptor);
    DWORD image=0;
    try {
        image=heroFloor?UploadHeroFloor(api,expanded):UploadOriginal(api,expanded);
        if(!image)return original;
        std::lock_guard<std::mutex> lock(imageMutex);
        images[{reinterpret_cast<uintptr_t>(api),image}]={w,h,width,height,false,original};
    }
    catch(const std::bad_alloc&) {
        if(image)originalRelease(api,image);
        originalRelease(api,original);throw;
    }
    return image;
}
static void ProtectTab(void* api,unsigned slot,const RECT& bounds) {
    auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<unsigned char*>(api)+0x24);
    if(device && protectRoomTab)protectRoomTab(device,slot,bounds);
}
static void ProtectTabVertices(void* api,unsigned slot,const float* vertices,int count) {
    if(!vertices || count<=0)return;
    const auto* renderer=static_cast<const unsigned char*>(api)+4;
    const float cx=float(*reinterpret_cast<const DWORD*>(renderer+0x69884)>>1);
    const float cy=float(*reinterpret_cast<const DWORD*>(renderer+0x69888)>>1);
    float left=800,top=600,right=0,bottom=0;
    for(int i=0;i<count;++i) {
        const float x=cx+vertices[i*5],y=cy-vertices[i*5+1];
        if(!std::isfinite(x) || !std::isfinite(y))return;
        left=(std::min)(left,x);right=(std::max)(right,x);
        top=(std::min)(top,y);bottom=(std::max)(bottom,y);
    }
    ProtectTab(api,slot,{LONG(std::floor(std::clamp(left,0.f,800.f))),LONG(std::floor(std::clamp(top,0.f,600.f))),
                         LONG(std::ceil(std::clamp(right,0.f,800.f))),LONG(std::ceil(std::clamp(bottom,0.f,600.f)))});
}
static bool UseMapPixelEdges(void* api,const Geometry& geometry) {
    if(!geometry.originalImage)return true;
    auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<unsigned char*>(api)+0x24);
    return device && fractionalMapScale && fractionalMapScale(device);
}
static QqtHDPixels::Cache::Plane VerifiedPixels(const Record& record) {
    const QqtHDPixels::Key key{record.pixels,record.width,record.height};
    auto pixels=pixelCache.Get(key);
    if(pixels)return pixels;
    auto loaded=std::make_shared<std::vector<unsigned char>>();
    if(!LoadPixelPlane(root,key,*loaded))return {};
    try {pixelCache.Remember(key,loaded);}catch(const std::bad_alloc&) {}
    return loaded;
}

// Create each alternate only when its window size is used. The owning GFX
// handle releases both alternates and guards publication with its generation.
static DWORD AlternateImage(void* api,DWORD image,const Geometry& geometry,bool stretch,
                            const QqtHDPixels::Cache::Plane* justLoaded=nullptr) {
    const Record& record=*(stretch?geometry.stretch:geometry.master);
    const auto attempted=stretch?&Geometry::stretchAttempted:&Geometry::smallAttempted;
    const auto handle=stretch?&Geometry::stretchImage:&Geometry::smallImage;
    if(geometry.*attempted)return geometry.*handle;
    const auto key=std::make_pair(reinterpret_cast<uintptr_t>(api),image);
    {
        std::lock_guard<std::mutex> lock(imageMutex);
        auto it=images.find(key);
        if(it==images.end() || it->second.generation!=geometry.generation)return 0;
        if(it->second.*attempted)return it->second.*handle;
        it->second.*attempted=true;
    }
    DWORD alternate=0;
    try {
        auto pixels=justLoaded?*justLoaded:VerifiedPixels(record);
        if(!pixels)return 0;
        std::vector<unsigned char> reduced;
        DWORD width=record.width,height=record.height;
        const unsigned char* data=pixels->data()+16;
        if(!stretch) {
            width=geometry.logicalWidth;height=geometry.logicalHeight;
            if(!QqtMasterArt::Downsample(data,record.width,record.height,width,height,reduced))return 0;
            data=reduced.data();
        }
        DWORD desc[7]={8,width,height,width*4,0,0,DWORD(reinterpret_cast<uintptr_t>(data))};
        alternate=UploadOriginal(api,desc);
    } catch(const std::bad_alloc&) {} // the already uploaded master remains drawable
    if(!alternate)return 0;
    {
        std::lock_guard<std::mutex> lock(imageMutex);
        auto it=images.find(key);
        if(it!=images.end() && it->second.generation==geometry.generation) {
            it->second.*handle=alternate;
            return alternate;
        }
    }
    // A released or reused handle must never receive a stale alternate.
    originalRelease(api,alternate);
    return 0;
}

static DWORD NativeImage(void* api,DWORD image,const Geometry& geometry,
                         const QqtHDPixels::Cache::Plane* justLoaded=nullptr) {
    if(!geometry.master || geometry.roomTab)return 0;
    auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<unsigned char*>(api)+0x24);
    if(!device || !nativeArtSize || !nativeArtSize(device))return 0;
    return AlternateImage(api,image,geometry,false,justLoaded);
}

static bool IsMasterSize(const Record& record) {
    return record.width==QqtMasterArt::MasterSize(record.logicalWidth) &&
           record.height==QqtMasterArt::MasterSize(record.logicalHeight);
}
static void PadMasterFlame(const unsigned char* source,DWORD width,DWORD height,
                           DWORD border,std::vector<unsigned char>& out) {
    const DWORD paddedWidth=width+border*2;
    out.resize(size_t(paddedWidth)*(height+border*2)*4);
    for(DWORD y=0;y<height+border*2;++y) {
        const DWORD sy=std::clamp(y,border,height+border-1)-border;
        const auto* row=source+size_t(sy)*width*4;
        auto* target=out.data()+size_t(y)*paddedWidth*4;
        std::memcpy(target+size_t(border)*4,row,size_t(width)*4);
        for(DWORD i=0;i<border;++i) {
            std::memcpy(target+i*4,row,4);
            std::memcpy(target+(width+border+i)*4,row+(width-1)*4,4);
        }
    }
}
static DWORD IndexedImage(void* api,const Digest& source,const Record& record,bool preload,bool flame=false) {
    auto pixels=VerifiedPixels(record);
    if(!pixels)return 0;
    Geometry geometry{record.logicalWidth,record.logicalHeight,record.width,record.height};
    const auto* data=pixels->data()+16;
    std::vector<unsigned char> padded;
    if(flame) {
        if(!IsMasterSize(record) || record.width>8188 || record.height>8188)return 0;
        geometry.seamlessFlame=true;
        geometry.flameBorder=2;
        PadMasterFlame(data,record.width,record.height,geometry.flameBorder,padded);
        geometry.width+=2*geometry.flameBorder;
        geometry.height+=2*geometry.flameBorder;
        data=padded.data();
    }
    DWORD hd[7]={8,geometry.width,geometry.height,geometry.width*4,0,0,DWORD(reinterpret_cast<uintptr_t>(data))};
    DWORD image=(preload?originalPreload:originalUpload)(api,hd);
    if(!image)return 0;
    geometry.uploadMode=8;
    if(record.logicalWidth>=63 && record.logicalWidth<=64 && record.logicalHeight<=27)
        geometry.roomTab=RoomTabSlot(source);
    if(QqtMasterArt::Active() && !flame && (!geometry.roomTab || IsMasterSize(record))) {
        geometry.master=&record;
        geometry.stretch=QqtStretch::Find(stretchAssets,source);
    }
    try {
        std::lock_guard<std::mutex> lock(imageMutex);
        if(geometry.master)geometry.generation=++nextGeneration;
        auto& destination=preload?flameCaches:images;
        destination[{reinterpret_cast<uintptr_t>(api),image}]=geometry;
    } catch(const std::bad_alloc&) {
        if(preload)originalReleaseCache(api,image,geometry.width,geometry.height);
        else originalRelease(api,image);
        throw;
    }
    if(!preload)NativeImage(api,image,geometry,&pixels);
    return image;
}

static DWORD LogicalImage(void* api,DWORD& image,Geometry& geometry) {
    if(geometry.master) {
        auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<unsigned char*>(api)+0x24);
        if(geometry.stretch && device && stretchArtSize && stretchArtSize(device)) {
            if(DWORD alternate=AlternateImage(api,image,geometry,true)) {
                image=alternate;
                geometry.width=geometry.stretch->width;
                geometry.height=geometry.stretch->height;
            }
            return 0; // both alternate and master retain the same logical quad
        }
        return NativeImage(api,image,geometry);
    }
    return UseMapPixelEdges(api,geometry)?0:geometry.originalImage;
}
static DWORD TryUploadHD(void* api,DWORD* descriptor) {
    Digest source{};
    if(!SourceHash(descriptor,source))return UploadOriginal(api,descriptor);
    const bool heroFloor=heroFloorLift && descriptor[0]==3 && IsHeroFloorPlane(source.data());
    const bool flame=IsSeamlessFlamePlane(source.data());
    // These exact pins are original RGB565/alpha32 explosion planes only.
    auto found=assets.find(source);
    if(flame) {
        if(QqtMasterArt::Active() && found!=assets.end() && found->second.logicalWidth==descriptor[1] &&
           found->second.logicalHeight==descriptor[2]) {
            if(DWORD image=IndexedImage(api,source,found->second,false,true))return image;
        }
        return UploadFlame(api,descriptor);
    }
    if(found==assets.end()) {
        if(mapPixelEdges && descriptor[0]==3 && IsSharpMapPlane(source.data()))return UploadMapPixelEdges(api,descriptor,heroFloor);
        if(heroFloor)return UploadHeroFloor(api,descriptor);
        return UploadOriginal(api,descriptor);
    }
    const Record& record=found->second;
    if(record.logicalWidth!=descriptor[1] || record.logicalHeight!=descriptor[2])return UploadOriginal(api,descriptor);
    const DWORD image=IndexedImage(api,source,record,false);
    return image?image:UploadOriginal(api,descriptor);
}
static DWORD __fastcall UploadHD(void* api,void*,DWORD* descriptor) {
    try { return TryUploadHD(api,descriptor); }
    catch(const std::bad_alloc&) {
        ScaleLog("HD upload allocation failed; original image retained");
        return UploadOriginal(api,descriptor);
    }
}
static DWORD PreloadOriginal(void* api,DWORD* descriptor) {
    DWORD cache=originalPreload(api,descriptor);
    if(cache)ForgetCache(api,cache);
    return cache;
}
static DWORD TryPreloadFlame(void* api,DWORD* descriptor) {
    Digest source{};
    // Keep the new asynchronous path scoped to the verified explosion planes.
    if(!SourceHash(descriptor,source) || !IsSeamlessFlamePlane(source.data()))
        return PreloadOriginal(api,descriptor);
    std::vector<unsigned char> rgb,alpha;DWORD padded[7]{};
    PadFlame(descriptor,rgb,alpha,padded);
    // The pinned slot 73 copies all pixels to locked textures before returning.
    DWORD cache=PreloadOriginal(api,padded);
    if(!cache)return PreloadOriginal(api,descriptor);
    try {
        std::lock_guard<std::mutex> lock(imageMutex);
        flameCaches[{reinterpret_cast<uintptr_t>(api),cache}]=
            {descriptor[1],descriptor[2],padded[1],padded[2],true};
    }
    catch(const std::bad_alloc&) {
        originalReleaseCache(api,cache,padded[1],padded[2]);throw;
    }
    return cache;
}
static DWORD TryPreloadMap(void* api,DWORD* descriptor) {
    Digest source{};
    if(!SourceHash(descriptor,source))return PreloadOriginal(api,descriptor);
    const bool flame=IsSeamlessFlamePlane(source.data());
    if(QqtMasterArt::Active()) {
        auto found=assets.find(source);
        if(found!=assets.end() && found->second.logicalWidth==descriptor[1] &&
           found->second.logicalHeight==descriptor[2]) {
            if(DWORD cache=IndexedImage(api,source,found->second,true,flame))return cache;
            if(!flame)return PreloadOriginal(api,descriptor);
        }
    }
    if(flame)return TryPreloadFlame(api,descriptor);
    const bool hero=heroFloorLift && descriptor[0]==3 && IsHeroFloorPlane(source.data());
    const bool edges=mapPixelEdges && descriptor[0]==3 && IsSharpMapPlane(source.data()) && assets.find(source)==assets.end();
    if(!hero && !edges)return PreloadOriginal(api,descriptor);
    const DWORD w=descriptor[1],h=descriptor[2];
    std::vector<unsigned char> nativePixels;DWORD nativeDescriptor[7]{};
    DWORD* native=descriptor;
    if(hero){GradeHeroFloor(descriptor,nativePixels,nativeDescriptor);native=nativeDescriptor;}
    std::vector<unsigned char> rgb,alpha,sharpPixels;DWORD expanded[7]{},graded[7]{};
    DWORD* sharp=expanded;
    const bool canExpand=edges && w<=8192/3 && h<=8192/3 && uint64_t(w)*h*27<=64*1024*1024;
    if(canExpand) {
        const DWORD width=w*3,height=h*3,stride=(width*2+7)&~7u;
        BuildMapPixelEdges3x(reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[4])),
            reinterpret_cast<const unsigned char*>(uintptr_t(descriptor[5])),w,h,descriptor[3],rgb,alpha);
        const DWORD result[7]={3,width,height,stride,DWORD(uintptr_t(rgb.data())),DWORD(uintptr_t(alpha.data())),0};
        std::memcpy(expanded,result,sizeof(result));
        if(hero){GradeHeroFloor(expanded,sharpPixels,graded);sharp=graded;}
    }
    DWORD original=PreloadOriginal(api,native);if(!original)return PreloadOriginal(api,descriptor);
    DWORD cache=0;
    try {
        if(canExpand)cache=PreloadOriginal(api,sharp);
        std::lock_guard<std::mutex> lock(imageMutex);
        // originalImage holds an unconsumed native cache until slot 72 wraps
        // both arrays. Slot 74 instead releases both arrays if preload is dropped.
        if(cache)flameCaches[{reinterpret_cast<uintptr_t>(api),cache}]={w,h,sharp[1],sharp[2],false,original,sharp[0]};
        else if(hero)flameCaches[{reinterpret_cast<uintptr_t>(api),original}]={w,h,w,h,false,0,native[0]};
    }
    catch(const std::bad_alloc&) {
        if(cache)originalReleaseCache(api,cache,sharp[1],sharp[2]);
        originalReleaseCache(api,original,w,h);throw;
    }
    return cache?cache:original;
}
static DWORD __fastcall PreloadFlameHD(void* api,void*,DWORD* descriptor) {
    try { return TryPreloadMap(api,descriptor); }
    catch(const std::bad_alloc&) {
        ScaleLog("Flame preload allocation failed; original image retained");
        return PreloadOriginal(api,descriptor);
    }
}
static DWORD __fastcall WrapCacheHD(void* api,void*,DWORD cache,DWORD width,DWORD height,DWORD mode) {
    auto node=TakeFlameCache(api,cache);
    const DWORD physicalWidth=node.empty()?width:node.mapped().width;
    const DWORD physicalHeight=node.empty()?height:node.mapped().height;
    const DWORD uploadMode=node.empty() || !node.mapped().uploadMode?mode:node.mapped().uploadMode;
    DWORD original=0;
    if(!node.empty() && node.mapped().originalImage) {
        original=originalWrapCache(api,node.mapped().originalImage,node.mapped().logicalWidth,node.mapped().logicalHeight,uploadMode);
        if(!original){originalReleaseCache(api,cache,physicalWidth,physicalHeight);return 0;}
        node.mapped().originalImage=original;
    }
    // Never hold our map lock while entering native GFX's renderer mutex.
    DWORD image=originalWrapCache(api,cache,physicalWidth,physicalHeight,uploadMode);
    if(!image){if(original)originalRelease(api,original);return image;}
    Geometry loaded{};
    {
        std::lock_guard<std::mutex> lock(imageMutex);
        images.erase({reinterpret_cast<uintptr_t>(api),image});
        if(!node.empty()) {
            // Native GFX consumed the cache. Reuse its map node at no allocation cost.
            loaded=node.mapped();
            node.key().second=image;
            images.insert(std::move(node));
        }
    }
    if(loaded.master)NativeImage(api,image,loaded);
    return image;
}
static void __fastcall ReleaseCacheHD(void* api,void*,DWORD cache,DWORD width,DWORD height) {
    auto node=TakeFlameCache(api,cache);
    if(!node.empty() && node.mapped().originalImage)originalReleaseCache(api,node.mapped().originalImage,
        node.mapped().logicalWidth,node.mapped().logicalHeight);
    originalReleaseCache(api,cache,node.empty()?width:node.mapped().width,
                         node.empty()?height:node.mapped().height);
}
static void __fastcall ReleaseHD(void* api,void*,DWORD image) {
    Geometry geometry{};
    {
        std::lock_guard<std::mutex> lock(imageMutex);
        auto node=images.extract({reinterpret_cast<uintptr_t>(api),image});
        if(!node.empty())geometry=node.mapped();
    }
    if(geometry.originalImage)originalRelease(api,geometry.originalImage);
    if(geometry.smallImage)originalRelease(api,geometry.smallImage);
    if(geometry.stretchImage)originalRelease(api,geometry.stretchImage);
    originalRelease(api,image);
}
static void* __fastcall DestroyHD(void* api,void*,DWORD flags) {
    ForgetAPI(api);
    return originalDestroy(api,flags);
}
static DWORD Normal(void* api,DWORD image,int x,int y,DWORD flags,DWORD color,const Geometry& geometry) {
    auto* renderer=static_cast<unsigned char*>(api)+4;
    const DWORD width=*reinterpret_cast<DWORD*>(renderer+0x69884),height=*reinterpret_cast<DWORD*>(renderer+0x69888);
    const float border=geometry.seamlessFlame?1.0f:0.0f;
    const float left=float(x)-float(width>>1)-border,right=left+geometry.logicalWidth+border*2;
    const float top=float(height>>1)-float(y)+border,bottom=top-geometry.logicalHeight-border*2;
    // Extend all four sides with the copied edge pixels, not a stretched image.
    // DIMG frame offsets, logical canvas and gameplay coordinates stay intact.
    float u0=0.f,v0=0.f,u1=float(geometry.width)+.5f,v1=float(geometry.height)+.5f;
    if(geometry.seamlessFlame) {
        u0=FlameUV(-1.f,geometry.width,geometry.logicalWidth,geometry.flameBorder);
        u1=FlameUV(float(geometry.logicalWidth+1),geometry.width,geometry.logicalWidth,geometry.flameBorder);
        v0=FlameUV(-1.f,geometry.height,geometry.logicalHeight,geometry.flameBorder);
        v1=FlameUV(float(geometry.logicalHeight+1),geometry.height,geometry.logicalHeight,geometry.flameBorder);
    }
    float vertices[20]={left,bottom,1,u0,v1,left,top,1,u0,v0,
        right,top,1,u1,v0,right,bottom,1,u1,v1};
    if(flags&0x200)for(int i=0;i<4;++i)vertices[i*5]=i<2?right:left;
    originalQuad(api,vertices,image,color,flags);
    return 1; // Original normal and tinted image wrappers return success=1.
}
static DWORD __fastcall DrawHD(void* api,void*,DWORD image,int x,int y,DWORD flags,int alpha) {
    Geometry geometry{};
    if(!Lookup(api,image,geometry))return originalDraw(api,image,x,y,flags,alpha);
    if(geometry.roomTab)ProtectTab(api,geometry.roomTab,{x,y,x+LONG(geometry.logicalWidth),y+LONG(geometry.logicalHeight)});
    if(DWORD logical=LogicalImage(api,image,geometry))return originalDraw(api,logical,x,y,flags,alpha);
    return Normal(api,image,x,y,flags,(DWORD(alpha)<<24)|0xffffff,geometry);
}
static DWORD __fastcall ColorDrawHD(void* api,void*,DWORD image,int x,int y,DWORD depth,DWORD color) {
    Geometry geometry{};
    if(!Lookup(api,image,geometry))return originalColorDraw(api,image,x,y,depth,color);
    if(geometry.roomTab)ProtectTab(api,geometry.roomTab,{x,y,x+LONG(geometry.logicalWidth),y+LONG(geometry.logicalHeight)});
    if(DWORD logical=LogicalImage(api,image,geometry))return originalColorDraw(api,logical,x,y,depth,color);
    return Normal(api,image,x,y,0,color,geometry);
}
static DWORD __fastcall QuadHD(void* api,void*,float* vertices,DWORD image,DWORD color,DWORD flags) {
    Geometry geometry{};
    if(!Lookup(api,image,geometry))return originalQuad(api,vertices,image,color,flags);
    if(geometry.roomTab)ProtectTabVertices(api,geometry.roomTab,vertices,4);
    if(DWORD logical=LogicalImage(api,image,geometry))return originalQuad(api,vertices,logical,color,flags);
    float mapped[20]{};MapQuad(geometry,vertices,mapped);
    return originalQuad(api,mapped,image,color,flags);
}
static DWORD __fastcall PolygonHD(void* api,void*,float* vertices,DWORD count,DWORD image,DWORD color,DWORD flags) {
    Geometry geometry{};
    // The pinned GFX implementation interprets the low count byte as signed.
    const int vertexCount=static_cast<signed char>(count&0xff);
    if(!vertices || vertexCount<1 || !Lookup(api,image,geometry))
        return originalPolygon(api,vertices,count,image,color,flags);
    if(geometry.roomTab)ProtectTabVertices(api,geometry.roomTab,vertices,vertexCount);
    if(DWORD logical=LogicalImage(api,image,geometry))return originalPolygon(api,vertices,count,logical,color,flags);
    float mapped[127*5]{};
    MapVertices(geometry,vertices,mapped,static_cast<size_t>(vertexCount));
    return originalPolygon(api,mapped,count,image,color,flags);
}
static bool Install(bool mastersOnly=false) {
    std::lock_guard<std::mutex> lock(installMutex);
    if(installed)return true;
    wchar_t path[32768]{};
    DWORD length=GetModuleFileNameW(nullptr,path,32768);
    if(!length || length>=32768)return false;
    std::wstring folder(path,length);
    const size_t slash=folder.find_last_of(L"\\/");if(slash==std::wstring::npos)return false;
    root=folder.substr(0,slash)+L"\\res\\qqt-hd";
    std::vector<unsigned char> bytes;
    if(!ReadFile(root+L"\\index.bin",bytes,kHdIndexReadLimit))return false;
    // Item downloads can replace the retail index. Use the master atlas only
    // for its matching resource set, so new equipment keeps its retail mapping.
    std::vector<unsigned char> baseDigest,masterIndex;
    Digest actual{};
    if(FileHash(bytes,actual)) {
        const std::wstring shared=root+L"\\masters";
        for(const auto& directory : {shared,root+L"-masters"}) {
            if(!ReadFile(directory+L"\\base.sha256",baseDigest,actual.size()) ||
               baseDigest.size()!=actual.size() || !std::equal(actual.begin(),actual.end(),baseDigest.begin()) ||
               !ReadFile(directory+L"\\index.bin",masterIndex,kHdIndexReadLimit))continue;
            bytes.swap(masterIndex);
            if(directory!=shared)root=directory;
            break;
        }
    }
    if(bytes.size()<kHdIndexHeaderBytes || std::memcmp(bytes.data(),"QQTHDIM1",8))return false;
    DWORD count=0;std::memcpy(&count,bytes.data()+8,4);
    if(!count || count>kHdIndexMaxRecords || bytes.size()!=size_t(kHdIndexHeaderBytes)+size_t(count)*kHdIndexRecordBytes)return false;
    std::map<Digest,Record> checked;
    bool allMasters=true, hasMaster=false;
    for(DWORD i=0;i<count;++i) {
        const auto* entry=bytes.data()+12+size_t(i)*80;
        Digest source{};Record record{};
        std::memcpy(source.data(),entry,32);std::memcpy(&record.logicalWidth,entry+32,16);std::memcpy(record.pixels.data(),entry+48,32);
        if(!record.logicalWidth || !record.logicalHeight || !record.width || !record.height ||
           record.logicalWidth>8192 || record.logicalHeight>8192 || record.width>8192 || record.height>8192 ||
           size_t(record.width)*record.height*4+16>64*1024*1024 || !checked.emplace(source,record).second)return false;
        const bool master=record.width==QqtMasterArt::MasterSize(record.logicalWidth) &&
                          record.height==QqtMasterArt::MasterSize(record.logicalHeight);
        const bool keptTab=record.width==record.logicalWidth*2 && record.height==record.logicalHeight*2 &&
                           RoomTabSlot(source)!=0;
        allMasters=allMasters && (master || keptTab);
        hasMaster=hasMaster || (master && (record.logicalWidth>1 || record.logicalHeight>1));
    }
    if(mastersOnly && !(allMasters && hasMaster))return false;
    QqtStretch::Index stretch;
    if(allMasters && hasMaster) {
        try {
            const std::wstring folder=root+L"\\stretch";
            std::vector<unsigned char> stamp,supplement;
            Digest masterHash{};
            if(ReadFile(folder+L"\\base.sha256",stamp,masterHash.size()) && stamp.size()==masterHash.size() &&
               FileHash(bytes,masterHash) && std::equal(stamp.begin(),stamp.end(),masterHash.begin()) &&
               ReadFile(folder+L"\\index.bin",supplement,QqtStretch::kReadLimit))
                QqtStretch::Parse(supplement.data(),supplement.size(),checked,stretch);
        } catch(const std::bad_alloc&) { ScaleLog("Stretch art index unavailable; master art retained"); }
    }
    HMODULE module=GetModuleHandleW(L"GFX.dll");if(!module)return false;
    length=GetModuleFileNameW(module,path,32768);
    if(!length || length>=32768 || !ReadFile(std::wstring(path,length),bytes,8*1024*1024))return false;
    Digest signature{};
    if(!FileHash(bytes,signature) || Hex(signature)!=L"a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386")return false;
    auto* base=reinterpret_cast<unsigned char*>(module);
    const auto* dos=reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    const auto* nt=reinterpret_cast<IMAGE_NT_HEADERS32*>(base+dos->e_lfanew);
    if(nt->OptionalHeader.SizeOfImage<0x3f084+78*4)return false;
    auto** table=reinterpret_cast<void**>(base+0x3f084);
    const int slots[10]={56,57,58,59,70,71,72,73,74,77};
    const uintptr_t rvas[10]={0x1140,0x13e8,0x13c5,0x1078,0x12e4,0x14ce,0x147e,0x13c0,0x130c,0x100f};
    for(int i=0;i<10;++i)if(table[slots[i]]!=base+rvas[i])return false;
    void* observedReplacements[10] = {reinterpret_cast<void*>(&UploadHD), reinterpret_cast<void*>(&ReleaseHD),
        reinterpret_cast<void*>(&DrawHD), reinterpret_cast<void*>(&ColorDrawHD), reinterpret_cast<void*>(&QuadHD),
        reinterpret_cast<void*>(&PolygonHD), reinterpret_cast<void*>(&WrapCacheHD), reinterpret_cast<void*>(&PreloadFlameHD),
        reinterpret_cast<void*>(&ReleaseCacheHD), reinterpret_cast<void*>(&DestroyHD)};
    QqtMemoryPatchObservationV2::WriteGuard observations[10];
    for (size_t i = 0; i < 10; ++i)
        observations[i].Begin(22, table + slots[i], &observedReplacements[i], sizeof(void*));
    DWORD protection=0;
    if(!VirtualProtect(table,78*4,PAGE_READWRITE,&protection))return false;
    originalUpload=reinterpret_cast<Upload>(table[56]);originalRelease=reinterpret_cast<Release>(table[57]);
    originalDraw=reinterpret_cast<Draw>(table[58]);originalColorDraw=reinterpret_cast<ColorDraw>(table[59]);
    originalQuad=reinterpret_cast<Quad>(table[70]);assets.swap(checked);
    stretchAssets.swap(stretch);
    originalPolygon=reinterpret_cast<Polygon>(table[71]);
    originalWrapCache=reinterpret_cast<WrapCache>(table[72]);
    originalPreload=reinterpret_cast<Upload>(table[73]);
    originalReleaseCache=reinterpret_cast<ReleaseCache>(table[74]);
    originalDestroy=reinterpret_cast<Destroy>(table[77]);
    QqtMasterArt::installed.store(allMasters && hasMaster,std::memory_order_release);
    table[56]=reinterpret_cast<void*>(&UploadHD);table[57]=reinterpret_cast<void*>(&ReleaseHD);
    table[58]=reinterpret_cast<void*>(&DrawHD);table[59]=reinterpret_cast<void*>(&ColorDrawHD);
    table[70]=reinterpret_cast<void*>(&QuadHD);
    table[71]=reinterpret_cast<void*>(&PolygonHD);
    table[72]=reinterpret_cast<void*>(&WrapCacheHD);
    table[73]=reinterpret_cast<void*>(&PreloadFlameHD);
    table[74]=reinterpret_cast<void*>(&ReleaseCacheHD);
    table[77]=reinterpret_cast<void*>(&DestroyHD);
    DWORD ignored=0;const BOOL observationRestored = VirtualProtect(table,78*4,protection,&ignored);
    for (auto& observation : observations) observation.Complete(observationRestored != FALSE);
    installed=true;
    try {
        std::vector<QqtHDPixels::Key> jobs;jobs.reserve(assets.size());
        for(const auto& entry:assets)jobs.push_back({entry.second.pixels,entry.second.width,entry.second.height});
        pixelCache.Start(root,std::move(jobs),LoadPixelPlane);
    } catch(const std::bad_alloc&) {
        ScaleLog("HD background preparation unavailable; synchronous HD loading retained");
    }
    ScaleLog("HD image adapter installed: %lu source planes; original logical metadata retained",count);
    return true;
}
[[maybe_unused]] static bool InstallConfigured() {
    wchar_t path[32768]{};
    DWORD length=GetModuleFileNameW(nullptr,path,32768);
    if(!length || length>=32768)return false;
    std::wstring config(path,length);
    const size_t slash=config.find_last_of(L"\\/");if(slash==std::wstring::npos)return false;
    config.resize(slash);config+=L"\\config\\HDUI.ini";
    const bool filters=QqtDisplayOptions::EnabledAtStartup();
    heroFloorLift=filters?std::min(GetPrivateProfileIntW(L"Map",L"hero_floor_lift",0,config.c_str()),30u):0;
    mapPixelEdges=filters && GetPrivateProfileIntW(L"Map",L"pixel_edges",1,config.c_str())==1;
    try { if(Install(!filters))return true; }
    catch(const std::bad_alloc&) { ScaleLog("HD index allocation failed; original images retained"); }
    if(filters)ScaleLog("HD UI requested but unavailable; original images retained");
    return false;
}
} // namespace QqtHD
