# coding: utf-8
# Share the retail petPan declaration across screens; no second pet home.
import time as qqtRoomPetTime
try:
    import qqtfeatures as qqtRoomPetNative
except ImportError:
    qqtRoomPetNative = None
try:
    import __builtin__ as qqtPetBuiltins
except ImportError:
    import builtins as qqtPetBuiltins

qqtSharedPetNamespaces = []

def qqtPetFunctionGlobals(function):
    function = getattr(function, 'im_func', function)
    return getattr(function, 'func_globals', getattr(function, '__globals__', None))

def qqtPetOriginalCallback(callback):
    callback = getattr(callback, 'im_func', callback)
    return getattr(callback, '_qqtRoomPetOriginal', callback)

def qqtPetBindCallback(callback, original):
    # The complete adapter can be re-executed in uiMain by uiSelRoom.
    # Keep the actual native callback, not another wrapper's mutable globals.
    callback._qqtRoomPetOriginal = original
    return callback

def qqtBindPetControls(control):
    # Original tooltips save their path when classes are declared. Include
    # inherited item/skill rows while preserving every image and rectangle.
    for name in dir(control):
        if name.startswith('__'): continue
        value = getattr(control, name)
        if isinstance(value, str) and value.startswith('UI.selRoom.petPan'):
            setattr(control, name, 'UI.petPan' + value[len('UI.selRoom.petPan'):])
        elif hasattr(value, '__bases__'):
            qqtBindPetControls(value)
        else:
            namespace = qqtPetFunctionGlobals(value)
            if namespace is not None:
                found = 0
                for existing in qqtSharedPetNamespaces:
                    if existing is namespace: found = 1
                if not found: qqtSharedPetNamespaces.append(namespace)

qqtSharedPetPanel = UI.children.selRoom.children.petPan
qqtSharedPetOriginalDenit = qqtPetOriginalCallback(qqtSharedPetPanel.__dict__['OnDenit'])
qqtPetDataGlobals = qqtPetFunctionGlobals(qqtSharedPetOriginalDenit)
qqtBindPetControls(qqtSharedPetPanel)
qqtRoomPetPreviousMsgBox = qqtPetOriginalCallback(ui_OnMsgBoxResult)
qqtRoomPetOriginalButton = qqtPetOriginalCallback(UI.children.guideBar.children.PetBtn.__dict__['OnClick'])
for qqtPetCallback in (qqtRoomPetPreviousMsgBox, qqtRoomPetOriginalButton):
    qqtPetNamespace = qqtPetFunctionGlobals(qqtPetCallback)
    if qqtPetNamespace is not None:
        qqtSharedPetNamespaces.append(qqtPetNamespace)
uiPetPan = 'UI.petPan'
for qqtPetNamespace in qqtSharedPetNamespaces:
    qqtPetNamespace['uiPetPan'] = uiPetPan
UI.children.petPan = qqtSharedPetPanel
# Native lobby initialization still references this path directly. Keep the
# hidden retail declaration as a compatibility target; both declarations use
# the same callbacks/data, and all player-facing entry points open UI.petPan.

# Reinstallation is neither a cancellation nor an authenticated completion.
qqtRoomPetRoom = globals().get('qqtRoomPetRoom', 0)
qqtRoomPetOwner = globals().get('qqtRoomPetOwner', 0)
qqtRoomPetPending = globals().get('qqtRoomPetPending')
qqtRoomPetPendingState = globals().get('qqtRoomPetPendingState')
qqtRoomPetConfirm = globals().get('qqtRoomPetConfirm')
qqtRoomPetReleaseConfirm = globals().get('qqtRoomPetReleaseConfirm')
qqtRoomPetNeedsReopen = globals().get('qqtRoomPetNeedsReopen', 0)
qqtRoomPetRefresh = globals().get('qqtRoomPetRefresh')

