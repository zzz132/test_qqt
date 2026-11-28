"""Inventory right-click and immutable batch-sale callbacks with engine doubles."""
import importlib.util
from pathlib import Path
from types import SimpleNamespace
import unittest

ROOT=Path(__file__).resolve().parents[1]

def module(name, path):
    spec=importlib.util.spec_from_file_location(name,path)
    result=importlib.util.module_from_spec(spec);spec.loader.exec_module(result);return result

legacy=module('legacy_pet_sale_tests',ROOT/'scripts/test-pet-sale-ui.py')
shop_test=module('inventory_feature_tests',ROOT/'scripts/test-workorder-feature-ui.py')

class InventoryPetSaleTests(unittest.TestCase):
    def setUp(self):
        self.fixture=legacy.PetSaleUITests()
        self.fixture.setUp();self.addCleanup(self.fixture.doCleanups)
        self.f=self.fixture;self.ns=self.f.ns
        self.f.screen='shop'
        self.ns.update(TEdit=self.ns['TLabel'],Win_GetText=lambda p:self.f.text.get(p,''),
                       UI=SimpleNamespace(children=SimpleNamespace()))
        path=ROOT/'scripts/feature-ui/pet_inventory_sale_fragment.py'
        exec(compile(path.read_text(encoding='utf-8'),str(path),'exec'),self.ns)
        exec('def inventoryTestMainInit(): pass',self.ns)
        self.ns['UI'].OnInit=self.ns['inventoryTestMainInit']

    @property
    def state(self):return self.ns['qqtPetInventoryState']
    def call(self,name,*args):return self.ns[name](*args)
    def commands(self):return self.f.commands()
    def receive(self,body,account=None):self.f.receive(body,account)
    def quote(self,token=legacy.TOKEN,count=None,price=40000,stock=5):
        if count is None:count=self.state['count']
        self.receive('quote_count|%d|%s|%d|%d|1120|%d'%(self.state['card'],token,price,stock,count))
    def open(self):self.assertEqual(self.call('qqtOpenPetSaleForItem',28047),1)
    def count(self,value):self.f.text['UI.qqtPetSaleQuantity.quantity']=str(value)

    def test_inventory_right_click_replaces_only_pet_card_delete(self):
        ns,calls,texts=shop_test.namespace('uiShop')
        ns['UI']=self.ns['UI'];ns['itemList'][28047]=('petcard','pet','卡片')
        texts.update({'UI.shop.repairDlg.ID':'28047','UI.shop.repairDlg.title':'宠物卡'})
        dialog=ns['UI_children_shop'].children.repairDlg
        dialog.OnSelfShow()
        self.assertIn(('Win_SetText',('UI.shop.repairDlg.removeBtn','出售')),calls)
        dialog.children.removeBtn.OnClick(None)
        self.assertEqual(self.commands(),['/qqt petsell quote-count 28047 1'])
        self.assertFalse(any(name=='ui_setCapture' and args==('UI.shop.qqtDiscard',) for name,args in calls))
        texts['UI.shop.repairDlg.ID']='40001';dialog.OnSelfShow()
        self.assertIn(('Win_SetText',('UI.shop.repairDlg.removeBtn','删除')),calls)

    def test_three_card_quote_confirmation_and_receipt(self):
        self.open();self.quote()
        self.count(3);self.call('qqtPetInventoryConfirm')
        self.assertEqual(self.commands()[-1],'/qqt petsell quote-count 28047 3')
        self.assertFalse(any('sell-count' in c for c in self.commands()))
        self.quote(legacy.OTHER_TOKEN)
        self.assertIn('120000',self.f.text['UI.qqtPetSaleQuantity.quote'])
        self.call('qqtPetInventoryConfirm');self.call('qqtPetInventoryConfirm')
        self.assertEqual(self.commands().count('/qqt petsell sell-count 28047 3 '+legacy.OTHER_TOKEN),1)
        self.receive('sold_count|28047|%s|40000|2|120000|3'%legacy.OTHER_TOKEN)
        self.assertEqual(self.state['phase'],'idle')
        self.assertIn('已出售3张',self.f.text['UI.qqtPetSaleQuantity.status'])
        self.assertIn('120000',self.f.text['UI.qqtPetSaleQuantity.status'])

    def test_cancel_and_invalid_count_send_no_sale(self):
        self.open();self.quote()
        before=self.commands()[:]
        for count in ('0','-1','1.5','100000','１２','', '1x'):
            self.count(count);self.call('qqtPetInventoryConfirm')
            self.assertEqual(self.commands(),before,count)
        self.call('qqtPetInventoryClose');self.call('qqtPetInventoryConfirm')
        self.assertEqual(self.commands(),before)

    def test_unconfirmed_sale_reopen_and_retry_keep_item_count_token(self):
        self.open();self.quote();self.count(3);self.call('qqtPetInventoryRefresh');self.quote(legacy.OTHER_TOKEN)
        self.call('qqtPetInventoryConfirm');self.call('qqtPetInventoryClose')
        self.f.now+=11
        other=next(r[0] for r in self.ns['qqtPetCodexCards'] if r[0]!=28047)
        self.call('qqtOpenPetSaleForItem',other)
        self.assertEqual((self.state['card'],self.state['count'],self.state['token']),(28047,3,legacy.OTHER_TOKEN))
        self.count(5);self.call('qqtPetInventoryConfirm')
        self.assertEqual(self.commands()[-2:],['/qqt petsell sell-count 28047 3 '+legacy.OTHER_TOKEN]*2)

    def test_wrong_account_count_token_and_legacy_quote_are_ignored(self):
        self.open()
        self.receive('quote|28047|%s|40000|5|1120'%legacy.TOKEN)
        self.assertEqual(self.state['phase'],'quoting')
        self.quote(count=3);self.assertEqual(self.state['phase'],'quoting')
        self.receive('quote_count|28047|%s|40000|5|1120|1'%legacy.TOKEN,1000002)
        self.assertEqual(self.state['phase'],'quoting')
        self.quote();self.call('qqtPetInventoryConfirm')
        self.receive('sold_count|28047|%s|40000|4|40000|1'%legacy.OTHER_TOKEN)
        self.assertEqual(self.state['phase'],'selling')
        self.f.account=1000002;self.call('qqtPetInventoryConfirm')
        self.assertEqual(self.state['phase'],'idle');self.assertFalse(self.state['open'])

    def test_old_server_rejection_does_not_downgrade_to_single_card_or_discard(self):
        self.open();self.receive('error|28047|-|bad_request')
        self.assertEqual(self.state['phase'],'idle')
        self.assertIn('不支持按数量',self.f.text['UI.qqtPetSaleQuantity.status'])
        self.assertEqual(self.commands(),['/qqt petsell quote-count 28047 1'])

    def test_maximum_all_prices_and_dialog_geometry(self):
        for index,(rank,price) in enumerate({'S':40000,'A':800,'B':800,'C':200,'D':100}.items()):
            row=next(r for r in self.ns['qqtPetCodexCards'] if r[2]==rank)
            self.call('qqtOpenPetSaleForItem',row[0]);self.quote(token=('%032x'%(index+1)),price=price,stock=99999)
            self.assertEqual(self.state['phase'],'quoted')
            self.call('qqtPetInventoryMaximum')
            self.assertTrue(self.commands()[-1].endswith(' 99999'))
            self.call('qqtPetInventoryClose')
        dialog=self.ns['QQTPetSaleQuantityDialog']
        x,y,w,h=dialog.rect
        self.assertTrue(0<=x and x+w<=800 and 0<=y and y+h<=600)
        for name,control in dialog.children.__dict__.items():
            if name.startswith('__'):continue
            cx,cy,cw,ch=control.rect
            self.assertTrue(0<=cx and cx+cw<=w and 0<=cy and cy+ch<=h,name)
            if hasattr(control,'caption'):
                for line in control.caption.splitlines():self.assertLessEqual(len(line.encode('gbk'))*control.textsize/2,cw,name)
            if hasattr(control,'OnDraw'):
                self.f.bars.clear();control.OnDraw()
                self.assertEqual((min(b[0] for b in self.f.bars),min(b[1] for b in self.f.bars)),(x+cx,y+cy))

    def test_room_readonly_and_no_handler_cannot_delete_pet_card(self):
        self.open();self.quote();self.f.screen='room'
        before=self.commands()[:];self.call('qqtPetInventoryConfirm');self.assertEqual(self.commands(),before)
        ns,calls,texts=shop_test.namespace('uiShop')
        ns['UI']=SimpleNamespace(OnInit=lambda:None);ns['itemList'][28047]=('petcard',)
        texts['UI.shop.repairDlg.ID']='28047';ns['qqtOpenDiscard'](None)
        self.assertFalse(any(name=='ui_setCapture' for name,_ in calls))

if __name__=='__main__':unittest.main()
