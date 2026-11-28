# coding: utf-8
class QQTBossSkillLabel(TLabel):
    rect = (0, 20, 120, 18)
    visible = 0
    initlayer = 2000
    textfont = 1
    textsize = 12
    textstyle = dt_center | dt_vcenter
    drawcolor = (255, 235, 80, 255)
    textEdgeType = 1

class QQTBossSkillWarningLabel(QQTBossSkillLabel):
    rect = (24, 4, 552, 22)
    textsize = 14

class QQTBossSkillSpeechLabel(QQTBossSkillLabel):
    rect = (16, 140, 220, 24)
    textsize = 16
    drawcolor = (80, 170, 255, 255)
