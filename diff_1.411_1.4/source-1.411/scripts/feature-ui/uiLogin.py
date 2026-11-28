# coding: utf-8
# QQT_FEATURE_UI_V1
# All credentials stay in the client's original password widget and Login API.
qqtLoginFPS = 256
qqtLoginOperationMode = 0
qqtLoginHD = 0
qqtOriginalLoginInit = UI_children_login.__dict__['OnInit']
qqtOriginalLoginClick = UI_children_login.children.loginDlg.children.confirmBtn.__dict__['OnClick']
qqtOriginalLoginOK = LoginOK
qqtPendingLogin = None
qqtNativeRenderer = None
qqtNativeSettings = None
qqtSunnyLogin = False
try:
    import qqtrender
    # Settings remain available when the optional login artwork is absent.
    qqtNativeSettings = qqtrender
    if qqtrender.available(): qqtNativeRenderer = qqtrender
    if qqtNativeRenderer and hasattr(qqtrender, 'panel_available'):
        qqtSunnyLogin = bool(qqtrender.panel_available())
except ImportError:
    pass

def qqtSyncLoginChrome():
    # A DLL that exists but has no HD panel must still fall back to plain
    # button captions, matching the official 1.31 renderer-less path.
    if qqtSunnyLogin and qqtNativeRenderer and hasattr(qqtNativeRenderer, 'login_controls'):
        qqtNativeRenderer.login_controls(
            qqtLoginFPS,
            int(bool(Win_IsChecked('UI.login.loginDlg.showPassword'))),
            int(bool(Win_IsChecked('UI.login.loginDlg.rememberPassword'))),
            qqtLoginOperationMode,
            qqtLoginHD)
    else:
        # Renderer-less fallback: the native painter normally draws the
        # selection underline, so mark it on the plain buttons instead.
        for key, value, caption in (('fps64', 64, '64'), ('fps128', 128, '128'),
                ('fps256', 256, '256'), ('fps512', 512, '512')):
            if qqtLoginFPS == value:
                caption = '[' + caption + ']'
            Win_SetText('UI.login.' + key, caption)
        caption = '千帧'
        if qqtLoginOperationMode:
            caption = '[' + caption + ']'
        Win_SetText('UI.login.operationMode', caption)
        caption = '高清'
        if qqtLoginHD:
            caption = '[' + caption + ']'
        Win_SetText('UI.login.hdMode', caption)

def qqtLoginNote(text):
    Win_SetText('UI.login.loginDlg.status', text)

def qqtSetLoginFPS(value):
    global qqtLoginFPS
    if value not in (64, 128, 256, 512) or not qqtNativeFeatures:
        return
    if qqtNativeFeatures.login_fps(value) != value:
        qqtLoginNote('帧率设置保存失败，请检查安装目录。')
        return
    qqtLoginFPS = value
    qqtSyncLoginChrome()
    if qqtLoginOperationMode:
        qqtLoginNote('画面已选 %d 帧，千帧已开启，重启后生效。' % value)
    else:
        qqtLoginNote('已保存，重启后画面、人物和放泡按 %d 帧同步。' % value)

def qqtSetLoginOperationHz():
    global qqtLoginOperationMode
    value = 1 - qqtLoginOperationMode
    if not qqtNativeFeatures or not hasattr(qqtNativeFeatures, 'login_operation_mode') or qqtNativeFeatures.login_operation_mode(value) != value:
        qqtLoginNote('千帧设置保存失败，请检查安装目录。')
        return
    qqtLoginOperationMode = value
    qqtSyncLoginChrome()
    if value:
        message = '千帧已开启，重启客户端后生效。画面保持 %d 帧，人物和放泡按 1024 帧处理。' % qqtLoginFPS
    else:
        message = '千帧已关闭，重启客户端后生效。人物和放泡将跟随画面 %d 帧。' % qqtLoginFPS
    qqtLoginNote(message)
    Win_ShowMsgBox(message, '', 0, 'UI.SysMsgbox', -1)

def qqtSetLoginHD():
    global qqtLoginHD
    value = 1 - qqtLoginHD
    if not qqtNativeSettings or not hasattr(qqtNativeSettings, 'login_hd_mode') or qqtNativeSettings.login_hd_mode(value) != value:
        qqtLoginNote('高清设置保存失败，请检查安装目录。')
        return
    qqtLoginHD = value
    qqtSyncLoginChrome()
    if value:
        message = '高清已开启，重启客户端后生效。'
    else:
        message = '高清已关闭，重启客户端后生效。'
    qqtLoginNote(message)
    Win_ShowMsgBox(message, '', 0, 'UI.Sysmsgbox', -1)

