#pragma once
#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <limits>
#include <new>
#include <vector>

namespace QqtMasterArt {
namespace detail {
constexpr int bits=22;
constexpr int unit=1<<bits;
constexpr int half=unit/2;
constexpr uint64_t limitBytes=64u*1024*1024;

inline double Sinc(double t) {
    if(t==0)return 1;
    t*=3.14159265358979323846;
    return std::sin(t)/t;
}

struct Kernel {
    unsigned start,count;
    size_t firstWeight;
};
struct Axis {
    std::vector<Kernel> taps;
    std::vector<int> weights;
    bool Build(unsigned input,unsigned output) {
        const double scale=double(input)/output,radius=3.0*scale;
        const unsigned capacity=unsigned(std::ceil(radius))*2+1;
        std::vector<double> work(capacity);
        taps.reserve(output);
        weights.reserve(size_t(capacity)*output);
        for(unsigned x=0;x<output;++x) {
            const double center=(x+0.5)*scale;
            const int start=std::max(0,int(center-radius+0.5));
            const int stop=std::min(int(input),int(center+radius+0.5));
            const auto count=unsigned(stop-start);
            taps.push_back({unsigned(start),count,weights.size()});
            double sum=0;
            for(unsigned j=0;j<count;++j) {
                const double t=(start+int(j)-center+0.5)/scale;
                work[j]=std::abs(t)<3.0 ? Sinc(t)*Sinc(t/3.0) : 0.0;
                sum+=work[j];
            }
            if(sum==0)return false;
            int64_t magnitude=0;
            for(unsigned j=0;j<count;++j) {
                // Pillow's 8-bit Lanczos path quantizes each signed coefficient.
                const double normalized=work[j]/sum*unit;
                const int quantized=int(normalized+(normalized<0 ? -0.5 : 0.5));
                weights.push_back(quantized);
                magnitude+=std::abs(quantized);
            }
            if(magnitude*255+half>std::numeric_limits<int>::max())return false;
        }
        return true;
    }
};

inline unsigned char Channel(int sum) {
    return static_cast<unsigned char>(std::clamp(sum/unit,0,255));
}
inline void Sample(const Axis& axis,unsigned at,const unsigned char* input,size_t stride,
                   unsigned char* out) {
    const auto& row=axis.taps[at];
    const unsigned char* p=input+size_t(row.start)*stride;
    const int* coefficients=axis.weights.data()+row.firstWeight;
    std::array<int,4> sum{half,half,half,half};
    for(unsigned i=0;i<row.count;++i) {
        for(unsigned c=0;c<4;++c)sum[c]+=coefficients[i]*p[c];
        if(i+1<row.count)p+=stride;
    }
    for(unsigned c=0;c<4;++c)out[c]=Channel(sum[c]);
}
} // namespace detail

// Take verified straight BGRA from a master, and return a tightly packed logical
// plane. Each filter pass rounds once on premultiplied colors, like the art builder.
inline bool Downsample(const unsigned char* bgra,unsigned sw,unsigned sh,unsigned dw,unsigned dh,
                       std::vector<unsigned char>& result) {
    result.clear();
    if(!bgra || !sw || !sh || !dw || !dh || dw>sw || dh>sh || sw>8192 || sh>8192)return false;
    const uint64_t srcBytes=uint64_t(sw)*sh*4, midBytes=uint64_t(dw)*sh*4, dstBytes=uint64_t(dw)*dh*4;
    if(srcBytes>detail::limitBytes || midBytes+dstBytes+sw*4>detail::limitBytes)return false;
    try {
        if(sw==dw && sh==dh){result.assign(bgra,bgra+size_t(srcBytes));return true;}
        detail::Axis horizontal, vertical;
        if(!horizontal.Build(sw,dw) || !vertical.Build(sh,dh))return false;
        std::vector<unsigned char> row(sw*4), intermediate(static_cast<size_t>(midBytes));
        const size_t stride=size_t(dw)*4;
        for(unsigned y=0;y<sh;++y) {
            const auto* source=bgra+size_t(y)*sw*4;
            for(unsigned x=0;x<sw;++x) {
                const unsigned alpha=source[x*4+3];
                for(unsigned c=0;c<3;++c)row[x*4+c]=static_cast<unsigned char>((source[x*4+c]*alpha+127)/255);
                row[x*4+3]=static_cast<unsigned char>(alpha);
            }
            auto* output=intermediate.data()+y*stride;
            for(unsigned x=0;x<dw;++x)detail::Sample(horizontal,x,row.data(),4,output+x*4);
        }
        result.resize(static_cast<size_t>(dstBytes));
        for(unsigned y=0;y<dh;++y)for(unsigned x=0;x<dw;++x) {
            auto* pixel=result.data()+y*stride+x*4;
            detail::Sample(vertical,y,intermediate.data()+x*4,stride,pixel);
            const unsigned alpha=pixel[3];
            if(alpha && alpha!=255) {
                for(unsigned c=0;c<3;++c)pixel[c]=static_cast<unsigned char>(std::min(255u,pixel[c]*255u/alpha));
            }
        }
        return true;
    } catch(const std::bad_alloc&) {
        result.clear();
        return false;
    }
}
}
