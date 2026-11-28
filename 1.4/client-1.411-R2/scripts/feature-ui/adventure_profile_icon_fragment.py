# coding: utf-8
# Keep the medal beside the real level, not beside the optional lower tier.
class QQTAdventureProfileIcon(TStatic, Static):
    rect = (38, 0, 25, 25)
    bkimage = ''
    # Same declared animation contract as the adventure HUD badge.
    framescheme = [(0, 99, 0, 99, 0, 99, 0, 99)]
    framespeed = 0.15
    loopspeed = 4.0

qqtAdventureTierChildren.qqtRankIcon = QQTAdventureProfileIcon
QQTAdventureTierLabel.rect = (12, 3, 24, 16)
# The enlarged badge ends at x=63/y=25. Keep the actual level and the next
# label outside it; the 20px legacy images still render at their native size.
QQTAdventureLevelValue.rect = (66, 3, 22, 16)
QQTAdventureCourageLabel.rect = (12, 26, 76, 16)
qqtOriginalAdventureIconProfile = qqtUpdateAdventureProfile

def qqtAdventureLevelForProjection(projected):
    level = 0
    for index in range(len(qqtAdventureTierStats)):
        if projected < qqtAdventureTierStats[index][5]: break
        level = index
    return level

def qqtUpdateAdventureProfile():
    qqtOriginalAdventureIconProfile()
    if not Win_IsVisible(uiPlayerInfoDlg): return
    detail = GetPlayerDetail()
    projected = long(detail.m_stGameInfo.m_dwExtPoint)
    level = qqtAdventureLevelForProjection(projected)
    Win_SetImg(uiPveInfoDlg + '.qqtRankIcon', qqtAdventureIconPath(level))