# Keep an unanswered consumable operation across closing/reopening the retail
# panel, room changes and UI source reloads. Only the authenticated server's
# durable receipt may complete it; a timer or a pet cache change cannot.
if not hasattr(qqtPetBuiltins, 'qqtRoomPetOperations'):
    qqtPetBuiltins.qqtRoomPetOperations = {'serial': 0, 'pending': {}}
qqtRoomPetOperations = qqtPetBuiltins.qqtRoomPetOperations

def qqtRoomPetOperation():
    return qqtRoomPetOperations['pending'].get(long(uin))

def qqtRoomPetOperationReady():
    if qqtRoomPetNative is None: return 0
    ready = getattr(qqtRoomPetNative, 'room_pet_operation_ready', None)
    return ready is not None and ready()

def qqtRoomPetOperationSend(operation, verb):
    # The shared sender preserves the player's input and rechecks the current
    # native account immediately before dispatch. Status/cancel are allowed
    # after leaving the original room, but never as another account.
    if long(GetLocalUin()) != operation['uin'] or long(uin) != operation['uin']: return 0
    screen = Win_GetCurScreen()
    if screen not in ('room', 'selRoom'): return 0
    send = globals().get('qqtSendFeatureCommand')
    if not send: return 0
    command = '/qqt room-pet-sync %s %s' % (verb, operation['token'])
    if verb != 'status':
        command += ' %d %d %d %d' % (operation['room'], operation['event'], operation['pet'], operation['item'])
    return send(screen == 'room', command, operation['uin'])

def qqtPumpRoomPetOperation():
    qqtPumpRoomPetRefresh()
    operation = qqtRoomPetOperation()
    if operation is None or operation.get('batch') or not qqtRoomPetOperationReady(): return
    room, editable = qqtRoomPetsContext()
    if room != operation['room'] or not editable:
        operation['cancelled'] = 1
    now = qqtRoomPetTime.time()
    if now < operation['next']: return
    # A status miss is not a rejection: the original packet may still be in
    # transit. Reuse its exact token in the same editable room, or cancel that
    # immutable token durably before allowing another operation elsewhere.
    verb = 'status'
    if operation['phase'] == 'unknown':
        if not operation.get('cancelled'):
            verb = 'use'
        else:
            verb = 'cancel'
    operation['next'] = now + 3
    if qqtRoomPetOperationSend(operation, verb):
        operation['phase'] = 'waiting'

qqtPetBuiltins.qqtPumpRoomPetOperation = qqtPumpRoomPetOperation

def qqtPumpRoomPetRefresh():
    refresh = qqtRoomPetRefresh
    if (refresh is None or qqtRoomPetPending != refresh['pending'] or not qqtRoomPetNeedsReopen
            or long(GetLocalUin()) != refresh['pending'][0] or long(uin) != refresh['pending'][0]): return
    room, editable = qqtRoomPetsContext()
    screen = Win_GetCurScreen()
    if screen not in ('room','selRoom') or (screen == 'room' and room != refresh['pending'][1]): return
    now = qqtRoomPetTime.time()
    if now < refresh['next']: return
    refresh['next'] = now + 3
    owner, oldRoom, event, petID, itemID = refresh['pending']
    send = globals().get('qqtSendFeatureCommand')
    if send:
        send(screen == 'room','/qqt room-pet-sync refresh %s %d %d %d' %
             (refresh['token'],oldRoom,event,petID),owner)

def qqtRoomPetsContext():
    if Win_GetCurScreen() != 'room': return (0, 0)
    try:
        return qqtPetBuiltins.qqtRoomPetContext()
    except (AttributeError, NameError):
        return (0, 0)

def qqtRoomPetsSameContext():
    room, editable = qqtRoomPetsContext()
    return room != 0 and room == qqtRoomPetRoom and uin == qqtRoomPetOwner

def qqtRoomPetsEditable():
    return (qqtRoomPetsSameContext() and qqtRoomPetsContext()[1]
            and qqtRoomPetPending is None and qqtRoomPetConfirm is None
            and qqtRoomPetReleaseConfirm is None
            and qqtRoomPetOperation() is None
            and not qqtRoomPetNeedsReopen)

