# coding: utf-8
# Replace only the original menu's official-site button. Other help/league
# destinations retain their own handlers and the current room stays open.
def qqtOpenOfficialWebsite(this):
    Win_ShowWidget(uiMenuDlg, 0)
    try:
        # Retail Python 2.3 embeds nt but does not ship the os wrapper.
        import nt
        nt.startfile('http://forum.hjqqt.com/')
    except (ImportError, AttributeError, OSError):
        ui_msgBox(2)
        Win_ShowMsgBox('无法打开浏览器，请检查系统默认浏览器设置，或手动访问 http://forum.hjqqt.com/',
                       '进入官网', 2, 'UI.SysMsgbox', -1)
        return 0
    return 1

UI.children.menuDlg.children.QQTWebBtn.OnClick = qqtOpenOfficialWebsite
