"""Verify the face tab routes to the native group even when its index changes."""
from pathlib import Path
from types import SimpleNamespace
import unittest

class FaceForgeTests(unittest.TestCase):
    def namespace(self, groups):
        calls=[]
        children=SimpleNamespace()
        shop=SimpleNamespace(children=SimpleNamespace(refineDlg=SimpleNamespace(children=SimpleNamespace(AvatarForgeDlg=SimpleNamespace(children=children)))))
        ns=dict(QQTShopButton=object, UI_children_shop=shop, dt_center=1, dt_vcenter=2,
                g_AvatarTypeList=groups, g_AvatarForgeCurrentType=1,
                g_AvatarForgePage=[[2,3,4,5],5],g_AvatarRevertPage=[[1,2,3,4],5],
                Win_SetCheck=lambda path,value:calls.append(('check',path,value)),
                PlaySound=lambda *args:None,soundUI='ui',
                ui_showAvatar=lambda:calls.append(('refresh',groups[ns['g_AvatarForgeCurrentType']])))
        source=Path(__file__).with_name('feature-ui').joinpath('uiShop.py').read_text(encoding='utf8')
        exec(source[source.index('# The retail forge declares six native groups'):],ns)
        return ns,calls,children

    def test_click_selects_native_face_group_and_refreshes_the_list(self):
        for groups in [['cap','body','wing','bomb','face','equip'],['face','cap','body','wing','bomb','equip']]:
            ns,calls,children=self.namespace(groups)
            children.qqtFaceForge.OnClick('UI.shop.refineDlg.AvatarForgeDlg.qqtFaceForge')
            self.assertEqual(ns['g_AvatarForgeCurrentType'],groups.index('face'))
            self.assertEqual(calls[-1],('refresh','face'))
            self.assertEqual(len([x for x in calls if x[0]=='check']),4)
            self.assertEqual(ns['g_AvatarForgePage'],[[2,3,4,5,0,0],5])
            self.assertEqual(ns['g_AvatarRevertPage'],[[1,2,3,4,0,0],5])

    def test_unavailable_native_group_does_not_redirect_another_group(self):
        ns,calls,children=self.namespace(['cap','body','wing','bomb'])
        children.qqtFaceForge.OnClick('face-tab')
        self.assertEqual(ns['g_AvatarForgeCurrentType'],1)
        self.assertEqual(calls,[])

if __name__=='__main__':unittest.main()
