# coding: utf-8
# The retail horn mode disables the VIP picker and resets it to normal faces.
# Retain its quota, input length and send routing; only restore the picker.
def qqtFacePickerScreen():
    screen = Win_GetCurScreen()
    if screen in ('room', 'selRoom'): return 'UI.' + screen + '.chatArea'
    return ''

def qqtRefreshFacePicker():
    path = qqtFacePickerScreen()
    if not path: return
    image = 'object/ui/chat/btn_facemember.img'
    page, count = facePage, facePageNum
    if isMemberFace:
        image = 'object/ui/chat/btn_facenormal.img'
        page, count = memberFacePage, memberFacePageNum
    Win_SetImg(path + '.faceBtn.faceDlg.choose', image)
    if Win_GetCurScreen() == 'room':
        setRoomFacePage(page, count)
    else:
        setFacePage(page, count)

def ChangeChatMode(newMode, qqtPreviousMode=ChangeChatMode):
    global isMemberFace
    previous = isMemberFace
    result = qqtPreviousMode(newMode)
    path = qqtFacePickerScreen()
    if path:
        isMemberFace = previous
        Win_EnableWidget(path + '.faceBtn.faceDlg.choose', 1)
        qqtRefreshFacePicker()
    return result

def qqtChooseChatFaces(this):
    global isMemberFace
    isMemberFace = not isMemberFace
    qqtRefreshFacePicker()
    PlaySound(soundUI, 1)
    path = qqtFacePickerScreen()
    if path: Win_SetFocus(path + '.chatEdit')

for qqtFaceScreenName in ('UI_children_room', 'UI_children_selRoom'):
    qqtFaceScreen = globals().get(qqtFaceScreenName)
    if qqtFaceScreen:
        qqtFaceScreen.children.chatArea.children.faceBtn.children.faceDlg.children.choose.OnClick = qqtChooseChatFaces

# A MULTIEDIT parses both /mNN VIP faces and ordinary face codes, as in lobby.
qqtFaceRoom = globals().get('UI_children_room')
if qqtFaceRoom:
    qqtFaceRoomWords = qqtFaceRoom.children.chatArea.children.chatPanel.children.speaker0.children.words
    qqtFaceRoomWords.type = 'MULTIEDIT'
    qqtFaceRoomWords.rowspace = 0
    qqtFaceRoomWords.maxline = 1
