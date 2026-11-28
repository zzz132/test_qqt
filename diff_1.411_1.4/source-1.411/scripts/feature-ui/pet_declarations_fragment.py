# coding: ascii
# Prepare native root windows before uiMain is handed to the UI builder.
# uiSelRoom installs their live callbacks/data later, after section entry.
import marshal as qqtPetDeclarationMarshal

def qqtPetDeclarationCode(code, names):
    for child in code.co_consts:
        if hasattr(child, 'co_code') and child.co_name == names[0]:
            if len(names) == 1: return child
            return qqtPetDeclarationCode(child, names[1:])
    raise RuntimeError('Missing retail pet declaration')

qqtPetDeclarationFile = file('res/uiRes/uiSelRoom.pyc', 'rb')
try:
    qqtPetDeclarationModule = qqtPetDeclarationMarshal.loads(qqtPetDeclarationFile.read()[8:])
finally:
    qqtPetDeclarationFile.close()
qqtPetDeclarationClass = qqtPetDeclarationCode(qqtPetDeclarationModule,
    ('UI_children_selRoom', 'children', 'petPan'))
qqtPetDeclarationFunction = type(lambda: None)
qqtPetDeclarationValues = qqtPetDeclarationFunction(qqtPetDeclarationClass, globals())()

class QQTEarlyPetPanel(TStatic): pass
for qqtPetName, qqtPetValue in qqtPetDeclarationValues.items():
    setattr(QQTEarlyPetPanel, qqtPetName, qqtPetValue)

class QQTEarlyPetBaseSkills(QQTEarlyPetPanel.children.baseSkillDlg):
    # gameUI builds children from this class's own __dict__, not inherited
    # attributes. Keep the three retail talent labels alongside the fourth.
    class children:
        skill0 = QQTEarlyPetPanel.children.baseSkillDlg.children.skill0
        skill1 = QQTEarlyPetPanel.children.baseSkillDlg.children.skill1
        skill2 = QQTEarlyPetPanel.children.baseSkillDlg.children.skill2
        class skill3(QQTEarlyPetPanel.children.baseSkillDlg.children.skill0):
            rect = (10, 77, 88, 18)
            textsize = 12
            textstyle = dt_center | dt_vcenter
            visible = 0
QQTEarlyPetPanel.children.baseSkillDlg = QQTEarlyPetBaseSkills

def qqtPetDeclarationPaths(control):
    for name in dir(control):
        if name.startswith('__'): continue
        value = getattr(control, name)
        if isinstance(value, str) and value.startswith('UI.selRoom.petPan'):
            setattr(control, name, 'UI.petPan' + value[len('UI.selRoom.petPan'):])
        elif hasattr(value, '__bases__'):
            qqtPetDeclarationPaths(value)
qqtPetDeclarationPaths(QQTEarlyPetPanel)
qqtMountPetBorders(QQTEarlyPetPanel)
UI.children.petPan = QQTEarlyPetPanel

class QQTEarlyRoomPetEntry(UI.children.guideBar.children.PetBtn):
    visible = 0
    initlayer = 1000
    def OnClick(this): return qqtRoomPetButton(this)
qqtPetBarRect = UI.children.guideBar.rect
qqtPetEntryRect = UI.children.guideBar.children.PetBtn.rect
QQTEarlyRoomPetEntry.rect = (qqtPetBarRect[0] + qqtPetEntryRect[0],
    qqtPetBarRect[1] + qqtPetEntryRect[1], qqtPetEntryRect[2], qqtPetEntryRect[3])
UI.children.qqtRoomPetEntry = QQTEarlyRoomPetEntry

class QQTEarlyRoomPetReadyNotice(UI.children.SysMsgbox):
    visible = 0
    def OnMsgBoxOk(handle): Win_ShowWidget('UI.qqtRoomPetReadyNotice', 0)
    OnMsgBoxCancel = OnMsgBoxOk
    class children:
        textlabel = UI.children.SysMsgbox.children.textlabel
        class yesbtn(UI.children.SysMsgbox.children.yesbtn):
            bkimage = 'object/ui/common/btn_confirm.img'
            defaultok = 1
QQTEarlyRoomPetReadyNotice.children.yesbtn.rect = (
    (UI.children.SysMsgbox.rect[2] - 44) // 2,
    UI.children.SysMsgbox.children.yesbtn.rect[1], 44, 32)
UI.children.qqtRoomPetReadyNotice = QQTEarlyRoomPetReadyNotice
