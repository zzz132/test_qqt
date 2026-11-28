#include "native_size_clarity_policy.h"
#include <cstdio>
#include <cstdlib>
#include <initializer_list>
static unsigned checks=0;
static void need(bool value,const char* message) {
    ++checks;if (!value) {std::fprintf(stderr,"FAIL %s\n",message);std::exit(1);}
}
int main() {
    const FrameClarityOutput exact{800,600,800,600,true,true,true};
    const ScaleArea full{0,0,800,600};
    need(NativeSizeClarityBypass(exact,800,600,full),"complete physical native-size output bypasses");
    need(!NativeSizeClarityBypass({},800,600,full),"unknown legacy context retains filter");
    for (unsigned variant=0;variant<17;++variant) {
        auto output=exact;auto area=full;unsigned width=800,height=600;
        switch (variant) {
            case 0:output.windowed=false;break;case 1:output.wholeClient=false;break;
            case 2:output.physicalPixels=false;break;
            case 3:output.clientWidth=1200;output.clientHeight=900;break;
            case 4:output.logicalWidth=640;break;case 5:output.logicalHeight=480;break;
            case 6:width=1200;height=900;break;case 7:width=799;break;case 8:height=599;break;
            case 9:area.x=1;break;case 10:area.y=1;break;
            case 11:area.width=799;break;case 12:area.height=599;break;
            case 13:output.clientWidth=1600;output.clientHeight=1200;break;
            case 14:output.clientWidth=0;break;case 15:output.clientHeight=-1;break;
            case 16:area={100,0,800,600};output.clientWidth=1000;break;
        }
        need(!NativeSizeClarityBypass(output,width,height,area),"enlarged/cropped/letterbox/DPI-unknown/reset/invalid dimensions retain filter");
    }
    // A window saved as logical800x600 at150%DPI physically1200x900 must keep
    // the large-window filter. Reported DPI never overrides physical pixels.
    for (int dpi:{96,120,144,192}) {
        auto output=exact;output.clientWidth=800*dpi/96;output.clientHeight=600*dpi/96;
        need(NativeSizeClarityBypass(output,800,600,full)==(dpi==96),"physical client dimensions decide rather than DPI-scaled preference");
    }
    for (int width:{800,973,1200,1590,1600,1920,1000}) {
        const int height=width==1920?1080:width==1000?1000:width*3/4;
        auto output=exact;output.clientWidth=width;output.clientHeight=height;
        const auto area=FitScaleArea(width,height,800,600);
        need(NativeSizeClarityBypass(output,width,height,area)==(width==800&&height==600),"all large and letterboxed native outputs keep existing filter");
    }
    std::printf("PASS %u native-size clarity policy checks; no renderer or timing measurement\n",checks);
}
