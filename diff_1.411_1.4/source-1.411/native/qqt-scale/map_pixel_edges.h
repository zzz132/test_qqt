#pragma once
#include <cstdint>
#include <cstring>
#include <vector>

// Scale3x's original-colour neighbour selection, with the entire outer pixel
// row and every transparency boundary locked to their original 3x blocks.
// Reference: https://www.scale2x.it/algorithm.html (Scale3x).
static void BuildMapPixelEdges3x(const unsigned char* source,const unsigned char* alpha,
    unsigned width,unsigned height,unsigned stride,std::vector<unsigned char>& pixels,
    std::vector<unsigned char>& coverage) {
    const unsigned outputWidth=width*3,outputStride=(outputWidth*2+7)&~7u;
    pixels.resize(size_t(outputStride)*height*3);
    coverage.resize(size_t(outputStride/2)*height*3);
    auto rgb=[&](unsigned x,unsigned y) {
        uint16_t value=0;std::memcpy(&value,source+size_t(y)*stride+x*2,2);return value;
    };
    auto opacity=[&](unsigned x,unsigned y) { return alpha[size_t(y)*(stride/2)+x]; };
    for(unsigned y=0;y<height;++y)for(unsigned x=0;x<width;++x) {
        const uint16_t e=rgb(x,y);uint16_t output[9]={e,e,e,e,e,e,e,e,e};
        bool interior=x>0 && y>0 && x+1<width && y+1<height;
        if(interior)for(unsigned ny=y-1;ny<=y+1;++ny)for(unsigned nx=x-1;nx<=x+1;++nx)
            if(opacity(nx,ny)!=32)interior=false;
        if(interior) {
            const uint16_t a=rgb(x-1,y-1),b=rgb(x,y-1),c=rgb(x+1,y-1),
                d=rgb(x-1,y),f=rgb(x+1,y),g=rgb(x-1,y+1),h=rgb(x,y+1),i=rgb(x+1,y+1);
            if(b!=h && d!=f) {
                output[0]=d==b?d:e;
                output[1]=((d==b && e!=c) || (b==f && e!=a))?b:e;
                output[2]=b==f?f:e;
                output[3]=((d==b && e!=g) || (d==h && e!=a))?d:e;
                output[5]=((b==f && e!=i) || (h==f && e!=c))?f:e;
                output[6]=d==h?d:e;
                output[7]=((d==h && e!=i) || (h==f && e!=g))?h:e;
                output[8]=h==f?f:e;
            }
        }
        for(unsigned oy=0;oy<3;++oy)for(unsigned ox=0;ox<3;++ox) {
            const size_t row=size_t(y*3+oy);
            std::memcpy(pixels.data()+row*outputStride+(x*3+ox)*2,&output[oy*3+ox],2);
            coverage[row*(outputStride/2)+x*3+ox]=opacity(x,y);
        }
    }
}
