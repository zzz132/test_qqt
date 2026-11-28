# coding: utf-8
# Shared only by display screens. Inventory/forge/shop paths are never filtered.
import __builtin__ as qqtAppearanceBuiltins
import sys as qqtAppearanceSys
try:
    import qqtfeatures as qqtAppearanceDecorationNative
except ImportError:
    qqtAppearanceDecorationNative=None
if not hasattr(qqtAppearanceBuiltins,'qqtAppearanceDecorations'):
    qqtAppearanceBuiltins.qqtAppearanceDecorations={'original':Win_SetImg,'images':{},'applied':{}}
qqtAppearanceDecorations=qqtAppearanceBuiltins.qqtAppearanceDecorations
qqtAppearanceDecorationSlots={'bg':16,'frame':17,'enter':18,'namecard':19,'namecardbound':20}

def qqtAppearanceDecorationOwner(path):
    # All retail room/lobby namecard owners have a hidden uin label. Never
    # infer ownership from a display name or from an account's seat number.
    try: return long(Win_GetText(path+'.uin'))
    except (ValueError,TypeError,AttributeError): return 0

def qqtAppearanceDecorationValue(path,image):
    parts=path.split('.')
    parent,part='.'.join(parts[:-1]),parts[-1]
    owner=qqtAppearanceDecorationOwner(parent)
    if owner<=0 or not qqtAppearanceDecorationNative:return image
    try:
        masks=qqtAppearanceDecorationNative.appearance_matrix()
        column=2
        if owner==long(GetLocalUin()):column=0
        if not (masks[column]&(1<<qqtAppearanceDecorationSlots[part])):return ''
    except (AttributeError,TypeError,IndexError):pass
    return image

def qqtAppearanceDecorationPath(path):
    if not isinstance(path,str) or '.' not in path:return False
    part=path.split('.')[-1]
    if part not in qqtAppearanceDecorationSlots:return False
    return (path.startswith('UI.room.player') or path.startswith('UI.selRoom.playerListDlg.playerInfo') or
        path.startswith('UI.socialityDlg.playerListDlg.playerInfo'))

def qqtAppearanceSetImage(path,image,*args):
    if qqtAppearanceDecorationPath(path):
        qqtAppearanceDecorations['images'][path]=(image,args)
        image=qqtAppearanceDecorationValue(path,image)
        qqtAppearanceDecorations['applied'][path]=(image,args)
    return qqtAppearanceDecorations['original'](path,image,*args)

def qqtAppearanceBindImages():
    original=qqtAppearanceDecorations['original']
    for namespace in [globals(),vars(qqtAppearanceBuiltins)]+[vars(m) for m in qqtAppearanceSys.modules.values() if m]:
        if namespace.get('Win_SetImg') is original:namespace['Win_SetImg']=qqtAppearanceSetImage

def qqtAppearanceRefreshDecorations():
    qqtAppearanceBindImages()
    state=qqtAppearanceDecorations
    for path,(image,args) in state['images'].items():
        value=(qqtAppearanceDecorationValue(path,image),args)
        if state['applied'].get(path)!=value:
            state['original'](path,value[0],*args)
            state['applied'][path]=value
    Win_Timer('UI.qqtAppearanceDecorationTimer',250)

class QQTAppearanceDecorationTimer(TStatic):
    rect=(0,0,1,1)
    visible=0
    def OnInit():qqtAppearanceRefreshDecorations()
    def OnTimer():qqtAppearanceRefreshDecorations()
UI.children.qqtAppearanceDecorationTimer=QQTAppearanceDecorationTimer
qqtAppearanceBindImages()