def qqtRoomPetsControls():
    if Win_GetCurScreen() != 'room': return
    enabled = qqtRoomPetsEditable() and qqtRoomPetConfirm is None
    operation = qqtRoomPetOperation()
    resumeBatch = operation and operation.get('batch') and qqtRoomPetsSameContext() and qqtRoomPetsContext()[1]
    Win_EnableWidget(uiPetPan + '.petStateBtn', bool(enabled and
                     qqtPetDataGlobals.get('curPetState', 0) in (1, 2)))
    for index in range(12):
        Win_EnableWidget(uiPetPan + '.foodDlg.petItem%d' % index, bool(enabled or resumeBatch))
    petID = qqtPetDataGlobals.get('curPetId', 0)
    Win_EnableWidget(uiPetPan + '.adoptPetBtn', bool(enabled))
    for name in ('freePetBtn', 'changeNameBtn', 'nameEdit'):
        Win_EnableWidget(uiPetPan + '.' + name, bool(enabled and petID))

def qqtSharedPetDenit():
    global qqtRoomPetRoom
    closeBatch = globals().get('qqtPetFeedBatchClose')
    if closeBatch: closeBatch(0)
    # Keep an unanswered room confirmation until its -8 callback consumes
    # it. Dropping it here would let a late OK reach the lobby's handler.
    qqtRoomPetRoom = 0
    Win_Timer(uiPetPan, 0)
    return qqtSharedPetOriginalDenit()
qqtSharedPetPanel.OnDenit = qqtPetBindCallback(qqtSharedPetDenit, qqtSharedPetOriginalDenit)

def qqtRoomPetsClose():
    qqtSharedPetDenit()
    Win_ShowWidget('UI.qqtRoomPetEntry', 0)
    Win_ShowWidget('UI.qqtRoomPetReadyNotice', 0)

def qqtSharedPetTick(this):
    qqtPumpRoomPetOperation()
    # A queued room timer must not close the shared window in the lobby.
    if Win_GetCurScreen() != 'room':
        Win_Timer(uiPetPan, 0)
        return
    if not Win_IsVisible(uiPetPan):
        Win_Timer(uiPetPan, 0)
        return
    if not qqtRoomPetsSameContext():
        qqtRoomPetsClose()
        return
    if not qqtRoomPetsContext()[1]:
        qqtRoomPetsClose()
        qqtRoomPetReadyNotice()
        return
    drain = getattr(qqtPetBuiltins, 'qqtDrainAdventureNotices', None)
    if drain: drain()
    qqtRoomPetReconcileCarry()
    qqtRoomPetsControls()
qqtSharedPetPanel.OnTimer = qqtSharedPetTick

def qqtRoomPetsOpen():
    global qqtRoomPetRoom, qqtRoomPetOwner, qqtRoomPetPending
    global qqtRoomPetNeedsReopen, qqtRoomPetRefresh
    room, editable = qqtRoomPetsContext()
    if not room: return
    if not editable:
        qqtRoomPetReadyNotice()
        return
    if Win_IsVisible(uiPetPan): return
    if uin != qqtRoomPetOwner:
        qqtRoomPetPending = None
        qqtRoomPetNeedsReopen = 0
        qqtRoomPetRefresh = None
    qqtRoomPetRoom, qqtRoomPetOwner = room, uin
    CloseC2CDealDlg(bC2CDealShow)
    PlaySound(soundUI, 1)
    RequestPetsInfo()
    qqtPetDataGlobals['UpdatePetInfo']()
    Win_ShowWidget(uiPetPan, 1)
    ui_setCapture(uiPetPan)
    Win_Timer(uiPetPan, 250)
    qqtRoomPetsControls()
    qqtPumpRoomPetOperation()

