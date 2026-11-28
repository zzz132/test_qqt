# coding: utf-8
# QQT_FEATURE_UI_V1
# Minimal native bootstrap, not the removed studio splash. The one-shot
# dispatch lets native UI construction finish before entering the login screen.
def qqtLogoInit():
    Win_ShowWidget(uiGuideBar, 0)
    Win_ShowWidget(uiSocialityDlg, 0)
    Win_ShowWidget(uiMenuDlg, 0)
    NotifyMainWndReady(500)
    Win_Timer('UI.logo.enterLogin', 30)

def qqtLogoNext(this):
    Win_Timer('UI.logo.enterLogin', 0)
    GotoUIScreen('login')

def qqtLogoDenit():
    Win_Timer('UI.logo.enterLogin', 0)

class UI_children_logo:
    type = 'SCREEN'
    rect = (0, 0, 800, 600)
    bkimage = 'object/ui/login/qqt_native_background.img'
    OnInit = qqtLogoInit
    OnDenit = qqtLogoDenit
    class children:
        class enterLogin(TStatic):
            rect = (0, 0, 0, 0)
            OnTimer = qqtLogoNext

UI.children.logo = UI_children_logo
