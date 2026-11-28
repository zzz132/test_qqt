# coding: utf-8
# A narrow login-only ticker; the left-side characters remain unobstructed.
qqtProjectName = '堂屿旧梦'
qqtProjectDisclaimer = ('堂屿旧梦怀旧版 是基于热爱制作的玩家项目，定位始终明确：免费、非商业、以交流与体验为主。\n\n'
    '本项目属于粉丝自制的非营利复刻作品，不提供任何付费下载、付费特权或商业服务。\n'
    '项目中涉及的原始游戏素材、角色或相关知识产权归原权利方所有。\n'
    '若权利方认为存在不适合继续展示或宣传的内容，可通过邮箱联系处理。')
qqtProjectNoticeTitle = '免责声明'
qqtProjectNoticeRect = (20, 574, 760, 22)
qqtProjectNoticeWhite = (255, 255, 255, 255)
qqtProjectNoticePath = 'UI.login.qqtProjectNotice'
qqtProjectNoticeText = qqtProjectDisclaimer.replace('\n', ' ')
qqtProjectNoticeCells = []
qqtNoticeByte = 0
while qqtNoticeByte < len(qqtProjectNoticeText):
    qqtNoticeCount = 1
    if ord(qqtProjectNoticeText[qqtNoticeByte]) >= 128: qqtNoticeCount = 2
    qqtProjectNoticeCells.append(qqtProjectNoticeText[qqtNoticeByte:qqtNoticeByte+qqtNoticeCount])
    qqtNoticeByte += qqtNoticeCount
qqtProjectNoticeCells.extend([' '] * 12)
qqtProjectNoticeIndex = 0
qqtProjectNoticeElapsed = 0


def qqtProjectNoticeLine():
    words = []; used = 0
    for offset in range(len(qqtProjectNoticeCells)):
        cell = qqtProjectNoticeCells[(qqtProjectNoticeIndex+offset) % len(qqtProjectNoticeCells)]
        if used + len(cell) > 100: break
        words.append(cell); used += len(cell)
    return ''.join(words)


def qqtProjectNoticeTick(this):
    global qqtProjectNoticeIndex, qqtProjectNoticeElapsed
    if Win_GetCurScreen() != 'login':
        Win_Timer(qqtProjectNoticePath, 0)
        return
    qqtProjectNoticeElapsed += 50
    if qqtProjectNoticeElapsed >= 350:
        qqtProjectNoticeElapsed -= 350
        qqtProjectNoticeIndex = (qqtProjectNoticeIndex+1) % len(qqtProjectNoticeCells)
        Win_SetText(qqtProjectNoticePath+'.words', qqtProjectNoticeLine())


def qqtInstallLoginProjectNotice(screen):
    class Notice(TStatic):
        rect = qqtProjectNoticeRect
        initlayer = 10002
        style = 32768 | 64
        # The native HD painter scrolls its own high-resolution glyph texture.
        # This bounded GBK ticker is only the renderer-less fallback.
        visible = not globals().get('qqtSunnyLogin', False)
        OnTimer = qqtProjectNoticeTick
        class children:
            class horn(TStatic):
                rect = (2, -1, 45, 24)
                bkimage = 'object/ui/chat/btn_speaker.img'
            class words(TLabel):
                rect = (34, 0, 714, 22)
                caption = qqtProjectNoticeLine()
                textfont = 1
                textsize = 14
                textstyle = dt_left | dt_vcenter
                drawcolor = qqtProjectNoticeWhite
                textEdgeType = -1
    screen.children.qqtProjectNotice = Notice
    originalInit = screen.__dict__['OnInit']
    originalDenit = screen.__dict__.get('OnDenit')
    def init():
        global qqtProjectNoticeIndex, qqtProjectNoticeElapsed
        originalInit()
        qqtProjectNoticeIndex = 0
        qqtProjectNoticeElapsed = 0
        if not globals().get('qqtSunnyLogin', False):
            Win_SetText(qqtProjectNoticePath+'.words', qqtProjectNoticeLine())
            Win_Timer(qqtProjectNoticePath, 50)
    def denit():
        Win_Timer(qqtProjectNoticePath, 0)
        if originalDenit: originalDenit()
    screen.OnInit = init
    screen.OnDenit = denit


def qqtInstallSectionProjectFooter(screen):
    screen.children.billboard.visible = 0
    class FooterMask(TStatic):
        rect = (536, 585, 264, 15)
        initlayer = 100000
        def OnDraw():
            x, y, width, height = Win_GetRect('UI.selSect.qqtProjectFooter', value_channel_winrect)
            sc_drawBar(x, y, width, height, -16777216 + 12 * 65536 + 62 * 256 + 96)
    screen.children.qqtProjectFooter = FooterMask
