# coding: utf-8
class QQTBossSkillNotice:
    warningRoots = ()
    speechRoots = ()
    speechY = 140
    speechWidth = 552
    speechRise = 32

    def showWarnings(self, texts):
        for slot, root in enumerate(self.warningRoots):
            if slot < len(texts):
                Win_SetText(root, texts[slot])
                Win_ShowWidget(root, 1)
            else:
                Win_ShowWidget(root, 0)

    def showSpeeches(self, speeches):
        for slot, root in enumerate(self.speechRoots):
            if slot < len(speeches):
                text, age = speeches[slot]
                y = self.speechY + slot * 25 - int(age * self.speechRise)
                Win_SetText(root, text)
                Win_SetRect(root, value_channel_winrect, 16, y, self.speechWidth, 24)
                Win_ShowWidget(root, 1)
            else:
                Win_ShowWidget(root, 0)

    def players(self, account):
        names, mine = {}, 0
        for seat in range(8):
            try:
                player = GetSeatInfo(seat).player
                pid, uin = int(player.m_nPlayerID), long(player.m_dwUin)
                if uin:
                    names[pid] = GetPlayerNickNamebyUin(uin, 0).replace('\n', '')
                    if uin == account: mine = pid
            except (AttributeError, TypeError, ValueError, IndexError):
                continue
        return names, mine
