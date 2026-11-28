#pragma once
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>
#include <vector>

namespace QqtNativeDetail {
constexpr int NativeWidth = 800;
constexpr int MaxChange = 16;
struct Coefficients {
    std::uint8_t gain[256][256]{};
    std::uint8_t extension[256]{};
    std::uint8_t channel[2 * MaxChange + 1][256]{};
    Coefficients() {
        for (int delta = -MaxChange; delta <= MaxChange; ++delta)
            for (int c = 0; c < 256; ++c)
                channel[delta + MaxChange][c] = static_cast<std::uint8_t>(
                    c == 0 || c == 255 ? c : std::clamp(c + delta, 1, 254));
        for (int span = 0; span < 256; ++span) {
            extension[span] = static_cast<std::uint8_t>(std::clamp((span - 8) / 8, 0, 6));
            const int weight = std::clamp(((214 - span) * 256 + 76) / 152, 0, 256);
            for (int distance = 2; distance < 256; ++distance)
                gain[span][distance] = static_cast<std::uint8_t>(
                    (std::min)(MaxChange, ((distance - 1) * weight * 115 + 12800) / 25600));
        }
    }
};

struct LumaRow {
    std::array<std::uint8_t, NativeWidth> light, low, high;
    void Load(const DWORD* pixels, int first, int last) {
        for (int x = first-1; x <= last; ++x) {
            const DWORD p = pixels[x];
            light[x] = static_cast<std::uint8_t>((77 * ((p >> 16) & 255) +
                            150 * ((p >> 8) & 255) + 29 * (p & 255) + 128) >> 8);
        }
        for (int x = first; x < last; ++x) {
            low[x] = (std::min)(light[x], (std::min)(light[x-1], light[x+1]));
            high[x] = (std::max)(light[x], (std::max)(light[x-1], light[x+1]));
        }
    }
};

// Refresh both the original colour and the radius-one filter within this half-open rectangle.
inline void ApplyRegion(const DWORD* source, DWORD* output, int width, int height,
                        int x0, int y0, int x1, int y1) {
    if (x0 == 0 && x1 == width) {
        const size_t offset = size_t(y0) * width;
        std::memcpy(output+offset, source+offset, size_t(y1-y0)*width*sizeof(DWORD));
    } else {
        for (int y=y0; y<y1; ++y) {
            const size_t offset = size_t(y)*width+x0;
            std::memcpy(output+offset, source+offset, size_t(x1-x0)*sizeof(DWORD));
        }
    }
    if (width > NativeWidth) return;
    x0 = (std::max)(x0,1); x1 = (std::min)(x1,width-1);
    y0 = (std::max)(y0,1); y1 = (std::min)(y1,height-1);
    if (x0>=x1 || y0>=y1) return;
    static const Coefficients tables;
    LumaRow rows[3];
    rows[(y0-1)%3].Load(source+size_t(y0-1)*width,x0,x1);
    rows[y0%3].Load(source+size_t(y0)*width,x0,x1);
    for (int y=y0; y<y1; ++y) {
        const size_t offset = size_t(y) * width;
        auto& bottom = rows[(y+1)%3];
        bottom.Load(source+offset+width,x0,x1);
        const auto& top = rows[(y-1)%3];
        const auto& mid = rows[y%3];
        for (int x = x0; x < x1; ++x) {
            const int center = mid.light[x];
            const int average = (top.light[x]+mid.light[x-1]+mid.light[x+1]+bottom.light[x]+2)/4;
            const int detail = center-average;
            const int low = (std::min)(mid.low[x], (std::min)(top.low[x],bottom.low[x]));
            const int high = (std::max)(mid.high[x], (std::max)(top.high[x],bottom.high[x]));
            const int span = high-low;
            const int magnitude = tables.gain[span][detail < 0 ? -detail : detail];
            if (!magnitude) continue;
            const int extension = tables.extension[span];
            const int delta = std::clamp(detail < 0 ? -magnitude : magnitude,
                                         low-center-extension,high-center+extension);
            const auto& adjust = tables.channel[delta+MaxChange];
            const DWORD p = source[offset+x];
            output[offset+x] = (p & 0xff000000u) | (DWORD(adjust[(p>>16)&255])<<16) |
                               (DWORD(adjust[(p>>8)&255])<<8) | DWORD(adjust[p&255]);
        }
    }
}

inline void Apply(const DWORD* source, DWORD* output, int width, int height) {
    if (!source || !output || source == output || width <= 0 || height <= 0) return;
    ApplyRegion(source,output,width,height,0,0,width,height);
}

class FrameCache {
    static constexpr int Height = 600, TileWidth = 32, TileHeight = 16;
    static constexpr int Cols = NativeWidth/TileWidth, Bands = (Height+TileHeight-1)/TileHeight;
    static constexpr size_t Count = size_t(NativeWidth)*Height;
    using TileMasks = std::array<std::uint32_t,Bands>;
    std::vector<DWORD> previous_, output_;
    bool valid_ = false;
    using Areas = std::array<RECT,3>;
    Areas visible_{}, drawn_{};
    static bool Nonempty(const RECT& r) { return r.right>r.left && r.bottom>r.top; }
    static bool EqualArea(const RECT& a,const RECT& b) {
        return a.left==b.left && a.top==b.top && a.right==b.right && a.bottom==b.bottom;
    }
    static bool EqualPixels(const DWORD* a,const DWORD* b,const RECT& r) {
        for(LONG y=r.top;y<r.bottom;++y) {
            const auto i=size_t(y)*NativeWidth+r.left;
            if(std::memcmp(a+i,b+i,size_t(r.right-r.left)*sizeof(DWORD)))return false;
        }
        return true;
    }

