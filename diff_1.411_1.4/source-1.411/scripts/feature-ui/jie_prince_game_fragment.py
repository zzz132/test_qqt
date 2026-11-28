# coding: utf-8
class QQTJieReverseLabel(QQTBossSkillLabel):
    pass
UI_children_game.children.qqtJieReverse = QQTJieReverseLabel

for qqtJieSpeechID in range(1, 5):
    class QQTJiePrinceSpeech(QQTBossSkillSpeechLabel):
        rect = (16, 140, 552, 24)
    setattr(UI_children_game.children, 'qqtJieSpeech%d' % qqtJieSpeechID,
            QQTJiePrinceSpeech)
for qqtJieWarningID in range(1, 3):
    class QQTJiePrinceWarning(QQTBossSkillWarningLabel):
        rect = (24, 4 + (qqtJieWarningID - 1) * 22, 552, 22)
    setattr(UI_children_game.children, 'qqtJieWarning%d' % qqtJieWarningID,
            QQTJiePrinceWarning)
