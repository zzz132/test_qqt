#include "practice_record_keys.h"
#include "practice_restore_mode.h"
#include <cstdio>
#include <cstdlib>

static void expect(bool value,const char* rule) {
    if (!value) { std::fprintf(stderr,"FAIL %s\n",rule); std::exit(1); }
    std::printf("PASS %s\n",rule);
}
int main() {
    using namespace qqt_practice_record_keys;
    Lease lease;
    Press keys;
    permit(lease,1000,true);
    permit(lease,1200,true);
    expect(decide(lease,keys,1200,1)==Action::Start,"1 starts after UI ready");
    expect(decide(lease,keys,1201,1)==Action::None,"holding 1 does not restart");
    expect(decide(lease,keys,1202,0)==Action::None,"release has no action");
    expect(decide(lease,keys,1203,2)==Action::Stop,"2 immediately stops a just-started recording");
    expect(decide(lease,keys,1204,3)==Action::Stop,"held 2 plus newly pressed 1 still prefers stop");
    expect(decide(lease,keys,1205,3)==Action::None,"holding both does not repeat");
    permit(lease,1210,false);
    decide(lease,keys,1211,0);
    expect(decide(lease,keys,1212,1)==Action::None,"editing/revoked permission refuses 1");
    permit(lease,1300,true);
    permit(lease,1500,true);
    expect(decide(lease,keys,1500,1)==Action::None,"a held key does not fire when typing permission returns");
    decide(lease,keys,1501,0);
    expect(decide(lease,keys,1502,3)==Action::Stop,"simultaneous 1 and 2 stop");
    decide(lease,keys,1503,0);
    expect(decide(lease,keys,1900,1)==Action::None,"stalled UI expires permission");
    using namespace qqt_practice_restore_mode;
    State mode;
    expect(mode.current==kFull && !mode.needsSave,"fresh default uses old full saves");
    select(mode,kPosition);
    expect(!restoreAllowed(mode),"switch requires a fresh F5");
    noteSave(mode,kFull);
    expect(!restoreAllowed(mode),"foreign save API cannot unlock selected mode");
    noteSave(mode,kPosition);
    expect(restoreAllowed(mode),"matching position F5 unlocks F9");
    select(mode,kFull);
    expect(!restoreAllowed(mode),"returning to full still requires F5");
    select(mode,kFull);
    expect(!restoreAllowed(mode),"same-mode UI push cannot clear the gate");
    noteSave(mode,kFull);
    expect(restoreAllowed(mode),"matching full F5 unlocks F9");
    reset(mode);
    expect(!restoreAllowed(mode) && mode.lastSaved==kNone,"restart discards current-run save readiness");
    std::puts("RESULT PASS (pure rules only, not game acceptance)");
}