def qqtNativeLoginInit():
    global qqtLoginFPS, qqtPendingLogin, qqtLoginOperationMode, qqtLoginHD
    qqtPendingLogin = None
    qqtOriginalLoginInit()
    if qqtNativeRenderer: qqtNativeRenderer.login_frame()
    for name in ('playAnimBtn', 'userProtocolCk', 'agreeUserProtocal', 'vnetLoginBtn'):
        Win_ShowWidget('UI.login.loginDlg.' + name, 0)
    if qqtNativeFeatures: qqtLoginFPS = qqtNativeFeatures.login_fps()
    # Both switches are independent and closed on first run: only an explicit
    # stored 1 enables them, so a missing or legacy key never turns them on.
    qqtLoginOperationMode = 0
    if qqtNativeFeatures and hasattr(qqtNativeFeatures, 'login_operation_mode'):
        if qqtNativeFeatures.login_operation_mode() == 1:
            qqtLoginOperationMode = 1
    qqtLoginHD = 0
    if qqtNativeSettings and hasattr(qqtNativeSettings, 'login_hd_mode'):
        if qqtNativeSettings.login_hd_mode() == 1:
            qqtLoginHD = 1
    Win_SetDrawWinRect('UI.login.logo', 0, 0, 270, 202)
    if Win_GetText('UI.login.loginDlg.player1.id') in ('0', '-1'):
        Win_SetText('UI.login.loginDlg.player1.id', '')
        Win_SetFocus('UI.login.loginDlg.player1.id')
    Win_SetCheck('UI.login.loginDlg.showPassword', 0)
    Win_ShowWidget('UI.login.loginDlg.player1.plain', 0)
    account, password = ('', '')
    if qqtNativeFeatures: account, password = qqtNativeFeatures.saved_login()
    Win_SetCheck('UI.login.loginDlg.rememberPassword', bool(account and password))
    Win_SetText('UI.login.loginDlg.player1.id', account)
    Win_SetText('UI.login.loginDlg.player1.pwd', password)
    Win_SetText('UI.login.loginDlg.player1.plain', '')
    qqtSyncLoginChrome()
    if account: Win_SetFocus('UI.login.loginDlg.player1.pwd')
    else: Win_SetFocus('UI.login.loginDlg.player1.id')
    qqtLoginNote('')

def qqtShowLoginPassword(this):
    visible = Win_IsChecked('UI.login.loginDlg.showPassword')
    path = 'UI.login.loginDlg.player1.'
    if visible:
        Win_SetText(path + 'plain', Win_GetText(path + 'pwd'))
    else:
        Win_SetText(path + 'pwd', Win_GetText(path + 'plain'))
        Win_SetText(path + 'plain', '')
    Win_ShowWidget(path + 'plain', visible)
    Win_ShowWidget(path + 'pwd', not visible)
    if visible: Win_SetFocus(path + 'plain')
    else: Win_SetFocus(path + 'pwd')
    qqtSyncLoginChrome()

def qqtRememberLoginPassword(this):
    global qqtPendingLogin
    if not Win_IsChecked('UI.login.loginDlg.rememberPassword'):
        qqtPendingLogin = None
        if qqtNativeFeatures and not qqtNativeFeatures.remember_login('', ''):
            qqtLoginNote('清除已记住的密码失败，请重试。')
    qqtSyncLoginChrome()

def LoginOK():
    global qqtPendingLogin
    pending = qqtPendingLogin
    qqtPendingLogin = None
    # The native success path can hide/recreate login widgets before this
    # callback. Persist the submitted values, never read the destroyed UI.
    # A duplicate success notification has no pending attempt to overwrite.
    if qqtNativeFeatures and pending is not None:
        account, password, remember = pending
        if remember:
            if not qqtNativeFeatures.remember_login(account, password):
                Win_ShowMsgBox('登录成功，但未能记住密码。', '', 0, 'UI.SysMsgbox', -1)
        else:
            qqtNativeFeatures.remember_login('', '')
    Win_SetText('UI.login.loginDlg.player1.pwd', '')
    Win_SetText('UI.login.loginDlg.player1.plain', '')
    if qqtNativeRenderer and hasattr(qqtNativeRenderer, 'end_login'):
        qqtNativeRenderer.end_login()
    qqtOriginalLoginOK()

