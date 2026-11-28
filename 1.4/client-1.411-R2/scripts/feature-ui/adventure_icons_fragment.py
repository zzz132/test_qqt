# coding: utf-8
# Display-only namespace. Never send this value as a profile/balance/tier.
qqtAdventureIconBase = 1700000000

def qqtStaffBadgePath(value):
    value = long(value)
    roles = ('admin', 'patrol', 'streamer', 'referee', 'captain')
    if 1700000101 <= value <= 1700000105:
        return 'object/ui/level/staff/%s.img' % roles[int(value - 1700000101)]
    return ''

def qqtAdventureIconLevel(value):
    value = long(value)
    if qqtAdventureIconBase <= value <= qqtAdventureIconBase + 40:
        return int(value - qqtAdventureIconBase)
    return -1

def qqtAdventureIconPath(level):
    level = max(0, min(40, int(level)))
    if level > 30:
        return 'object/ui/level/adventure/%03d.img' % level
    # Preserve the retail low-rank medal style, mapped by courage level,
    # independent of the competitive six-step rank. Level zero is unranked.
    if level == 0: return ''
    return 'object/ui/level/medal/%03d.img' % level

def qqtAdventureChatRibbonPath(level):
    # Retail 1..30 medals are a foreground layer, not the complete badge.
    # Restore their native ribbon. Its fixed first variant is decoration;
    # it must not introduce the competitive score's six-step sub-rank.
    if 1 <= level <= 30:
        return Level().getMinLevel(level, 1)
    return ''

# Retail ordinary room chat uses this no-family header (QQTSection RVA
# 0x1fd3d..0x1fd67). Staff lines have no family header; reuse that existing
# invisible form to mark a repaired line without changing its name or UIN.
qqtAdventureChatMarker = '/<kin=-1>'

def qqtAdventureChatMarkerLine(message):
    # Recognize the repaired staff prefix before parsing any player text as
    # a kin/name header. This is stateless: a redraw or module reload cannot
    # consume another level tag from the player's own message.
    if not message.startswith(qqtAdventureChatMarker): return 0
    rest = message[len(qqtAdventureChatMarker):]
    if not rest.startswith('/<level='): return 0
    end = rest.find('>')
    if end < 0: return 0
    value = rest[len('/<level='):end]
    if not value or len(value) > 10 or value.strip('0123456789'): return 0
    if qqtStaffBadgePath(long(value)): return 1
    return 0

def qqtAdventureStaffChatLine(message):
    # The native staff title path (room and lobby renderers, RVA 1f94b) emits
    # one plain "/<level=1700000101>Nick\xcb\xb5:Content" line with no
    # kin/level/name header, so the route below never matches it. Adventure
    # rooms prepend exactly one courage token plus a space to Content, which
    # would draw a second gold icon next to the staff badge. Keep the staff
    # badge, the nickname, the says marker and every player byte; drop only
    # that one server-shaped prefix.
    if not message.startswith('/<level='): return message
    badgeEnd = message.find('>')
    if badgeEnd < 0: return message
    badge = message[len('/<level='):badgeEnd]
    if (not badge or len(badge) > 10 or badge.strip('0123456789') or
            not qqtStaffBadgePath(long(badge))):
        return message
    says = '\xcb\xb5:'
    if isinstance(message, unicode): says = u'\u8bf4:'
    saysStart = message.find(says, badgeEnd + 1)
    if saysStart < 0: return message
    bodyStart = saysStart + len(says)
    body = message[bodyStart:]
    if not body.startswith('/<level='): return message
    pointEnd = body.find('>')
    if pointEnd < 0: return message
    point = body[len('/<level='):pointEnd]
    if (not point or len(point) > 10 or point.strip('0123456789') or
            qqtAdventureIconLevel(long(point)) < 0):
        return message
    content = body[pointEnd + 1:]
    # The server writes "<token> " + text. Requiring that whole shape keeps a
    # player's literal level tag anywhere else in the message untouched.
    if content[:1] != ' ' or len(content) < 2: return message
    # The explicit marker guard above keeps later passes inert even if the
    # player's text itself contains level/name tokens.
    return qqtAdventureChatMarker + message[:bodyStart] + content[1:]

