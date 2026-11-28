# coding: utf-8
# Native labels share the game's coordinate system and font painter. They
# have no input handler and never capture gameplay keys or open a dialog.
def qqtPetrificationLabelClass():
    class Mark(QQTBossSkillLabel):
        pass
    return Mark
for qqtPetrifyID in range(1, 9):
    setattr(UI_children_game.children, 'qqtPetrify%d' % qqtPetrifyID,
            qqtPetrificationLabelClass())
class QQTPetrificationWarning(QQTBossSkillWarningLabel):
    pass
UI_children_game.children.qqtPetrifyWarning = QQTPetrificationWarning

# The retail NPC-talk callback ends at a disabled output routine. Reuse the
# game's TLabel/font/edge painter for its missing blue, upward-moving speech.
class QQTPetrificationSpeech(QQTBossSkillSpeechLabel):
    pass
UI_children_game.children.qqtPetrifySpeech = QQTPetrificationSpeech