def qqtNativeLoginClick(this):
    global qqtPendingLogin
    qqtPendingLogin = None
    if Win_IsChecked('UI.login.loginDlg.showPassword'):
        Win_SetText('UI.login.loginDlg.player1.pwd', Win_GetText('UI.login.loginDlg.player1.plain'))
    account = Win_GetText('UI.login.loginDlg.player1.id').strip()
    password = Win_GetText('UI.login.loginDlg.player1.pwd')
    if not account.isdigit() or long(account) < 10001 or long(account) > 4294967295L:
        qqtLoginNote('请输入有效的账号。')
        Win_SetFocus('UI.login.loginDlg.player1.id')
        return
    if len(password) < 6 or len(password) > 16:
        qqtLoginNote('密码长度应为6至16位。')
        return
    for character in password:
        if ord(character) < 33 or ord(character) > 126:
            qqtLoginNote('密码请使用英文字符或数字，不含空格。')
            return
    qqtLoginNote('正在登录，请稍候……')
    qqtPendingLogin = (account, password, bool(Win_IsChecked('UI.login.loginDlg.rememberPassword')))
    try:
        qqtOriginalLoginClick(this)
    except:
        qqtPendingLogin = None
        raise

def qqtLoginDraw():
    if qqtNativeRenderer: qqtNativeRenderer.login_frame()

def qqtLoginPanelDraw():
    qqtRoundBox(461, 272, 308, 166, qqtBlueColor(86, 195, 226))
    qqtRoundBox(463, 274, 304, 162, qqtBlueColor(5, 104, 157))
    for y in (310, 359):
        qqtRoundBox(559, y, 190, 38, qqtBlueColor(117, 204, 232))
        qqtRoundBox(561, y + 2, 186, 34, qqtBlueColor(29, 99, 146))

UI_children_login.rect = (0, 0, 800, 600)
UI_children_login.bkimage = 'object/ui/login/qqt_native_background.img'
if qqtNativeRenderer: UI_children_login.bkimage = 'object/ui/login/qqt_native_transparent.img'
UI_children_login.OnInit = qqtNativeLoginInit
UI_children_login.OnEscape = lambda: Quit()
UI_children_login.children.logo.rect = (480, 45, 270, 202)
UI_children_login.children.logo.bkimage = 'object/ui/login/qqt_native_brand.img'
if qqtNativeRenderer: UI_children_login.children.logo.bkimage = ''
qqtLoginPanel = UI_children_login.children.loginDlg
qqtLoginPanel.rect = (461, 272, 308, 214)
qqtLoginPanel.bkimage = ''
qqtLoginPanel.OnDraw = qqtLoginPanelDraw
qqtLoginWidgets = qqtLoginPanel.children
qqtLoginWidgets.playAnimBtn.OnClick = lambda this: None
for qqtHiddenLoginWidget in ('playAnimBtn', 'userProtocolCk', 'agreeUserProtocal', 'vnetLoginBtn'):
    getattr(qqtLoginWidgets, qqtHiddenLoginWidget).visible = 0
qqtLoginWidgets.player1.children.id.rect = (107, 43, 172, 29)
qqtLoginWidgets.player1.children.id.editmethod = edit_normal
qqtLoginWidgets.player1.children.id.maxchar = 10
# Native EDIT selection starts at caption.y, while text is vertically centered.
# Use one 12-pixel line for both, retaining the previous text baseline (5 + 4).
qqtLoginWidgets.player1.children.id.captionrect = (0, 9, 170, 12)
qqtLoginWidgets.player1.children.id.textsize = 12
qqtLoginWidgets.player1.children.id.textstyle = dt_vcenter
qqtLoginWidgets.player1.children.pwd.rect = (107, 92, 172, 29)
qqtLoginWidgets.player1.children.pwd.captionrect = (0, 9, 170, 12)
qqtLoginWidgets.player1.children.pwd.textsize = 12
qqtLoginWidgets.player1.children.pwd.textstyle = dt_vcenter
qqtLoginWidgets.confirmBtn.OnClick = qqtNativeLoginClick

class QQTLoginLabel(TLabel, Static):
    rect = (18, 12, 280, 20)
    caption = '账号登录'
    textsize = 14
    drawcolor = (255, 255, 255, 255)
    textEdgeType = -1
