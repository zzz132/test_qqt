# coding: utf-8
# Bridge the room screen's live state; do not copy its readiness into uiMain.
import time as qqtRoomPetAppearanceClock
def qqtRoomPetContext():
    if Win_GetCurScreen() != 'room':
        return (0, 0)
    return (roomID, not isMeReady)

try:
    import __builtin__ as qqtRoomPetBuiltins
except ImportError:
    import builtins as qqtRoomPetBuiltins
qqtRoomPetBuiltins.qqtRoomPetContext = qqtRoomPetContext

# Only the authenticated native notice queue supplies these display records.
# A local inventory refresh alone cannot update other seats' pet models.
qqtRoomPetAppearance = globals().get('qqtRoomPetAppearance', {})
qqtRoomPetAppearancePending = globals().get('qqtRoomPetAppearancePending', {})
qqtRoomPetAppearanceNextApply = globals().get('qqtRoomPetAppearanceNextApply', {})
qqtRoomPetAppearanceContext = globals().get('qqtRoomPetAppearanceContext')
qqtRoomPetAppearanceHello = globals().get('qqtRoomPetAppearanceHello', 0)
qqtRoomPetAppearanceNeedSync = globals().get('qqtRoomPetAppearanceNeedSync', 0)
qqtRoomPetAppearanceSyncAttempts = globals().get('qqtRoomPetAppearanceSyncAttempts', 0)
qqtRoomPetAppearanceNextSync = globals().get('qqtRoomPetAppearanceNextSync', 0)

def qqtResetRoomPetAppearance(context):
    global qqtRoomPetAppearanceContext, qqtRoomPetAppearanceHello
    global qqtRoomPetAppearanceNeedSync, qqtRoomPetAppearanceSyncAttempts, qqtRoomPetAppearanceNextSync
    qqtRoomPetAppearance.clear()
    qqtRoomPetAppearancePending.clear()
    qqtRoomPetAppearanceNextApply.clear()
    qqtRoomPetAppearanceContext, qqtRoomPetAppearanceHello = context, 0
    qqtRoomPetAppearanceNeedSync, qqtRoomPetAppearanceSyncAttempts = 0, 0
    qqtRoomPetAppearanceNextSync = 0

def qqtRoomPetAppearanceLiveContext():
    try:
        account = long(GetLocalUin())
        if (Win_GetCurScreen() == 'room' and roomID and account == long(uin)
                and account > 0 and account <= long('4294967295')):
            return (account, roomID)
    except (AttributeError, NameError, TypeError, ValueError, RuntimeError):
        pass
    return None

def qqtRoomPetAppearanceSeatOwner(seat):
    try:
        value = long(getUinbySeatID(seat))
        if value > 0 and value <= long('4294967295'): return value
    except (AttributeError, NameError, TypeError, ValueError, RuntimeError):
        pass
    return 0

def qqtReceiveRoomPetAppearance(message):
    if not message.startswith('QQT_ROOM_PET_APPEARANCE|'): return 0
    parts = message.split('|')
    if len(parts) != 8 or parts[1] != '1': return 1
    for part in parts[2:]:
        if not part or len(part) > 10 or part.strip('0123456789'): return 1
    recordRoom, owner, seat, petID, petType, level = map(long, parts[2:])
    if (Win_GetCurScreen() != 'room' or recordRoom != roomID or owner < 1 or
            owner > long('4294967295') or seat < 1 or seat > 8 or
            petID > long('4294967295') or petType > 2147483647 or level > 65535): return 1
    if (not petID and (petType or level)) or (petID and (not petType or not level)): return 1
    context = qqtRoomPetAppearanceLiveContext()
    if context is None: return 1
    if context != qqtRoomPetAppearanceContext: qqtResetRoomPetAppearance(context)
    seat = int(seat)-1
    now = qqtRoomPetAppearanceClock.time()
    record = (owner, long(petID), int(petType), int(level))
    previous = qqtRoomPetAppearancePending.get(seat)
    # Only eight seats can enter this map. A newer FIFO record replaces its
    # candidate; an exact duplicate cannot extend the deadline or retry timer.
    if previous is None or previous[:4] != record:
        qqtRoomPetAppearancePending[seat] = record + (now + 5, 0)
    qqtPumpRoomPetAppearance()
    return 1

