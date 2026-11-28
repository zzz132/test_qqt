// Root-only future build; complete native fixture and original ABI gates.
#define main OldAnchorMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main
#include "original-geometry-functions.inc"
#include "frame-chord-cases.inc"
#include "closed-boundary-cases.inc"
int main(int argc,char** argv) {
    static_assert(sizeof(void*)==4,"requires unchanged x86 fixture layout");
    static_assert(sizeof(real_turn::State)<=0x10000,"unchanged State ABI budget");
    const char* mode=argc>1?argv[1]:"boundary";
    if(!std::strcmp(mode,"boundary")) runClosedBoundaryCases();
    else if(!std::strcmp(mode,"open")) openBoundaryProgress();
    else return 2;
    std::fprintf(stderr,"M03_C_CLOSED_BOUNDARY_OWNED_X86 mode=%s checks=%u failures=%u; NOT native gameplay\n",mode,checks,failures);
    return failures?44:0;
}
