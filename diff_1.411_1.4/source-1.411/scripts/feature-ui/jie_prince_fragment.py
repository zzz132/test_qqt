# coding: utf-8
class QQTJiePrinceNotice(QQTBossSkillNotice):
    warningRoots = tuple(['UI.game.qqtJieWarning%d' % slot for slot in range(1, 3)])
    speechRoots = tuple(['UI.game.qqtJieSpeech%d' % slot for slot in range(1, 5)])
    speechY = 130
    speechRise = 18

    skillNames = {
        1: '暗黑杰王子 · 四向飞镖',
        2: '暗黑杰王子 · 逆向咒令',
        3: '暗黑杰王子 · 烟雾',
        4: '暗黑杰王子 · 慢慢胶锁定',
        5: '暗黑杰王子 · 糖泡锁定',
        7: '金色杰王子 · 负向问号',
        8: '金色杰王子 · 血包',
        9: '金色杰王子 · 四向飞镖',
        10: '金色杰王子 · 隐身',
        11: '金色杰王子 · 电网',
    }
    releaseTexts = {
        0x4a12: '暗黑杰王子 · 投出慢慢胶！',
        0x4a13: '烈焰守护！杰王子无敌 5 秒，四向飞镖齐发！',
        0x4b50: '金色杰王子 · 投出慢慢胶！',
    }

qqtJiePrinceNotice = QQTJiePrinceNotice()

def qqtJiePrincePump():
    if Win_GetCurScreen() != 'game':
        return
    native = globals().get('qqtNativeFeatures')
    if not native or not hasattr(native, 'jie_prince_view'):
        return
    labels, notices, warnings = native.jie_prince_view()
    reverseRoot = 'UI.game.qqtJieReverse'
    reverseVisible = 0
    for row in labels.split('|'):
        fields = row.split(',')
        if len(fields) != 5: continue
        try: kind, seconds, x, y = map(int, fields[1:])
        except (TypeError, ValueError): continue
        if kind == 3 and 1 <= seconds <= 5:
            Win_SetText(reverseRoot, '逆向 %d' % seconds)
            markY = y - 108
            if y < 128: markY = y + 12
            Win_SetRect(reverseRoot, value_channel_winrect, max(0, min(480, x - 60)), markY, 120, 18)
            reverseVisible = 1
            break
    Win_ShowWidget(reverseRoot, reverseVisible)
    lines = []
    if warnings:
        for row in warnings.split('|'):
            skill, seconds = map(int, row.split(','))
            lines.append('%s %d 秒后施放' % (qqtJiePrinceNotice.skillNames[skill], seconds))
    qqtJiePrinceNotice.showWarnings(lines)
    speeches = []
    for row in notices.split('|'):
        fields = row.split(',')
        if len(fields) != 4:
            continue
        try: skill, age = int(fields[0]), int(fields[3])
        except (TypeError, ValueError): continue
        text = qqtJiePrinceNotice.releaseTexts.get(skill)
        if text and 0 <= age < 1800:
            speeches.append((text, age / 1000.0))
    qqtJiePrinceNotice.showSpeeches(speeches)

class QQTJiePrincePump(TStatic):
    rect = (0, 0, 1, 1)
    def OnDraw(): qqtJiePrincePump()
UI.children.qqtJiePrincePump = QQTJiePrincePump
