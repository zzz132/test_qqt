// Root-only future build. No Windows executable is produced by this author.
// Original geometry function bodies/assertions are included byte-for-byte.
// The complete raw original remains a separate Root build/run target.
#define main OldAnchorMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main
#include "original-geometry-functions.inc"
#include "frame-chord-cases.inc"
int main(int argc,char** argv) {
    static_assert(sizeof(void*)==4,"requires unchanged x86 fixture layout");
    static_assert(sizeof(real_turn::State)<=0x10000,"unchanged State ABI budget");
    const char* mode=argc>1?argv[1]:"chord";
    if(!std::strcmp(mode,"vector")) originalVectorCap();
    else if(!std::strcmp(mode,"chord")) wholeFrameChord();
    else if(!std::strcmp(mode,"progress")) runNewGeometryCases();
    else {std::fprintf(stderr,"unknown geometry mode\n");return 2;}
    std::fprintf(stderr,"M03_C_OWNED_X86 mode=%s checks=%u failures=%u; controlled core states, NOT native gameplay\n",mode,checks,failures);
    return failures?44:0;
}
