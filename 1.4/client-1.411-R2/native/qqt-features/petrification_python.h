#pragma once
static PyObject* petrificationFreeze(PyObject*,PyObject*) {
    void* layer=clientLayer();void* game=supported?field<void*>(layer,0x7d4):nullptr;
    const auto text=QqtPetrificationNative::FreezeReport(layer,game,supported&&petrificationInstalled);
    return buildValue("s",text.c_str());
}
static PyObject* petrificationSlide(PyObject*,PyObject*) {
    void* layer=clientLayer();void* game=supported?field<void*>(layer,0x7d4):nullptr;
    const auto text=QqtPetrificationNative::SlideReport(layer,game,supported&&petrificationInstalled);
    return buildValue("s",text.c_str());
}
static PyObject* petrificationSync(PyObject*,PyObject*) {
    if(!supported||!petrificationInstalled||!QqtPetrificationEvents::installed||!practiceInstalled||!drawInstalled||!bubbleAppearanceInstalled)return buildValue("s","");
    const auto text=QqtPetrification::Sync();return buildValue("s",text.c_str());
}
static PyObject* petrificationView(PyObject*,PyObject*) {
    void* layer=clientLayer();void* game=supported?field<void*>(layer,0x7d4):nullptr;
    const auto text=QqtPetrificationNative::View(layer,game,supported&&petrificationInstalled);
    return buildValue("s",text.c_str());
}
static PyObject* petrificationReset(PyObject*,PyObject*) {
    QqtPetrification::Reset();return integer(1);
}
static PyObject* petrificationTalks(PyObject*,PyObject*) {
 void* layer=clientLayer();void* game=supported?field<void*>(layer,0x7d4):nullptr;
 const auto text=QqtPetrificationEvents::PopTalk(layer,game);return buildValue("s",text.c_str());
}
static PyObject* petrificationDiagnostic(PyObject*,PyObject*) {
 void* layer=clientLayer();void* game=supported?field<void*>(layer,0x7d4):nullptr;
 const auto text=QqtPetrificationEvents::Diagnostic(layer,game);return buildValue("s",text.c_str());
}
#define QQT_PETRIFICATION_METHODS \
    {"petrification_slide",petrificationSlide,1,"Report the target's native slide sample."}, \
    {"petrification_freeze",petrificationFreeze,1,"Report the local target's latched freeze position."}, \
    {"petrification_talks",petrificationTalks,1,"Read one deduplicated native stone-wave speech event."}, \
    {"petrification_diagnostic",petrificationDiagnostic,1,"Read bounded observational counters for this scope."}, \
    {"petrification_sync",petrificationSync,1,"Synchronize the authoritative petrification clock."}, \
    {"petrification_view",petrificationView,1,"Read warning/statue UI on the scene thread."}, \
    {"petrification_reset",petrificationReset,1,"Discard the previous login's petrification scope."},
