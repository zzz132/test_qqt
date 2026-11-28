// This facade also exercises the actual no-queue advance callsite. The
// production observation wrapper and Client callee still execute unchanged.
#include "secondary-single-observation-native.cpp"
QQT_FIXTURE_EXPORT void __thiscall ReplayPlain(uintptr_t controller,int elapsed) {
    real_turn::advanceRemoteOnly(controller,elapsed);
}