def qqtPumpRoomPetAppearance():
    global qqtRoomPetAppearanceHello, qqtRoomPetAppearanceNeedSync
    global qqtRoomPetAppearanceSyncAttempts, qqtRoomPetAppearanceNextSync
    context = qqtRoomPetAppearanceLiveContext()
    if context != qqtRoomPetAppearanceContext:
        qqtResetRoomPetAppearance(context)
    if context is None: return
    native = globals().get('qqtNativeFeatures')
    try:
        if native is None or not native.room_pet_appearance_ready(): return
        now = qqtRoomPetAppearanceClock.time()
        if ((not qqtRoomPetAppearanceHello or qqtRoomPetAppearanceNeedSync)
                and qqtRoomPetAppearanceSyncAttempts < 3 and now >= qqtRoomPetAppearanceNextSync):
            # Three attempts per room/account, including failed sends. A
            # delayed seat label must never create per-frame network traffic.
            qqtRoomPetAppearanceSyncAttempts += 1
            qqtRoomPetAppearanceNextSync = now + 5
            if qqtSendFeatureCommand(1, '/qqt room-pet-sync ready 2'):
                qqtRoomPetAppearanceHello = 1
                qqtRoomPetAppearanceNeedSync = 0
        for seat in list(qqtRoomPetAppearancePending.keys()):
            owner, petID, petType, level, expires, retry = qqtRoomPetAppearancePending[seat]
            if now >= expires or expires - now > 5:
                del qqtRoomPetAppearancePending[seat]
                qqtRoomPetAppearanceNeedSync = 1
                continue
            if qqtRoomPetAppearanceSeatOwner(seat) != owner:
                qqtRoomPetAppearanceNeedSync = 1
                continue
            if now < retry: continue
            qqtRoomPetAppearancePending[seat] = (owner, petID, petType, level, expires, now + 0.25)
            if native.room_pet_appearance(seat, petType, level):
                qqtRoomPetAppearance[seat] = (owner, petType, level)
                qqtRoomPetAppearanceNextApply[seat] = now + 0.25
                del qqtRoomPetAppearancePending[seat]
            else:
                qqtRoomPetAppearanceNeedSync = 1
        # Recheck the owner when a role/seat is rebuilt. Native code skips an
        # unchanged model and never creates a player or a network peer.
        for seat in list(qqtRoomPetAppearance.keys()):
            owner, petType, level = qqtRoomPetAppearance[seat]
            if qqtRoomPetAppearanceSeatOwner(seat) != owner:
                del qqtRoomPetAppearance[seat]
                qqtRoomPetAppearanceNextApply.pop(seat, None)
                qqtRoomPetAppearanceNeedSync = 1
                continue
            if seat in qqtRoomPetAppearancePending or now < qqtRoomPetAppearanceNextApply.get(seat, 0): continue
            qqtRoomPetAppearanceNextApply[seat] = now + 0.25
            if not native.room_pet_appearance(seat, petType, level): qqtRoomPetAppearanceNeedSync = 1
    except (AttributeError, TypeError, ValueError, RuntimeError):
        return

qqtPetAppearancePreviousDenit = getattr(UI_children_room.__dict__.get('OnDenit'),
    '_qqtRoomPetAppearanceOriginal', UI_children_room.__dict__.get('OnDenit'))
def qqtRoomPetAppearanceDenit(previous=qqtPetAppearancePreviousDenit):
    qqtResetRoomPetAppearance(None)
    if previous is not None: return previous()
qqtRoomPetAppearanceDenit._qqtRoomPetAppearanceOriginal = qqtPetAppearancePreviousDenit
UI_children_room.OnDenit = qqtRoomPetAppearanceDenit
qqtRoomPetBuiltins.qqtReceiveRoomPetAppearance = qqtReceiveRoomPetAppearance
