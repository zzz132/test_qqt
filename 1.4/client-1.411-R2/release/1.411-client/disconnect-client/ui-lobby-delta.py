# coding: utf-8

qqtDisconnectOriginalLogout = getattr(LogoutSection, '_qqtDisconnectOriginal', LogoutSection)
def qqtDisconnectExplicitLogout(*args):
    native = globals().get('qqtNativeFeatures')
    cancel = native and getattr(native, 'disconnect_cancel', None)
    if cancel:
        cancel()
    return qqtDisconnectOriginalLogout(*args)
qqtDisconnectExplicitLogout._qqtDisconnectOriginal = qqtDisconnectOriginalLogout
LogoutSection = qqtDisconnectExplicitLogout
