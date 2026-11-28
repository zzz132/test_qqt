# coding: utf-8
import time as qqtMatchStartTime
qqtMatchStartNext = 0
qqtMatchStartHelloNext = 0
qqtPetEggsHelloNext = 0
qqtMatchStartAccount = 0
qqtMatchStartCancelled = ''

def qqtMatchStartPump():
    global qqtMatchStartNext, qqtMatchStartHelloNext, qqtMatchStartAccount, qqtMatchStartCancelled, qqtPetEggsHelloNext
    native = globals().get('qqtNativeFeatures')
    if not native or not hasattr(native, 'match_start_poll'): return
    account, screen = long(GetLocalUin()), Win_GetCurScreen()
    if screen != 'game': Win_ShowWidget('UI.qqtMatchStartStatus', 0)
    if account != qqtMatchStartAccount or screen in ('login', 'logo', 'selSect'):
        if hasattr(native, 'match_start_reset'): native.match_start_reset()
        qqtMatchStartAccount = account
        qqtMatchStartNext, qqtMatchStartHelloNext, qqtPetEggsHelloNext = 0, 0, 0
        qqtMatchStartCancelled = ''
    if not account or screen not in ('selRoom', 'room', 'game'): return
    now = qqtMatchStartTime.clock()
    if now >= qqtPetEggsHelloNext and hasattr(native, 'pet_eggs_ready') and native.pet_eggs_ready():
        if qqtSendFeatureCommand(int(screen != 'selRoom'), '/qqt activities pet-eggs-v1', account):
            qqtPetEggsHelloNext = now + 10
    if not hasattr(native, 'match_start_ready') or not native.match_start_ready(): return
    if now >= qqtMatchStartHelloNext:
        if qqtSendFeatureCommand(int(screen != 'selRoom'), '/qqt match-start hello', account): qqtMatchStartHelloNext = now + 10
    if now < qqtMatchStartNext: return
    qqtMatchStartNext = now + 0.5
    command = native.match_start_poll(int(screen == 'game'))
    Win_ShowWidget('UI.qqtMatchStartStatus', bool(command and screen == 'game' and not command.startswith('cancel ')))
    if command.startswith('cancel '):
        if screen == 'game' and qqtMatchStartCancelled != command:
            qqtMatchStartCancelled = command
            Quit()
    elif command:
        qqtMatchStartCancelled = ''
        qqtSendFeatureCommand(int(screen != 'selRoom'), command, account)
    else:
        qqtMatchStartCancelled = ''

class QQTMatchStartPump(TStatic):
    rect = (0, 0, 1, 1)
    def OnDraw(): qqtMatchStartPump()
UI.children.qqtMatchStartPump = QQTMatchStartPump

class QQTMatchStartStatus(TLabel):
    rect = (24, 48, 552, 24)
    visible = 0
    initlayer = 9999
    textsize = 14
    textstyle = dt_center
    caption = '正在等待其他玩家进入对局……'
    drawcolor = (255, 235, 80, 255)
    textEdgeType = 1
UI.children.qqtMatchStartStatus = QQTMatchStartStatus