class QQTLoginAccount(QQTLoginLabel):
    rect = (18, 48, 80, 24)
    caption = '账号：'
class QQTLoginPassword(QQTLoginAccount):
    rect = (18, 97, 80, 24)
    caption = '密码：'
class QQTLoginStatus(QQTLoginLabel):
    rect = (0, -21, 308, 20)
    caption = ''
    textsize = 12
    drawcolor = (6, 83, 128, 255)
qqtLoginWidgets.title = QQTLoginLabel
qqtLoginWidgets.accountTitle = QQTLoginAccount
qqtLoginWidgets.passwordTitle = QQTLoginPassword
qqtLoginWidgets.status = QQTLoginStatus

def qqtDrawLoginCheckbox(x, path):
    sc_drawBar(x, 412, 15, 15, qqtBlueColor(96, 192, 218))
    sc_drawBar(x + 1, 413, 13, 13, qqtBlueColor(247, 253, 255))
    if Win_IsChecked(path):
        color = qqtBlueColor(0, 109, 153)
        for step in range(4): sc_drawBar(x + 2 + step, 419 + step, 2, 2, color)
        for step in range(7): sc_drawBar(x + 5 + step, 422 - step, 2, 2, color)

class QQTLoginShowPassword(TStdCheck):
    rect = (18, 138, 122, 22)
    bkimage = ''
    caption = '显示密码'
    captionrect = (22, 0, 100, 22)
    drawcolor = (235, 250, 255, 255)
    textstyle = dt_vcenter
    def OnDraw(): qqtDrawLoginCheckbox(479, 'UI.login.loginDlg.showPassword')
    def OnClick(this): qqtShowLoginPassword(this)
class QQTLoginRememberPassword(QQTLoginShowPassword):
    rect = (166, 138, 122, 22)
    caption = '记住密码'
    def OnDraw(): qqtDrawLoginCheckbox(627, 'UI.login.loginDlg.rememberPassword')
    def OnClick(this): qqtRememberLoginPassword(this)
class QQTLoginPlainPassword(TEdit):
    rect = (107, 92, 172, 29)
    captionrect = (0, 9, 170, 12)
    textsize = 12
    textstyle = dt_vcenter
    editable = 1
    maxchar = 16
    visible = 0
    drawcolor = (255, 255, 255, 255)
    def OnTab(): Win_SetFocus('UI.login.loginDlg.player1.id')
qqtLoginWidgets.showPassword = QQTLoginShowPassword
qqtLoginWidgets.rememberPassword = QQTLoginRememberPassword
qqtLoginWidgets.player1.children.plain = QQTLoginPlainPassword

def qqtLoginRegister(this):
    if not qqtNativeFeatures or not qqtNativeFeatures.login_action(1):
        qqtLoginNote('无法打开注册，请检查客户端是否完整。')

for button, x, width, title in (
        (qqtLoginWidgets.helpBtn, 0, 94, '注册'),
        (qqtLoginWidgets.confirmBtn, 105, 98, '登录'),
        (qqtLoginWidgets.quitBtn, 214, 94, '离开')):
    button.rect = (x, 176, width, 37)
    button.bkimage = ''
    button.caption = title
    button.textsize = 16
    button.textEdgeType = -1
    button.textstyle = dt_center | dt_vcenter
    button.drawcolor = (255, 255, 255, 255)
qqtLoginWidgets.helpBtn.OnDraw = lambda: qqtGlossBox(461, 448, 94, 37, 0)
qqtLoginWidgets.helpBtn.OnClick = qqtLoginRegister
qqtLoginWidgets.confirmBtn.OnDraw = lambda: qqtGlossBox(566, 448, 98, 37, 1)
qqtLoginWidgets.quitBtn.OnDraw = lambda: qqtGlossBox(675, 448, 94, 37, 0)

class QQTLoginFooter(QQTLoginLabel):
    initlayer = 10002
    rect = (460, 536, 310, 20)
    caption = ''
    visible = 0
    textstyle = dt_center | dt_vcenter
    textsize = 14
    drawcolor = (6, 83, 128, 255)
class QQTLoginFooterSecond(QQTLoginFooter):
    rect = (460, 561, 310, 20)
    caption = ''
class QQTLoginFrameTitle(QQTLoginFooter):
    rect = (460, 503, 41, 20)
    caption = '帧率'
    textsize = 12
