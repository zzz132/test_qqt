# coding: utf-8
# QQT_LEGACY_SPECTATOR_DRAFT_GUARD_V1
# Compatibility append for the released c503 spectator fragment and its older
# native sender. Current paired clients use feature_command_preserve_chat.
# Do not add this append to the normal feature UI composition.
qqtLegacySpectatorCommand = qqtScreenCommand

def qqtScreenCommand(command):
    scene = Win_GetCurScreen()
    account = long(GetLocalUin())
    path = None
    if scene == 'selRoom':
        path = 'UI.selRoom.chatArea.chatEdit'
    elif scene == 'room':
        path = 'UI.room.chatArea.chatEdit'
    draft = None
    if path:
        draft = Win_GetText(path)
    try:
        return qqtLegacySpectatorCommand(command)
    finally:
        # The synchronous legacy route reset can clear this native edit. Never
        # restore an old account's draft after a logout or a scene transition.
        if path and Win_GetCurScreen() == scene and long(GetLocalUin()) == account:
            if Win_GetText(path) != draft:
                Win_SetText(path, draft)
