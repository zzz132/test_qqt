#pragma once
// Local rendering only. Slot order is shared with appearance_fragment.py.
namespace qqt_appearance {
constexpr unsigned slotCount = 21;
constexpr unsigned allSlots = (1U << slotCount) - 1;
constexpr int physicalSlot[21] = {0,0,1,2,-1,3,-1,4,4,5,6,-1,-1,7,8,10,9,11,12,14,15};
struct Matrix {
    unsigned masks[4] = {allSlots,allSlots,allSlots,allSlots};
    bool visible(bool self, bool forge, unsigned slot) const {
        return slot >= slotCount || (masks[(self ? 0 : 2) + (forge ? 1 : 0)] & (1U << slot));
    }
    // Version 1 exposed only cap/body/back/bubble forge controls. Carry the
    // hidden recipe groups into their newly exposed physical part slots;
    // never re-enable a hidden bit or change either base-appearance column.
    void migrateV1Forge() {
        for (unsigned column : {1U,3U}) {
            unsigned& mask=masks[column];
            if (!(mask & (1U<<0))) mask &= ~((1U<<2)|(1U<<4));
            if (!(mask & (1U<<7))) mask &= ~((1U<<5)|(1U<<6)|(1U<<8));
            if (!(mask & (1U<<10))) mask &= ~(1U<<9);
        }
    }
    void migrate(int mode) {
        for (unsigned i=0;i<4;++i) masks[i] = hidesPlayer(mode,i<2) ? 0 : allSlots;
    }
};
}
static qqt_appearance::Matrix appearanceMatrix;
static bool appearanceMatrixEnabled = false;
static bool appearanceVisible(bool self, bool forge, unsigned slot) {
    return appearanceMatrixEnabled ? appearanceMatrix.visible(self,forge,slot) :
        !qqt_appearance::hidesPlayer(appearance,self);
}
static const wchar_t* appearanceKeys[] = {L"self_base",L"self_forge",L"others_base",L"others_forge"};
static bool saveAppearanceMatrix() {
    if (!settingsPath[0]) return false;
    // One profile write publishes all four columns atomically to readers.
    wchar_t section[256] = {}, *at=section;
    for (unsigned i=0;i<4;++i) {
        int length=swprintf(at,64,L"%ls=%u",appearanceKeys[i],appearanceMatrix.masks[i]);
        if (length<0) return false;
        at+=length+1;
    }
    wcscpy(at,L"version=2");
    return WritePrivateProfileSectionW(L"appearance_matrix",section,settingsPath)!=FALSE;
}
static void loadAppearanceMatrix(int legacy) {
    appearanceMatrix.migrate(legacy);
    const unsigned version=GetPrivateProfileIntW(L"appearance_matrix",L"version",0,settingsPath);
    if (version==1 || version==2) {
        for (unsigned i=0;i<4;++i)
            appearanceMatrix.masks[i]=GetPrivateProfileIntW(L"appearance_matrix",appearanceKeys[i],
                appearanceMatrix.masks[i],settingsPath)&qqt_appearance::allSlots;
    }
    if (version==1) {
        appearanceMatrix.migrateV1Forge();
        // A failed write still applies the corrected view in memory. The next
        // read repeats the idempotent migration; Save reports write failure.
        saveAppearanceMatrix();
    }
    appearanceMatrixEnabled=true;
}
static PyObject* getAppearanceMatrix(PyObject*,PyObject*) {
    return buildValue("(iiii)",appearanceMatrix.masks[0],appearanceMatrix.masks[1],
        appearanceMatrix.masks[2],appearanceMatrix.masks[3]);
}
static PyObject* setAppearanceMatrix(PyObject*,PyObject* args) {
    int values[4];
    if (!parse(args,"iiii",values,values+1,values+2,values+3)) return nullptr;
    if (!supported || !drawInstalled || !bubbleAppearanceInstalled || !appearanceScopesInstalled) return integer(0);
    for (int value:values) if (value<0 || unsigned(value)>qqt_appearance::allSlots) return integer(0);
    const auto previous=appearanceMatrix;
    for (unsigned i=0;i<4;++i) appearanceMatrix.masks[i]=values[i];
    if (!saveAppearanceMatrix()) { appearanceMatrix=previous; return integer(0); }
    appearanceMatrixEnabled=true;
    return integer(1);
}
