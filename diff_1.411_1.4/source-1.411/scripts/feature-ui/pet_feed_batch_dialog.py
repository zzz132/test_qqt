# coding: utf-8
# Declare the root widget before the original game builds its native UI tree.
class QQTPetFeedLabel(TLabel):
    drawcolor = (255, 255, 255, 255)
    textsize = 12
    textEdgeType = -1

class QQTPetFeedBatchDialog(TDlg):
    rect = (216, 137, 368, 326)
    visible = 0
    initlayer = 999999
    bkimage = 'object/ui/common/dlg_msgBox.img'
    def OnEscape(): qqtPetFeedBatchClose()
    def OnDraw(): qqtPetFeedBatchDraw()
    class children:
        class title(QQTPetFeedLabel):
            rect = (30, 70, 306, 19)
            caption = '批量喂养'
            textstyle = dt_center
        class icon(TStatic):
            rect = (32, 90, 36, 36)
            bkImgFlag = dt_center
        class item(QQTPetFeedLabel):
            rect = (74, 91, 185, 16)
        class pet(QQTPetFeedLabel):
            rect = (74, 108, 185, 16)
        class stock(QQTPetFeedLabel):
            rect = (258, 100, 78, 16)
        class label(QQTPetFeedLabel):
            rect = (31, 138, 32, 18)
            caption = '数量'
        class minus(TButton):
            rect = (68, 130, 32, 27)
            bkimage = 'object/ui/task/qqt_pet_feed_step.img'
            framescheme = [(0, 0, 0, 0, 0, 0, 1, 1)]
            caption = '-'
            drawcolor = (255, 255, 255, 255)
            def OnClick(this): qqtPetFeedBatchAdjust(-1)
        class quantity(TEdit):
            rect = (104, 130, 68, 27)
            captionrect = (4, 4, 60, 18)
            caption = '1'
            maxchar = 4
            bkcolor = (55, 60, 70, 255)
            drawcolor = (255, 255, 255, 255)
            textstyle = dt_center
            def OnEnter(this=None): qqtPetFeedBatchSubmit()
        class plus(minus):
            rect = (176, 130, 32, 27)
            caption = '+'
            def OnClick(this): qqtPetFeedBatchAdjust(1)
        class maximum(minus):
            rect = (278, 130, 58, 27)
            bkimage = 'object/ui/task/qqt_pet_feed_all.img'
            caption = '全部'
            def OnClick(this): qqtPetFeedBatchAdjust(0)
        class effect(QQTPetFeedLabel):
            rect = (31, 165, 305, 21)
            drawcolor = (255, 232, 139, 255)
        class status(QQTPetFeedLabel):
            rect = (31, 190, 305, 38)
        class confirm(TButton):
            rect = (92, 280, 44, 32)
            bkimage = 'object/ui/common/btn_confirm.img'
            framescheme = [(0, 0, 2, 2, 3, 3, 1, 1)]
            def OnClick(this): qqtPetFeedBatchSubmit()
        class cancel(confirm):
            rect = (227, 280, 44, 32)
            bkimage = 'object/ui/common/btn_cancel.img'
            def OnClick(this): qqtPetFeedBatchClose()
        class cross(cancel):
            rect = (318, 29, 22, 22)
            bkimage = 'object/ui/common/btn_cross.img'

UI.children.qqtPetFeedBatch = QQTPetFeedBatchDialog
