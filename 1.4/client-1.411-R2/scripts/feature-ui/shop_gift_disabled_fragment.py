# coding: utf-8
# QQT_SHOP_GIFT_DISABLED_V1
# Retail gifts have three payment branches but one native send API. Block that
# API as well as the UI: retained callbacks and native script evaluation must
# not send REQUEST_PRESENT_COMMODITY after the button has been hidden.

def qqtShopGiftDisabled(*args, **kwargs):
    return 0

def qqtIsShopGiftPath(path):
    if not isinstance(path, basestring): return 0
    if path == 'UI.shop.donateDlg' or path.startswith('UI.shop.donateDlg.'):
        return 1
    if path == 'UI.shop.buyDlg.donateBtn': return 1
    # Some legacy skins expose the same shop action from a player menu.
    # Do not match chat donateInfo, C2C trading, marriage or reward UI.
    for menu in ('UI.playerMenu', 'UI.friendMenu', 'UI.room.playerMenu',
                 'UI.room.friendMenu', 'UI.selRoom.playerMenu', 'UI.selRoom.friendMenu'):
        for button in ('donateBtn', 'giftBtn', 'presentBtn', 'shopGiftBtn'):
            if path == menu + '.' + button: return 1
    return 0

def qqtInstallShopGiftGuards(namespace):
    namespace['PresentCommodity'] = qqtShopGiftDisabled
    namespace['setDonateDlg'] = qqtShopGiftDisabled
    def wrapVisibility(original):
        def guarded(path, value):
            if qqtIsShopGiftPath(path): value = 0
            return original(path, value)
        guarded.qqtShopGiftGuard = 1
        return guarded
    def wrapFocus(original):
        def guarded(*args):
            # Retail category buttons call Win_SetFocus() to clear focus
            # before changing subtype. Preserve that native zero-argument
            # form as well as explicit path calls and their optional args.
            if args and qqtIsShopGiftPath(args[0]): return 0
            return original(*args)
        guarded.qqtShopGiftGuard = 1
        return guarded
    for name in ('Win_ShowWidget', 'Win_EnableWidget'):
        original = namespace.get(name)
        if original and not getattr(original, 'qqtShopGiftGuard', 0):
            namespace[name] = wrapVisibility(original)
    for name in ('ui_setCapture', 'Win_SetFocus'):
        original = namespace.get(name)
        if original and not getattr(original, 'qqtShopGiftGuard', 0):
            namespace[name] = wrapFocus(original)

def qqtDisableShopGiftWidget(widget):
    widget.visible = 0
    # Retail declarations use 'enable'; 'enabled' is ignored by the engine.
    widget.enable = 0
    widget.rect = (0, 0, 0, 0)
    widget.OnClick = qqtShopGiftDisabled
    widget.OnEnter = qqtShopGiftDisabled

def qqtDisableShopGiftChildren(node, path):
    # Only walk declared children; never invoke a dynamic __getattr__ on a
    # native control, and never remove ordinary shop/friend/room navigation.
    children = getattr(node, '__dict__', {}).get('children')
    if children is None: return
    for name, child in children.__dict__.items():
        if name.startswith('__'): continue
        childPath = path + '.' + name
        if qqtIsShopGiftPath(childPath):
            qqtDisableShopGiftWidget(child)
        if childPath == 'UI.shop.donateDlg':
            controls = getattr(child, '__dict__', {}).get('children')
            if controls is not None:
                for controlName in ('confirm', 'receiveUin', 'text', 'checkRectQBPresent'):
                    control = controls.__dict__.get(controlName)
                    if control is not None: qqtDisableShopGiftWidget(control)
        # The UI tree contains hundreds of unrelated controls. Only these
        # branches can lead to the reviewed gift dialog or context menu.
        if childPath in ('UI.shop', 'UI.shop.buyDlg', 'UI.room', 'UI.selRoom',
                         'UI.playerMenu', 'UI.friendMenu', 'UI.room.playerMenu',
                         'UI.room.friendMenu', 'UI.selRoom.playerMenu', 'UI.selRoom.friendMenu'):
            qqtDisableShopGiftChildren(child, childPath)

qqtInstallShopGiftGuards(globals())
import __main__
import __builtin__
qqtInstallShopGiftGuards(__main__.__dict__)
qqtInstallShopGiftGuards(__builtin__.__dict__)
for qqtGiftRootName, qqtGiftRootPath in (('UI', 'UI'), ('UI_children_shop', 'UI.shop'),
                                       ('UI_children_room', 'UI.room'), ('UI_children_selRoom', 'UI.selRoom')):
    qqtGiftRoot = globals().get(qqtGiftRootName)
    if qqtGiftRoot is not None: qqtDisableShopGiftChildren(qqtGiftRoot, qqtGiftRootPath)