# Clone the retail MESSAGEBOX artwork without modifying other confirmations.
qqtRoomPetReadyText = '玩家未准备状态下可以打开宠物之家'
class QQTRoomPetReadyNotice(UI.children.SysMsgbox):
    visible = 0
    def OnMsgBoxOk(handle):
        Win_ShowWidget('UI.qqtRoomPetReadyNotice', 0)
    def OnMsgBoxCancel(handle):
        Win_ShowWidget('UI.qqtRoomPetReadyNotice', 0)
    class children:
        textlabel = UI.children.SysMsgbox.children.textlabel
        class yesbtn(UI.children.SysMsgbox.children.yesbtn):
            bkimage = 'object/ui/common/btn_confirm.img'
            defaultok = 1

qqtReadyOriginalRect = UI.children.SysMsgbox.children.yesbtn.rect
QQTRoomPetReadyNotice.children.yesbtn.rect = (
    (UI.children.SysMsgbox.rect[2] - 44) // 2,
    qqtReadyOriginalRect[1], 44, 32)
UI.children.qqtRoomPetReadyNotice = QQTRoomPetReadyNotice

def qqtRoomPetReadyNotice():
    ui_setCapture('UI.qqtRoomPetReadyNotice')
    Win_ShowMsgBox(qqtRoomPetReadyText, '温馨提示', 0, 'UI.qqtRoomPetReadyNotice', 0)

# Use the original native operations with the existing ready/one-flight guard.
qqtPetOriginalTake = qqtPetOriginalCallback(qqtPetDataGlobals['TakePet'])
qqtPetOriginalStop = qqtPetOriginalCallback(qqtPetDataGlobals['StopTakePet'])
qqtPetOriginalRaise = qqtPetOriginalCallback(qqtPetDataGlobals['RaisePet'])
qqtPetOriginalFree = qqtPetOriginalCallback(FreePet)
qqtPetOriginalRename = qqtPetOriginalCallback(ChangePetName)

def qqtRoomPetAction(event, petID, itemID, original, args):
    global qqtRoomPetPending, qqtRoomPetPendingState
    if Win_GetCurScreen() != 'room': return original(*args)
    if not qqtRoomPetsEditable(): return
    qqtRoomPetPending = (uin, qqtRoomPetRoom, event, petID, itemID)
    qqtRoomPetPendingState = None
    if event in (2, 3):
        try:
            qqtRoomPetPendingState = qqtPetDataGlobals['GetPetBaseInfo'](petID).m_wPetState
        except (KeyError, AttributeError, RuntimeError):
            pass
    qqtRoomPetsControls()
    return original(*args)

def qqtRoomPetReconcileCarry():
    global qqtRoomPetPending, qqtRoomPetPendingState, qqtRoomPetNeedsReopen, qqtRoomPetRefresh
    if qqtRoomPetPending is None or not qqtRoomPetsSameContext(): return
    owner, room, event, petID, itemID = qqtRoomPetPending
    if (owner, room) != (uin, qqtRoomPetRoom) or event not in (2, 3): return
    expected = {2: 1, 3: 2}[event]
    # Older native room screens can apply the server's pet refresh without
    # dispatching the private completion broadcast to Python. Accept only a
    # real cache transition for this pet's carry state; never infer item use,
    # rename/release success, or completion merely from elapsed time.
    if qqtRoomPetPendingState not in (1, 2) or qqtRoomPetPendingState == expected: return
    try:
        pet = qqtPetDataGlobals['GetPetBaseInfo'](petID)
        if pet.m_wPetState != expected: return
    except (KeyError, AttributeError, RuntimeError):
        return
    qqtRoomPetPending = None
    qqtRoomPetPendingState = None
    qqtRoomPetNeedsReopen = 0
    qqtRoomPetRefresh = None
    qqtPetDataGlobals['curPetId'] = petID
    qqtPetDataGlobals['UpdatePetInfo']()
    qqtPetDataGlobals['UpdatePetItemUi']()

def qqtRoomPetTake(petID):
    return qqtRoomPetAction(2, petID, 0, qqtPetOriginalTake, (petID,))

def qqtRoomPetStop(petID):
    return qqtRoomPetAction(3, petID, 0, qqtPetOriginalStop, (petID,))

