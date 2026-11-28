"""Validate native Lucky Star geometry, HD font planes and release integration."""
import hashlib,importlib.util,json,struct,tempfile,unittest
from pathlib import Path
from PIL import Image
ROOT=Path(__file__).resolve().parents[1]

def load(name):
    spec=importlib.util.spec_from_file_location(name,ROOT/'scripts'/name)
    result=importlib.util.module_from_spec(spec);spec.loader.exec_module(result);return result

class LuckyAssets(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.assets=load('install-lucky-ui-assets.py');cls.files,cls.index=cls.assets.plan()
        cls.events=load('install-events-assets.py');cls.rows=cls.events.parse_index(cls.index)
        cls.decoder=staticmethod(load('preview-lucky-ui.py').decode)

    def test_native_pixels_have_matching_two_times_planes(self):
        seen=set()
        for path,data in self.files.items():
            if not path.endswith('.img'):continue
            count=struct.unpack_from('<I',data,16)[0]
            for frame in range(count):
                low,logical,offset,key=self.decoder(data,frame)
                self.assertEqual(offset,(0,0));self.assertEqual(logical,low.size)
                row=self.rows[key];lw,lh,pw,ph=struct.unpack_from('<4I',row,32)
                self.assertEqual((lw,lh),logical);self.assertEqual((pw,ph),(lw*2,lh*2))
                blob=self.files['res/qqt-hd/pixels/'+row[48:].hex()+'.bin']
                self.assertEqual(hashlib.sha256(blob).digest(),row[48:]);self.assertEqual(len(blob),16+pw*ph*4)
                seen.add(key)
        self.assertEqual(seen,set(self.rows))

    def test_coin_uses_exact_original_pixels_centered_without_scene_offset(self):
        coin=Image.open(ROOT/'assets/lucky-ui/source/coin.png').convert('RGBA');coin=coin.crop(coin.getbbox())
        actual,size,offset,_=self.decoder(self.files['object/ui/lucky/coin.img'])
        self.assertEqual(size,(50,50));self.assertEqual(offset,(0,0))
        x,y=(50-coin.width)//2,(50-coin.height)//2
        self.assertEqual(actual.crop((x,y,x+coin.width,y+coin.height)).tobytes(),coin.tobytes())
        box=actual.getbbox();self.assertLessEqual(abs((box[0]+box[2])/2-25),.5);self.assertLessEqual(abs((box[1]+box[3])/2-25),.5)

    def test_mascot_reuses_original_pixels_without_legacy_payment_text(self):
        original=Image.open(ROOT/'assets/lucky-ui/source/machine-tip.png').convert('RGBA')
        actual,size,offset,_=self.decoder(self.files['object/ui/lucky/mascot.img'])
        self.assertEqual(size,(460,235));self.assertEqual(offset,(0,0))
        self.assertFalse(actual.crop((180,0,391,64)).getbbox())
        self.assertFalse(actual.crop((0,0,240,100)).getbbox())
        self.assertEqual(actual.crop((240,64,460,235)).tobytes(),original.crop((240,64,460,235)).tobytes())
        self.assertTrue(actual.getbbox())

    def test_native_hover_and_explicit_tip_share_the_edited_plaque(self):
        data=self.files['object/ui/lucky/machine_tip.img']
        self.assertEqual(data,self.files['object/ui/shop/luckyStar/tip.img'])
        actual,size,offset,_=self.decoder(data)
        original=Image.open(ROOT/'assets/lucky-ui/source/machine-tip.png').convert('RGBA')
        self.assertEqual(size,(460,235));self.assertEqual(offset,(0,0))
        self.assertNotEqual(actual.crop((182,15,389,64)).tobytes(),original.crop((182,15,389,64)).tobytes())
        self.assertEqual(actual.crop((0,64,460,235)).tobytes(),original.crop((0,64,460,235)).tobytes())

    def test_native_tab_states_and_current_chinese_names_are_not_blank(self):
        tab=self.files['object/ui/lucky/tab.img'];a=self.decoder(tab,0);b=self.decoder(tab,1)
        self.assertEqual(a[1],(65,28));self.assertEqual(b[1],a[1]);self.assertNotEqual(a[0].tobytes(),b[0].tobytes())
        for c in '欢乐星霜月猫爵紫水晶蓝青糖币首次保底自然概率':
            path='object/ui/lucky/font/dark_'+c.encode('gbk').hex()+'.img'
            image,size,_,_=self.decoder(self.files[path]);self.assertEqual(size,(14,18));self.assertTrue(image.getbbox())

    def test_scroll_thumb_and_track_share_the_same_horizontal_canvas(self):
        resources=load('install-task-ui-assets.py').resources()
        thumb,size,_,_=self.decoder(resources['qqt_scroll_thumb.img'])
        self.assertEqual(size,(16,25))
        tb=thumb.getbbox();self.assertEqual(tb[0]+tb[2],16)
        for height in (55,115):
            track,size,_,_=self.decoder(resources['qqt_scroll_track%d.img'%height])
            self.assertEqual(size,(16,height))
            box=track.getbbox();self.assertEqual(box[0]+box[2],16)
        for direction in ('previous','next'):
            data=self.files['object/ui/lucky/page_'+direction+'.img']
            self.assertEqual(struct.unpack_from('<I',data,16)[0],4)
            self.assertEqual(self.decoder(data)[1],(18,18))

    def test_full_hd_release_receipt_follows_native_hover_override(self):
        with tempfile.TemporaryDirectory() as folder:
            client=Path(folder)/'runtime/client-patched';client.mkdir(parents=True)
            report=client.parent/'patches/dot-hd-assets.json';report.parent.mkdir()
            before={'files':{self.assets.NATIVE_TIP:self.assets.ORIGINAL_TIP_SHA256,
                             'other.img':'unchanged','res/qqt-hd/index.bin':'pinned'},
                    'manifest_sha256':'reviewed','index_sha256':'pinned'}
            report.write_text(json.dumps(before),'utf-8')
            self.assets.stage(client)
            after=json.loads(report.read_text('utf-8'))
            expected=json.loads(json.dumps(before))
            expected['files'][self.assets.NATIVE_TIP]=hashlib.sha256(self.files[self.assets.NATIVE_TIP]).hexdigest()
            self.assertEqual(after,expected)
            self.assets.stage(client,check=True)
            self.assets.stage(client)
            self.assertEqual(json.loads(report.read_text('utf-8')),expected)
            report.write_text(json.dumps(before),'utf-8')
            with self.assertRaisesRegex(ValueError,'Stale Lucky Star'):
                self.assets.stage(client,check=True)

    def test_unknown_hd_receipt_cannot_be_blessed_by_generated_art(self):
        with tempfile.TemporaryDirectory() as folder:
            client=Path(folder)/'runtime/client-patched';client.mkdir(parents=True)
            report=client.parent/'patches/dot-hd-assets.json';report.parent.mkdir()
            raw=json.dumps({'files':{self.assets.NATIVE_TIP:'unreviewed'}})
            report.write_text(raw,'utf-8')
            with self.assertRaisesRegex(ValueError,'Unapproved Lucky Star'):
                self.assets.stage(client)
            self.assertEqual(report.read_text('utf-8'),raw)
            self.assertEqual(list(client.iterdir()),[])

    def test_all_bundled_hd_assets_fit_renderer_limit_and_are_retained(self):
        verifier=load('verify-player-client.py')
        builtin=verifier.builtin_hd_records()
        self.assertTrue(set(self.rows.values())<=builtin)
        original=(ROOT/'build-assets/hd-inputs/res/qqt-hd/index.bin').read_bytes()
        merged=self.events.merge_indices(original,b'QQTHDIM1'+struct.pack('<I',len(builtin))+b''.join(sorted(builtin)))
        self.assertLessEqual(len(self.events.parse_index(merged)),20000)
        self.assertTrue(set(self.events.parse_index(original))<=set(self.events.parse_index(merged)))
        for script in ('build-release.ps1','build-installed-client-patch.ps1'):
            text=(ROOT/'scripts'/script).read_text('utf-8')
            self.assertLess(text.index('install-events-assets.py'),text.index('install-lucky-ui-assets.py'))

if __name__=='__main__':unittest.main()
