#pragma once
// Exact retail Core GetObject calling sequence. The returned interface is
// borrowed (the retail begin/end wrappers do not release it), and belongs to
// CSection at interface-0xBF30, not to the Client layer's GAME_BEGIN copy.
#if defined(_MSC_VER)
__declspec(naked) static void* __cdecl practiceSectionInterfaceNative() {
    __asm {
        push ebp
        mov ebp, esp
        sub esp, 4
        mov dword ptr [ebp-4], 0
        mov ecx, dword ptr [0x7faf04]
        mov edx, dword ptr [ecx]
        lea eax, [ebp-4]
        push eax
        push 0x79a908
        push ecx
        call dword ptr [edx+0x14]
        mov eax, dword ptr [ebp-4]
        leave
        ret
    }
}
#else
__attribute__((naked,noinline)) static void* __cdecl practiceSectionInterfaceNative() {
    __asm__ volatile(
        ".intel_syntax noprefix\n"
        "push ebp\nmov ebp,esp\nsub esp,4\nmov dword ptr [ebp-4],0\n"
        "mov ecx,dword ptr [0x7faf04]\nmov edx,dword ptr [ecx]\nlea eax,[ebp-4]\n"
        "push eax\npush 0x79a908\npush ecx\ncall dword ptr [edx+0x14]\n"
        "mov eax,dword ptr [ebp-4]\nleave\nret\n.att_syntax prefix\n");
}
#endif
static qqt_practice_section_role::Snapshot practiceSectionRoleSnapshot{};
static unsigned practiceSectionRoleLastResult=0;
static unsigned practiceSectionRoleVerified=0;
static unsigned char practiceSectionRoleOriginalA=0,practiceSectionRoleOriginalB=0;
static void* practiceSectionObject() {
    if (!supported) return nullptr;
    const uintptr_t core=reinterpret_cast<uintptr_t>(GetModuleHandleW(L"Core.dll"));
    const uintptr_t section=reinterpret_cast<uintptr_t>(GetModuleHandleW(L"QQTSection.dll"));
    void* manager=*reinterpret_cast<void**>(0x7faf04);
    if (!core || !section || !manager ||
        field<uintptr_t>(field<void*>(manager,0),0x14)!=core+0x1177) return nullptr;
    void* object=practiceSectionInterfaceNative();
    if (!object || field<uintptr_t>(object,0)!=section+0x54928 ||
        field<uintptr_t>(reinterpret_cast<void*>(section+0x54928),0x1b4)!=section+0x137f ||
        field<uintptr_t>(reinterpret_cast<void*>(section+0x54928),0x1b0)!=section+0x11e5) return nullptr;
    const uintptr_t address=reinterpret_cast<uintptr_t>(object);
    return address>0xbf30 ? reinterpret_cast<void*>(address-0xbf30) : nullptr;
}
static void practiceSectionRoleSet(void* object,uint32_t id,unsigned char role) {
    const uintptr_t section=reinterpret_cast<uintptr_t>(GetModuleHandleW(L"QQTSection.dll"));
    if (!object || !section) return;
    using Set=void(__thiscall*)(void*,uint32_t,unsigned);
    native<Set>(section+0x24d72)(object,id,static_cast<unsigned>(role));
}
static qqt_practice_section_role::Callbacks practiceSectionRoleCallbacks() {
    qqt_practice_section_role::Callbacks cb{};
    cb.currentSection=&practiceSectionObject;
    cb.inPractice=&inPractice;
    cb.setRole=&practiceSectionRoleSet;
    // CSection is process-owned. Current pointer, slot IDs and the actual
    // practice edge protect this short session; no invented login epoch.
    return cb;
}
static void practiceSectionRoleCapture() {
    const unsigned result=qqt_practice_section_role::BeforeSetup(practiceSectionRoleSnapshot,practiceSectionRoleCallbacks());
    if (result) practiceSectionRoleLastResult=result;
    if (result&qqt_practice_section_role::kCaptured) {
        practiceSectionRoleOriginalA=practiceSectionRoleSnapshot.roleA;
        practiceSectionRoleOriginalB=practiceSectionRoleSnapshot.roleB;
        practiceSectionRoleVerified=0;
    }
}
static void practiceSectionRolePoll(bool active) {
    const auto snapshot=practiceSectionRoleSnapshot;
    const unsigned result=qqt_practice_section_role::Poll(practiceSectionRoleSnapshot,practiceSectionRoleCallbacks(),active);
    if (!result) return;
    practiceSectionRoleLastResult=result;
    void* object=practiceSectionObject();
    if (object!=snapshot.section) return;
    if (result&qqt_practice_section_role::kRestoredA)
        if (field<unsigned char>(object,0x1e6)==snapshot.roleA) practiceSectionRoleVerified|=1;
    if (result&qqt_practice_section_role::kRestoredB)
        if (field<unsigned char>(object,0x25c6)==snapshot.roleB) practiceSectionRoleVerified|=2;
}
static PyObject* practiceSectionRoleStatusPy(PyObject*,PyObject*) {
    void* object=practiceSectionObject();
    return buildValue("(iiiiiiii)",int(practiceSectionRoleSnapshot.armed),int(practiceSectionRoleSnapshot.sawPractice),
        int(practiceSectionRoleOriginalA),int(practiceSectionRoleOriginalB),
        object?int(field<unsigned char>(object,0x1e6)):-1,object?int(field<unsigned char>(object,0x25c6)):-1,
        int(practiceSectionRoleLastResult),int(practiceSectionRoleVerified));
}
