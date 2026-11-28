# coding: utf-8
# MULTIEDIT parses faces/badges via its caption setter. Unlike RICHEDIT chat
# history, its native text dispatcher ignores the itemtext append channel.
qqtBugleBadgeSlots = [''] * msgcnt
qqtNativeBugleBroadcast = qqtOriginalBroadcast

def qqtSplitBugleBadge(name):
    if not name.startswith('/<level='): return '', name
    end = name.find('>')
    if end < 0: return '', name
    value = name[8:end]
    if not value or len(value) > 10 or value.strip('0123456789'):
        return '', name
    if not qqtStaffBadgePath(long(value)) and qqtAdventureIconLevel(long(value)) < 0:
        return '', name
    return name[:end + 1], name[end + 1:]

def qqtBugleColorText(path, text):
    Win_SetDrawColor(path, broadcastColor[0], broadcastColor[1],
                     broadcastColor[2], broadcastColor[3])
    Win_SetText(path, text)

def qqtSyncBugleText():
    # The retail parent keeps its image, animation and lifetime. Only the
    # MULTIEDIT child owns text, including when InitSpeaker restores a queue
    # on a reused scene. Clear inactive slots before they can reappear.
    screen = Win_GetCurScreen()
    if screen == 'game':
        parent = 'UI.game.broadcastZone.speaker'
        Win_SetText(parent, '')
        text = ''
        if bmsg[0]:
            text = qqtBugleBadgeSlots[0] + namebuf[0] + msgbuf[0]
        qqtBugleColorText(parent + '.words', text)
        return
    if screen not in ('selRoom', 'room'): return
    for index in range(min(msgcnt, len(qqtBugleBadgeSlots))):
        text = ''
        if bmsg[index]:
            text = qqtBugleBadgeSlots[index] + namebuf[index] + msgbuf[index]
        for panel in ('chatPanel', 'kinchatPanel', 'wisperPanel'):
            parent = 'UI.' + screen + '.chatArea.' + panel + '.speaker%d' % index
            if screen == 'room':
                # Keep the native transparent nickname button and its UIN
                # click handlers, but draw the complete line underneath it.
                Win_SetText(parent + '.nameBtn', '')
                x, y, width, height = Win_GetRect(parent, value_channel_winrect)
                Win_SetRect(parent + '.words', value_channel_winrect, x + 12, y + 3, width - 12, height - 3)
                Win_SetRect(parent + '.words', value_channel_clientrect, 0, 0, width - 12, height - 3)
                Win_SetRect(parent + '.words', value_channel_captionrect, 0, 0, width - 12, height - 3)
            qqtBugleColorText(parent + '.words', text)

def qqtBadgeBroadcast(name, uin, msg):
    badge, plainName = qqtSplitBugleBadge(name)
    # Native NotifyBroadcast shifts only through the first free slot.
    for index in range(msgcnt):
        if not bmsg[index] or index == msgcnt - 1: break
    for slot in range(index, 0, -1):
        qqtBugleBadgeSlots[slot] = qqtBugleBadgeSlots[slot - 1]
    qqtBugleBadgeSlots[0] = badge
    result = qqtNativeBugleBroadcast(plainName, uin, msg)
    qqtSyncBugleText()
    return result

qqtNativeInitSpeaker = InitSpeaker
qqtNativeRemoveBugle = NotifyRemoveMsg

def qqtInitSpeaker():
    result = qqtNativeInitSpeaker()
    qqtSyncBugleText()
    return result

def qqtRemoveBugle():
    result = qqtNativeRemoveBugle()
    qqtSyncBugleText()
    return result

InitSpeaker = qqtInitSpeaker
NotifyRemoveMsg = qqtRemoveBugle
qqtOriginalBroadcast = qqtBadgeBroadcast
