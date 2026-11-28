#pragma once
static PyObject* matchStartPoll(PyObject*,PyObject* args) {
    int inGame=0;if(!parse(args,"i",&inGame))return nullptr;
    if(!supported||!practiceInstalled||!QqtMatchStart::installed)return buildValue("s","");
    const auto text=QqtMatchStart::Poll(field<void*>(clientLayer(),0x7d4),inGame!=0);
    return buildValue("s",text.c_str());
}
static PyObject* matchStartReady(PyObject*,PyObject*) { return integer(supported&&practiceInstalled&&QqtMatchStart::installed); }
static PyObject* matchStartReset(PyObject*,PyObject*) {
    QqtMatchStart::Reset();
    qqt_activity_pickups::resetPetEggs();
    return integer(1);
}
#define QQT_MATCH_START_METHODS \
    {"match_start_ready",matchStartReady,1,"Require both scene pause and duplicate-begin guards before opting in."}, \
    {"match_start_reset",matchStartReset,1,"Discard scene confirmation scope at account navigation."}, \
    {"match_start_poll",matchStartPoll,1,"Confirm actual native scene construction before starting play."},