def qqtRoomPetRaise(itemID, petID):
    if Win_GetCurScreen() != 'room':
        if qqtRoomPetOperation() is not None:
            qqtPumpRoomPetOperation()
            return
        return qqtPetOriginalRaise(itemID, petID)
    entry = itemList.get(itemID)
    if entry is None or entry[0] not in ('food', 'skill', 'petcard'): return
    event = {'food': 1, 'skill': 6, 'petcard': 7}[entry[0]]
    if not qqtRoomPetsEditable(): return
    if not qqtRoomPetOperationReady():
        Win_ShowMsgBox('请更新配套客户端后再使用房间宠物道具。', '温馨提示', 0, uiPetPan, 0)
        return
    owner = long(uin)
    if owner < 1 or owner > long('4294967295') or long(GetLocalUin()) != owner: return
    qqtRoomPetOperations['serial'] = (qqtRoomPetOperations['serial'] + 1) & long('4294967295')
    token = '%016x%08x%08x' % (long(qqtRoomPetTime.time() * 1000000), owner, qqtRoomPetOperations['serial'])
    operation = {'uin': owner, 'room': qqtRoomPetRoom, 'event': event,
                 'pet': petID, 'item': itemID, 'token': token,
                 'phase': 'waiting', 'next': qqtRoomPetTime.time() + 3}
    qqtRoomPetOperations['pending'][owner] = operation
    qqtRoomPetsControls()
    # The original RaisePet packet has no nonce. Never send it for a room
    # consumable, including after a timeout or a lost refresh notification.
    return qqtRoomPetOperationSend(operation, 'use')

def qqtRoomPetFree(petID):
    return qqtRoomPetAction(4, petID, 0, qqtPetOriginalFree, (petID,))

def qqtRoomPetRename(petID, name):
    return qqtRoomPetAction(5, petID, 0, qqtPetOriginalRename, (petID, name))

qqtPetOriginalFreeClick = qqtPetOriginalCallback(qqtSharedPetPanel.children.freePetBtn.__dict__['OnClick'])
qqtPetOriginalAdoptClick = qqtPetOriginalCallback(qqtSharedPetPanel.children.adoptPetBtn.__dict__['OnClick'])

def qqtRoomPetFreeClick(this):
    global qqtRoomPetReleaseConfirm
    if Win_GetCurScreen() != 'room': return qqtPetOriginalFreeClick(this)
    if not qqtRoomPetsEditable(): return
    petID = qqtPetDataGlobals.get('curPetId', 0)
    if not petID: return
    qqtRoomPetReleaseConfirm = (qqtRoomPetRoom, uin, petID)
    qqtPetOriginalFreeClick(this)
    qqtRoomPetsControls()

def qqtRoomPetAdoptClick(this):
    if Win_GetCurScreen() != 'room': return qqtPetOriginalAdoptClick(this)
    if not qqtRoomPetsEditable(): return
    # The room adoption path uses owned pet cards in the retail item panel.
    # The old button enters the shop screen and leaves this room.
    qqtPetDataGlobals['UpdatePetItemUi']()
    Win_ShowWidget(uiPetPan + '.foodDlg', 1)
    PlaySound(soundUI, 1)

qqtSharedPetPanel.children.freePetBtn.OnClick = qqtPetBindCallback(qqtRoomPetFreeClick, qqtPetOriginalFreeClick)
qqtSharedPetPanel.children.adoptPetBtn.OnClick = qqtPetBindCallback(qqtRoomPetAdoptClick, qqtPetOriginalAdoptClick)

for qqtPetWrapper, qqtPetOriginal in ((qqtRoomPetTake, qqtPetOriginalTake),
        (qqtRoomPetStop, qqtPetOriginalStop), (qqtRoomPetRaise, qqtPetOriginalRaise),
        (qqtRoomPetFree, qqtPetOriginalFree), (qqtRoomPetRename, qqtPetOriginalRename)):
    qqtPetBindCallback(qqtPetWrapper, qqtPetOriginal)

