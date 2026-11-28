# coding: utf-8
# QQT_RUNTIME_ADMISSION_LOGIC_V1 uiLogin
if not globals().get('qqtAdmissionLoginInstalled', False):
    # This suffix also applies to local UI files without replacing their existing
    # payloads, widgets, saved-login logic or art. Never queue credentials to retry.
    qqtAdmissionLoginWaiting = False
    qqtAdmissionOriginalLoginInit = UI_children_login.__dict__['OnInit']
    qqtAdmissionOriginalLoginClick = UI_children_login.children.loginDlg.children.confirmBtn.__dict__['OnClick']
    qqtAdmissionOriginalLoginDraw = qqtLoginDraw

    def qqtAdmissionLoginStatus(fresh):
        if not qqtNativeFeatures or not hasattr(qqtNativeFeatures, 'runtime_admission'): return 4
        try:
            state = qqtNativeFeatures.runtime_admission(fresh)
            if state in (1, 2, 3, 4): return state
        except Exception:
            pass
        return 4

    def qqtAdmissionLoginNote(state):
        if state == 1: qqtLoginNote('正在检查QQ堂文件和已加载模块，请稍候……')
        elif state == 2: qqtLoginNote('QQ堂文件和模块检查完成，请登录。')
        elif state == 3: qqtLoginNote('QQ堂自身或其已加载模块中检测到受限模块，请使用完整客户端重试。')
        else: qqtLoginNote('运行环境检查未完成，请完整解压客户端后重试。')

    def qqtAdmissionLoginInit():
        global qqtAdmissionLoginWaiting
        qqtAdmissionOriginalLoginInit()
        qqtAdmissionLoginWaiting = True
        qqtAdmissionLoginNote(qqtAdmissionLoginStatus(1))

    def qqtAdmissionLoginClick(this):
        global qqtPendingLogin, qqtAdmissionLoginWaiting
        qqtPendingLogin = None
        state = qqtAdmissionLoginStatus(0)
        if state != 2:
            qqtAdmissionLoginNote(state)
            qqtAdmissionLoginWaiting = True
            if state != 1: qqtAdmissionLoginStatus(1)
            return
        qqtAdmissionLoginWaiting = False
        return qqtAdmissionOriginalLoginClick(this)

    def qqtAdmissionLauncherLogin(account, password):
        global qqtAdmissionLoginWaiting
        # Check and submit in one GUI-thread call. Never populate the
        # credential widgets while a new scan is pending.
        state = qqtAdmissionLoginStatus(0)
        if state != 2:
            qqtAdmissionLoginNote(state)
            qqtAdmissionLoginWaiting = state == 1
            return state
        qqtAdmissionLoginWaiting = False
        player = 'UI.login.loginDlg.player1.'
        try:
            Win_SetText(player + 'id', str(account))
            Win_SetText(player + 'pwd', password)
            if Win_IsChecked('UI.login.loginDlg.showPassword'):
                Win_SetText(player + 'plain', password)
            qqtAdmissionOriginalLoginClick('UI.login.loginDlg.confirmBtn')
        finally:
            Win_SetText(player + 'pwd', '')
            Win_SetText(player + 'plain', '')
        return 2

    def qqtAdmissionLoginDraw():
        global qqtAdmissionLoginWaiting
        qqtAdmissionOriginalLoginDraw()
        if qqtAdmissionLoginWaiting:
            state = qqtAdmissionLoginStatus(0)
            if state != 1:
                qqtAdmissionLoginWaiting = False
                qqtAdmissionLoginNote(state)

    UI_children_login.OnInit = qqtAdmissionLoginInit
    UI_children_login.children.loginDlg.children.confirmBtn.OnClick = qqtAdmissionLoginClick
    qqtLoginDraw = qqtAdmissionLoginDraw
    import __builtin__
    __builtin__.qqtAdmissionLauncherLogin = qqtAdmissionLauncherLogin
    qqtAdmissionLoginInstalled = True
