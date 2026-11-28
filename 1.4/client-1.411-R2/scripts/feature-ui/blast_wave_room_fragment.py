import time as qqtRoomBlastClock

qqtRoomBlastContext = None
qqtRoomBlastSeats = ()
qqtRoomBlastNextRead = 0
qqtRoomBlastRecords = {}

def qqtReceiveRoomBlastWave(message):
    parts = message.split('|')
    if (len(parts) < 3 or len(parts) > 11 or Win_GetCurScreen() != 'room'
            or parts[2] != str(roomID) or qqtRoomBlastContext != (long(GetLocalUin()), roomID)):
        return
    records = {}
    for entry in parts[3:]:
        fields = entry.split(':')
        if len(fields) != 4 or [x for x in fields if not x.isdigit()]:
            return
        seat, owner, role, color = map(long, fields)
        if seat > 7 or not owner or not role or color not in (1, 2) or seat in records:
            return
        records[seat] = (owner, role, color)
    qqtRoomBlastRecords.clear()
    qqtRoomBlastRecords.update(records)

def qqtPumpRoomBlastWave():
    global qqtRoomBlastContext, qqtRoomBlastSeats, qqtRoomBlastNextRead
    context = qqtRoomPetAppearanceLiveContext()
    native = globals().get('qqtNativeFeatures')
    if context is None or native is None or not hasattr(native, 'blast_wave_room'):
        return
    if context != qqtRoomBlastContext:
        qqtRoomBlastContext = context
        qqtRoomBlastRecords.clear()
        qqtRoomBlastSeats = ()
        qqtRoomBlastNextRead = 0
    seats = []
    packed = 0
    for seat in range(8):
        owner, role = 0, 0
        try:
            info = GetSeatInfo(seat)
            if ord(info.seatStatus) == 2:
                owner = long(info.player.m_dwUin)
                role = int(info.player.m_stGameInfo.m_bRoleID)
        except (AttributeError, IndexError, TypeError, ValueError, RuntimeError):
            pass
        seats.append((owner, role))
        record = qqtRoomBlastRecords.get(seat)
        if record is not None and record[:2] == (owner, role):
            packed |= record[2] << (seat * 2)
    if not native.blast_wave_room(roomID, packed):
        return
    now = qqtRoomBlastClock.time()
    if seats != qqtRoomBlastSeats or now >= qqtRoomBlastNextRead:
        # Query on a seat or role change and periodically for expiration.
        qqtRoomBlastSeats = seats
        qqtRoomBlastNextRead = now + 15
        if not qqtSendFeatureCommand(1, '/qqt blast-wave room %d' % roomID):
            qqtRoomBlastNextRead = now + 2

qqtRoomBlastPreviousDenit = UI_children_room.__dict__.get('OnDenit')
def qqtRoomBlastDenit(previous=qqtRoomBlastPreviousDenit):
    global qqtRoomBlastContext
    qqtRoomBlastContext = None
    native = globals().get('qqtNativeFeatures')
    if native is not None and hasattr(native, 'blast_wave_room'):
        native.blast_wave_room(0, 0)
    if previous is not None:
        return previous()

UI_children_room.OnDenit = qqtRoomBlastDenit
qqtRoomPetBuiltins.qqtReceiveRoomBlastWave = qqtReceiveRoomBlastWave
