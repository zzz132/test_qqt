# coding: utf-8
# QQT_RUNTIME_ADMISSION_LOGIC_V1 uiMain
if not globals().get('qqtAdmissionMainInstalled', False):
    def qqtAdmissionStatus(fresh):
        try:
            import qqtfeatures
            state = qqtfeatures.runtime_admission(int(bool(fresh)))
            if state in (1, 2, 3, 4): return state
        except Exception:
            pass
        return 4

    qqtAdmissionOriginalMainInit = getattr(UI, 'OnInit', None)
    qqtAdmissionOriginalMainInit = getattr(qqtAdmissionOriginalMainInit, 'im_func', qqtAdmissionOriginalMainInit)

    def qqtAdmissionMainInit():
        if qqtAdmissionOriginalMainInit: qqtAdmissionOriginalMainInit()
        # Login retains its strict pending/denied/incomplete gate. No timer,
        # overlay, game-entry check or in-game memory monitoring is installed.
        qqtAdmissionStatus(1)

    UI.OnInit = qqtAdmissionMainInit
    qqtAdmissionMainInstalled = True
