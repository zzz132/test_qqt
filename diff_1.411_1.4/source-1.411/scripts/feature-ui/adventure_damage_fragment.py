# coding: utf-8
# Transport only. The native authenticated receiver arms and acknowledges the
# bounded damage ledger. Public chat callbacks cannot configure it.
qqtAdventureDamageAccount = globals().get('qqtAdventureDamageAccount')
qqtAdventureDamageElapsed = globals().get('qqtAdventureDamageElapsed', 0)
qqtAdventureDamageRegistration = globals().get('qqtAdventureDamageRegistration')
qqtAdventureDamageRegistrationRetry = globals().get('qqtAdventureDamageRegistrationRetry', 0)
qqtAdventureDamageDisconnected = globals().get('qqtAdventureDamageDisconnected', 0)
qqtAdventureDamageOriginalTick = getattr(qqtAdventureStateTick,
    '_qqtAdventureDamageOriginal', qqtAdventureStateTick)


def qqtAdventureDamagePump(elapsed):
    global qqtAdventureDamageAccount, qqtAdventureDamageElapsed
    global qqtAdventureDamageRegistration, qqtAdventureDamageRegistrationRetry
    global qqtAdventureDamageDisconnected
    native = globals().get('qqtNativeFeatures')
    if not native:
        return 0
    status = getattr(native, 'adventure_damage_status', None)
    poll = getattr(native, 'adventure_damage_poll', None)
    abort = getattr(native, 'adventure_damage_abort', None)
    if not status or not poll or not abort:
        return 0
    account = long(GetLocalUin())
    if qqtAdventureDamageAccount != account:
        previous = qqtAdventureDamageAccount
        if previous is not None:
            if not abort():
                return 0
        qqtAdventureDamageAccount = account
        qqtAdventureDamageElapsed = 0
        qqtAdventureDamageRegistration = None
        qqtAdventureDamageRegistrationRetry = 0
        qqtAdventureDamageDisconnected = 0
        if previous is not None:
            return 0
    if account < 1 or account > long('4294967295'):
        return 0
    scene = Win_GetCurScreen()
    # These screens end the connection even if the old UIN remains visible.
    # Ordinary game->room/lobby transitions must retain the closing queue.
    if scene in ('login', 'logo', 'selSect'):
        if not qqtAdventureDamageDisconnected:
            if not abort():
                return 0
            qqtAdventureDamageDisconnected = 1
        qqtAdventureDamageRegistration = None
        qqtAdventureDamageRegistrationRetry = 0
        return 0
    if scene not in ('game', 'room', 'selRoom'):
        qqtAdventureDamageRegistration = None
        return 0
    qqtAdventureDamageDisconnected = 0
    if scene == 'game':
        qqtAdventureDamageRegistration = None
    # Use the existing UI clock; one poll per draw, even after a long pause.
    # The native sender separately paces ready/H/Z retries and never pops on
    # send success. Only a nonce-bound K acknowledgement consumes a report.
    delta = max(0, min(250, elapsed))
    qqtAdventureDamageElapsed += delta
    qqtAdventureDamageRegistrationRetry = max(0, qqtAdventureDamageRegistrationRetry - delta)
    if qqtAdventureDamageElapsed < 50:
        return 0
    qqtAdventureDamageElapsed = 0
    state = status()
    if not isinstance(state, tuple) or len(state) != 12 or state[0] not in (1, 2):
        return 0
    for value in state:
        if not isinstance(value, (int, long)) or value < 0 or value > long('4294967295'):
            return 0
    # Declare capability before GAME_BEGIN so that the server can put A before
    # that packet in the same connection FIFO. This does not arm the ledger.
    # Do not delay a closing stage's report/footer to send another declaration.
    registration = (account, scene)
    if scene != 'game' and not (state[10] or state[11]):
        if qqtAdventureDamageRegistration is None or qqtAdventureDamageRegistration[:2] != registration:
            qqtAdventureDamageRegistration = (account, scene, 0)
            qqtAdventureDamageRegistrationRetry = 0
        if not qqtAdventureDamageRegistration[2]:
            if qqtAdventureDamageRegistrationRetry > 0:
                return 0
            accepted = qqtSendFeatureCommand(int(scene != 'selRoom'),
                                             '/qqt pve-damage ready %d' % state[0], account)
            qqtAdventureDamageRegistration = (account, scene, int(bool(accepted)))
            qqtAdventureDamageRegistrationRetry = 5000
            return 0
    if not (state[6] or state[7] or state[10] or state[11]):
        return 0
    command = poll()
    if not isinstance(command, str) or not command or len(command) >= 500:
        return 0
    for char in command:
        if ord(char) < 32 or ord(char) > 126:
            return 0
    prefix = '/qqt pve-damage '
    if not command.startswith(prefix):
        return 0
    body = command[len(prefix):]
    if body == 'ready %d' % state[0]:
        if scene != 'game' or state[3] != 12 or state[4:7] != (1, 1, 1):
            return 0
    elif not body.startswith('H|') and not body.startswith('Z|'):
        return 0
    # A closing stage must still drain after returning to the room/lobby.
    # No game->room transition clears it; an account change is an explicit abort.
    return qqtSendFeatureCommand(int(scene != 'selRoom'), command, account)


def qqtAdventureDamageTick(elapsed):
    result = qqtAdventureDamageOriginalTick(elapsed)
    try:
        qqtAdventureDamagePump(elapsed)
    except (AttributeError, TypeError, ValueError, RuntimeError, OverflowError):
        # An unavailable optional audit never interrupts the original UI clock,
        # contests, ordinary adventure, or base experience settlement.
        pass
    return result


qqtAdventureDamageTick._qqtAdventureDamageOriginal = qqtAdventureDamageOriginalTick
qqtAdventureStateTick = qqtAdventureDamageTick