    bool FindSparseChanges(const DWORD* raw, TileMasks& masks) const {
        constexpr unsigned Full = (1u<<Cols)-1u;
        int changed=0;
        for (int band=0; band<Bands; ++band) {
            unsigned mask=0;
            const int startY=band*TileHeight, endY=(std::min)(startY+TileHeight,Height);
            for (int y=startY; y<endY && mask!=Full; ++y) {
                const DWORD* a=raw+size_t(y)*NativeWidth;
                const DWORD* b=previous_.data()+size_t(y)*NativeWidth;
                if (std::memcmp(a,b,NativeWidth*sizeof(DWORD))==0) continue;
                for (int col=0; col<Cols; ++col) {
                    const unsigned bit=1u<<col;
                    if ((mask&bit) || std::memcmp(a+col*TileWidth,b+col*TileWidth,TileWidth*sizeof(DWORD))==0) continue;
                    mask|=bit;
                    if (++changed>Cols*Bands/3) return false;
                }
            }
            masks[band]=mask;
        }
        return true;
    }
    void UpdateTiles(const DWORD* input,const TileMasks& masks) {
        for (int band=0; band<Bands; ++band) {
            const unsigned mask=masks[band];
            for (int col=0; col<Cols;) {
                if (!(mask&(1u<<col))) { ++col; continue; }
                const int first=col;
                while (col<Cols && (mask&(1u<<col))) ++col;
                ApplyRegion(input,output_.data(),NativeWidth,Height,
                    (std::max)(first*TileWidth-1,0), (std::max)(band*TileHeight-1,0),
                    (std::min)(col*TileWidth+1,NativeWidth), (std::min)((band+1)*TileHeight+1,Height));
            }
        }
    }
public:
    void Reset() { valid_=false; previous_.clear(); output_.clear(); visible_={}; drawn_={}; }
    void ProtectRoomTab(unsigned slot,const RECT& rect) {
        if(slot<1 || slot>drawn_.size())return;
        const RECT clipped{(std::max)(0L,rect.left),(std::max)(0L,rect.top),
                           (std::min)(LONG(NativeWidth),rect.right),(std::min)(LONG(Height),rect.bottom)};
        if(Nonempty(clipped))drawn_[slot-1]=clipped;
    }
    const DWORD* Update(const DWORD* input) {
        if (!input) return nullptr;
        auto next=drawn_; drawn_={};
        const bool same=valid_ && std::memcmp(input,previous_.data(),Count*sizeof(DWORD))==0;
        bool moved=false;
        for(size_t i=0;i<next.size();++i) {
            const RECT& last=visible_[i];
            // A retained UI frame can be presented again without redrawing the tabs.
            if(!Nonempty(next[i]) && valid_ && Nonempty(last) &&
               (same || EqualPixels(input,previous_.data(),last)))next[i]=last;
            moved|=!EqualArea(next[i],last);
        }
        if(same && !moved)return output_.data();
        previous_.resize(Count); output_.resize(Count);
        if(!same) {
            TileMasks changes{};
            if (valid_ && FindSparseChanges(input,changes)) UpdateTiles(input,changes);
            else Apply(input,output_.data(),NativeWidth,Height);
        }
        for(size_t i=0;i<next.size();++i) {
            const RECT& last=visible_[i];
            if(Nonempty(last) && !EqualArea(last,next[i]))
                ApplyRegion(input,output_.data(),NativeWidth,Height,last.left,last.top,last.right,last.bottom);
        }
        for(const RECT& r:next) if(Nonempty(r)) for(LONG y=r.top;y<r.bottom;++y) {
            const auto i=size_t(y)*NativeWidth+r.left;
            std::memcpy(output_.data()+i,input+i,size_t(r.right-r.left)*sizeof(DWORD));
        }
        visible_=next;
        if(!same)std::memcpy(previous_.data(),input,Count*sizeof(DWORD));
        valid_=true;
        return output_.data();
    }
};
}
