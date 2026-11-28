# coding: utf-8
# QQT_FEATURE_UI_V1
qqtRemarkTarget = 0
qqtAppearanceMode = 0
try:
    import qqtfeatures as qqtNativeFeatures
    qqtAppearanceMode = qqtNativeFeatures.appearance_mode()
except (ImportError, AttributeError):
    qqtNativeFeatures = None

# A reserved server source UIN (zero) carries the opening-gift receipt over
# the existing private chat notification. Player chat always has a nonzero
# authenticated source UIN. Keep the receipt until the lobby screen exists.
qqtWelcomePrefix = 'QQT_WELCOME_GIFT|'
qqtWelcomePending = None
qqtWelcomeShowing = None
qqtWelcomeAcknowledged = {}

def qqtTryShowWelcomeNotice():
    global qqtWelcomePending, qqtWelcomeShowing
    if qqtWelcomePending is None or qqtWelcomeShowing is not None:
        return
    if Win_GetCurScreen() != 'selRoom':
        return
    nonce, message = qqtWelcomePending
    qqtWelcomePending = None
    qqtWelcomeShowing = nonce
    try:
        # The original UI helper selects the native one-button layout and
        # captures input; Win_ShowMsgBox only fills and opens that dialog.
        ui_msgBox(2)
        Win_ShowMsgBox(message, '欢迎礼包', 2, 'UI.SysMsgbox', -11)
    except Exception:
        qqtWelcomeShowing = None
        qqtWelcomePending = (nonce, message)

def qqtReceiveWelcomeNotice(message):
    global qqtWelcomePending
    if not message.startswith(qqtWelcomePrefix):
        return 0
    parts = message.split('|', 2)
    if len(parts) != 3 or len(parts[1]) != 32 or not parts[2]:
        return 0
    for character in parts[1]:
        if character not in '0123456789abcdef':
            return 0
    nonce = parts[1]
    if nonce in qqtWelcomeAcknowledged:
        qqtSendFeatureCommand(0, '/qqt welcome-ack ' + nonce)
        return 1
    if qqtWelcomeShowing == nonce or (qqtWelcomePending is not None and qqtWelcomePending[0] == nonce):
        return 1
    qqtWelcomePending = (nonce, parts[2])
    qqtTryShowWelcomeNotice()
    return 1

qqtOriginalMsgBoxResult = ui_OnMsgBoxResult
def ui_OnMsgBoxResult(handle, isOK):
    global qqtWelcomeShowing
    if handle != -11:
        return qqtOriginalMsgBoxResult(handle, isOK)
    if qqtWelcomeShowing is None:
        return
    nonce = qqtWelcomeShowing
    qqtWelcomeShowing = None
    if isOK:
        qqtWelcomeAcknowledged[nonce] = 1
        qqtSendFeatureCommand(0, '/qqt welcome-ack ' + nonce)
    qqtTryShowWelcomeNotice()

class QQTRemarkButton(TButton):
    rect = (0, 124, 67, 20)
    caption = '好友备注'
    bkcolor = (30, 60, 100, 255)
    drawcolor = (255, 255, 255, 255)
    def OnClick(this):
        global qqtRemarkTarget
        qqtRemarkTarget = friendUin
        Win_ShowWidget(uiPlayerMenu, 0)
        Win_SetText('UI.qqtRemark.title', '好友备注：' + friendName)
        Win_SetText('UI.qqtRemark.text', '')
        ui_setCapture('UI.qqtRemark')
        Win_SetFocus('UI.qqtRemark.text')

class QQTRemarkDialog(TDlg):
    rect = (220, 205, 360, 190)
    visible = 0
    initlayer = 999999
    bkcolor = (30, 45, 65, 255)
    def OnEscape():
        Win_ShowWidget('UI.qqtRemark', 0)
    class children:
        class title(TLabel):
            rect = (15, 15, 330, 24)
            drawcolor = (255, 255, 255, 255)
        class text(TEdit):
            rect = (15, 55, 330, 26)
            maxchar = 19
            bkcolor = (255, 255, 255, 255)
            drawcolor = (0, 0, 0, 255)
        class hint(title):
            rect = (15, 95, 330, 35)
            caption = '仅自己可见；最多19字节（约9个汉字）。\n保存空备注可恢复原昵称。'
        class save(QQTRemarkButton):
            rect = (15, 145, 150, 26)
            caption = '保存备注'
            def OnClick(this):
                qqtSendFeatureCommand(0, '/qqt remark ' + str(qqtRemarkTarget) + ' ' + Win_GetText('UI.qqtRemark.text'))
                Win_ShowWidget('UI.qqtRemark', 0)
        class close(save):
            rect = (195, 145, 150, 26)
            caption = '取消'
            def OnClick(this):
                Win_ShowWidget('UI.qqtRemark', 0)

UI.children.qqtRemark = QQTRemarkDialog
UI.children.playerMenu.children.qqtRemark = QQTRemarkButton
UI.children.playerMenu.rect = (110, 110, 67, 146)

def qqtFitPlayerMenu():
    Win_Move2Pos(uiPlayerMenu, max(0, min(733, Win_GetX(uiPlayerMenu))),
                 max(0, min(454, Win_GetY(uiPlayerMenu))))

UI.children.playerMenu.OnSelfShow = qqtFitPlayerMenu

def qqtMaskProfileUin(account):
    text = str(account)
    if len(text) < 3 or not text.isdigit() or long(text) <= 0:
        return '*'
    return text[0] + '*' * (len(text) - 2) + text[-1]

def qqtFillPrivateProfile(formatter):
    # Replace text before it reaches the native widget, including first open.
    # The formatter may belong to another screen's Python namespace.
    namespace = formatter.func_globals
    original = namespace['Win_SetText']
    def setProfileText(path, text):
        if path == uiPlayerInfoDlg + '.QQ':
            text = qqtMaskProfileUin(GetPlayerDetail().m_dwFriendUin)
        return original(path, text)
    namespace['Win_SetText'] = setProfileText
    try:
        return formatter()
    finally:
        namespace['Win_SetText'] = original

UI.children.playerInfoDlg.children.QQ.visible = 1
UI.children.playerInfoDlg.children.QQ.caption = '*'
UI.children.playerInfoDlg.children.avtUin.visible = 0

def qqtProfileAddFriend(this):
    global friendUin
    friendUin = int(GetPlayerDetail().m_dwFriendUin)
    nickname = GetPlayerNickNamebyUin(friendUin, 0).replace('\n', '')
    Win_ShowWidget(uiPlayerInfoDlg, 0)
    Win_SetText(uiAddFriendDlg + '.text', '')
    Win_SetFocus(uiAddFriendDlg + '.text')
    Win_SetText(uiAddFriendDlg + '.name', nickname)
    ui_setCapture(uiAddFriendDlg)

def qqtProfileDeleteFriend(this):
    account = int(GetPlayerDetail().m_dwFriendUin)
    Win_ShowWidget(uiPlayerInfoDlg, 0)
    DoFriendTask('', 0, account, 2)

def qqtProfilePrivateChat(this):
    name = Win_GetText(uiPlayerInfoDlg + '.nickName')
    account = int(GetPlayerDetail().m_dwFriendUin)
    Win_ShowWidget(uiPlayerInfoDlg, 0)
    NotifyWisper(name, account)

def qqtProfileSpark(this):
    global beSparkedUin, beSparkedNick
    beSparkedUin = int(GetPlayerDetail().m_dwFriendUin)
    beSparkedNick = Win_GetText(uiPlayerInfoDlg + '.nickName')
    Win_ShowWidget(uiPlayerInfoDlg, 0)
    PlaySound(soundLeave, 1)
    Win_SetText(uiSparkDlg + '.spouseName', beSparkedNick)
    ui_setCapture(uiSparkDlg)
    PlaySound(soundLeave, 1)

UI.children.playerInfoDlg.children.addFriendBtn.OnClick = qqtProfileAddFriend
UI.children.playerInfoDlg.children.deleteFriendBtn.OnClick = qqtProfileDeleteFriend
UI.children.playerInfoDlg.children.privateChatBtn.OnClick = qqtProfilePrivateChat
UI.children.playerInfoDlg.children.spark.OnClick = qqtProfileSpark

# The original guide-bar menu exposes the retired telephone customer-service
# destination through GCSBtn (btn_GCS.img / Navigate(3)).  Hide only that
# button; keep the other menu actions and the guide bar intact.
UI.children.menuDlg.children.GCSBtn.visible = 0

# Fixed release rewards are account-wide and survive re-adoption and logout.
# Generated from the same reviewed plan as the server; no bonus selection UI.
qqtPetCodexPrefix = '宠物图鉴|'
qqtPetCodexPending = 0
qqtPetCodexNativePending = 0
qqtPetCodexDeadline = 0
import time as qqtPetCodexTime
qqtPetCodexPage = 0
qqtPetCodexPageSize = 12
qqtPetCodexProtocol = 4
qqtPetCodexRequestSequence = 0
qqtPetCodexRequest = ''
qqtPetCodexIncoming = {}
qqtPetCodexIncomingHeader = None
qqtPetCodexSnapshotToken = ''
qqtPetCodexRetryAt = 0
qqtPetCodexRetries = 0
# BEGIN GENERATED PET CODEX DATA
qqtPetCodexCards = (
    (28047, '圣诞老人', 'S', 500, ('积分', '糖币')),
    (28049, '九尾狐', 'S', 500, ('勇气', '亲密')),
    (28042, '至尊火麒麟', 'S', 500, ('勇气', '糖币')),
    (28026, '熊猫大宝', 'S', 500, ('积分', '亲密')),
    (28050, '雪人', 'S', 500, ('积分', '勇气')),
    (28051, '白光虎', 'S', 500, ('勇气', '材料')),
    (28041, '神龙', 'S', 500, ('积分', '材料')),
    (28052, '海豚', 'S', 500, ('勇气', '材料')),
    (28057, '独角兽', 'S', 500, ('亲密', '材料')),
    (28079, '地狱火龙', 'S', 500, ('糖币', '亲密')),
    (28080, '沙漠乔驼', 'S', 500, ('勇气', '材料')),
    (28048, '寒光马', 'A', 250, ('材料', '亲密')),
    (28017, '光明火精灵', 'A', 250, ('积分', '糖币')),
    (28023, '紫光龙', 'A', 250, ('勇气', '材料')),
    (28031, '圣诞麋鹿', 'A', 250, ('材料', '糖币')),
    (28032, '机甲蝎', 'A', 250, ('糖币', '积分')),
    (28033, '幸运牛娃娃', 'A', 250, ('糖币', '亲密')),
    (28034, '丘比特', 'A', 250, ('亲密', '积分')),
    (28053, '嫦娥玉兔', 'A', 250, ('亲密', '勇气')),
    (28054, '乖乖虎', 'A', 250, ('糖币', '亲密')),
    (28055, '格里芬', 'A', 250, ('勇气', '材料')),
    (28056, '肥胖龙', 'A', 250, ('积分', '勇气')),
    (28029, '梦想宝宝', 'B', 200, ('积分',)),
    (28058, '贵妇犬', 'B', 200, ('亲密',)),
    (28024, '陆行鸟', 'B', 200, ('勇气',)),
    (28016, '黑暗火精灵', 'B', 200, ('积分',)),
    (28019, '流光龙', 'B', 200, ('勇气',)),
    (28045, '饲养快女', 'B', 200, ('积分',)),
    (28018, '小菜娃', 'B', 200, ('亲密',)),
    (28025, '粉便便', 'B', 200, ('材料',)),
    (28028, '爱心宝宝', 'B', 200, ('亲密',)),
    (28059, '孙小圣', 'B', 200, ('积分',)),
    (28060, '龙宝宝', 'B', 200, ('亲密',)),
    (28061, '帝黑星', 'B', 200, ('糖币',)),
    (28062, '彩雀', 'B', 200, ('糖币',)),
    (28063, '胖小丁', 'B', 200, ('材料',)),
    (28064, '宝石小鬼', 'C', 150, ('糖币',)),
    (28027, '咪咪猫', 'C', 150, ('亲密',)),
    (28040, 'No.1神兽', 'C', 150, ('材料',)),
    (28044, '螃蟹', 'C', 150, ('勇气',)),
    (28046, '暗夜使者', 'C', 150, ('糖币',)),
    (28065, '小蝴蝶', 'C', 150, ('积分',)),
    (28066, '肥松鼠', 'C', 150, ('勇气',)),
    (28067, '外星人', 'C', 150, ('材料',)),
    (28068, '龙猫', 'C', 150, ('积分',)),
    (28069, '幽灵王子', 'C', 150, ('勇气',)),
    (28070, '毛毛兽', 'C', 150, ('积分',)),
    (28071, '树苗', 'C', 150, ('糖币',)),
    (28072, '酷比兔子', 'C', 150, ('亲密',)),
    (28073, '糖果国王', 'C', 150, ('糖币',)),
    (28074, '新年兔子', 'D', 100, ('勇气',)),
    (28014, '爱情酷比', 'D', 100, ('积分',)),
    (28043, '红包Q', 'D', 100, ('糖币',)),
    (28008, '布鲁斯', 'D', 100, ('积分',)),
    (28013, '恩佐', 'D', 100, ('材料',)),
    (28010, '善战的恶魔', 'D', 100, ('勇气',)),
    (28075, '私房猫', 'D', 100, ('糖币',)),
    (28076, '飞骷髅', 'D', 100, ('材料',)),
    (28077, '小雪兔', 'D', 100, ('材料',)),
    (28078, '炯炯有神', 'D', 100, ('积分',)),
    (28038, '爱情Q哥', 'D', 100, ('亲密',)),
    (28039, '爱情Q妹', 'D', 100, ('亲密',)),
    (28006, '勤劳米多', 'D', 100, ('材料',)),
    (28036, '旺旺狗', 'D', 100, ('糖币',)),
    (28085, '小萝莉', 'A', 250, ('积分', '糖币')),
)
qqtPetCodexCollectionCards = (
    (28081, '幽糖巫喵', 'B', (250,), ('糖币',)),
    (28082, '绯月魅喵', 'A', (300, 300), ('积分', '糖币')),
    (28083, '霜月猫爵', 'S', (600, 300), ('积分', '勇气')),
    (28084, '夜幕猫爵', 'A', (300, 300), ('积分', '材料')),
    (28086, '缀夜星', 'S', (600, 600), ('积分', '糖币')),
)
qqtPetCodexSnapshotCards = qqtPetCodexCards + qqtPetCodexCollectionCards
qqtPetCodexCollectionBonusVersion = '789965297'
qqtPetSaleCards = (
    (28047, '圣诞老人', 'S'),
    (28048, '寒光马', 'A'),
    (28049, '九尾狐', 'S'),
    (28042, '至尊火麒麟', 'S'),
    (28026, '熊猫大宝', 'S'),
    (28050, '雪人', 'S'),
    (28051, '白光虎', 'S'),
    (28041, '神龙', 'S'),
    (28052, '海豚', 'S'),
    (28017, '光明火精灵', 'A'),
    (28023, '紫光龙', 'A'),
    (28031, '圣诞麋鹿', 'A'),
    (28032, '机甲蝎', 'A'),
    (28033, '幸运牛娃娃', 'A'),
    (28034, '丘比特', 'A'),
    (28053, '嫦娥玉兔', 'A'),
    (28054, '乖乖虎', 'A'),
    (28055, '格里芬', 'A'),
    (28056, '肥胖龙', 'A'),
    (28057, '独角兽', 'S'),
    (28029, '梦想宝宝', 'B'),
    (28058, '贵妇犬', 'B'),
    (28024, '陆行鸟', 'B'),
    (28016, '黑暗火精灵', 'B'),
    (28019, '流光龙', 'B'),
    (28045, '饲养快女', 'B'),
    (28018, '小菜娃', 'B'),
    (28025, '粉便便', 'B'),
    (28028, '爱心宝宝', 'B'),
    (28059, '孙小圣', 'B'),
    (28060, '龙宝宝', 'B'),
    (28061, '帝黑星', 'B'),
    (28062, '彩雀', 'B'),
    (28063, '胖小丁', 'B'),
    (28064, '宝石小鬼', 'C'),
    (28027, '咪咪猫', 'C'),
    (28040, 'No.1神兽', 'C'),
    (28044, '螃蟹', 'C'),
    (28046, '暗夜使者', 'C'),
    (28065, '小蝴蝶', 'C'),
    (28066, '肥松鼠', 'C'),
    (28067, '外星人', 'C'),
    (28068, '龙猫', 'C'),
    (28069, '幽灵王子', 'C'),
    (28070, '毛毛兽', 'C'),
    (28071, '树苗', 'C'),
    (28072, '酷比兔子', 'C'),
    (28073, '糖果国王', 'C'),
    (28074, '新年兔子', 'D'),
    (28014, '爱情酷比', 'D'),
    (28043, '红包Q', 'D'),
    (28008, '布鲁斯', 'D'),
    (28013, '恩佐', 'D'),
    (28010, '善战的恶魔', 'D'),
    (28075, '私房猫', 'D'),
    (28076, '飞骷髅', 'D'),
    (28077, '小雪兔', 'D'),
    (28078, '炯炯有神', 'D'),
    (28038, '爱情Q哥', 'D'),
    (28039, '爱情Q妹', 'D'),
    (28006, '勤劳米多', 'D'),
    (28036, '旺旺狗', 'D'),
    (28079, '地狱火龙', 'S'),
    (28080, '沙漠乔驼', 'S'),
    (28081, '幽糖巫喵', 'B'),
    (28082, '绯月魅喵', 'A'),
    (28083, '霜月猫爵', 'S'),
    (28084, '夜幕猫爵', 'A'),
    (28085, '小萝莉', 'A'),
    (28086, '缀夜星', 'S'),
)
# END GENERATED PET CODEX DATA
qqtContentPetPrices = {}
try:
    qqtContentPetFile = open('config/activity-content/pets.tsv','rb')
    try: qqtContentPetRows = qqtContentPetFile.read(65536).split('\n')
    finally: qqtContentPetFile.close()
    for qqtContentPetRow in qqtContentPetRows:
        if not qqtContentPetRow: continue
        qqtContentPetFields = qqtContentPetRow.split('\t')
        if len(qqtContentPetFields)!=2: raise ValueError('bad pet catalog')
        qqtContentPetID,qqtContentPetPrice = map(int,qqtContentPetFields)
        if qqtContentPetID<33000 or qqtContentPetID>33999 or qqtContentPetPrice<0 or qqtContentPetPrice>10000000: raise ValueError('bad pet catalog')
        if qqtContentPetPrice:
            import itemCFG as qqtContentPetItems
            qqtContentPetEntry = qqtContentPetItems.itemList[qqtContentPetID]
            if qqtContentPetEntry[0]!='petcard': raise ValueError('bad pet card')
            qqtContentPetPrices[qqtContentPetID]=qqtContentPetPrice
            qqtPetSaleCards += ((qqtContentPetID,qqtContentPetEntry[2],'-'),)