UI_children_login.children.footer = QQTLoginFooter
UI_children_login.children.footerSecond = QQTLoginFooterSecond
UI_children_login.children.frameTitle = QQTLoginFrameTitle

# Four 59px caps at a 66px pitch, matching the native painter underline
# at 515 + index*66 and the static chrome from build-login-panel.py.
class QQTLoginFPS64(TButton):
    initlayer = 10002
    rect = (508, 496, 59, 29)
    caption = '64'
    textsize = 12
    textstyle = dt_center | dt_vcenter
    drawcolor = (6, 83, 128, 255)
    def OnClick(this): qqtSetLoginFPS(64)
class QQTLoginFPS128(QQTLoginFPS64):
    rect = (574, 496, 59, 29)
    caption = '128'
    def OnClick(this): qqtSetLoginFPS(128)
class QQTLoginFPS256(QQTLoginFPS64):
    rect = (640, 496, 59, 29)
    caption = '256'
    def OnClick(this): qqtSetLoginFPS(256)
class QQTLoginFPS512(QQTLoginFPS64):
    rect = (706, 496, 59, 29)
    caption = '512'
    def OnClick(this): qqtSetLoginFPS(512)
UI_children_login.children.fps64 = QQTLoginFPS64
UI_children_login.children.fps128 = QQTLoginFPS128
UI_children_login.children.fps256 = QQTLoginFPS256
UI_children_login.children.fps512 = QQTLoginFPS512

# Independent switches below the caps; the painter keeps both underlines at
# y=560 (606 and 696) so each option can be on while the other is off.
class QQTLoginOperationMode(QQTLoginFPS64):
    rect = (598, 535, 77, 29)
    caption = '千帧'
    def OnClick(this): qqtSetLoginOperationHz()
UI_children_login.children.operationMode = QQTLoginOperationMode

class QQTLoginHD(QQTLoginFPS64):
    rect = (688, 535, 77, 29)
    caption = '高清'
    def OnClick(this): qqtSetLoginHD()
UI_children_login.children.hdMode = QQTLoginHD

class QQTLoginBackdrop(TStatic, Static):
    rect = (444, 38, 342, 547)
    initlayer = 100
    def OnDraw(): qqtLoginDraw()
UI_children_login.children.backdrop = QQTLoginBackdrop

# Static chrome is rendered directly at 1200x900 with the rounded login font.
# Original native edits, buttons, checkboxes and their hit areas stay active.
if qqtSunnyLogin:
    qqtLoginPanel.OnDraw = lambda: None
    for qqtSunnyLabel in (qqtLoginWidgets.title, qqtLoginWidgets.accountTitle,
            qqtLoginWidgets.passwordTitle, qqtLoginWidgets.showPassword,
            qqtLoginWidgets.rememberPassword, qqtLoginWidgets.helpBtn,
            qqtLoginWidgets.confirmBtn, qqtLoginWidgets.quitBtn,
            QQTLoginFooter, QQTLoginFooterSecond, QQTLoginFrameTitle):
        qqtSunnyLabel.caption = ''
    for qqtSunnyButton in (qqtLoginWidgets.helpBtn, qqtLoginWidgets.confirmBtn,
            qqtLoginWidgets.quitBtn):
        qqtSunnyButton.OnDraw = lambda: None
        qqtSunnyX, qqtSunnyY, qqtSunnyWidth, qqtSunnyHeight = qqtSunnyButton.rect
        qqtSunnyButton.rect = (qqtSunnyX, qqtSunnyY - 12, qqtSunnyWidth, qqtSunnyHeight)
    for qqtSunnyEdit in (qqtLoginWidgets.player1.children.id,
            qqtLoginWidgets.player1.children.pwd, QQTLoginPlainPassword):
        qqtSunnyEdit.drawcolor = (241, 231, 211, 255)
        # Match the dark HD field in both states, retaining the native edit,
        # caret and selection instead of inheriting the original black skin.
        qqtSunnyEdit.bkcolor = (28, 25, 36, 255)
        qqtSunnyEdit.focuscolor = (28, 25, 36, 255)
        qqtSunnyEdit.textEdgeType = -1
    for qqtSunnyRate in (QQTLoginFPS64, QQTLoginFPS128,
            QQTLoginFPS256, QQTLoginFPS512, QQTLoginOperationMode, QQTLoginHD):
        qqtSunnyRate.caption = ''
