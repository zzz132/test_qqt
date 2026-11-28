#define QQT_CORNER_ENTRY_TEST
#include "peer_nopath_corner_recovery_test.cpp"

int main() {
    begin("host intent cannot spend an old native corner",919,79);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(919*real_turn::Q,79*real_turn::Q);
    obstacle[1][23]=true;
    scriptStepX=2;scriptStepY=2;
    unsigned now=1000;ticks(now,1,32);
    auto& a=cursor();
    need(a.nativePending && a.nativeProved,"fixture must have a proved second leg before intent");
    const int x=a.x,y=a.y;
    a.intentActive=1;
    real_turn::advanceAutonomy(a,1033,true);
    need(!a.nativePending && !a.nativeProved,"host intent retained a native proof");
    need(a.x==x && a.y==y,"corner-only consumed optional host route");
    a.intentActive=0;
    real_turn::advanceAutonomy(a,1034,true);
    need(a.x==x && a.y==y,"expired intent revived an old native goal");
    std::printf("native corner intent handoff checks=%u failures=%u\n",checks,failures);
    return failures?1:0;
}
