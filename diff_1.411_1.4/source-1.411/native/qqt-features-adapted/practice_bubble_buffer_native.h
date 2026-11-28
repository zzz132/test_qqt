#pragma once
#include "practice_bubble_correction.h"
// Keep old shipped Python APIs inert; the new explicit button has its own API.
static PyObject* practiceBubbleBufferPermitPy(PyObject*, PyObject* args) {
    int ignored=0;if(!parse(args,"i",&ignored))return nullptr;return integer(0);
}
static PyObject* practiceBubbleBufferStatusPy(PyObject*, PyObject*) {
    return buildValue("(iiiiiiiiiiiiiiii)",0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0);
}
static qqt_practice_bubble_correction::State practiceBubbleCorrectionState;
static bool practiceMp4EditFocusNative();
static void practiceBubbleCorrectionReset(){practiceBubbleCorrectionState.reset();}
static bool practiceBubbleCorrectionAllowed(){
    if(!practiceBubblePositionCorrection || !supported || !practiceInstalled ||
       !practiceAdventure || !inPractice() || practice_checkpoint::g_watchOnly ||
       practice_checkpoint::phase()!=practice_checkpoint::Phase::Idle)return false;
    DWORD pid=0;GetWindowThreadProcessId(GetForegroundWindow(),&pid);
    if(pid!=GetCurrentProcessId() || practiceMp4EditFocusNative())return false;
    void* game=field<void*>(clientLayer(),0x7d4);
    if(!game || game!=activeConstructedGame || !practiceSceneGeneration || field<int>(game,8)!=1)return false;
    void* player=field<void*>(game,0x4b34);
    void* stats=player?field<void*>(player,0x400):nullptr;
    return stats && (field<int>(stats,0xe0)^0x1234)>0;
}
// Same byte-pinned action-5 release. Live calls only serve a due explicit
// correction; replay calls only rearm an already-recorded final pulse.
static void practiceNativeBubbleRearm(void* manager){
    if(!manager ||
       std::memcmp(reinterpret_cast<const void*>(QqtItemKeys::pressAddress),QqtItemKeys::pressCode,sizeof(QqtItemKeys::pressCode)) ||
       std::memcmp(reinterpret_cast<const void*>(QqtItemKeys::releaseAddress),QqtItemKeys::releaseCode,sizeof(QqtItemKeys::releaseCode)))return;
    using Action=void(__thiscall*)(void*,int);
    reinterpret_cast<Action>(QqtItemKeys::releaseAddress)(manager,5);
}
static void practiceReplayBubbleRearm(void* manager){practiceNativeBubbleRearm(manager);}
