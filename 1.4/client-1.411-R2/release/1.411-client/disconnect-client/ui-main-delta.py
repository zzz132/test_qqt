# coding: utf-8
qqtDisconnectOriginalTick = getattr(qqtAdventureStateTick,
    '_qqtDisconnectOriginal', qqtAdventureStateTick)
qqtDisconnectRegisterElapsed = 0

def qqtDisconnectConfirmationTick(elapsed):
    global qqtDisconnectRegisterElapsed
    if Win_GetCurScreen() not in ('selRoom', 'room', 'game'):
        qqtDisconnectRegisterElapsed = 0
    else:
        qqtDisconnectRegisterElapsed += max(0, min(250, elapsed))
        if qqtDisconnectRegisterElapsed >= 1000:
            qqtDisconnectRegisterElapsed = 0
            native = globals().get('qqtNativeFeatures')
            ready = native and getattr(native, 'disconnect_ready', None)
            if ready:
                command = ready()
                if command:
                    qqtSendFeatureCommand(int(Win_GetCurScreen() != 'selRoom'),
                                          command, long(GetLocalUin()))
    return qqtDisconnectOriginalTick(elapsed)

qqtDisconnectConfirmationTick._qqtDisconnectOriginal = qqtDisconnectOriginalTick
qqtAdventureStateTick = qqtDisconnectConfirmationTick