for qqtPetNamespace in qqtSharedPetNamespaces + [globals()]:
    qqtPetNamespace['TakePet'] = qqtRoomPetTake
    qqtPetNamespace['StopTakePet'] = qqtRoomPetStop
    qqtPetNamespace['RaisePet'] = qqtRoomPetRaise
    qqtPetNamespace['FreePet'] = qqtRoomPetFree
    qqtPetNamespace['ChangePetName'] = qqtRoomPetRename

qqtPetOriginalItemClick = qqtPetOriginalCallback(qqtSharedPetPanel.children.foodDlg.children.petItem0.__dict__['OnRClick'])
qqtPetItemGlobals = qqtPetFunctionGlobals(qqtPetOriginalItemClick)

def qqtRoomPetItemClick():
    global qqtRoomPetConfirm
    screen = Win_GetCurScreen()
    batch = globals().get('qqtPetFeedBatchOpen')
    if screen != 'room':
        qqtRoomPetConfirm = None
        if screen != 'selRoom' or not batch: return qqtPetOriginalItemClick()
    pending = qqtRoomPetOperation()
    if pending and pending.get('batch') and batch:
        return batch(pending['item'], pending['pet'])
    if screen == 'room' and (not qqtRoomPetsEditable() or qqtRoomPetConfirm is not None): return
    index = qqtPetItemGlobals['petItemPos'] + qqtPetItemGlobals['getMyIdx2']()
    items = qqtPetItemGlobals['petItemList']
    if index < 0 or index >= len(items):
        if screen == 'selRoom': return qqtPetOriginalItemClick()
        return
    itemID = items[index].m_nItemID
    if screen == 'selRoom' and (not 26001 <= itemID <= 26010 or not itemList.has_key(itemID)):
        return qqtPetOriginalItemClick()
    if items[index].m_iNumOfItem <= 0 or not itemList.has_key(itemID): return
    if itemList[itemID][0] not in ('food', 'skill', 'petcard'): return
    petID = qqtPetItemGlobals['curPetId']
    if itemList[itemID][0] != 'petcard' and not petID: return
    if batch and 26001 <= itemID <= 26010 and itemList[itemID][0] == 'food' and batch(itemID, petID):
        return
    if screen == 'selRoom': return qqtPetOriginalItemClick()
    qqtRoomPetConfirm = (qqtRoomPetRoom, uin, petID, itemID)
    qqtPetOriginalItemClick()
    qqtRoomPetsControls()
qqtSharedPetPanel.children.foodDlg.children.petItem0.OnRClick = qqtPetBindCallback(qqtRoomPetItemClick, qqtPetOriginalItemClick)

def qqtRoomPetMsgBoxResult(handle, isOK):
    global qqtRoomPetConfirm, qqtRoomPetReleaseConfirm
    if handle == -9 and qqtRoomPetReleaseConfirm is not None:
        room, owner, petID = qqtRoomPetReleaseConfirm
        qqtRoomPetReleaseConfirm = None
        if (isOK and qqtRoomPetsEditable() and Win_IsVisible(uiPetPan)
                and (room, owner) == (qqtRoomPetRoom, uin)):
            qqtRoomPetFree(petID)
            ui_setCapture(uiPetPan)
        return
    if handle != -8 or qqtRoomPetConfirm is None:
        return qqtRoomPetPreviousMsgBox(handle, isOK)
    confirmation = qqtRoomPetConfirm
    qqtRoomPetConfirm = None
    room, owner, petID, itemID = confirmation
    if not isOK or not qqtRoomPetsEditable() or not Win_IsVisible(uiPetPan): return
    if (room, owner) != (qqtRoomPetRoom, uin): return
    # Original confirmation artwork/text, with immutable room/pet/item IDs.
    qqtRoomPetRaise(itemID, petID)
    ui_setCapture(uiPetPan)
ui_OnMsgBoxResult = qqtPetBindCallback(qqtRoomPetMsgBoxResult, qqtRoomPetPreviousMsgBox)