except IOError:
    pass


def qqtPetCodexPercent(basisPoints, target=None):
    if target == '亲密': basisPoints = basisPoints // 5
    if basisPoints % 100 == 0: return '%d%%' % (basisPoints // 100)
    return '%d.%d%%' % (basisPoints // 100, (basisPoints % 100) // 10)

qqtPetCodexStates = {}
qqtPetCodexSnapshot = None
qqtPetCodexComplete = 0
qqtPetCodexVisible = 0
qqtPetCodexAccount = 0
qqtPetCodexViewPage = 0
qqtPetCodexCollection = 0
qqtPetCodexFilter = 0
qqtPetCodexGrade = 0
qqtPetCodexSelected = 0
qqtPetCodexVisibleCards = []
qqtPetCodexError = ''
qqtPetCodexStateText = ('未激活', '已获得·未激活', '已生效', '待生效')
qqtPetCodexStateColor = ((102,120,131,255), (5,110,170,255), (36,114,57,255), (155,94,16,255))
qqtPetCodexGrades = ('全部', 'S', 'A', 'B', 'C', 'D')
qqtPetCodexTargets = {'积分':'竞技积分', '勇气':'探险勇气', '糖币':'结算糖币', '亲密':'夫妻亲密', '材料':'探险材料'}

def qqtPetCodexFiltered():
    if qqtPetCodexCollection: return qqtPetCodexCollectionCards
    result = []
    for card in qqtPetCodexCards:
        if qqtPetCodexGrade and card[2] != qqtPetCodexGrades[qqtPetCodexGrade]: continue
        state = qqtPetCodexStates.get(card[0], -1)
        if qqtPetCodexFilter == 1 and state != 2: continue
        if qqtPetCodexFilter == 2 and state != 3: continue
        if qqtPetCodexFilter == 3 and state not in (0, 1): continue
        result.append(card)
    return result

def qqtPetCodexSelect(index):
    global qqtPetCodexSelected
    if index < 0 or index >= len(qqtPetCodexVisibleCards): return
    qqtPetCodexSelected = qqtPetCodexVisibleCards[index][0]
    qqtShowPetCodexPage()

def qqtPetCodexDetail(card):
    root = 'UI.qqtPetCodex.detail'
    Win_ShowWidget(root, card is not None)
    if card is None: return
    cardID, name, rank, basisPoints, targets = card
    Win_SetText(root+'.name', name)
    Win_SetText(root+'.rank', rank+'级')
    # Shared native icon helper accounts for a trimmed frame's origin and
    # sets both source and destination rectangles, not just its widget size.
    qqtActivityDrawIcon(root+'.icon', 'res/uiRes/icon/petcard/petcard%d.img'%cardID, 80, 80)
    qqtDrawPetBorder(root+'.border', qqtPetCardBorder(cardID), 80, 80)
    state = -1
    if qqtPetCodexComplete: state = qqtPetCodexStates.get(cardID, -1)
    status, note, note2 = '读取中', '正在读取账号放生记录', '加成以服务器记录为准'
    color = (87,113,129,255)
    if qqtPetCodexError and not qqtPetCodexComplete: status, note = '读取失败', '请点击刷新图鉴重试'
    if state >= 0:
        status = ('未激活', '已获得 · 尚未激活', '已生效 · 永久累计', '待生效 · 次日开启')[state]
        color = qqtPetCodexStateColor[state]
        note = ('需获得并培养对应宠物', '宠物满4级后放生可激活', '已计入账号今日加成', '北京时间 次日00:00生效')[state]
        note2 = ('满4级放生后次日生效', '出售宠物卡不会激活', '无需携带，永久保留', '今日加成暂不包含此项')[state]
    if qqtPetCodexCollection and (state >= 0 or not qqtPetCodexError):
        if state >= 0: status, color = qqtPetCodexCollectionStatus(state)
        note, note2 = '首次领养自动点亮', '北京时间 次日00:00生效'
        if state == 2: note, note2 = '已计入账号今日加成', '无需携带，永久保留'
        if state == 3: note, note2 = '北京时间 次日00:00生效', '收藏记录永久保留'
    Win_SetText(root+'.status', status)
    Win_SetDrawColor(root+'.status', *color)
    Win_SetText(root+'.note', note)
    Win_SetText(root+'.note2', note2)
    for slot in range(2):
        present = slot < len(targets)
        Win_ShowWidget(root+'.bonusLabel%d'%slot, present)
        Win_ShowWidget(root+'.bonusValue%d'%slot, present)
        if present:
            target = targets[slot]
            rate = basisPoints
            if qqtPetCodexCollection: rate = basisPoints[slot]
            Win_SetText(root+'.bonusLabel%d'%slot, qqtPetCodexTargets[target])
            Win_SetText(root+'.bonusValue%d'%slot, '+'+qqtPetCodexPercent(rate,target))

def qqtPetCodexCollectionStatus(state):
    return ('未收藏', '已收藏', '已收藏 · 已生效', '已收藏 · 待生效')[state], qqtPetCodexStateColor[state]

def qqtPetCodexRulesText():
    if qqtPetCodexCollection: return '首次领养永久点亮，次日北京时间00:00生效。'
    return '满4级放生后次日生效，同种不叠加。'

def qqtPetCodexSwitchTab(collection):
    global qqtPetCodexCollection, qqtPetCodexFilter, qqtPetCodexGrade, qqtPetCodexViewPage, qqtPetCodexSelected
    if collection == qqtPetCodexCollection or qqtPetCodexProtocol != 4: return
    qqtPetCodexCollection = collection
    qqtPetCodexFilter, qqtPetCodexGrade, qqtPetCodexViewPage, qqtPetCodexSelected = 0, 0, 0, 0
    if qqtPetCodexComplete and not qqtPetCodexPending and not qqtPetCodexError:
        Win_SetText('UI.qqtPetCodex.progress', qqtPetCodexRulesText())
    qqtPetCodexSummary()
    qqtShowPetCodexPage()

def qqtShowPetCodexPage():
    global qqtPetCodexVisibleCards, qqtPetCodexViewPage, qqtPetCodexSelected
    root = 'UI.qqtPetCodex'
    rows = qqtPetCodexFiltered()
    pages = max(1, (len(rows)+11)//12)
    qqtPetCodexViewPage = min(max(0,qqtPetCodexViewPage), pages-1)
    start = qqtPetCodexViewPage*12
    qqtPetCodexVisibleCards = rows[start:start+12]
    ids = [card[0] for card in qqtPetCodexVisibleCards]
    if qqtPetCodexSelected not in ids:
        qqtPetCodexSelected = 0
        if ids: qqtPetCodexSelected = ids[0]
    selected = None
    for index in range(12):
        path = root+'.card%d'%index
        present = index < len(qqtPetCodexVisibleCards)
        Win_ShowWidget(path, present)
        if not present: continue
        card = qqtPetCodexVisibleCards[index]
        cardID, name, rank, basisPoints, targets = card
        chosen = cardID == qqtPetCodexSelected
        if chosen: selected = card
        Win_SetImg(path, 'object/ui/task/qqt_codex_card%d.img'%int(chosen))
        qqtActivityDrawIcon(path+'.icon', 'res/uiRes/icon/petcard/petcard%d.img'%cardID,50,50)
        qqtDrawPetBorder(path+'.border', qqtPetCardBorder(cardID), 50, 50)
        Win_SetText(path+'.label', name)
        Win_SetText(path+'.rank', rank)
        state = -1
        if qqtPetCodexComplete: state = qqtPetCodexStates.get(cardID, -1)
        text, color = '读取中', (87,113,129,255)
        if qqtPetCodexError and not qqtPetCodexComplete: text = '读取失败'
        if state >= 0:
            if qqtPetCodexCollection: text, color = qqtPetCodexCollectionStatus(state)
            else: text, color = qqtPetCodexStateText[state], qqtPetCodexStateColor[state]
        Win_SetText(path+'.status', text)
        Win_SetDrawColor(path+'.status', *color)
    qqtPetCodexDetail(selected)
    Win_ShowWidget(root+'.empty', not rows)
    Win_SetText(root+'.page', '%d / %d'%(qqtPetCodexViewPage+1,pages))
    for name,enabled in (('previous',qqtPetCodexComplete and qqtPetCodexViewPage>0),
                         ('next',qqtPetCodexComplete and qqtPetCodexViewPage+1<pages)):
        Win_EnableWidget(root+'.'+name, enabled)
    for index in range(4):
        path = root+'.filter%d'%index
        Win_ShowWidget(path, not qqtPetCodexCollection)
        kind, color = 'white', (21,76,105,255)
        if index == qqtPetCodexFilter: kind, color = 'blue', (255,255,255,255)
        width = 80
        if index == 0: width = 63
        Win_SetImg(path, 'object/ui/task/qqt_ui_%s_%d_26.img'%(kind,width))
        Win_SetDrawColor(path,*color)
        Win_EnableWidget(path,qqtPetCodexComplete)
    Win_ShowWidget(root+'.grade', not qqtPetCodexCollection)
    Win_EnableWidget(root+'.grade',qqtPetCodexComplete)
    Win_SetText(root+'.grade', '评级：'+qqtPetCodexGrades[qqtPetCodexGrade]+' >')
    for index in range(2):
        kind, color = 'white', (21,76,105,255)
        if index == qqtPetCodexCollection: kind, color = 'blue', (255,255,255,255)
        path = root+'.tab%d'%index
        Win_SetImg(path,'object/ui/task/qqt_ui_%s_106_25.img'%kind)
        Win_SetDrawColor(path,*color)
        Win_EnableWidget(path,qqtPetCodexProtocol == 4)

def qqtPetCodexFinishLoading(message):
    global qqtPetCodexPending, qqtPetCodexDeadline, qqtPetCodexNativePending
    qqtPetCodexPending = 0
    qqtPetCodexNativePending = 0
    qqtPetCodexDeadline = 0
    # Keep a small UI-thread watchdog while visible, including the help child.
    # It closes stale account data if the player logs out or starts a match.
    Win_Timer('UI.qqtPetCodex', 250)
    Win_SetText('UI.qqtPetCodex.progress', message)

def qqtPetCodexReadFailed(message):
    global qqtPetCodexStates, qqtPetCodexSnapshot, qqtPetCodexComplete, qqtPetCodexError
    if qqtPetCodexProtocol == 4 and qqtPetCodexComplete:
        message = message+' 当前显示上次读取结果。'
    else:
        qqtPetCodexStates, qqtPetCodexSnapshot = {}, None
        qqtPetCodexComplete = 0
    qqtPetCodexError = message
    if qqtPetCodexProtocol == 4: qqtPetCodexTrace('failed')
    qqtPetCodexFinishLoading(message)
    qqtPetCodexSummary()
    qqtShowPetCodexPage()

def qqtPetCodexSummary():
    root = 'UI.qqtPetCodex'
    summary, pending, width = '读取中', '', 0
    values = ['--']*5
    if qqtPetCodexError: summary = '读取失败'
    if qqtPetCodexComplete:
        version,total,activated = qqtPetCodexSnapshot[:3]
        if qqtPetCodexCollection:
            collected, waiting = 0, 0
            bonuses = dict.fromkeys(qqtPetCodexTargets, 0)
            for cardID, name, rank, rates, targets in qqtPetCodexCollectionCards:
                state = qqtPetCodexStates.get(cardID, 0)
                if state: collected += 1
                if state == 3: waiting += 1
                if state == 2:
                    for target, rate in zip(targets, rates): bonuses[target] += rate
            total = len(qqtPetCodexCollectionCards)
            summary = '已收藏 %d / %d'%(collected,total)
            pending = '%d种待生效'%waiting
            width = collected*100//max(1,total)
            values = ['+'+qqtPetCodexPercent(bonuses[target],target) for target in ('积分','勇气','糖币','亲密','材料')]
        else:
            total = len(qqtPetCodexCards)
            summary = '已生效 %d / %d'%(activated,total)
            width = min(100,activated*100//max(1,total))
            values = ['+'+qqtPetCodexPercent(value) for value in qqtPetCodexSnapshot[3:]]
            pending = '%d种待生效'%len([card for card in qqtPetCodexCards if qqtPetCodexStates.get(card[0]) == 3])
            if version == 2: pending = '旧版记录'
    Win_SetText(root+'.count', summary)
    Win_SetText(root+'.pendingCount', pending)
    Win_ShowWidget(root+'.fill',width>0)
    Win_SetDrawTexRect(root+'.fill',0,0,max(1,width),12)
    Win_SetDrawWinRect(root+'.fill',0,0,max(1,width),12)
    subtitle = '已激活图鉴可永久累计加成'
    if qqtPetCodexCollection: subtitle = '今日珍藏宠物图鉴加成'
    Win_SetText(root+'.subtitle', subtitle)
    for index in range(5):
        Win_SetText(root+'.value%d'%index,values[index])

def qqtPetCodexCatalogVersion():
    return qqtPetCodexCollectionBonusVersion

def qqtPetCodexTrace(event):
    # Launcher layout: runtime/client-patched beside runtime/logs. Diagnostics
    # are bounded and optional on read-only/legacy installations; never let
    # a logging failure interrupt the UI. One account file and one rotation.
    try:
        import os
        directory = os.path.join(os.getcwd(),'..','logs')
        if not os.path.isdir(directory): return
        path = os.path.join(directory,'pet-codex-%d.log'%GetLocalUin())
        if os.path.isfile(path) and os.path.getsize(path)>65536:
            if os.path.isfile(path+'.old'): os.remove(path+'.old')
            os.rename(path,path+'.old')
        handle = open(path,'a')
        try: handle.write('time=%d request=%s received=%d event=%s\n'%(long(qqtPetCodexTime.time()),qqtPetCodexRequest,len(qqtPetCodexIncoming),event))
        finally: handle.close()
    except Exception:
        pass

def qqtPetCodexStartSnapshot():
    global qqtPetCodexRequestSequence, qqtPetCodexRequest, qqtPetCodexPending, qqtPetCodexDeadline
    global qqtPetCodexIncoming, qqtPetCodexIncomingHeader, qqtPetCodexSnapshotToken
    global qqtPetCodexRetryAt, qqtPetCodexRetries, qqtPetCodexError, qqtPetCodexNativePending
    qqtPetCodexRequestSequence += 1
    qqtPetCodexRequest = '%d-%d'%(long(qqtPetCodexTime.time()*1000),qqtPetCodexRequestSequence)
    qqtPetCodexIncoming, qqtPetCodexIncomingHeader, qqtPetCodexSnapshotToken = {},None,''
    now = qqtPetCodexTime.time()
    qqtPetCodexPending, qqtPetCodexDeadline, qqtPetCodexRetryAt, qqtPetCodexRetries = 1,now+15,now+3,0
    qqtPetCodexError, qqtPetCodexNativePending = '',0
    Win_SetText('UI.qqtPetCodex.progress','正在读取图鉴 0 / %d页...'%((len(qqtPetCodexSnapshotCards)+11)//12))
    Win_Timer('UI.qqtPetCodex',250)
    qqtPetCodexSendSnapshot()

def qqtPetCodexSendSnapshot():
    command = '/qqt petcodex 4 %s %s'%(qqtPetCodexRequest,qqtPetCodexCatalogVersion())
    if qqtPetCodexSnapshotToken:
        missing = [str(i) for i in range((len(qqtPetCodexSnapshotCards)+11)//12) if i not in qqtPetCodexIncoming]
        command += ' '+qqtPetCodexSnapshotToken+' '+','.join(missing)
    ready = getattr(globals().get('qqtNativeFeatures'),'pet_codex_notice_ready',None)
    try:
        if ready and ready(): command += ' raw'
        sent = qqtSendFeatureCommand(Win_GetCurScreen()=='room',command)
        if not sent: qqtPetCodexReadFailed('查询发送失败，请重新进入小区后刷新。')
    except Exception:
        qqtPetCodexReadFailed('查询发送失败，请重新进入小区后刷新。')
    qqtPetCodexTrace('send retry=%d'%qqtPetCodexRetries)

def qqtPetCodexPumpSnapshot():
    global qqtPetCodexRetryAt, qqtPetCodexRetries
    now = qqtPetCodexTime.time()
    if now >= qqtPetCodexDeadline:
        qqtPetCodexTrace('timeout')
        qqtPetCodexReadFailed('图鉴回复超时，请点击刷新重试。')
    elif now >= qqtPetCodexRetryAt and qqtPetCodexRetries < 2:
        qqtPetCodexRetries += 1
        qqtPetCodexRetryAt = now+3
        qqtPetCodexSendSnapshot()

def qqtPetCodexSnapshotMessage(message):
    global qqtPetCodexIncomingHeader, qqtPetCodexSnapshotToken
    global qqtPetCodexStates, qqtPetCodexSnapshot, qqtPetCodexComplete
    if message.startswith('宠物图鉴4错误|'):
        parts = message.split('|')
        if len(parts)!=3 or parts[1]!=qqtPetCodexRequest: return 1
        messages = {'catalog':'客户端与服务器图鉴目录不一致，请更新客户端。',
            'busy':'服务器繁忙，请稍后刷新。','query':'服务器查询图鉴失败，请稍后刷新。',
            'unavailable':'服务器图鉴暂不可用，请稍后刷新。','expired':'图鉴快照已过期，请刷新重试。',
            'invalid':'图鉴查询格式不兼容，请更新客户端与服务端。'}
        qqtPetCodexTrace('error='+parts[2])
        qqtPetCodexReadFailed(messages.get(parts[2],'图鉴读取失败，请刷新重试。'))
        return 1
    if not message.startswith('宠物图鉴4|'): return 0
    parts = message.split('|')
    if len(parts)<2 or parts[1]!=qqtPetCodexRequest: return 1
    if qqtPetCodexTime.time() >= qqtPetCodexDeadline:
        qqtPetCodexReadFailed('图鉴回复超时，请刷新重试。')
        return 1
    try:
        if len(parts)!=9: raise ValueError('record')
        prefix,request,token,catalog,day,page,pages,header,body = parts
        if catalog!=qqtPetCodexCatalogVersion():
            qqtPetCodexReadFailed('客户端与服务器图鉴目录不一致，请更新客户端。')
            return 1
        if not token or len(token)>40 or len(day)!=10: raise ValueError('snapshot')
        page,pages = int(page),int(pages)
        if pages!=(len(qqtPetCodexSnapshotCards)+11)//12 or page<0 or page>=pages: raise ValueError('page')
        values = header.split(',')
        if len(values)!=7 or [v for v in values if not v.isdigit()]: raise ValueError('header')
        values = [int(v) for v in values]
        if values[0]!=len(qqtPetCodexSnapshotCards) or values[1]>len(qqtPetCodexCards): raise ValueError('catalog')
        identity = (token,day,header)
        if qqtPetCodexIncomingHeader is not None and identity!=qqtPetCodexIncomingHeader: raise ValueError('mixed snapshot')
        states = {}
        expected = [card[0] for card in qqtPetCodexSnapshotCards[page*12:page*12+12]]
        collectionIDs = [card[0] for card in qqtPetCodexCollectionCards]
        for row in body.split(';'):
            fields = row.split(',')
            if len(fields)!=2 or not fields[0].isdigit() or fields[1] not in ('0','1','2','3'): raise ValueError('state')
            cardID,state = int(fields[0]),int(fields[1])
            if cardID not in expected or cardID in states: raise ValueError('card')
            if cardID in collectionIDs and state == 1: raise ValueError('collection state')
            states[cardID] = state
        if len(states)!=len(expected): raise ValueError('missing card')
        if page in qqtPetCodexIncoming and states!=qqtPetCodexIncoming[page]: raise ValueError('duplicate')
        qqtPetCodexIncomingHeader,qqtPetCodexSnapshotToken = identity,token
        qqtPetCodexIncoming[page] = states
        Win_SetText('UI.qqtPetCodex.progress','正在读取图鉴 %d / %d页...'%(len(qqtPetCodexIncoming),pages))
        qqtPetCodexTrace('page=%d snapshot=%s'%(page,token))
        if len(qqtPetCodexIncoming)==pages:
            combined = {}
            for states in qqtPetCodexIncoming.values(): combined.update(states)
            if len([card for card in qqtPetCodexCards if combined.get(card[0])==2])>values[1]: raise ValueError('total')
            qqtPetCodexStates,qqtPetCodexSnapshot,qqtPetCodexComplete = combined,[3]+values,1
            qqtPetCodexFinishLoading(qqtPetCodexRulesText())
            qqtPetCodexSummary()
            qqtShowPetCodexPage()
            qqtPetCodexTrace('complete snapshot='+token)
    except (ValueError,TypeError,OverflowError):
        qqtPetCodexTrace('malformed')
        qqtPetCodexReadFailed('图鉴回复数据不完整或不兼容，请刷新重试。')
    return 1

def qqtPetCodexTick(this):
    qqtPetCodexPump()
    if qqtPetCodexVisible: Win_Timer('UI.qqtPetCodex',250)

def qqtPetCodexPump():
    if not qqtPetCodexVisible: return
    if Win_GetCurScreen() not in ('selRoom', 'room') or GetLocalUin()!=qqtPetCodexAccount:
        qqtClosePetCodex()
        return
    if not qqtPetCodexPending: return
    drain = globals().get('qqtDrainAdventureNotices')
    if drain: drain()
    if qqtPetCodexProtocol == 4:
        if qqtPetCodexPending: qqtPetCodexPumpSnapshot()
        return
    if qqtPetCodexPending and qqtPetCodexTime.time() >= qqtPetCodexDeadline:
        if qqtPetCodexTryLegacy(): return
        qqtPetCodexReadFailed('读取超时，请点击刷新。')

def qqtPetCodexTryLegacy():
    if not qqtPetCodexNativePending: return 0
    qqtRequestPetCodexPage(qqtPetCodexPage, 0)
    return 1

def qqtRequestPetCodexPage(page, useNative=1):
    global qqtPetCodexPending, qqtPetCodexPage, qqtPetCodexDeadline, qqtPetCodexNativePending
    pages = (len(qqtPetCodexCards)+11)//12
    if not qqtPetCodexVisible or page < 0 or page >= pages: return
    qqtPetCodexPage, qqtPetCodexPending = page, 1
    qqtPetCodexDeadline = qqtPetCodexTime.time()+10
    Win_SetText('UI.qqtPetCodex.progress','正在读取全部图鉴 %d / %d...'%(page+1,pages))
    Win_Timer('UI.qqtPetCodex',250)
    command = '/qqt petcodex 3 %d'%page
    native = globals().get('qqtNativeFeatures')
    ready = getattr(native, 'pet_codex_notice_ready', None)
    qqtPetCodexNativePending = 0
    if useNative and ready and ready():
        command += ' raw'
        qqtPetCodexNativePending = 1
    try:
        if Win_GetCurScreen() == 'room': sent = qqtSendFeatureCommand(1,command)
        else: sent = qqtSendFeatureCommand(0,command)
        if not sent: qqtPetCodexReadFailed('查询发送失败，请重新进入小区后刷新。')
    except Exception:
        qqtPetCodexReadFailed('查询发送失败，请重新进入小区后刷新。')

def qqtPetCodexTurnPage(direction):
    global qqtPetCodexViewPage
    if not qqtPetCodexComplete: return
    pages = max(1,(len(qqtPetCodexFiltered())+11)//12)
    page = qqtPetCodexViewPage+direction
    if page<0 or page>=pages: return
    qqtPetCodexViewPage = page
    qqtShowPetCodexPage()

def qqtPetCodexSetFilter(index):
    global qqtPetCodexFilter, qqtPetCodexViewPage
    if not qqtPetCodexComplete or index not in (0,1,2,3): return
    qqtPetCodexFilter, qqtPetCodexViewPage = index, 0
    qqtShowPetCodexPage()

def qqtPetCodexNextGrade():
    global qqtPetCodexGrade, qqtPetCodexViewPage
    if not qqtPetCodexComplete: return
    qqtPetCodexGrade = (qqtPetCodexGrade+1)%len(qqtPetCodexGrades)
    qqtPetCodexViewPage = 0
    qqtShowPetCodexPage()

def qqtUpdatePetCodexMessage(message):
    global qqtPetCodexSnapshot, qqtPetCodexComplete
    if not qqtPetCodexPending or not qqtPetCodexVisible:
        return message.startswith('宠物图鉴4|') or message.startswith('宠物图鉴4错误|')
    if GetLocalUin()!=qqtPetCodexAccount:
        qqtClosePetCodex()
        return 0
    if qqtPetCodexProtocol == 4:
        if qqtPetCodexSnapshotMessage(message): return 1
        if message.startswith('宠物图鉴读取失败：查询格式无效。'):
            qqtPetCodexReadFailed('服务端尚未支持新版图鉴，请更新服务端。')
            return 1
        if message.startswith('宠物图鉴暂不可用') or message.startswith('宠物图鉴读取失败'):
            qqtPetCodexReadFailed('服务器查询图鉴失败，请稍后刷新。')
            return 1
        return 0
    if qqtPetCodexTime.time() >= qqtPetCodexDeadline:
        if qqtPetCodexTryLegacy(): return 0
        qqtPetCodexReadFailed('读取超时，请点击刷新。')
        return 0
    if message == '宠物图鉴读取失败：查询格式无效。' and qqtPetCodexTryLegacy(): return 1
    if message.startswith('宠物图鉴暂不可用。') or message.startswith('宠物图鉴读取失败'):
        qqtPetCodexReadFailed('读取失败，请刷新或更新服务端。')
        return 1
    if not message.startswith(qqtPetCodexPrefix): return 0
    payload = message[len(qqtPetCodexPrefix):]
    blocks = payload.split('|')
    if len(blocks)!=2:
        if payload.startswith('28047,'):
            qqtPetCodexReadFailed('当前服务端尚未启用新图鉴，请更新。')
            return 1
        return 0
    header = blocks[0].split(',')
    if len(header)!=9: return 0
    for value in header:
        if not value.isdigit(): return 0
    values = [int(value) for value in header]
    version,page,total,activated = values[:4]
    if version not in (2,3) or page!=qqtPetCodexPage or total!=len(qqtPetCodexCards) or activated>total: return 0
    expected = qqtPetCodexCards[page*12:page*12+12]
    records = blocks[1].split(';')
    if len(records)!=len(expected): return 0
    states = {}
    for record in records:
        parts = record.split(',')
        allowed = ('0','1','2')
        if version == 3: allowed = ('0','1','2','3')
        if len(parts)!=2 or not parts[0].isdigit() or parts[1] not in allowed: return 0
        cardID = int(parts[0])
        if cardID in states: return 0
        states[cardID] = int(parts[1])
    activeOnPage = 0
    for card in expected:
        if card[0] not in states: return 0
        if states[card[0]] == 2: activeOnPage += 1
    if activeOnPage > activated: return 0
    snapshot = values[:1]+values[2:]
    # Do not mix daily totals across midnight or a server-side GM edit.
    if qqtPetCodexSnapshot is not None and snapshot!=qqtPetCodexSnapshot:
        qqtPetCodexReadFailed('图鉴记录已变化，请点击刷新。')
        return 1
    qqtPetCodexSnapshot = snapshot
    qqtPetCodexStates.update(states)
    if page+1 < (total+11)//12:
        qqtRequestPetCodexPage(page+1)
        return 1
    if len(qqtPetCodexStates)!=total:
        qqtPetCodexReadFailed('图鉴记录不完整，请点击刷新。')
        return 1
    qqtPetCodexComplete = 1
    message = '满4级放生后次日生效，同种不叠加。'
    if version == 2: message = '旧版服务端未提供待生效记录；请更新服务端。'
    qqtPetCodexFinishLoading(message)
    qqtPetCodexSummary()
    qqtShowPetCodexPage()
    return 1

import __builtin__ as qqtCodexReceivers
qqtCodexReceivers.qqtUpdatePetCodexMessage = qqtUpdatePetCodexMessage

def qqtPetCodexRefresh():
    global qqtPetCodexStates, qqtPetCodexSnapshot, qqtPetCodexComplete, qqtPetCodexError
    global qqtPetCodexFilter, qqtPetCodexGrade, qqtPetCodexViewPage
    if not qqtPetCodexVisible or qqtPetCodexPending: return
    if qqtPetCodexProtocol == 4:
        qqtPetCodexStartSnapshot()
        qqtPetCodexSummary()
        qqtShowPetCodexPage()
        return
    qqtPetCodexStates, qqtPetCodexSnapshot = {}, None
    qqtPetCodexComplete, qqtPetCodexError = 0, ''
    qqtPetCodexFilter, qqtPetCodexGrade, qqtPetCodexViewPage = 0, 0, 0
    qqtPetCodexSummary()
    qqtShowPetCodexPage()
    qqtRequestPetCodexPage(0)

def qqtOpenPetCodex():
    global qqtPetCodexVisible, qqtPetCodexAccount
    if Win_GetCurScreen() not in ('selRoom','room'): return
    qqtClosePetCodex()
    qqtPetCodexVisible, qqtPetCodexAccount = 1, GetLocalUin()
    ui_setCapture('UI.qqtPetCodex')
    qqtPetCodexRefresh()

def qqtClosePetCodex():
    global qqtPetCodexPending, qqtPetCodexDeadline, qqtPetCodexNativePending, qqtPetCodexVisible
    global qqtPetCodexStates, qqtPetCodexSnapshot, qqtPetCodexComplete
    global qqtPetCodexRequest, qqtPetCodexIncoming, qqtPetCodexIncomingHeader, qqtPetCodexSnapshotToken
    global qqtPetCodexCollection
    qqtPetCodexCollection = 0
    qqtPetCodexPending, qqtPetCodexNativePending, qqtPetCodexDeadline, qqtPetCodexVisible = 0,0,0,0
    qqtPetCodexStates, qqtPetCodexSnapshot, qqtPetCodexComplete = {},None,0
    qqtPetCodexRequest, qqtPetCodexIncoming, qqtPetCodexIncomingHeader, qqtPetCodexSnapshotToken = '',{},None,''
    Win_Timer('UI.qqtPetCodex',0)
    Win_ShowWidget('UI.qqtPetCodexHelp',0)
    Win_ShowWidget('UI.qqtPetCodex',0)

def qqtPetCodexHelpOpen():
    if qqtPetCodexVisible: ui_setCapture('UI.qqtPetCodexHelp')

def qqtPetCodexHelpClose():
    Win_ShowWidget('UI.qqtPetCodexHelp',0)
    if qqtPetCodexVisible: ui_setCapture('UI.qqtPetCodex')


class QQTPetCodexButton(TButton):
    # Original profile: action buttons occupy y=248..275, tabs y=285..316,
    # avatar preview x=245..341/y=317..413, details x=0..264/y=298..471.
    rect = (250, 430, 86, 31)
    # Above the empty right edge of the profile details panel, below the avatar.
    initlayer = 200001
    bkimage = 'object/ui/task/qqt_pet_codex_entry.img'
    framescheme = [(0, 0, 1, 1, 1, 1, 0, 0)]
    caption = '' # The single-line caption is baked into the original-style skin.
    drawflag = 32
    def OnClick(this): qqtOpenPetCodex()

def qqtPetCodexLabel(bounds, text='', color=(21,76,105,255), size=12, center=0):
    class Label(TLabel, Static):
        rect = bounds
        caption = text
        drawcolor = color
        textsize = size
        textEdgeType = -1
        drawflag = 32
        textstyle = dt_vcenter
    if center: Label.textstyle = dt_center | dt_vcenter
    return Label

def qqtPetCodexButtonControl(bounds, text, action, kind='white'):
    class Button(TButton):
        rect = bounds
        caption = text
        bkimage = 'object/ui/task/qqt_ui_%s_%d_%d.img'%(kind,bounds[2],bounds[3])
        framescheme = [(0,0,0,0,1,1,0,0)]
        drawcolor = (21,76,105,255)
        textsize = 12
        textEdgeType = -1
        drawflag = 32
        textstyle = dt_center | dt_vcenter
        def OnClick(this): action()
    return Button

class QQTPetCodexDialog(TDlg):
    rect = (40,26,720,548)
    visible = 0
    initlayer = 1000001
    darkBG = 0
    bkimage = 'object/ui/task/qqt_codex_panel.img'
    def OnDraw(): qqtPetCodexPump()
    def OnEscape(): qqtClosePetCodex()
    OnTimer = qqtPetCodexTick
    class children:
        subtitle = qqtPetCodexLabel((408,25,264,20),'已激活图鉴可永久累计加成',(255,255,255,255))
        tab0 = qqtPetCodexButtonControl((26,64,106,25),'常规宠物',lambda:qqtPetCodexSwitchTab(0))
        tab1 = qqtPetCodexButtonControl((138,64,106,25),'珍藏宠物',lambda:qqtPetCodexSwitchTab(1))
        count = qqtPetCodexLabel((257,65,123,20),'读取中',(5,110,170,255))
        pendingCount = qqtPetCodexLabel((494,65,82,20),'',(155,94,16,255))
        class fill(TStatic, Static):
            rect = (385,70,100,12)
            bkimage = 'object/ui/task/qqt_codex_fill.img'
            visible = 0
        help = qqtPetCodexButtonControl((578,64,106,25),'图鉴说明',qqtPetCodexHelpOpen)
        detailTitle = qqtPetCodexLabel((475,172,210,26),'宠物详情')
        grade = qqtPetCodexButtonControl((354,172,102,26),'评级：全部 >',qqtPetCodexNextGrade)
        empty = qqtPetCodexLabel((24,300,434,40),'暂无符合条件的宠物',(87,113,129,255),center=1)
        progress = qqtPetCodexLabel((25,481,670,22),'满4级放生后次日生效，同种不叠加。',(87,113,129,255))
        sell = qqtPetCodexButtonControl((24,509,114,26),'出售宠物卡',lambda:qqtOpenPetSale())
        previous = qqtPetCodexButtonControl((168,509,74,26),'上一页',lambda:qqtPetCodexTurnPage(-1))
        page = qqtPetCodexLabel((250,509,54,26),'1 / 6',center=1)
        next = qqtPetCodexButtonControl((315,509,74,26),'下一页',lambda:qqtPetCodexTurnPage(1))
        refresh = qqtPetCodexButtonControl((579,509,114,26),'刷新图鉴',qqtPetCodexRefresh)
        class close(TButton):
            rect = (680,8,22,22)
            bkimage = 'object/ui/common/btn_cross.img'
            def OnClick(this): qqtClosePetCodex()
        class detail(TStatic, Static):
            rect = (468,209,229,264)
            class children:
                rank = qqtPetCodexLabel((13,8,42,24),'',(153,98,10,255),14)
                name = qqtPetCodexLabel((59,8,158,24),'',size=16)
                class icon(TStatic, Static):
                    rect = (74,40,80,80)
                border = qqtPetBorderWidget((74,40,80,80))
                status = qqtPetCodexLabel((13,123,203,22),'',center=1)
                bonusLabel0 = qqtPetCodexLabel((24,153,96,22),'',(87,113,129,255))
                bonusLabel1 = qqtPetCodexLabel((24,176,96,22),'',(87,113,129,255))
                bonusValue0 = qqtPetCodexLabel((139,153,65,22),'',(36,114,57,255),14,1)
                bonusValue1 = qqtPetCodexLabel((139,176,65,22),'',(36,114,57,255),14,1)
                note = qqtPetCodexLabel((9,216,211,22),'',center=1)
                note2 = qqtPetCodexLabel((14,236,204,22),'',(87,113,129,255),center=1)

def qqtMakePetCodexCard(index):
    class Card(TButton):
        rect = (24+index%4*110,209+index//4*90,104,84)
        bkimage = 'object/ui/task/qqt_codex_card0.img'
        framescheme = [(0,0,0,0,0,0,0,0)]
        def OnClick(this): qqtPetCodexSelect(index)
        class children:
            class icon(TStatic, Static):
                rect = (27,2,50,50)
            border = qqtPetBorderWidget((27,2,50,50))
            label = qqtPetCodexLabel((3,52,98,16),'',center=1)
            rank = qqtPetCodexLabel((8,6,16,20),'',(153,98,10,255),14)
            status = qqtPetCodexLabel((3,67,98,16),'',center=1)
    return Card

def qqtPetCodexFilterButton(index):
    x,width = ((24,63),(93,80),(179,80),(265,80))[index]
    return qqtPetCodexButtonControl((x,172,width,26),('全部','已生效','待生效','未激活')[index],lambda:qqtPetCodexSetFilter(index))

for qqtCardIndex in range(12):
    setattr(QQTPetCodexDialog.children,'card%d'%qqtCardIndex,qqtMakePetCodexCard(qqtCardIndex))
for qqtCodexIndex in range(4):
    setattr(QQTPetCodexDialog.children,'filter%d'%qqtCodexIndex,qqtPetCodexFilterButton(qqtCodexIndex))
for qqtCodexIndex in range(5):
    setattr(QQTPetCodexDialog.children,'stat%d'%qqtCodexIndex,
            qqtPetCodexLabel((35+qqtCodexIndex*132,103,110,22),('竞技积分','探险勇气','结算糖币','夫妻亲密','探险材料')[qqtCodexIndex],(87,113,129,255),center=1))
    setattr(QQTPetCodexDialog.children,'value%d'%qqtCodexIndex,
            qqtPetCodexLabel((35+qqtCodexIndex*132,125,110,26),'--',(5,110,170,255),18,1))

class QQTPetCodexHelpDialog(TDlg):
    rect = (148,113,504,374)
    visible = 0
    initlayer = 1000002
    darkBG = 0
    bkimage = 'object/ui/task/qqt_codex_help.img'
    def OnDraw(): qqtPetCodexPump()
    def OnEscape(): qqtPetCodexHelpClose()
    class children:
        heading = qqtPetCodexLabel((40,74,420,24),'如何点亮图鉴',(5,110,170,255),16)
        number0 = qqtPetCodexLabel((40,108,28,24),'01',(153,98,10,255),14)
        number1 = qqtPetCodexLabel((40,140,28,24),'02',(153,98,10,255),14)
        number2 = qqtPetCodexLabel((40,172,28,24),'03',(153,98,10,255),14)
        step0 = qqtPetCodexLabel((75,108,385,24),'宠物达到4级后，在宠物界面放生。')
        step1 = qqtPetCodexLabel((75,140,385,24),'每种宠物只需成功激活一次。')
        step2 = qqtPetCodexLabel((75,172,385,24),'新增加成于次日00:00（北京时间）生效。')
        permanent = qqtPetCodexLabel((40,215,420,24),'永久保留 · 自动累计 · 无需携带',(36,114,57,255))
        note0 = qqtPetCodexLabel((40,244,420,24),'常规宠物须达到4级并放生，重复放生只激活一次。',(87,113,129,255))
        note1 = qqtPetCodexLabel((40,267,420,24),'珍藏宠物首次领养永久点亮，次日00:00生效。',(87,113,129,255))
        note2 = qqtPetCodexLabel((40,290,420,24),'出售宠物卡不会激活图鉴。',(87,113,129,255))
        confirm = qqtPetCodexButtonControl((185,326,134,28),'我知道了',qqtPetCodexHelpClose,'gold')
        class close(TButton):
            rect = (464,8,22,22)
            bkimage = 'object/ui/common/btn_cross.img'
            def OnClick(this): qqtPetCodexHelpClose()

UI.children.qqtPetCodex = QQTPetCodexDialog
UI.children.qqtPetCodexHelp = QQTPetCodexHelpDialog
UI.children.playerInfoDlg.children.qqtPetCodexButton = QQTPetCodexButton


# An explicit, one-card sale is separate from collection activation/release.
# The server quotes inventory and owns price, expiry and atomic replay. Never
# infer an inventory quantity from codex ownership or a currently active pet.
qqtPetSalePrices = {'S': 40000, 'A': 800, 'B': 800, 'C': 200, 'D': 100}

def qqtPetSaleUnitPrice(row):
    if row[0] in qqtContentPetPrices: return qqtContentPetPrices[row[0]]
    if row[0] == 28052: return 4000
    return qqtPetSalePrices[row[2]]

qqtPetSalePageSize = 6
qqtPetSaleDefaults = {'account': 0, 'open': 0, 'page': 0, 'phase': 'idle',
    'card': None, 'token': '', 'price': 0, 'quantity': 0, 'expires': 0,
    'deadline': 0, 'retry': 0, 'message': '', 'context': None}
qqtPetSaleState = qqtPetSaleDefaults.copy()
qqtPetSaleSeenTokens = {}

def qqtPetSaleSyncAccount():
    account = 0
    try:
        account = long(GetLocalUin())
    except Exception:
        pass
    if account < 1 or account > long('4294967295'): account = 0
    if account == qqtPetSaleState['account']: return 0
    qqtPetSaleState.clear()
    qqtPetSaleState.update(qqtPetSaleDefaults)
    qqtPetSaleState['account'] = account
    qqtPetSaleSeenTokens.clear()
    Win_Timer('UI.qqtPetSale', 0)
    Win_ShowWidget('UI.qqtPetSale', 0)
    return 1

def qqtPetSaleReady():
    native = globals().get('qqtNativeFeatures')
    ready = getattr(native, 'pet_sale_notice_ready', None)
    if not callable(ready): return 0
    try:
        return bool(ready())
    except Exception:
        return 0

def qqtPetSaleCard(cardID):
    for row in qqtPetSaleCards:
        if row[0] == cardID: return row
    return None

def qqtPetSaleClearSelection(message):
    qqtPetSaleState.update({'phase': 'idle', 'card': None, 'token': '',
        'price': 0, 'quantity': 0, 'expires': 0, 'deadline': 0,
        'retry': 0, 'message': message})

def qqtPetSaleRender():
    state = qqtPetSaleState
    if not state['open']: return
    ready = qqtPetSaleReady()
    screen = Win_GetCurScreen()
    state['context'] = (screen, ready)
    allowed = screen == 'selRoom' and ready and state['account'] > 0
    locked = state['phase'] in ('quoting', 'selling')
    start = state['page'] * qqtPetSalePageSize
    for index in range(qqtPetSalePageSize):
        path = 'UI.qqtPetSale.card%d' % index
        if start + index >= len(qqtPetSaleCards):
            Win_ShowWidget(path, 0)
            continue
        row = qqtPetSaleCards[start + index]
        Win_ShowWidget(path, 1)
        mark = ''
        if state['card'] == row[0]: mark = '已选 '
        Win_SetText(path, '%s%s  %s级' % (mark, row[1], row[2]))
        Win_EnableWidget(path, bool(allowed and not locked))
    pages = (len(qqtPetSaleCards) + qqtPetSalePageSize - 1) // qqtPetSalePageSize
    Win_SetText('UI.qqtPetSale.page', '第%d / %d页' % (state['page'] + 1, pages))
    Win_EnableWidget('UI.qqtPetSale.previous', not locked and state['page'] > 0)
    Win_EnableWidget('UI.qqtPetSale.next', not locked and state['page'] + 1 < pages)
    row = qqtPetSaleCard(state['card'])
    selected = '尚未选择宠物卡'
    quote = '选择后查询背包数量；不会出售现役宠物。'
    if row:
        selected = '已选：%s（%s级）' % (row[1], row[2])
        quote = '正在查询背包数量与单张价格…'
        if state['phase'] in ('quoted', 'selling'):
            quote = '本次出售1张：%d糖币；报价时背包数量：%d张' % (state['price'], state['quantity'])
    Win_SetText('UI.qqtPetSale.selected', selected)
    Win_SetText('UI.qqtPetSale.quote', quote)
    message = state['message'] or '请先选择卡片，核对报价后再点确认。'
    if screen != 'selRoom': message = '仅小区大厅可售卡；房间内只读，请先返回大厅。'
    elif not ready: message = '需要支持安全售卡通知的新版客户端，请更新。'
    Win_SetText('UI.qqtPetSale.status', message)
    caption = '确认出售1张'
    if state['phase'] == 'quoting':
        caption = '等待报价'
        if state['retry']: caption = '重新查询此卡'
    if state['phase'] == 'selling':
        caption = '等待出售结果'
        if state['retry']: caption = '重试同一笔出售'
    Win_SetText('UI.qqtPetSale.confirm', caption)
    canConfirm = state['phase'] == 'quoted' or (state['phase'] in ('quoting', 'selling') and state['retry'])
    Win_EnableWidget('UI.qqtPetSale.confirm', bool(allowed and canConfirm))

def qqtPetSaleSend(command):
    # Keep the existing dedicated feature transport so these clicks never
    # consume normal chat quota; the helper resets native destination routing.
    account = qqtPetSaleState['account']
    try:
        if (account < 1 or long(GetLocalUin()) != account or
                Win_GetCurScreen() != 'selRoom' or not qqtPetSaleReady()): return 0
        return bool(qqtSendFeatureCommand(0, command, account))
    except Exception:
        # Sending can fail after the server accepted the request. Keep
        # an unresolved sale token; only an explicit click may retry a read.
        return 0

def qqtPetSaleSelect(index):
    if qqtPetSaleSyncAccount(): return
    state = qqtPetSaleState
    if (not state['open'] or Win_GetCurScreen() != 'selRoom' or
            not qqtPetSaleReady() or state['phase'] in ('quoting', 'selling')): return
    if index < 0 or index >= qqtPetSalePageSize: return
    pos = state['page'] * qqtPetSalePageSize + index
    if pos >= len(qqtPetSaleCards): return
    row = qqtPetSaleCards[pos]
    if state['phase'] == 'quoted' and state['card'] == row[0]: return
    qqtPetSaleClearSelection('正在查询库存与报价，请稍候…')
    state.update({'phase': 'quoting', 'card': row[0], 'deadline': qqtPetCodexTime.time() + 10})
    qqtPetSaleRender()
    sent = qqtPetSaleSend('/qqt petsell quote %d' % row[0])
    if qqtPetSaleSyncAccount(): return
    if not sent and state['phase'] == 'quoting':
        state['deadline'] = 0
        state['retry'] = 1
        state['message'] = '查询结果尚未确认；可重新查询此卡，不会出售。'
        qqtPetSaleRender()

def qqtPetSaleTurnPage(direction):
    if qqtPetSaleSyncAccount(): return
    state = qqtPetSaleState
    if not state['open'] or state['phase'] in ('quoting', 'selling'): return
    page = state['page'] + direction
    pages = (len(qqtPetSaleCards) + qqtPetSalePageSize - 1) // qqtPetSalePageSize
    if page < 0 or page >= pages: return
    state['page'] = page
    qqtPetSaleClearSelection('')
    qqtPetSaleRender()

def qqtPetSaleConfirm():
    if qqtPetSaleSyncAccount(): return
    state = qqtPetSaleState
    if (not state['open'] or Win_GetCurScreen() != 'selRoom' or not qqtPetSaleReady() or
            state['phase'] not in ('quoting', 'quoted', 'selling')): return
    if state['phase'] == 'quoting':
        if not state['retry']: return
        # Explicit recovery of a lost read only, always the same card. A
        # delayed earlier quote can be invalidated by the server's newer
        # token, but can never sell a different card or trigger a write.
        state.update({'retry': 0, 'deadline': qqtPetCodexTime.time() + 10,
                      'message': '正在重新查询同一卡片；收到报价后仍需确认。'})
        qqtPetSaleRender()
        sent = qqtPetSaleSend('/qqt petsell quote %d' % state['card'])
        if qqtPetSaleSyncAccount(): return
        if not sent and state['phase'] == 'quoting':
            state.update({'deadline': 0, 'retry': 1,
                          'message': '查询结果尚未确认；可重新查询此卡，不会出售。'})
            qqtPetSaleRender()
        return
    if state['phase'] == 'selling' and not state['retry']: return
    if state['phase'] == 'quoted' and qqtPetCodexTime.time() >= state['expires']:
        qqtPetSaleClearSelection('报价已过期；请重新选择卡片并核对报价。')
        qqtPetSaleRender()
        return
    state.update({'phase': 'selling', 'retry': 0, 'deadline': qqtPetCodexTime.time() + 10,
                  'message': '正在出售1张，请等待结果；请勿重复操作。'})
    command = '/qqt petsell sell %d %s' % (state['card'], state['token'])
    qqtPetSaleRender()
    sent = qqtPetSaleSend(command)
    if qqtPetSaleSyncAccount(): return
    if not sent and state['phase'] == 'selling':
        state['deadline'] = 0
        state['retry'] = 1
        state['message'] = '出售结果尚未确认；重试仍只处理同一笔。'
        qqtPetSaleRender()

def qqtPetSaleToken(token):
    if len(token) != 32: return 0
    for character in token:
        if character not in '0123456789abcdef': return 0
    return 1

def qqtPetSaleNumber(value):
    if not value or len(value) > 10: return 0
    for character in value:
        if character not in '0123456789': return 0
    return long(value) <= long('4294967295')

def qqtUpdatePetSaleMessage(payload):
    # Called only by qqtDrainAdventureNotices after matching the local UIN.
    if qqtPetSaleSyncAccount(): return 0
    state = qqtPetSaleState
    if state['account'] < 1 or state['phase'] == 'idle' or len(payload) > 192: return 0
    parts = payload.split('|')
    if len(parts) not in (4, 6) or not qqtPetSaleNumber(parts[1]): return 0
    cardID = long(parts[1])
    if cardID != state['card']: return 0
    row = qqtPetSaleCard(cardID)
    if row is None: return 0
    if parts[0] == 'error':
        if len(parts) != 4: return 0
        if state['phase'] == 'quoting':
            if parts[2] != '-': return 0
        elif state['phase'] == 'selling':
            if parts[2] != state['token']: return 0
        else: return 0
        messages = {'bad_request': '请求未执行，请更新客户端后重试。',
            'lobby_only': '仅大厅可处理；请返回大厅后重试。',
            'not_sellable': '此物品不能作为宠物卡出售。',
            'missing': '背包中没有这张宠物卡；现役宠物不会出售。',
            'quote_invalid': '报价已失效，未成交；请重新选择并核对。',
            'money_limit': '糖币余额已达上限，本次没有出售。',
            'unavailable': '服务暂不可用；结果未确认，请稍后重试。',
            'retry': '结果未确认；可重试同一笔，最多出售1张。'}
        message = messages.get(parts[3], '结果尚未确认，请稍后重试同一笔。')
        if state['phase'] == 'selling' and parts[3] not in (
                'bad_request', 'not_sellable', 'missing', 'quote_invalid', 'money_limit'):
            state.update({'deadline': 0, 'retry': 1, 'message': message})
        elif state['phase'] == 'quoting' and parts[3] not in messages:
            # An unrecognized error is not evidence the quote completed.
            return 0
        else:
            qqtPetSaleClearSelection(message)
        qqtPetSaleRender()
        return 1
    if len(parts) != 6 or not qqtPetSaleToken(parts[2]): return 0
    for value in parts[3:]:
        if not qqtPetSaleNumber(value): return 0
    price, quantity, finalValue = map(long, parts[3:])
    if price != qqtPetSaleUnitPrice(row): return 0
    if parts[0] == 'quote':
        if state['phase'] != 'quoting' or parts[2] in qqtPetSaleSeenTokens or quantity < 1: return 0
        qqtPetSaleSeenTokens[parts[2]] = 1
        if not state['open']:
            qqtPetSaleClearSelection('')
        elif finalValue <= qqtPetCodexTime.time():
            qqtPetSaleClearSelection('报价已过期；请重新选择卡片并核对报价。')
        else:
            state.update({'phase': 'quoted', 'token': parts[2], 'price': price,
                'quantity': quantity, 'expires': finalValue, 'deadline': 0, 'retry': 0,
                'message': '请核对名称、等级、数量与价格；确认只出售1张。'})
    elif parts[0] == 'sold':
        if state['phase'] != 'selling' or parts[2] != state['token']: return 0
        qqtPetSaleClearSelection('已出售%s 1张，获得%d糖币。\n剩余卡片%d张，糖币余额%d。' %
            (row[1], price, quantity, finalValue))
    else: return 0
    qqtPetSaleRender()
    return 1

def qqtPetSalePump():
    if qqtPetSaleSyncAccount(): return
    state = qqtPetSaleState
    if not state['open']: return
    if Win_GetCurScreen() not in ('selRoom', 'room'):
        qqtClosePetSale()
        return
    drain = globals().get('qqtDrainAdventureNotices')
    if drain: drain()
    now = qqtPetCodexTime.time()
    if state['deadline'] and now >= state['deadline']:
        state['deadline'] = 0
        if state['phase'] == 'selling':
            state['retry'] = 1
            state['message'] = '结果未确认，可重试同一笔；关闭后也不会另售。'
        else:
            # No client request ID: keep the selected card locked. Only an
            # explicit click may retry the read; never retry it from a pump.
            state['retry'] = 1
            state['message'] = '报价暂无回复，可重新查询此卡；此操作不会出售。'
        qqtPetSaleRender()
    if state['phase'] == 'quoted' and now >= state['expires']:
        qqtPetSaleClearSelection('报价已过期；请重新选择卡片并核对报价。')
        qqtPetSaleRender()
    if state['context'] != (Win_GetCurScreen(), qqtPetSaleReady()): qqtPetSaleRender()

def qqtPetSaleTick(this):
    qqtPetSalePump()
    if qqtPetSaleState['open']: Win_Timer('UI.qqtPetSale', 250)

def qqtOpenPetSale():
    qqtPetSaleSyncAccount()
    if qqtPetSaleState['account'] < 1: return
    if Win_GetCurScreen() not in ('selRoom', 'room'): return
    qqtClosePetCodex()
    qqtPetSaleState['open'] = 1
    ui_setCapture('UI.qqtPetSale')
    qqtPetSalePump()
    qqtPetSaleRender()
    if qqtPetSaleState['open']: Win_Timer('UI.qqtPetSale', 250)

def qqtClosePetSale():
    # Closing cancels an unsubmitted quote, never an uncertain sale. Reopen
    # can only retry that exact token until its authenticated final result.
    if qqtPetSaleState['phase'] == 'quoted': qqtPetSaleClearSelection('')
    qqtPetSaleState['open'] = 0
    Win_Timer('UI.qqtPetSale', 0)
    Win_ShowWidget('UI.qqtPetSale', 0)

class QQTPetSaleDialog(TDlg):
    rect = (80, 64, 640, 472)
    visible = 0
    initlayer = 999999
    darkBG = 0
    def OnDraw():
        qqtPetSalePump()
        qqtRoundBox(80, 64, 640, 472, qqtBlueColor(0, 69, 120))
        qqtRoundBox(83, 67, 634, 466, qqtBlueColor(190, 243, 255))
        qqtRoundBox(87, 71, 626, 458, qqtBlueColor(0, 95, 148))
        qqtGlossBox(87, 71, 626, 32, 0)
    def OnEscape(): qqtClosePetSale()
    OnTimer = qqtPetSaleTick
    class children:
        class title(TLabel, Static):
            rect = (20, 10, 600, 26)
            caption = '出售宠物卡'
            textsize = 20
            textstyle = dt_center | dt_vcenter
            textEdgeType = -1
            drawflag = 32
            drawcolor = (255, 255, 255, 255)
        class rule(title):
            rect = (20, 44, 600, 24)
            caption = '只出售背包宠物卡，每次1张；现役宠物不出售。'
            textsize = 16
            textstyle = dt_vcenter
        class prices(rule):
            rect = (20, 68, 600, 24)
            caption = '单张糖币：海豚4000；其余S 40000 / A 800 / B 800 / C 200 / D 100'
        class page(rule):
            rect = (220, 252, 200, 28)
            caption = ''
            textstyle = dt_center | dt_vcenter
        class selected(rule):
            rect = (20, 292, 600, 24)
            caption = '尚未选择宠物卡'
        class quote(rule):
            rect = (20, 318, 600, 24)
            caption = ''
        class status(rule):
            rect = (20, 346, 600, 54)
            caption = ''
            textstyle = 0
        class previous(TButton):
            rect = (20, 252, 100, 28)
            caption = '上一页'
            textsize = 16
            textstyle = dt_center | dt_vcenter
            textEdgeType = -1
            drawflag = 32
            drawcolor = (255, 255, 255, 255)
            def OnDraw(): qqtGlossBox(100, 316, 100, 28, 0)
            def OnClick(this): qqtPetSaleTurnPage(-1)
        class next(previous):
            rect = (520, 252, 100, 28)
            caption = '下一页'
            def OnDraw(): qqtGlossBox(600, 316, 100, 28, 0)
            def OnClick(this): qqtPetSaleTurnPage(1)
        class confirm(previous):
            rect = (20, 422, 220, 30)
            caption = '确认出售1张'
            def OnDraw(): qqtGlossBox(100, 486, 220, 30, 1)
            def OnClick(this): qqtPetSaleConfirm()
        class close(previous):
            rect = (520, 422, 100, 30)
            caption = '关闭'
            def OnDraw(): qqtGlossBox(600, 486, 100, 30, 0)
            def OnClick(this): qqtClosePetSale()

def qqtMakePetSaleCard(index):
    class Card(TButton):
        rect = (20 + index % 2 * 300, 96 + index // 2 * 52, 288, 46)
        caption = ''
        textsize = 16
        textstyle = dt_center | dt_vcenter
        textEdgeType = -1
        drawflag = 32
        drawcolor = (255, 255, 255, 255)
        def OnDraw():
            pos = qqtPetSaleState['page'] * qqtPetSalePageSize + index
            selected = pos < len(qqtPetSaleCards) and qqtPetSaleState['card'] == qqtPetSaleCards[pos][0]
            qqtGlossBox(100 + index % 2 * 300, 160 + index // 2 * 52, 288, 46, selected)
        def OnClick(this): qqtPetSaleSelect(index)
    return Card

for qqtSaleCardIndex in range(qqtPetSalePageSize):
    setattr(QQTPetSaleDialog.children, 'card%d' % qqtSaleCardIndex, qqtMakePetSaleCard(qqtSaleCardIndex))
UI.children.qqtPetSale = QQTPetSaleDialog

qqtPracticePage = 0
qqtPracticeMaps = []
qqtPracticePageSize = 9
qqtPracticeSelected = -1
qqtPracticeCategory = 0
qqtPracticeQuery = ''
qqtPracticeLevel = 30
qqtPracticeLevelSyncing = 0
qqtPracticeLevelPath = 'UI.qqtPractice.adventureOptions.levelSlider'
qqtPracticeRoleIndex = 0
qqtPracticeRoles = ((1, 'xwk'), (2, 'tt'), (3, 'xq'), (4, 'cl'),
    (5, 'bbl'), (6, 'hy'), (7, 'mly'), (8, 'hwz'), (9, 'boy'),
    (13, 'kl'), (14, 'nz'), (15, 'wll'), (16, 'yy'), (18, 'yd'),
    (19, 'ld'), (20, 'ge'), (21, 'tb'), (22, 'girl'))
# Last room seat selection captured for this account. The retail account
# profile role (GetPlayerInfoByUin(...).m_stGameInfo.m_bRoleID) stays at its
# default 23 and does NOT follow UserSelRoleInRoom, so it is never used here.
# The default picker index is owned by one UIN; the room cache also carries
# the room id so a different account or room cannot reuse it.
qqtPracticeRoomRole = None
qqtPracticeRoomRoleProbe = 0
qqtPracticeRoleOwner = 0
qqtPracticeRoleScreen = ''


def qqtPracticePlayableRole(role):
    for item in qqtPracticeRoles:
        if item[0] == role:
            return 1
    return 0


def qqtPracticeRoleIndexFor(role):
    for index in range(len(qqtPracticeRoles)):
        if qqtPracticeRoles[index][0] == role:
            return index
    return -1


def qqtPracticeRoomID():
    try:
        return int(globals().get('roomID', 0) or 0)
    except (TypeError, ValueError):
        return 0


def qqtPracticeSeatRole():
    # Verified retail room getter: GetSeatIDByUin returns the local 0..7 seat
    # index, GetSeatInfo(seat) is that same native seat record, seatStatus
    # chr(2) means occupied, and the room player carries its own m_dwUin and
    # m_stGameInfo.m_bRoleID. Compare the uin so a stale seat row is refused.
    try:
        local = long(GetLocalUin())
        seat = int(GetSeatIDByUin(GetLocalUin()))
    except (NameError, AttributeError, TypeError, ValueError, RuntimeError, OverflowError):
        return 0
    if local <= 0 or seat < 0 or seat > 7:
        return 0
    try:
        info = GetSeatInfo(seat)
        if ord(info.seatStatus) != 2:
            return 0
        player = info.player
        if long(player.m_dwUin) != local:
            return 0
        role = int(player.m_stGameInfo.m_bRoleID)
    except (NameError, AttributeError, TypeError, ValueError, RuntimeError, IndexError, OverflowError):
        return 0
    if not qqtPracticePlayableRole(role):
        return 0
    return role


def qqtPracticeResetRoomRole(owner):
    # A different account (or a real logout) must not inherit the previous
    # owner's picker index or room cache.
    global qqtPracticeRoomRole, qqtPracticeRoleOwner, qqtPracticeRoleIndex
    global qqtPracticeRoomRoleProbe
    qqtPracticeRoomRole = None
    qqtPracticeRoleOwner = owner
    qqtPracticeRoleIndex = 0
    qqtPracticeRoomRoleProbe = 0


def qqtPracticeRoleWatch():
    # 50 ms owner/room lifecycle check. It never changes a manual picker
    # choice; it isolates the cache by UIN, clears it on logout/room change,
    # and refreshes the real seat role while the room is open (the player can
    # change 3 -> 6 without leaving).
    global qqtPracticeRoleScreen, qqtPracticeRoomRole
    try:
        local = long(GetLocalUin())
    except (NameError, AttributeError, TypeError, ValueError, RuntimeError, OverflowError):
        local = 0
    try:
        screen = Win_GetCurScreen()
    except (NameError, AttributeError, RuntimeError):
        screen = ''
    if local <= 0 or screen not in ('room', 'selRoom', 'game'):
        if (qqtPracticeRoleOwner or qqtPracticeRoomRole is not None
                or qqtPracticeRoleIndex):
            qqtPracticeResetRoomRole(0)
        qqtPracticeRoleScreen = screen
        return
    if local != qqtPracticeRoleOwner:
        qqtPracticeResetRoomRole(local)
    entered = screen != qqtPracticeRoleScreen
    qqtPracticeRoleScreen = screen
    if screen != 'room':
        return
    room = qqtPracticeRoomID()
    if (entered or qqtPracticeRoomRole is None
            or qqtPracticeRoomRole[1] != room):
        # Re-entering a room or changing rooms invalidates the old default.
        qqtPracticeRoomRole = None
    # Refresh the real seat on every room tick: the room character can change
    # without leaving (UserSelRoleInRoom). Only the cache is updated here; a
    # manual picker choice in qqtPracticeRoleIndex is never overwritten.
    role = qqtPracticeSeatRole()
    if role:
        qqtPracticeRoomRole = (local, room, role)


def qqtPracticeSyncRoomRole():
    # Called when the picker opens. Re-read the real seat while the room exists,
    # keep the captured role for the same account in the lobby, and drop it on
    # an account or room change. A missing seat never reuses another room's
    # role and never resets a valid captured default to the first character.
    global qqtPracticeRoomRole, qqtPracticeRoleIndex, qqtPracticeRoomRoleProbe
    qqtPracticeRoleWatch()
    try:
        local = long(GetLocalUin())
    except (NameError, AttributeError, TypeError, ValueError, RuntimeError, OverflowError):
        local = 0
    if local != qqtPracticeRoleOwner:
        qqtPracticeResetRoomRole(local)
    screen = ''
    try:
        screen = Win_GetCurScreen()
    except (NameError, AttributeError, RuntimeError):
        screen = ''
    room = qqtPracticeRoomID()
    role = 0
    if local <= 0:
        role = 0
    elif screen == 'room':
        role = qqtPracticeSeatRole()
        if role:
            qqtPracticeRoomRole = (local, room, role)
        elif (qqtPracticeRoomRole is not None and qqtPracticeRoomRole[0] == local
              and qqtPracticeRoomRole[1] == room):
            role = qqtPracticeRoomRole[2]
    elif (qqtPracticeRoomRole is not None and qqtPracticeRoomRole[0] == local):
        # The lobby keeps the role captured from the last real room. A new
        # room visit refreshes it in qqtPracticeRoleWatch before this runs.
        role = qqtPracticeRoomRole[2]
    qqtPracticeRoomRoleProbe = role
    index = qqtPracticeRoleIndexFor(role)
    if index >= 0:
        qqtPracticeRoleIndex = index
        return 1
    return 0


def qqtPracticeHP(level):
    # qqtAdventureTierStats is the generated client table of the real native
    # PVE tiers and is indexed 0..40 (41 rows, lev_0..lev_40). practice_setup
    # level L writes adventurePoints[L] (the same courage threshold), so the
    # matching HP row is table[L]; table[L-1] would silently shift every value.
    try:
        table = globals().get('qqtAdventureTierStats')
        if table and 0 <= level < len(table):
            return int(table[level][0])
    except (TypeError, ValueError, IndexError):
        pass
    return 0


def qqtPracticeLevelCaption(level):
    hp = qqtPracticeHP(level)
    if hp:
        return '血量：%d' % hp
    # Honest fallback when the generated table is not in this payload.
    return '等级：%d' % level


def qqtPracticeChooseRole(delta):
    global qqtPracticeRoleIndex
    qqtPracticeRoleIndex = (qqtPracticeRoleIndex + delta) % len(qqtPracticeRoles)
    key = qqtPracticeRoles[qqtPracticeRoleIndex][1]
    root = 'UI.qqtPractice.roleBar'
    Win_SetImg(root + '.portrait', 'object/ui/room/char/icon_%s.img' % key)
    Win_SetDrawWinRect(root + '.portrait', 0, 0, 34, 34)
    Win_SetImg(root + '.name', 'object/ui/room/char/name_%s.img' % key)
    Win_SetText(root + '.index', '%d / %d' % (qqtPracticeRoleIndex + 1, len(qqtPracticeRoles)))

qqtPracticeStages = []
qqtPracticeStage = 0
qqtPracticeTransition = None
qqtPracticeRestore = None
# Adventure practice can emulate the delayed view of a second local client.
# The native module accepts 0..2000 ms, and 0 disables it. Presets stay inside
# that range, so a rejected value means the practice gate is not open.
qqtPracticeLatencyOptions = (0, 35, 50, 100, 200, 500, 1000, 2000)
qqtPracticeLatencyDefault = 35
qqtPracticeLatencyIndex = 1
qqtPracticePeerOn = 0
qqtPracticePeerLast = 35
qqtPracticePeerNote = ''
qqtPracticeStageGroups = (
    (1601, 1602, 1603, 1604, 1605, 1606),
    (1607, 1608, 1609, 1610, 1611),
    (1612, 1613, 1614, 1615),
    (1616, 1617, 1618, 1619, 1620, 1621, 1622),
    (1623, 1624, 1625, 1626, 1627),
    (1628, 1629, 1630, 1631, 1632),
    (1633, 1634, 1635, 1636),
    (1800, 1801, 1802, 1803, 1804),
    (1637, 1638, 1639),
    (1640, 1641, 1642),
    (1643, 1644, 1645),
    (1646, 1648),
    (1649, 1650))

def qqtPracticeMapByID(mapID):
    for row in mapDesc:
        if row[0] == mapID: return row
    return None

def qqtPracticeNativeRule(row):
    # The .map header is the same source used by the server's map catalog.
    # mapDesc's final flag describes the item field, not the gameplay rule.
    filename = row[6]
    if not filename.endswith('.map') or '/' in filename or '\\' in filename:
        return 0
    try:
        source = open('map/' + filename, 'rb')
        try: header = source.read(8)
        finally: source.close()
    except (IOError, OSError):
        return 0
    if len(header) != 8: return 0
    rule = (ord(header[4:5]) | ord(header[5:6]) << 8 |
            ord(header[6:7]) << 16 | ord(header[7:8]) << 24)
    if rule in (1, 2, 3, 4, 5, 6, 7, 8, 13): return rule
    return 0

def qqtPracticeUInt16(data, offset):
    if offset < 0 or offset + 2 > len(data): return -1
    return ord(data[offset:offset + 1]) | ord(data[offset + 1:offset + 2]) << 8

def qqtPracticeUInt32(data, offset):
    if offset < 0 or offset + 4 > len(data): return -1
    return (ord(data[offset:offset + 1]) |
            ord(data[offset + 1:offset + 2]) << 8 |
            ord(data[offset + 2:offset + 3]) << 16 |
            ord(data[offset + 3:offset + 4]) << 24)

def qqtPracticeObjectiveCells(row):
    filename = row[6]
    if not filename.endswith('.map') or '/' in filename or '\\' in filename:
        return None
    try:
        source = open('map/' + filename, 'rb')
        try: data = source.read()
        finally: source.close()
    except (IOError, OSError):
        return None
    version = qqtPracticeUInt32(data, 0)
    if version == 3:
        headerSize, width, height = 12, 15, 13
    elif version == 4:
        headerSize = 20
        width = qqtPracticeUInt32(data, 12)
        height = qqtPracticeUInt32(data, 16)
    else:
        return None
    if width <= 0 or height <= 0 or width > 256 or height > 256:
        return None
    offset = headerSize + 3 * width * height * 4
    wallRules = qqtPracticeUInt32(data, offset)
    if wallRules < 0 or wallRules > 100:
        return None
    offset += 4 + wallRules * 16
    for maximum in (width * height, 8, 8):
        count = qqtPracticeUInt32(data, offset)
        if count < 0 or count > maximum:
            return None
        offset += 4 + count * 4
    count = qqtPracticeUInt32(data, offset)
    if count < 2 or count > width * height or offset + 4 + count * 4 > len(data):
        return None
    offset += 4
    firstRow = qqtPracticeUInt16(data, offset)
    firstCol = qqtPracticeUInt16(data, offset + 2)
    secondRow = qqtPracticeUInt16(data, offset + 4)
    secondCol = qqtPracticeUInt16(data, offset + 6)
    if (firstRow < 0 or firstRow >= height or firstCol < 0 or firstCol >= width or
            secondRow < 0 or secondRow >= height or secondCol < 0 or secondCol >= width):
        return None
    return (firstRow, firstCol, secondRow, secondCol)

def qqtPracticeStagesFor(row):
    for group in qqtPracticeStageGroups:
        if row[0] in group:
            result = []
            for mapID in group:
                stage = qqtPracticeMapByID(mapID)
                if stage and stage[11]: result.append(stage)
            return result
    return [row]

def qqtPracticeMatches(row):
    if not qqtPracticeQuery: return 1
    return (qqtPracticeQuery in str(row[0]) or
            qqtPracticeQuery in row[2].replace('\n', ' ').lower())

def qqtPracticeCardTitle(row):
    # The map number is useful both for searching and for recognizing a card
    # at a glance. Keep the name from the original map catalogue.
    return '%04d  %s' % (row[0], row[2].replace('\n', ' '))

def qqtPracticeRows():
    rows = []
    if qqtPracticeCategory:
        for group in qqtPracticeStageGroups:
            for mapID in group:
                row = qqtPracticeMapByID(mapID)
                if row and row[11] and qqtPracticeMatches(row):
                    rows.append(row)
                    break
    else:
        for row in mapDesc:
            if row[0] <= 0 or not row[7] or not row[11]: continue
            if (row[1] not in ('pve', 'practice', 'turotial', 'rand') and
                    row[12] in (0, 1) and qqtPracticeMatches(row)):
                rows.append(row)
    return rows

def qqtPracticeApplySearch():
    global qqtPracticeQuery
    qqtPracticeQuery = Win_GetText('UI.qqtPractice.searchBar.search').strip().lower()
    qqtPracticeRefresh(1)
    if qqtPracticeMaps:
        Win_SetText('UI.qqtPractice.status', '找到%d组地图；清空搜索框后再点搜索可显示全部。' %
                    len(qqtPracticeMaps))

def qqtPracticeShowSelection(index):
    global qqtPracticeSelected, qqtPracticeStages, qqtPracticeStage
    offset = qqtPracticePage * qqtPracticePageSize + index
    if offset < 0 or offset >= len(qqtPracticeMaps): return
    qqtPracticeSelected = offset
    for item in range(qqtPracticePageSize):
        path = 'UI.qqtPractice.map%d' % item
        Win_SetCheck(path, item == index)
        if item == index:
            Win_SetDrawColor(path + '.name', 255, 238, 150, 255)
        else:
            Win_SetDrawColor(path + '.name', 255, 255, 255, 255)
    row = qqtPracticeMaps[offset]
    if qqtPracticeCategory:
        qqtPracticeStages = qqtPracticeStagesFor(row)
        qqtPracticeStage = 0
        for stageIndex in range(len(qqtPracticeStages)):
            if qqtPracticeStages[stageIndex][0] == row[0]:
                qqtPracticeStage = stageIndex
                break
        qqtPracticeUpdateStage(0)
    else:
        qqtPracticeStages = []
        Win_SetText('UI.qqtPractice.mapInfo', '%s  ·  %d×%d  ·  最多%d人' %
                    (row[2].replace('\n', ' '), row[3], row[4], row[5]))
    # Keep the visible level and the native thumb on the value that the next
    # practice_setup call will actually use after a card change.
    qqtPracticeLevelSync()
    Win_SetText('UI.qqtPractice.status', '已选择地图；3 无限血/泡，4 重开。')

def qqtPracticeRefresh(reset):
    global qqtPracticePage, qqtPracticeMaps, qqtPracticeSelected
    if reset:
        qqtPracticePage = 0
        qqtPracticeMaps = qqtPracticeRows()
    pages = max(1, (len(qqtPracticeMaps) + qqtPracticePageSize - 1) // qqtPracticePageSize)
    qqtPracticePage = max(0, min(pages - 1, qqtPracticePage))
    Win_SetText('UI.qqtPractice.page', '%d / %d' % (qqtPracticePage + 1, pages))
    for index in range(qqtPracticePageSize):
        path = 'UI.qqtPractice.map%d' % index
        offset = qqtPracticePage * qqtPracticePageSize + index
        Win_ShowWidget(path, offset < len(qqtPracticeMaps))
        if offset < len(qqtPracticeMaps):
            row = qqtPracticeMaps[offset]
            Win_SetText(path + '.name', qqtPracticeCardTitle(row))
            Win_SetImg(path + '.preview', 'map/' + row[7])
            Win_SetDrawWinRect(path + '.preview', 0, 0, 110, 63)
    first = qqtPracticePage * qqtPracticePageSize
    last = min(first + qqtPracticePageSize, len(qqtPracticeMaps))
    if first < last:
        if reset or qqtPracticeSelected < first or qqtPracticeSelected >= last:
            qqtPracticeSelected = first
        qqtPracticeShowSelection(qqtPracticeSelected - first)
    else:
        qqtPracticeSelected = -1
        Win_SetText('UI.qqtPractice.mapInfo', '')
        Win_SetText('UI.qqtPractice.status', '没有匹配的地图；清空搜索框后点搜索可显示全部。')

def qqtPracticeSwitch(category):
    global qqtPracticeCategory, qqtPracticeQuery
    qqtPracticeCategory = category
    if category:
        qqtPracticeQuery = ''
    else:
        qqtPracticeQuery = Win_GetText('UI.qqtPractice.searchBar.search').strip().lower()
    Win_SetCheck('UI.qqtPractice.competitive', not category)
    Win_SetCheck('UI.qqtPractice.adventure', category)
    if category:
        Win_SetDrawColor('UI.qqtPractice.competitive', 20, 78, 117, 255)
        Win_SetDrawColor('UI.qqtPractice.adventure', 255, 238, 150, 255)
    else:
        Win_SetDrawColor('UI.qqtPractice.competitive', 255, 238, 150, 255)
        Win_SetDrawColor('UI.qqtPractice.adventure', 20, 78, 117, 255)
    Win_ShowWidget('UI.qqtPractice.adventureOptions', category)
    Win_ShowWidget('UI.qqtPractice.mapInfo', not category)
    Win_ShowWidget('UI.qqtPractice.searchBar', not category)
    qqtPracticeLevelSync()
    # Search and adventure controls share a full-width row above the footer.
    # Keep all footer controls fixed when switching map categories.
    qqtPracticeRefresh(1)

def qqtPracticeLevelSync():
    # The native thumb is the single source for both the label and the value
    # handed to practice_setup. A programmatic SetScrollPos can emit
    # OnPosChange, so suppress that echo while repositioning the thumb.
    global qqtPracticeLevelSyncing
    qqtPracticeLevelSyncing = 1
    try:
        Win_SetRange(qqtPracticeLevelPath, 39)
        Win_SetScrollPos(qqtPracticeLevelPath, qqtPracticeLevel - 1)
    finally:
        qqtPracticeLevelSyncing = 0
    Win_SetText('UI.qqtPractice.adventureOptions.level',
                qqtPracticeLevelCaption(qqtPracticeLevel))

def qqtPracticeLevelMoved():
    global qqtPracticeLevel
    if qqtPracticeLevelSyncing:
        return
    # Native slider positions 0..39 are the existing 1..40 practice levels.
    level = int(Win_GetPos(qqtPracticeLevelPath)) + 1
    qqtPracticeLevel = max(1, min(40, level))
    # Update on the OnPosChange notification itself: no timer, no polling.
    Win_SetText('UI.qqtPractice.adventureOptions.level',
                qqtPracticeLevelCaption(qqtPracticeLevel))

def qqtPracticeSetLevel(delta):
    global qqtPracticeLevel
    qqtPracticeLevel = max(1, min(40, qqtPracticeLevel + delta))
    qqtPracticeLevelSync()

def qqtPracticeLevelDraw():
    # Same gold thumb and native block-button hit area as the profile slider.
    # The widget itself handles dragging; this only mirrors its 0..39 position.
    x, y, width, thumb = 254, 474, 146, 12
    travel = width - thumb
    selected = (qqtPracticeLevel - 1) * travel // 39
    qqtRoundBox(x, y + 4, width, 12, qqtBlueColor(4, 82, 128))
    sc_drawBar(x + 2, y + 6, width - 4, 8, qqtBlueColor(32, 119, 158))
    sc_drawBar(x + 6, y + 6, travel, 8, qqtBlueColor(90, 209, 230))
    if selected:
        sc_drawBar(x + 6, y + 8, selected, 4, qqtBlueColor(255, 207, 80))
    sc_drawBar(x + 5 + travel, y + 3, 2, 14, qqtBlueColor(231, 253, 255))
    qqtRoundBox(x + selected, y, thumb, 20, qqtBlueColor(121, 66, 8))
    qqtRoundBox(x + selected + 1, y + 1, thumb - 2, 18, qqtBlueColor(255, 245, 169))
    sc_drawBar(x + selected + 3, y + 3, 6, 14, qqtBlueColor(255, 207, 69))
    sc_drawBar(x + selected + 5, y + 7, 2, 6, qqtBlueColor(157, 91, 15))

def qqtPracticeUpdateStage(delta):
    global qqtPracticeStage
    if not qqtPracticeStages: return
    qqtPracticeStage = max(0, min(len(qqtPracticeStages) - 1, qqtPracticeStage + delta))
    row = qqtPracticeStages[qqtPracticeStage]
    card = qqtPracticeSelected - qqtPracticePage * qqtPracticePageSize
    if card >= 0 and card < qqtPracticePageSize:
        path = 'UI.qqtPractice.map%d' % card
        Win_SetImg(path + '.preview', 'map/' + row[7])
        Win_SetDrawWinRect(path + '.preview', 0, 0, 110, 63)
        Win_SetText(path + '.name', qqtPracticeCardTitle(row))
    Win_SetText('UI.qqtPractice.adventureOptions.stage', '关卡 %d/%d' %
                (qqtPracticeStage + 1, len(qqtPracticeStages)))
    Win_SetText('UI.qqtPractice.mapInfo', '%s  ·  第%d关  ·  %d×%d' %
                (row[2].replace('\n', ' '), qqtPracticeStage + 1, row[3], row[4]))

def qqtEnterPractice():
    global qqtPracticeTransition, qqtPracticeRestore
    if qqtPracticeSelected < 0 or qqtPracticeSelected >= len(qqtPracticeMaps):
        Win_SetText('UI.qqtPractice.status', '请先选择一张地图。')
        return
    configured = 0
    selected = qqtPracticeMaps[qqtPracticeSelected]
    if qqtPracticeCategory and qqtPracticeStages:
        selected = qqtPracticeStages[qqtPracticeStage]
    nativeRule = 0
    objectiveCells = None
    if not qqtPracticeCategory:
        nativeRule = qqtPracticeNativeRule(selected)
        if not nativeRule:
            Win_SetText('UI.qqtPractice.status', '地图规则无法读取，请检查地图文件。')
            return
        objectiveCells = qqtPracticeObjectiveCells(selected)
        if nativeRule in (3, 6, 13) and objectiveCells is None:
            Win_SetText('UI.qqtPractice.status', '地图目标坐标无法读取，请检查地图文件。')
            return
    if qqtNativeFeatures:
        try:
            if not qqtNativeFeatures.practice_character(qqtPracticeRoles[qqtPracticeRoleIndex][0]):
                Win_SetText('UI.qqtPractice.status', '角色准备失败，请检查练习模块。')
                return
            if objectiveCells is None:
                configured = qqtNativeFeatures.practice_setup(
                    selected[0], qqtPracticeCategory,
                    qqtPracticeLevel, nativeRule)
            else:
                configured = qqtNativeFeatures.practice_setup(
                    selected[0], qqtPracticeCategory,
                    qqtPracticeLevel, nativeRule, 2,
                    objectiveCells[0], objectiveCells[1],
                    objectiveCells[2], objectiveCells[3])
        except AttributeError:
            configured = 0
    if configured:
        qqtPracticeTransition = None
        qqtPracticeRestore = None
        # A new training session starts with the pseudo-client switch off;
        # practice_setup already cleared the native latency.
        qqtResetPracticePeer()
        Win_ShowWidget('UI.qqtPractice', 0)
        DisableEnterRoom()
        sc_beginFreePractice()
    else:
        Win_SetText('UI.qqtPractice.status', '练习规则准备失败，请检查完整客户端和地图文件。')

def qqtOpenPractice(this):
    CloseC2CDealDlg(bC2CDealShow)
    Win_ShowWidget(uiTaskSelDlg, 0)
    Win_ShowWidget('UI.qqtPractice', 1)
    ui_setCapture('UI.qqtPractice')
    qqtPracticeSwitch(qqtPracticeCategory)
    qqtPracticeSetLevel(0)
    qqtPracticeRoleWatch()
    qqtPracticeSyncRoomRole()
    qqtPracticeChooseRole(0)

def qqtClosePractice():
    Win_ShowWidget('UI.qqtPractice', 0)
    Win_SetFocus('UI.selRoom.chatArea.chatEdit')

# Opaque, rounded chrome is drawn by the existing UI renderer. Map content
# always comes from mapDesc's original images, scaled by DrawWinRect.
def qqtBlueColor(r, g, b):
    return -16777216 + r * 65536 + g * 256 + b

def qqtRoundBox(x, y, w, h, color):
    sc_drawBar(x + 5, y, w - 10, h, color)
    sc_drawBar(x + 2, y + 2, w - 4, h - 4, color)
    sc_drawBar(x, y + 5, w, h - 10, color)

def qqtGlossBox(x, y, w, h, orange):
    if orange:
        edge, light, top, bottom = ((121, 66, 8), (255, 245, 169), (255, 207, 69), (225, 116, 15))
    else:
        edge, light, top, bottom = ((4, 91, 146), (169, 245, 255), (76, 216, 249), (3, 137, 204))
    qqtRoundBox(x, y, w, h, qqtBlueColor(*edge))
    qqtRoundBox(x + 1, y + 1, w - 2, h - 2, qqtBlueColor(*light))
    qqtRoundBox(x + 3, y + 3, w - 6, h - 6, qqtBlueColor(*bottom))
    for step in range(8):
        yy = y + 4 + step * (h - 9) // 8
        hh = (step + 1) * (h - 9) // 8 - step * (h - 9) // 8
        rgb = tuple([top[i] + (bottom[i] - top[i]) * step // 7 for i in range(3)])
        sc_drawBar(x + 5, yy, w - 10, max(1, hh), qqtBlueColor(*rgb))
    sc_drawBar(x + 8, y + 4, w - 16, 1, qqtBlueColor(*light))

class QQTPracticeDialog(TDlg):
    rect = (20, 80, 400, 488)
    visible = 0
    initlayer = 999999
    darkBG = 0
    def OnDraw():
        qqtRoundBox(20, 80, 400, 488, qqtBlueColor(0, 73, 123))
        qqtRoundBox(22, 82, 396, 484, qqtBlueColor(161, 243, 255))
        qqtRoundBox(25, 85, 390, 478, qqtBlueColor(21, 177, 222))
        qqtGlossBox(26, 85, 388, 27, 0)
        qqtRoundBox(28, 137, 384, 267, qqtBlueColor(4, 88, 140))
        qqtRoundBox(29, 138, 382, 265, qqtBlueColor(39, 183, 224))
        qqtRoundBox(29, 406, 382, 149, qqtBlueColor(5, 120, 180))
    def OnEscape(): qqtClosePractice()
    def OnEnter(): qqtEnterPractice()
    class children:
        class title(TLabel, Static):
            rect = (88, 6, 224, 20)
            caption = '训练场 · 选择练习地图'
            textsize = 20
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
        class close(TButton):
            rect = (370, 5, 23, 23)
            caption = '×'
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            def OnDraw(): qqtGlossBox(390, 85, 23, 23, 0)
            def OnClick(this): qqtClosePractice()
        class competitive(TCheck):
            rect = (12, 33, 186, 24)
            caption = '竞技地图'
            textsize = 16
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
            def OnDraw():
                qqtGlossBox(32, 113, 186, 24, 0)
                if qqtPracticeCategory:
                    qqtRoundBox(35, 116, 180, 18, qqtBlueColor(227, 241, 245))
                else:
                    sc_drawBar(39, 134, 172, 3, qqtBlueColor(255, 232, 109))
            def OnClick(this): qqtPracticeSwitch(0)
        class adventure(competitive):
            rect = (202, 33, 186, 24)
            caption = '探险地图'
            def OnDraw():
                qqtGlossBox(222, 113, 186, 24, 0)
                if qqtPracticeCategory:
                    sc_drawBar(229, 134, 172, 3, qqtBlueColor(255, 232, 109))
                else:
                    qqtRoundBox(225, 116, 180, 18, qqtBlueColor(227, 241, 245))
            def OnClick(this): qqtPracticeSwitch(1)
        class mapInfo(TLabel, Static):
            rect = (10, 324, 380, 16)
            textsize = 16
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 248, 193, 255)
            textEdgeType = -1
            drawflag = 32
        class searchBar(TStatic):
            rect = (12, 387, 376, 28)
            def OnDraw():
                qqtRoundBox(32, 467, 302, 28, qqtBlueColor(138, 227, 248))
                qqtRoundBox(34, 469, 298, 24, qqtBlueColor(0, 74, 122))
            class children:
                class label(TLabel, Static):
                    rect = (4, 2, 48, 24)
                    caption = '搜索：'
                    textsize = 14
                    textstyle = dt_center | dt_vcenter
                    drawcolor = (218, 245, 255, 255)
                    textEdgeType = -1
                    drawflag = 32
                class submit(TButton):
                    rect = (308, 0, 68, 28)
                    caption = '搜索'
                    textsize = 16
                    textstyle = dt_center | dt_vcenter
                    drawcolor = (255, 255, 255, 255)
                    textEdgeType = -1
                    drawflag = 32
                    def OnDraw(): qqtGlossBox(340, 467, 68, 28, 0)
                    def OnClick(this): qqtPracticeApplySearch()
                class search(TEdit):
                    rect = (54, 4, 240, 20)
                    caption = ''
                    maxchar = 24
                    bkcolor = (0, 74, 122, 255)
                    drawcolor = (255, 255, 255, 255)
                    textsize = 16
                    textEdgeType = -1
                    drawflag = 32
                    def OnEnter(): qqtPracticeApplySearch()
        class status(mapInfo):
            rect = (12, 456, 376, 18)
            caption = '请选择地图。'
            textsize = 14
            drawcolor = (220, 248, 255, 255)
            textEdgeType = -1
            drawflag = 32
        class page(mapInfo):
            rect = (47, 425, 45, 25)
            textsize = 16
            drawcolor = (255, 255, 255, 255)
        class previous(TButton):
            rect = (12, 422, 30, 32)
            bkimage = 'object/ui/common/btn_left.img'
            framescheme = [(0, 0, 2, 2, 3, 3, 1, 1)]
            def OnClick(this):
                global qqtPracticePage
                qqtPracticePage -= 1
                qqtPracticeRefresh(0)
        class following(previous):
            rect = (97, 422, 30, 32)
            bkimage = 'object/ui/common/btn_right.img'
            def OnClick(this):
                global qqtPracticePage
                qqtPracticePage += 1
                qqtPracticeRefresh(0)
        class enter(TButton):
            rect = (224, 422, 90, 32)
            caption = '进入练习'
            textsize = 16
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
            def OnDraw():
                qqtGlossBox(244, 502, 90, 32, 1)
            def OnClick(this): qqtEnterPractice()
        class cancel(enter):
            rect = (320, 422, 68, 32)
            caption = '返回'
            def OnDraw():
                qqtGlossBox(340, 502, 68, 32, 0)
            def OnClick(this): qqtClosePractice()
        class adventureOptions(TStatic):
            rect = (12, 387, 376, 34)
            visible = 0
            class children:
                class stage(TLabel, Static):
                    rect = (34, 5, 58, 24)
                    caption = '关卡 1/1'
                    textsize = 14
                    textstyle = dt_center | dt_vcenter
                    drawcolor = (255, 255, 255, 255)
                    textEdgeType = -1
                    drawflag = 32
                class stageDown(TButton):
                    # Give the original arrow art its full native footprint.
                    rect = (0, 0, 34, 34)
                    bkimage = 'object/ui/common/btn_left.img'
                    framescheme = [(0, 0, 2, 2, 3, 3, 1, 1)]
                    def OnClick(this): qqtPracticeUpdateStage(-1)
                class stageUp(stageDown):
                    rect = (92, 0, 34, 34)
                    bkimage = 'object/ui/common/btn_right.img'
                    def OnClick(this): qqtPracticeUpdateStage(1)
                class level(stage):
                    rect = (132, 4, 84, 26)
                    caption = '血量：--'
                    textsize = 16
                class levelSlider(TVScroll):
                    # Positions 0..39 are the existing practice levels 1..40.
                    rect = (222, 7, 146, 20)
                    style = 0
                    extendstyle = 0
                    pos = 29
                    range = 39
                    pagesize = -1
                    visible = 1
                    def OnInit(): qqtPracticeLevelSync()
                    def OnPosChange(): qqtPracticeLevelMoved()
                    def OnDraw(): qqtPracticeLevelDraw()
                    class children:
                        class blockbtn(TScrollBtn):
                            rect = (0, 0, 12, 20)
                            bkcolor = (0, 0, 0, 0)
                            framescheme = [(-1, -1, -1, -1, -1, -1, -1, -1)]
        class roleBar(TStatic):
            rect = (12, 343, 376, 35)
            class children:
                class label(TLabel, Static):
                    rect = (0, 6, 58, 24)
                    caption = '角色：'
                    textsize = 16
                    textstyle = dt_center | dt_vcenter
                    drawcolor = (255, 255, 255, 255)
                    textEdgeType = -1
                    drawflag = 32
                class previous(TButton):
                    rect = (59, 0, 33, 35)
                    bkimage = 'object/ui/common/btn_left.img'
                    framescheme = [(0, 0, 2, 2, 3, 3, 1, 1)]
                    def OnClick(this): qqtPracticeChooseRole(-1)
                class portrait(TStatic, Static):
                    rect = (102, 0, 34, 34)
                class name(TStatic, Static):
                    rect = (142, 0, 105, 34)
                class following(previous):
                    rect = (251, 0, 33, 35)
                    bkimage = 'object/ui/common/btn_right.img'
                    def OnClick(this): qqtPracticeChooseRole(1)
                class index(label):
                    rect = (288, 6, 85, 24)
                    caption = '1 / 18'

class QQTPracticeMapButton(TCheck):
    visible = 0
    rect = (13, 62, 118, 84)
    class children:
        class preview(TStatic, Static):
            rect = (4, 4, 110, 63)
            bkimage = 'map/rand.img'
        class name(TLabel, Static):
            rect = (2, 67, 114, 15)
            drawcolor = (255, 255, 255, 255)
            textstyle = dt_center | dt_vcenter
            textsize = 13
            textEdgeType = -1

def qqtMakePracticeMapButton(index):
    class MapButton(QQTPracticeMapButton):
        rect = (13 + index % 3 * 125, 62 + index // 3 * 88, 118, 84)
        def OnDraw():
            x = 33 + index % 3 * 125
            y = 142 + index // 3 * 88
            selected = qqtPracticeSelected == qqtPracticePage * qqtPracticePageSize + index
            edge = (255, 217, 40)
            if not selected: edge = (108, 234, 255)
            qqtRoundBox(x, y, 118, 84, qqtBlueColor(*edge))
            qqtRoundBox(x + 2, y + 2, 114, 80, qqtBlueColor(0, 93, 151))
            sc_drawBar(x + 5, y + 2, 108, 1, qqtBlueColor(205, 251, 255))
            sc_drawBar(x + 3, y + 66, 112, 16, qqtBlueColor(7, 103, 161))
            if selected: sc_drawBar(x + 4, y + 82, 110, 2, qqtBlueColor(255, 229, 69))
        def OnClick(this): qqtPracticeShowSelection(index)
        def OnDBClick():
            qqtPracticeShowSelection(index)
            qqtEnterPractice()
    return MapButton

for qqtMapIndex in range(qqtPracticePageSize):
    setattr(QQTPracticeDialog.children, 'map%d' % qqtMapIndex, qqtMakePracticeMapButton(qqtMapIndex))
UI.children.qqtPractice = QQTPracticeDialog

# Reuse the original login callback to initialize its account and wait state.
def qqtLauncherOpenLogin():
    # Hidden windows do not advance the splash timers. Cancel all three so a
    # delayed logo callback cannot send an authenticated lobby back to login.
    Win_Timer('UI.logo.enterLogin', 0)
    if Win_GetCurScreen() == 'logo':
        GotoUIScreen('login')
    if Win_GetCurScreen() != 'login':
        raise RuntimeError('login screen is not ready: ' + repr(Win_GetCurScreen()))

def qqtLauncherLogin(account, password):
    qqtLauncherOpenLogin()
    Win_SetText('UI.login.loginDlg.player1.id', str(account))
    Win_SetText('UI.login.loginDlg.player1.pwd', password)
    doUI('UI.login.loginDlg.confirmBtn', 'OnClick')
    Win_SetText('UI.login.loginDlg.player1.pwd', '')

def qqtLauncherLoginWhenReady(account, password):
    if Win_GetCurScreen() not in ('logo', 'login'): return 1
    qqtLauncherOpenLogin()
    submit = getattr(__builtin__, 'qqtAdmissionLauncherLogin', None)
    if submit is None: return 4
    return submit(account, password)

import __builtin__
__builtin__.qqtLauncherLogin = qqtLauncherLogin
__builtin__.qqtLauncherLoginWhenReady = qqtLauncherLoginWhenReady

class QQTPracticeHint(TDlg):
    rect = (626, 157, 173, 354)
    visible = 0
    bkcolor = (30, 90, 135, 255)
    initlayer = 999999
    def OnDraw():
        sc_drawBar(626, 157, 173, 354, -15972240)
        sc_drawBar(629, 160, 167, 348, -14784911)
        sc_drawBar(629, 160, 167, 35, -16220747)
    def OnTimer(this):
        qqtUpdatePracticeControls()
    class children:
        class title(TLabel):
            rect = (10, 12, 155, 28)
            caption = '练习模式 · 不限时'
            textsize = 16
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
        class help(title):
            rect = (10, 50, 155, 110)
            caption = '朝泡泡按住方向键，\n提示圈转满后变绿，\n绿色时按空格穿泡。\n\n1/2 录像  4 重开'
            textsize = 14
        class status(title):
            rect = (10, 184, 155, 28)
            caption = '朝泡泡按住方向键'
        class health(TButton):
            rect = (10, 222, 153, 34)
            caption = '无限血：关'
            textsize = 16
            textstyle = dt_center
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
            def OnDraw():
                sc_drawBar(636, 379, 153, 34, -16157555)
            def OnClick(this): qqtTogglePracticeControl(0)
        class bubbles(health):
            rect = (10, 268, 153, 34)
            caption = '无限泡泡：关'
            def OnDraw():
                sc_drawBar(636, 425, 153, 34, -16157555)
            def OnClick(this): qqtTogglePracticeControl(1)
        class note(title):
            rect = (10, 315, 153, 30)
            textsize = 14
            caption = '3 无限血/泡  4 重开'
UI.children.qqtPracticeHint = QQTPracticeHint

# Adventure uses the whole playfield: keep settings collapsed until requested.
qqtPracticeExpanded = 0

def qqtPracticeAdvance():
    global qqtPracticeTransition
    if (not qqtNativeFeatures or qqtPracticeTransition or
            qqtPracticeStage + 1 >= len(qqtPracticeStages)):
        return
    state = qqtNativeFeatures.practice_status()
    if not state[0] or not state[1] or not qqtNativeFeatures.practice_stage_status()[0]:
        return
    latency = 0
    if len(state) > 4:
        latency = state[4]
    # Slot 4 is the 50 ms timeout counter; latency travels in slot 5 so the
    # transition watchdog can never mistake one for the other.
    nextIndex = qqtPracticeStage + 1
    qqtPracticeTransition = [qqtPracticeStages[nextIndex][0], nextIndex,
                             state[2], state[3], 0, latency]
    Win_ShowWidget('UI.qqtPracticeNextStage', 0)
    try:
        LeaveGame()
    except Exception:
        qqtPracticeTransition = None

def qqtPracticeDriveTransition():
    global qqtPracticeTransition, qqtPracticeRestore, qqtPracticeStage
    if not qqtPracticeTransition or not qqtNativeFeatures: return
    qqtPracticeTransition[4] += 50
    if Win_GetCurScreen() == 'game' or qqtNativeFeatures.practice_status()[0]:
        if qqtPracticeTransition[4] > 10000:
            qqtPracticeTransition = None
        return
    target = qqtPracticeTransition
    qqtPracticeTransition = None
    if not qqtNativeFeatures.practice_setup(target[0], 1, qqtPracticeLevel, 0):
        return
    latency = 0
    if len(target) > 5:
        latency = target[5]
    qqtPracticeRestore = (target[2], target[3], latency)
    qqtPracticeStage = target[1]
    try:
        DisableEnterRoom()
        sc_beginFreePractice()
    except Exception:
        qqtPracticeRestore = None
        Win_SetText('UI.qqtPractice.status', '转关失败，请重新打开练习选图。')

# The panel grows upward from the bottom control strip, so the playfield
# keeps the same centre and the collapsed default hides everything.
def qqtPracticeLatencyValue():
    return qqtPracticeLatencyOptions[qqtPracticeLatencyIndex]

def qqtPracticeLatencyIndexFor(value):
    index = 0
    while index < len(qqtPracticeLatencyOptions):
        if qqtPracticeLatencyOptions[index] == value:
            return index
        index += 1
    return -1

def qqtApplyPracticeLatency(value):
    global qqtPracticePeerOn, qqtPracticePeerNote
    previous = qqtPracticePeerOn
    qqtPracticePeerOn = 0
    if not qqtNativeFeatures:
        qqtPracticePeerNote = '练习模块不可用'
        return 0
    if Win_GetCurScreen() != 'game':
        qqtPracticePeerNote = '请先进入探险练习'
        return 0
    try:
        state = qqtNativeFeatures.practice_status()
    except AttributeError:
        qqtPracticePeerNote = '缺少练习状态接口'
        return 0
    if not state[0]:
        qqtPracticePeerNote = '请先进入探险练习'
        return 0
    if not state[1]:
        qqtPracticePeerNote = '延迟仅用于探险练习'
        return 0
    installed = 0
    if len(state) > 5:
        installed = state[5]
    if not installed:
        qqtPracticePeerNote = '不可用：客户端缺少延迟模块'
        return 0
    try:
        accepted = qqtNativeFeatures.practice_latency(value)
    except AttributeError:
        accepted = 0
    if not accepted:
        # The module rejected the change, so the previous value still runs.
        qqtPracticePeerOn = previous
        qqtPracticePeerNote = '延迟未生效，请确认练习已开始'
        return 0
    if value:
        qqtPracticePeerOn = 1
    qqtPracticePeerNote = ''
    return 1

def qqtPracticeSelectLatency(value):
    global qqtPracticeLatencyIndex, qqtPracticePeerLast
    index = qqtPracticeLatencyIndexFor(value)
    if index < 0:
        return 0
    previous = qqtPracticeLatencyIndex
    qqtPracticeLatencyIndex = index
    # Keep the visible selection equal to the value the module accepted, so a
    # failed change cannot advertise a delay that was never installed.
    if qqtApplyPracticeLatency(value):
        if value:
            qqtPracticePeerLast = value
        return 1
    qqtPracticeLatencyIndex = previous
    return 0

def qqtPracticeCycleLatency(delta):
    index = (qqtPracticeLatencyIndex + delta) % len(qqtPracticeLatencyOptions)
    qqtPracticeSelectLatency(qqtPracticeLatencyOptions[index])
    qqtUpdatePracticeControls()
    Win_SetFocus('UI.game')

def qqtTogglePracticePeer():
    if qqtPracticePeerOn:
        qqtPracticeSelectLatency(0)
    else:
        value = qqtPracticePeerLast
        if not value:
            value = qqtPracticeLatencyDefault
        qqtPracticeSelectLatency(value)
    qqtUpdatePracticeControls()
    Win_SetFocus('UI.game')

def qqtResetPracticePeer():
    global qqtPracticeLatencyIndex, qqtPracticePeerOn, qqtPracticePeerLast
    global qqtPracticePeerNote
    qqtPracticeLatencyIndex = qqtPracticeLatencyIndexFor(qqtPracticeLatencyDefault)
    qqtPracticePeerOn = 0
    qqtPracticePeerLast = qqtPracticeLatencyDefault
    qqtPracticePeerNote = ''

class QQTPracticeSettings(TDlg):
    rect = (590, 266, 208, 214)
    visible = 0
    initlayer = 999999
    def OnDraw():
        qqtRoundBox(590, 266, 208, 214, qqtBlueColor(125, 234, 255))
        qqtRoundBox(592, 268, 204, 210, qqtBlueColor(4, 96, 144))
        sc_drawBar(599, 401, 190, 28, qqtBlueColor(3, 76, 120))
    class children:
        class title(TLabel, Static):
            rect = (8, 8, 192, 20)
            caption = '练习设置'
            textsize = 16
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
        class health(TButton):
            rect = (9, 33, 190, 28)
            caption = '无限血：关'
            textsize = 14
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
            def OnDraw(): qqtGlossBox(599, 299, 190, 28, 0)
            def OnClick(this): qqtTogglePracticeControl(0)
        class bubbles(health):
            rect = (9, 67, 190, 28)
            caption = '无限泡泡：关'
            def OnDraw(): qqtGlossBox(599, 333, 190, 28, 0)
            def OnClick(this): qqtTogglePracticeControl(1)
        class peer(health):
            rect = (9, 101, 190, 28)
            caption = '伪辅机：关'
            def OnDraw(): qqtGlossBox(599, 367, 190, 28, 0)
            def OnClick(this): qqtTogglePracticePeer()
        class latencyBar(TStatic):
            rect = (9, 135, 190, 28)
            class children:
                class previous(TButton):
                    rect = (0, 0, 34, 28)
                    bkimage = 'object/ui/common/btn_left.img'
                    framescheme = [(0, 0, 2, 2, 3, 3, 1, 1)]
                    def OnClick(this): qqtPracticeCycleLatency(-1)
                class value(TLabel):
                    rect = (34, 0, 122, 28)
                    caption = '延迟：关'
                    textstyle = dt_center | dt_vcenter
                    drawcolor = (255, 255, 255, 255)
                class following(previous):
                    rect = (156, 0, 34, 28)
                    bkimage = 'object/ui/common/btn_right.img'
                    def OnClick(this): qqtPracticeCycleLatency(1)
        class peerState(title):
            rect = (10, 167, 188, 26)
            textsize = 12
            caption = ''
        class note(title):
            rect = (10, 193, 188, 16)
            textsize = 14
            caption = '3 无限血/泡  4 重开'

class QQTPracticeSettingsToggle(TButton):
    rect = (700, 484, 97, 27)
    visible = 0
    initlayer = 999999
    caption = '练习设置'
    textsize = 16
    textstyle = dt_center | dt_vcenter
    drawcolor = (255, 255, 255, 255)
    textEdgeType = -1
    drawflag = 32
    def OnDraw(): qqtGlossBox(700, 484, 97, 27, 0)
    def OnClick(this):
        global qqtPracticeExpanded
        qqtPracticeExpanded = not qqtPracticeExpanded
        qqtUpdatePracticeControls()
        Win_SetFocus('UI.game')

class QQTPracticeNextStage(TButton):
    rect = (590, 484, 105, 27)
    visible = 0
    initlayer = 999999
    caption = '进入下一关'
    textsize = 16
    textstyle = dt_center | dt_vcenter
    drawcolor = (255, 255, 255, 255)
    textEdgeType = -1
    drawflag = 32
    def OnDraw(): qqtGlossBox(590, 484, 105, 27, 1)
    def OnClick(this): qqtPracticeAdvance()

UI.children.qqtPracticeSettings = QQTPracticeSettings
UI.children.qqtPracticeSettingsToggle = QQTPracticeSettingsToggle
UI.children.qqtPracticeNextStage = QQTPracticeNextStage

class QQTPracticeWatcher(TStatic):
    rect = (0, 0, 1, 1)
    visible = 1
    elapsed = 0
    def OnDraw():
        QQTPracticeWatcher.elapsed += sc_getDeltaTick()
        if QQTPracticeWatcher.elapsed >= 50:
            qqtAdventureStateTick(QQTPracticeWatcher.elapsed)
            QQTPracticeWatcher.elapsed = 0
            qqtPracticeRoleWatch()
            qqtPracticeDriveTransition()
            qqtUpdatePracticeControls()
UI.children.qqtPracticeWatcher = QQTPracticeWatcher

# Periodic refresh only writes practice widgets: it must never clear the
# lobby/room chat draft or move keyboard focus away from the chat edit box.
def qqtUpdatePracticeControls():
    global qqtPracticeExpanded, qqtPracticeRestore, qqtPracticeLatencyIndex
    if Win_GetCurScreen() != 'game' or not qqtNativeFeatures:
        Win_ShowWidget('UI.qqtPracticeHint', 0)
        Win_ShowWidget('UI.qqtPracticeSettings', 0)
        Win_ShowWidget('UI.qqtPracticeSettingsToggle', 0)
        Win_ShowWidget('UI.qqtPracticeNextStage', 0)
        qqtPracticeExpanded = 0
        if not qqtPracticeTransition and not qqtPracticeRestore:
            qqtResetPracticePeer()
        return
    state = qqtNativeFeatures.practice_status()
    if state[0] and state[1] and qqtPracticeRestore:
        restore = qqtPracticeRestore
        qqtPracticeRestore = None
        qqtNativeFeatures.practice_control(0, restore[0])
        qqtNativeFeatures.practice_control(1, restore[1])
        qqtApplyPracticeLatency(restore[2])
        state = qqtNativeFeatures.practice_status()
    path = 'UI.qqtPracticeHint'
    showHint = state[0] and not state[1]
    if bool(Win_IsVisible(path)) != bool(showHint):
        Win_ShowWidget(path, showHint)
    showSettings = state[0] and state[1]
    Win_ShowWidget('UI.qqtPracticeSettingsToggle', showSettings)
    Win_ShowWidget('UI.qqtPracticeSettings', showSettings and qqtPracticeExpanded)
    nextReady = (showSettings and not qqtPracticeTransition and
                 qqtPracticeStage + 1 < len(qqtPracticeStages) and
                 qqtNativeFeatures.practice_stage_status()[0])
    Win_ShowWidget('UI.qqtPracticeNextStage', nextReady)
    Win_SetText('UI.qqtPracticeSettingsToggle', ('练习设置', '收起设置')[bool(qqtPracticeExpanded)])
    if not state[0]:
        qqtPracticeExpanded = 0
        if not qqtPracticeTransition and not qqtPracticeRestore:
            qqtResetPracticePeer()
        return
    latency = 0
    if len(state) > 4:
        latency = state[4]
    latencyInstalled = 0
    if len(state) > 5:
        latencyInstalled = state[5]
    latencyIndex = qqtPracticeLatencyIndexFor(latency)
    if latencyIndex >= 0:
        qqtPracticeLatencyIndex = latencyIndex
    for child in ('health', 'bubbles', 'note'):
        Win_ShowWidget(path + '.' + child, state[1])
    if state[1]:
        Win_SetText('UI.qqtPracticeSettings.health', '无限血：' + ('关', '开')[state[2]])
        Win_SetText('UI.qqtPracticeSettings.bubbles', '无限泡泡：' + ('关', '开')[state[3]])
        Win_SetText('UI.qqtPracticeSettings.peer', ('伪辅机：关', '伪辅机：开')[bool(latency)])
        if latency:
            Win_SetText('UI.qqtPracticeSettings.latencyBar.value', '延迟：%dms' % latency)
        else:
            Win_SetText('UI.qqtPracticeSettings.latencyBar.value', '延迟：关')
        if not latencyInstalled:
            Win_SetText('UI.qqtPracticeSettings.peerState', '不可用：客户端缺少延迟模块')
        elif qqtPracticePeerNote:
            Win_SetText('UI.qqtPracticeSettings.peerState', qqtPracticePeerNote)
        else:
            Win_SetText('UI.qqtPracticeSettings.peerState', '')
        Win_SetText(path + '.help', '探险练习\n\n保留本关原生怪物\n及BOSS。\n\n无限血同时保护\n玩家和怪物。')
        Win_SetText(path + '.status', '结束请主动退出')
        Win_SetText(path + '.health', '无限血：' + ('关', '开')[state[2]])
        Win_SetText(path + '.bubbles', '无限泡泡：' + ('关', '开')[state[3]])
    else:
        Win_SetText(path + '.help', '朝泡泡按住方向键，\n提示圈转满后变绿，\n绿色时按空格穿泡。\n\n1/2 录像  4 重开')
        phase = qqtNativeFeatures.phase_status()
        text = ('朝泡泡按住方向键', '激活中：%d%%' % (phase[2] * 100 // 500), '已激活：空格穿泡')[phase[1]]
        Win_SetText(path + '.status', text)

def qqtTogglePracticeControl(option):
    if not qqtNativeFeatures: return
    state = qqtNativeFeatures.practice_status()
    if not state[0] or not state[1]: return
    qqtNativeFeatures.practice_control(option, not state[option + 2])
    qqtUpdatePracticeControls()
    Win_SetFocus('UI.game')

def qqtWrapReplayOpen(original, consumeFailure):
    def qqtPlayRecord(path):
        result = original(path)
        if consumeFailure():
            ui_msgBox(2)
            Win_ShowMsgBox('录像已损坏或格式不兼容。', '录像播放', 2, 'UI.SysMsgbox', 0)
        return result
    qqtPlayRecord.qqtReplayOpen = 1
    return qqtPlayRecord

if qqtNativeFeatures:
    qqtReplayOpenFailed = getattr(qqtNativeFeatures, 'native_replay_open_failed', None)
    if qqtReplayOpenFailed and not getattr(PlayRecord, 'qqtReplayOpen', 0):
        PlayRecord = qqtWrapReplayOpen(PlayRecord, qqtReplayOpenFailed)
