# coding: utf-8
# Background movement policy records use the authenticated private control
# channel. No public chat, periodic per-step upload or viewer dependency.
import time as qqtTeamStepsClock

qqtTeamStepAccount = long(0)
qqtTeamStepReady = 0
qqtTeamStepNextReady = 0
qqtTeamStepPending = []
qqtTeamStepScene = ''

def qqtReceiveTeamSteps(message):
    global qqtTeamStepReady, qqtTeamStepPending
    if not message.startswith('QQT_TEAM_STEPS|'):
        return 0
    fields = message.split('|')
    if len(fields) == 3 and fields[1] == 'READY':
        if fields[2].isdigit() and long(fields[2]) == long(GetLocalUin()):
            qqtTeamStepReady = 1
    elif len(fields) == 5 and fields[1] == 'FREEZE':
        nonce, boss, at = fields[2:]
        if len(nonce) != 32 or not boss.isdigit() or not at.isdigit():
            return 1
        if len(boss) > 5 or len(at) > 10 or int(boss) < 20000 or int(boss) > 65535 or long(at) > long('4294967295'):
            return 1
        for c in nonce:
            if c not in '0123456789abcdef':
                return 1
        key = (nonce, int(boss), at)
        for pending in qqtTeamStepPending:
            if pending[0] == key:
                return 1
        if len(qqtTeamStepPending) < 8:
            qqtTeamStepPending.append([key, qqtTeamStepsClock.clock() + 6, 0, 0])
    # ARM already ran in the native authenticated receiver before GAME_BEGIN.
    # Never arm or inject counters from ordinary Python chat callbacks.
    return 1

def qqtTeamStepsPump():
    global qqtTeamStepAccount, qqtTeamStepReady, qqtTeamStepNextReady, qqtTeamStepPending, qqtTeamStepScene
    if not qqtNativeFeatures or not hasattr(qqtNativeFeatures, 'team_steps_ready'):
        return
    if not qqtNativeFeatures.team_steps_ready():
        return
    account = long(GetLocalUin())
    if account != qqtTeamStepAccount:
        qqtTeamStepAccount, qqtTeamStepReady, qqtTeamStepNextReady = account, 0, 0
        qqtTeamStepPending = []
        qqtNativeFeatures.team_steps_reset()
    scene = Win_GetCurScreen()
    if scene != qqtTeamStepScene:
        qqtTeamStepScene = scene
        if scene in ('selRoom', 'room'):
            qqtTeamStepReady, qqtTeamStepNextReady = 0, 0
    if not account or scene not in ('selRoom', 'room', 'game'):
        return
    now = qqtTeamStepsClock.clock()
    inRoom = int(scene != 'selRoom')
    if not qqtTeamStepReady and now >= qqtTeamStepNextReady:
        qqtTeamStepNextReady = now + 5
        qqtSendFeatureCommand(inRoom, '/qqt team-steps ready', account)
    keep = []
    for pending in qqtTeamStepPending:
        key, deadline, sent, nextTry = pending
        if now >= deadline or sent >= 3:
            continue
        if now >= nextTry:
            command = qqtNativeFeatures.team_steps_report(key[0], key[1], key[2])
            if command and qqtSendFeatureCommand(inRoom, command, account):
                pending[2] += 1
                pending[3] = now + 1
            else:
                pending[3] = now + 0.1
        keep.append(pending)
    qqtTeamStepPending = keep