def qqtReceiveRoomPetResult(message):
    global qqtRoomPetPending, qqtRoomPetPendingState, qqtRoomPetNeedsReopen
    global qqtRoomPetRefresh
    if not message.startswith('QQT_ROOM_PET|'): return 0
    fields = message.split('|')
    if len(fields) >= 2 and fields[1] == '4':
        receive = globals().get('qqtReceivePetFeedBatch')
        if receive: receive(fields)
        return 1
    if len(fields) == 9 and fields[1] == '3':
        refresh = qqtRoomPetRefresh
        try:
            owner, room = long(fields[2]), int(fields[3])
            event, petID, itemID = map(int,fields[5:8])
        except (ValueError,TypeError): return 1
        if (refresh is None or not qqtRoomPetNeedsReopen or owner != long(uin)
                or owner != long(GetLocalUin()) or fields[4] != refresh['token']
                or qqtRoomPetPending != refresh['pending']
                or (owner,room,event,petID,itemID) != refresh['pending']): return 1
        current, editable = qqtRoomPetsContext()
        if Win_GetCurScreen() not in ('room','selRoom') or (Win_GetCurScreen() == 'room' and current != room): return 1
        if fields[8] != '0': return 1
        qqtRoomPetPending, qqtRoomPetPendingState = None, None
        qqtRoomPetNeedsReopen, qqtRoomPetRefresh = 0, None
        if qqtRoomPetsSameContext() and Win_IsVisible(uiPetPan):
            qqtPetDataGlobals['UpdatePetInfo']()
            qqtPetDataGlobals['UpdatePetItemUi']()
            qqtRoomPetsControls()
        return 1
    if len(fields) == 9 and fields[1] == '2':
        operation = qqtRoomPetOperation()
        try:
            owner, room = long(fields[2]), int(fields[3])
            event, petID, itemID = map(int, fields[5:8])
        except (ValueError, TypeError):
            return 1
        if (operation is None or owner != long(uin) or long(GetLocalUin()) != owner
                or owner != operation['uin'] or fields[4] != operation['token']): return 1
        result = fields[8]
        if result == 'unknown':
            if (room, event, petID, itemID) != (0, 0, 0, 0): return 1
            operation['phase'], operation['next'] = 'unknown', qqtRoomPetTime.time() + 1
            return 1
        if (room, event, petID, itemID) != (operation['room'], operation['event'], operation['pet'], operation['item']): return 1
        if result not in ('0', '1', '2'): return 1
        if result == '2':
            operation['phase'], operation['next'] = 'refresh', qqtRoomPetTime.time() + 1
        else:
            del qqtRoomPetOperations['pending'][owner]
            qqtRoomPetNeedsReopen = 0
        if qqtRoomPetsSameContext() and Win_IsVisible(uiPetPan):
            qqtPetDataGlobals['UpdatePetInfo']()
            qqtPetDataGlobals['UpdatePetItemUi']()
            qqtRoomPetsControls()
        return 1
    if len(fields) != 7: return 1
    try:
        owner, room, event, petID, itemID, result = map(int, fields[1:])
    except (ValueError, TypeError):
        return 1
    if result not in (0,1,2): return 1
    if owner != uin or qqtRoomPetPending is None: return 1
    # Legacy no-token completions are only for carry/name/release. A delayed
    # old consumption result must never unlock the tokenized operation.
    if qqtRoomPetOperation() is not None: return 1
    oldOwner, oldRoom, oldEvent, oldPet, oldItem = qqtRoomPetPending
    if (oldOwner, oldRoom, oldEvent, oldPet, oldItem) != (owner, room, event, petID, itemID): return 1
    if result == 2:
        qqtRoomPetNeedsReopen = 1
        if event in (2,3,4,5) and qqtRoomPetRefresh is None:
            qqtRoomPetOperations['serial'] = (qqtRoomPetOperations['serial'] + 1) & long('4294967295')
            token = '%016x%08x%08x' % (long(qqtRoomPetTime.time()*1000000),long(owner),qqtRoomPetOperations['serial'])
            qqtRoomPetRefresh = {'token':token,'pending':qqtRoomPetPending,'next':qqtRoomPetTime.time()+1}
            if Win_IsVisible(uiPetPan):
                Win_ShowMsgBox('宠物操作已完成，资料正在刷新；可关闭后重新打开宠物之家。','温馨提示',0,uiPetPan,0)
    else:
        qqtRoomPetPending = None
        qqtRoomPetPendingState = None
        qqtRoomPetNeedsReopen, qqtRoomPetRefresh = 0, None
    if qqtRoomPetsSameContext() and Win_IsVisible(uiPetPan):
        qqtPetDataGlobals['UpdatePetInfo']()
        qqtPetDataGlobals['UpdatePetItemUi']()
        qqtRoomPetsControls()
    return 1
