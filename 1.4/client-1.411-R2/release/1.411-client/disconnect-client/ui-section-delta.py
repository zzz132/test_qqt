# coding: utf-8
# Append to the exact installed uiSelSect bytecode; preserve its v3 login and
# native explicit-leave lifecycle instead of rebuilding historical UI source.
qqtDisconnectOriginalSectionLogin = getattr(Channel.__dict__['login'],
    '_qqtDisconnectOriginal', Channel.__dict__['login'])

def qqtDisconnectSectionLogin(this, account, channel, area, section):
    native = globals().get('qqtNativeFeatures')
    begin = native and getattr(native, 'disconnect_begin', None)
    if not begin or not begin(long(account)):
        Win_ShowMsgBox('连接确认组件尚未就绪，请退出后重新启动QQ堂。',
                       'QQ堂启动器', 3, 'UI.SysMsgbox', -1)
        return None
    return qqtDisconnectOriginalSectionLogin(this, account, channel, area, section)

qqtDisconnectSectionLogin._qqtDisconnectOriginal = qqtDisconnectOriginalSectionLogin
qqtDisconnectSectionLogin.qqtSectionLoginV3 = 1
Channel.login = qqtDisconnectSectionLogin

qqtDisconnectOriginalLogout = getattr(LogoutSection, '_qqtDisconnectOriginal', LogoutSection)
def qqtDisconnectExplicitLogout(*args):
    native = globals().get('qqtNativeFeatures')
    cancel = native and getattr(native, 'disconnect_cancel', None)
    if cancel:
        cancel()
    return qqtDisconnectOriginalLogout(*args)
qqtDisconnectExplicitLogout._qqtDisconnectOriginal = qqtDisconnectOriginalLogout
LogoutSection = qqtDisconnectExplicitLogout