def qqtAdventureChatLine(message):
    # QQTSection formats chat as kin/level/name + nickname, optionally "says:".
    # Older servers carry courage in a display token at the start of Content.
    # Move that one token to the existing nickname badge, leaving the native
    # name/UIN routing, staff badge, colors and player text byte-for-byte.
    if not isinstance(message, basestring):
        return message
    if qqtAdventureChatMarkerLine(message):
        return message
    if not message.startswith('/<kin='):
        return qqtAdventureStaffChatLine(message)
    nameStart = message.find('/<name=')
    if nameStart < 0: return message
    nameEnd = message.find('>', nameStart)
    if nameEnd < 0: return message
    says = '\xcb\xb5:'
    if isinstance(message, unicode): says = u'\u8bf4:'
    saysStart = message.find(says, nameEnd + 1)
    bodyStart = saysStart + len(says)
    if saysStart < 0:
        # The native compact "%s%s" format has no says separator. Skip
        # staff/name decorations and find the server's courage marker.
        bodyStart = message.find('/<level=', nameEnd + 1)
        while bodyStart >= 0:
            end = message.find('>', bodyStart)
            if end < 0: return message
            value = message[bodyStart + len('/<level='):end]
            if (value and len(value) <= 10 and not value.strip('0123456789')
                    and qqtAdventureIconLevel(long(value)) >= 0):
                break
            bodyStart = message.find('/<level=', end + 1)
        if bodyStart < 0: return message
    body = message[bodyStart:]
    if not body.startswith('/<level='): return message
    tokenEnd = body.find('>')
    if tokenEnd < 0: return message
    point = body[len('/<level='):tokenEnd]
    if (not point or len(point) > 10 or point.strip('0123456789') or
            qqtAdventureIconLevel(long(point)) < 0):
        return message
    badgeStart = message.rfind('/<level=', 0, nameStart)
    if badgeStart < 0: return message
    badgeEnd = message.find('>', badgeStart, nameStart)
    if badgeEnd < 0: return message
    previous = message[badgeStart + len('/<level='):badgeEnd]
    if (not previous or len(previous) > 10 or previous.strip('0123456789') or
            qqtStaffBadgePath(long(previous)) or
            qqtAdventureIconLevel(long(previous)) >= 0):
        return message
    content = body[tokenEnd + 1:]
    # Remove only the server-inserted separator; retain any player spaces.
    if content.startswith(' '): content = content[1:]
    return (message[:badgeStart] + body[:tokenEnd + 1] +
            message[badgeEnd + 1:bodyStart] + content)

def qqtInstallAdventureChatText(namespace):
    original = namespace.get('Win_SetColorText')
    if not original or getattr(original, 'qqtAdventureChatText', 0): return
    def setColorText(*args):
        if (len(args) >= 2 and isinstance(args[0], basestring) and
                args[0].find('chatList') >= 0):
            args = (args[0], qqtAdventureChatLine(args[1])) + args[2:]
        return original(*args)
    setColorText.qqtAdventureChatText = 1
    namespace['Win_SetColorText'] = setColorText

def qqtInstallAdventureChatPresentation():
    # Install at screen entry, after the existing room-state text hooks have
    # registered. Wrapping the native binding during module import would
    # break those hooks' original-function identity checks.
    import __main__
    import __builtin__
    qqtInstallAdventureChatText(globals())
    qqtInstallAdventureChatText(__main__.__dict__)
    qqtInstallAdventureChatText(__builtin__.__dict__)

def qqtAdventureIconsHello(inRoom=0):
    qqtInstallAdventureChatPresentation()
    # A fresh transport must opt in before receiving courage chat tokens.
    if inRoom:
        qqtSendFeatureCommand(1, '/qqt adventure-icons ready')
    else:
        qqtSendFeatureCommand(0, '/qqt adventure-icons ready')

def qqtInstallAdventureIconInit(screen, inRoom):
    original = screen.__dict__.get('OnInit')
    if not original or getattr(original, 'qqtAdventureReadyInit', 0): return
    def initialize(*args, **kwargs):
        result = original(*args, **kwargs)
        qqtAdventureIconsHello(inRoom)
        return result
    initialize.qqtAdventureReadyInit = 1
    screen.OnInit = initialize

# Retail OnEnter is the Return-key handler (send chat/confirm a password),
# not a screen-entry event. Announce on initialization even if no key is used.
for qqtAdventureScreenName, qqtAdventureInRoom in (
        ('UI_children_selRoom', 0), ('UI_children_room', 1)):
    qqtAdventureScreen = globals().get(qqtAdventureScreenName)
    if qqtAdventureScreen:
        qqtInstallAdventureIconInit(qqtAdventureScreen, qqtAdventureInRoom)

def qqtAdventureChatInBattle():
    # QQTSection prefixes room chat with the sender's competitive Point even
    # when a server has not supplied a real-courage display token. Suppress
    # only that legacy icon in the visible PVE game scene; repaired courage
    # headers still draw normally. Lobby, ordinary rooms and competitive retain
    # the retail lookup and staff/name/account routing stays untouched.
    try:
        return Win_GetCurScreen() == 'game' and Win_IsVisible('UI.game.pvePlayerList')
    except (NameError, AttributeError):
        return 0

def qqtInstallAdventureIconCallbacks(namespace):
    originalMain = namespace.get('ui_GetLevelMainPath')
    originalSub = namespace.get('ui_GetLevelSubPath')
    if not originalMain or not originalSub: return
    if getattr(originalMain, 'qqtAdventureIcons', 0): return
    def mainPath(point):
        badge = qqtStaffBadgePath(point)
        if badge: return badge
        level = qqtAdventureIconLevel(point)
        if level >= 0: return qqtAdventureIconPath(level)
        if qqtAdventureChatInBattle(): return ''
        return originalMain(point)
    def subPath(point):
        if qqtStaffBadgePath(point): return ''
        level = qqtAdventureIconLevel(point)
        if level >= 0: return qqtAdventureChatRibbonPath(level)
        if qqtAdventureChatInBattle(): return ''
        return originalSub(point)
    mainPath.qqtAdventureIcons = 1
    subPath.qqtAdventureIcons = 1
    namespace['ui_GetLevelMainPath'] = mainPath
    namespace['ui_GetLevelSubPath'] = subPath

qqtInstallAdventureIconCallbacks(globals())
# Native rich text evaluates the same callbacks through these namespaces.
# Hook only existing callbacks, preserving the original competitive lookup.
import __main__
import __builtin__
qqtInstallAdventureIconCallbacks(__main__.__dict__)
qqtInstallAdventureIconCallbacks(__builtin__.__dict__)