qqtPetBuiltins.qqtReceiveRoomPetResult = qqtReceiveRoomPetResult

def qqtRoomPetButton(this):
    if Win_GetCurScreen() == 'room': result = qqtRoomPetsOpen()
    else: result = qqtRoomPetOriginalButton(this)
    operation = qqtRoomPetOperation()
    if operation and operation.get('batch') and Win_IsVisible(uiPetPan):
        qqtPetFeedBatchOpen(operation['item'], operation['pet'])
    return result
UI.children.guideBar.children.PetBtn.OnClick = qqtPetBindCallback(qqtRoomPetButton, qqtRoomPetOriginalButton)

# Native competitive setRoomNormal disables the whole guideBar parent.
# Keep its other controls disabled; expose the same artwork as a root sibling.
class QQTRoomPetEntry(UI.children.guideBar.children.PetBtn):
    visible = 0
    initlayer = 1000
    def OnClick(this):
        return qqtRoomPetButton(this)

qqtRoomPetBarRect = getattr(UI.children.guideBar, 'rect', (0, 0, 0, 0))
qqtRoomPetButtonRect = UI.children.guideBar.children.PetBtn.rect
QQTRoomPetEntry.rect = (qqtRoomPetBarRect[0] + qqtRoomPetButtonRect[0],
                       qqtRoomPetBarRect[1] + qqtRoomPetButtonRect[1],
                       qqtRoomPetButtonRect[2], qqtRoomPetButtonRect[3])
UI.children.qqtRoomPetEntry = QQTRoomPetEntry

def qqtShowRoomPetEntry():
    Win_ShowWidget('UI.qqtRoomPetEntry', Win_GetCurScreen() == 'room')
qqtPetBuiltins.qqtShowRoomPetEntry = qqtShowRoomPetEntry

# Root modals need explicit scene cleanup; preserve the original callbacks.
qqtPetOriginalRoomDenit = globals().get('qqtPetOriginalRoomDenit')
qqtPetBoundRoom = globals().get('qqtPetBoundRoom')
qqtPetOriginalLobbyDenit = qqtPetOriginalCallback(UI.children.selRoom.__dict__.get('OnDenit'))

def qqtPetRoomDenit():
    qqtRoomPetsClose()
    if qqtPetOriginalRoomDenit is not None: return qqtPetOriginalRoomDenit()

def qqtPetLobbyDenit():
    qqtRoomPetsClose()
    if qqtPetOriginalLobbyDenit is not None: return qqtPetOriginalLobbyDenit()
UI.children.selRoom.OnDenit = qqtPetBindCallback(qqtPetLobbyDenit, qqtPetOriginalLobbyDenit)

def qqtBindRoomPetCleanup():
    global qqtPetOriginalRoomDenit, qqtPetBoundRoom
    room = getattr(UI.children, 'room', None)
    if room is None or room is qqtPetBoundRoom: return
    qqtPetOriginalRoomDenit = qqtPetOriginalCallback(room.__dict__.get('OnDenit'))
    qqtPetBoundRoom = room
    room.OnDenit = qqtPetBindCallback(qqtPetRoomDenit, qqtPetOriginalRoomDenit)

qqtPetBuiltins.qqtBindRoomPetCleanup = qqtBindRoomPetCleanup
qqtBindRoomPetCleanup()
