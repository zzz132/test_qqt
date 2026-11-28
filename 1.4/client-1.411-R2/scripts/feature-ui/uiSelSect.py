# coding: utf-8
# QQT_FEATURE_UI_V1

# Python 2.3: leaving the lobby owns native teardown. Entering it must not
# invoke LogoutSection again before the original login request.
def qqtInstallSectionLogin(channelClass):
    current = channelClass.__dict__['login']
    if getattr(current, 'qqtSectionLoginV3', 0):
        return current
    if (getattr(current, 'qqtSectionLoginV2', 0) or
        getattr(current, '__name__', '') == 'qqtCleanSectionLogin'):
        raise RuntimeError('section login requires a fresh client')
    original = current
    busy = [0]
    def login(this, account, channel, area, section):
        global chIdx, areaIdx
        if busy[0]:
            return None
        busy[0] = 1
        try:
            qqtAdventureProgressByUin.clear()
            globals().get('qqtAdventureTierByUin', {}).clear()
            chIdx, areaIdx = channel, area
            native = globals().get('qqtNativeFeatures')
            begin = native and getattr(native, 'disconnect_begin', None)
            if not begin or not begin(long(account)):
                raise RuntimeError('section confirmation bridge unavailable')
            return original(this, account, channel, area, section)
        finally:
            busy[0] = 0
    login.qqtSectionLoginV3 = 1
    channelClass.login = login
    return login

qqtInstallSectionLogin(Channel)

def qqtLauncherSectionReady(account):
    if Win_GetCurScreen() != 'selSect' or not uin: return 1
    if uin != account: return 3
    if chIdx < 0 or areaIdx < 0: return 1
    if Win_IsVisible('UI.selSect.selServerDlg'):
        if not fetch_ZoneNames() or Channel().getAreaCnt(chIdx) != 1: return 1
        doUI('UI.selSect.selServerDlg.confirm', 'OnClick')
        return 1
    channel = Channel()
    if channel.getSectCnt(chIdx, areaIdx) != 1: return 1
    name = channel.getInfo(0, 1).name
    row = 'UI.selSect.sect1'
    if not name: return 1
    if Win_GetText(row + '.name') != name:
        Win_SetScrollPos('UI.selSect.scroll', 0)
        doUI('UI.selSect.scroll', 'OnPosChange')
        return 1
    return 2

import __builtin__
__builtin__.qqtLauncherSectionReady = qqtLauncherSectionReady
