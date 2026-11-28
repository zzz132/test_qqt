import copy
import io
import json
from pathlib import Path
import struct
import tempfile
import unittest
import xml.etree.ElementTree as ET
import zipfile
from qqt_editor import assets, core, integration


class EditorTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.bundle=assets.Bundle()
        cls.catalog=cls.bundle.elements

    def test_every_native_element_footprint_and_deletion(self):
        for elem,info in self.catalog.items():
            with self.subTest(elem=elem):
                w,h=info['size']
                m=core.new_map(max(20,w+4),max(17,h+4))
                if elem in core.BUN_BASES:
                    m['mode']=3;m['bao']=[[2,2],[m['H']-2,m['W']-2]]
                core.place(m,self.catalog,'mid',2,2,elem)
                self.assertEqual(m['mid'][2][2],elem)
                self.assertEqual(sum(v!=0 for row in m['mid'] for v in row),w*h)
                self.assertFalse(core.validate(m,None,self.catalog)[0])
                encoded=core.encode_map(m)
                self.assertEqual(core.encode_map(core.decode_map(encoded)),encoded)
                core.erase(m,self.catalog,'mid',2+h-1,2+w-1)
                self.assertFalse(any(v for row in m['mid'] for v in row))

    def test_every_element_preview_available_and_ground_exists(self):
        ground=[]
        for elem,info in self.catalog.items():
            self.assertTrue(info['available'],elem)
            self.assertIsNotNone(self.bundle.image(elem=elem),elem)
            if all(a==3855 for a in info['grid_attr']):
                ground.append(elem)
        self.assertGreater(len(ground),100)

    def test_all_monster_templates_and_levels_preserve_semantics(self):
        images=set()
        for template in self.bundle.templates:
            npc=ET.fromstring(template['xml'])
            self.assertIsNotNone(npc.find('NPCBounds'))
            self.assertIsNotNone(npc.find('NPCSkillInfo'))
            images.add(template['image'])
        for image in images:
            self.assertIsNotNone(self.bundle.image(npc=image),image)
        for name in self.bundle.archive.namelist():
            if not name.startswith('levels/'):
                continue
            level=core.decode_level(self.bundle.archive.read(name))
            self.assertEqual(semantic(level),semantic(core.decode_level(core.deflate(core.encode_level(level)))))

    def add_template(self, level, template, row, col, w, h):
        npc=ET.fromstring(template['xml'])
        npc.find('NPCInfo').attrib.update(BornRow=str(row),BornCol=str(col))
        npc.find('NPCBounds').attrib.update(BeginRow='0',BeginCol='0',EndRow=str(h-1),EndCol=str(w-1))
        level.find('map/NPCs').append(npc)
        return npc

    def blank_exploration_map(self, w=40, h=40):
        m=core.new_map(w,h)
        m['mode']=12
        m['maxp']=core.MAX_PLAYERS
        m['sp1']=[[1,1],[1,2],[1,3],[1,4]]
        m['sp2']=[[2,1],[2,2],[2,3],[2,4]]
        return m

    def test_all_295_native_templates_validate_in_blank_exploration_map(self):
        # Each template gets its own blank 40x40 map; the per-level 256-NPC guard is untouched.
        self.assertEqual(len(self.bundle.templates),295)
        for index,template in enumerate(self.bundle.templates):
            with self.subTest(index=index,name=template['name'],source=template['source']):
                m=self.blank_exploration_map()
                level=core.new_level(40,40)
                self.add_template(level,template,10,10,40,40)
                errors,warnings=core.validate(m,level,self.catalog)
                self.assertEqual(errors,[])

    def test_blank_optional_skill_numbers_roundtrip_unchanged(self):
        template=next(t for t in self.bundle.templates if t['id']==30000)
        level=core.new_level(40,40)
        npc=self.add_template(level,template,10,10,40,40)
        level.find('map/NPCs').set('NPCNum','1')
        skill=npc.find('NPCSkillInfo/Skills1')
        self.assertEqual(skill.get('HPLower'),'')
        skill.set('FutureNote','未知文本')
        got=core.decode_level(core.deflate(core.encode_level(level)))
        self.assertEqual(semantic(got),semantic(level))
        self.assertEqual(got.find('map/NPCs/NPC1/NPCSkillInfo/Skills1').get('FutureNote'),'未知文本')

    def test_validate_skill_numbers_contract(self):
        valid=ET.fromstring('<NPCSkillInfo SkillNums="1"><Skills1 SkiLLID="21000" HPLower="" FutureNote="text"/></NPCSkillInfo>')
        self.assertIsNone(core.validate_skill_numbers(valid))
        with self.assertRaisesRegex(ValueError,'SkillsN'):
            core.validate_skill_numbers(ET.fromstring('<NPCSkillInfo><Skill1 SkiLLID="1"/></NPCSkillInfo>'))
        with self.assertRaisesRegex(ValueError,'64'):
            core.validate_skill_numbers(ET.fromstring('<NPCSkillInfo>'+'<Skills1 SkiLLID="1"/>'*65+'</NPCSkillInfo>'))
        with self.assertRaisesRegex(ValueError,'SkiLLID.*不能为空'):
            core.validate_skill_numbers(ET.fromstring('<NPCSkillInfo><Skills1 SkiLLID=""/></NPCSkillInfo>'))

    def test_required_npc_and_skill_errors_name_fields_with_values(self):
        template=next(t for t in self.bundle.templates if t['id']==30000)
        cases=[('NPCInfo','HP','', '血量（HP）不能为空'),
               ('NPCInfo','HP',None, '血量（HP）不能为空'),
               ('NPCInfo','HP','many', '血量（HP）需要填写整数'),
               ('NPCBounds','BeginRow','', '范围起始行（BeginRow）不能为空'),
               ('NPCBounds','BeginRow','abc', '范围起始行（BeginRow）需要填写整数'),
               ('Skills1','SkiLLID','', '技能编号（SkiLLID）不能为空'),
               ('Skills1','SkiLLID',None, '技能编号（SkiLLID）不能为空'),
               ('Skills1','HPLower','not-a-number', '血量下限（HPLower）需要填写32位整数'),
               ('Skills1','TimeLower','2147483648', '时间下限（TimeLower）须在32位整数范围内')]
        for tag,key,value,message in cases:
            with self.subTest(field=tag+'/'+key,value=value):
                m=self.blank_exploration_map()
                level=core.new_level(40,40)
                npc=self.add_template(level,template,10,10,40,40)
                node=npc.find('NPCSkillInfo/Skills1') if tag=='Skills1' else npc.find(tag)
                if value is None:
                    node.attrib.pop(key)
                else:
                    node.set(key,value)
                errors,warnings=core.validate(m,level,self.catalog)
                text='\n'.join(errors)
                self.assertIn(message,text)
                self.assertIn('怪物1属性不正确',text)
                self.assertNotIn('invalid literal',text)
        for tag,message in (('NPCInfo','缺少 NPCInfo 属性节点'),('NPCBounds','缺少活动范围节点（NPCBounds）')):
            with self.subTest(missing=tag):
                m=self.blank_exploration_map()
                level=core.new_level(40,40)
                npc=self.add_template(level,template,10,10,40,40)
                npc.remove(npc.find(tag))
                text='\n'.join(core.validate(m,level,self.catalog)[0])
                self.assertIn(message,text)
                self.assertNotIn('invalid literal',text)

    def test_player_capacity_and_spawn_limits_keep_old_codec_lossless(self):
        m=self.blank_exploration_map()
        self.assertEqual(core.validate(m,None,self.catalog)[0],[])
        m['maxp']=5
        errors=core.validate(m,None,self.catalog)[0]
        self.assertTrue(any('1–4' in e for e in errors),errors)
        m=self.blank_exploration_map()
        m['sp1'].append([3,1])
        errors=core.validate(m,None,self.catalog)[0]
        self.assertTrue(any('最多4个' in e for e in errors),errors)
        old=core.new_map()
        old['maxp']=8
        old['sp1']=[[0,i] for i in range(8)]
        old['sp2']=[[1,i] for i in range(8)]
        errors=core.validate(old,None,self.catalog)[0]
        self.assertTrue(any('1–4' in e for e in errors),errors)
        raw=core.encode_map(old)
        decoded=core.decode_map(raw)
        self.assertEqual(decoded,old)
        self.assertEqual(core.encode_map(decoded),raw)

    def test_unknown_monster_fields_exit_skills_and_unicode_preserved(self):
        level=core.decode_level(b'<BattleMap extra="root"><map ContinueID="9" NextMapIndex="1602" LevelRow="4" LevelCol="39" future="keep"><BattleFields BattleNum="0"/><NPCs NPCNum="1"><NPC1 x="y"><NPCInfo NPCID="30033" future="z" NickName="test"/><NPCBounds/><NPCSkillInfo SkillNums="1"><Skills1 SkiLLID="21072" NewTrigger="5"/></NPCSkillInfo><Future/></NPC1></NPCs><FutureMap/></map></BattleMap>')
        level.find('map/NPCs/NPC1/NPCInfo').set('NickName','地图测试')
        got=core.decode_level(core.deflate(core.encode_level(level)))
        self.assertEqual(semantic(got),semantic(level))

    def test_overlap_replacement_erases_whole_old_footprint(self):
        large=next(k for k,v in self.catalog.items() if v['size']==[2,2])
        small=next(k for k,v in self.catalog.items() if v['size']==[1,1])
        m=core.new_map()
        core.place(m,self.catalog,'mid',4,4,large)
        core.place(m,self.catalog,'mid',5,5,small)
        self.assertEqual(sum(v!=0 for row in m['mid'] for v in row),1)
        self.assertEqual(m['mid'][5][5],small)

    def test_out_of_bounds_placement_keeps_original_map(self):
        elem=next(k for k,v in self.catalog.items() if v['size']==[2,2])
        m=core.new_map()
        before=copy.deepcopy(m)
        with self.assertRaises(ValueError):core.place(m,self.catalog,'mid',12,14,elem)
        self.assertEqual(m,before)

    def test_map_rejects_truncation_and_huge_dimensions(self):
        raw=core.encode_map(core.new_map())
        for cut in (0,10,100,len(raw)-1):
            with self.assertRaises(ValueError):core.decode_map(raw[:cut])
        bad=bytearray(raw)
        struct.pack_into('<I',bad,12,0xffffffff)
        with self.assertRaises(ValueError):core.decode_map(bad)

    def test_empty_sprite_frame_uses_sixteen_bytes(self):
        raw=b'QQF\x1aDIMG'+struct.pack('<8I',65536,24,2,1,0,0,1,1)
        raw+=struct.pack('<IiiI',0,0,0,0)
        raw+=struct.pack('<Iii4I',0,0,0,8,1,1,4)+bytes([0,0,255,255])
        frames=assets.frames(raw)
        self.assertIsNone(frames[0])
        self.assertEqual(frames[1].getpixel((0,0)),(255,0,0,255))

    def test_metadata_import_never_executes_code(self):
        source="raise Exception('executed')\nclass QQTMapElem:\n size=(1,1)\nclass QQTMapElem1001(QQTMapElem):\n imageID=1001\n GridAttr=(3855,)\n"
        self.assertEqual(assets.metadata(source)[1001]['size'],[1,1])

    def test_project_save_open_history_and_zip_path_rejection(self):
        doc=core.Document(level=core.new_level(15,13))
        doc.checkpoint()
        doc.title='测试地图'
        doc.undo();self.assertEqual(doc.title,'我的地图')
        doc.redo();self.assertEqual(doc.title,'测试地图')
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)/'中文路径.qqmap'
            doc.save(path)
            self.assertFalse(doc.dirty)
            other=core.Document.open(path)
            self.assertEqual(semantic(other.level),semantic(doc.level))
            self.assertEqual(other.map,doc.map)
            with zipfile.ZipFile(path,'a') as archive:archive.writestr('../escape','no')
            with self.assertRaises(ValueError):core.Document.open(path)

    def test_item_rules_are_quantity_ranges_not_coordinates(self):
        m=core.new_map()
        m['items']=[[51,100,200,.5]]
        self.assertFalse(core.validate(m,None,self.catalog)[0])
        m['items']=[[51,200,100,.5]]
        self.assertTrue(core.validate(m,None,self.catalog)[0])

    def test_item_points_follow_destructible_walls(self):
        elem=next(k for k,v in self.catalog.items() if v['life']>0 and v['size']==[1,1] and not v['can_hide'])
        m=core.new_map()
        core.place(m,self.catalog,'mid',4,5,elem)
        self.assertEqual(m['itpoints'],[[4,5]])
        core.erase(m,self.catalog,'mid',4,5)
        self.assertEqual(m['itpoints'],[])

    def test_size_registration_preserves_unrelated_sections(self):
        raw=b'[battlefield_map1601]\r\nmapCfgSize=11\r\nother=keep\r\n[next]\r\nx=12\r\n'
        changed=integration.size_registration(raw,1601,999)
        self.assertEqual(changed,raw.replace(b'mapCfgSize=11',b'mapCfgSize=999'))

    def test_ground_fill_respects_wall_boundaries_and_can_be_undone(self):
        doc=core.Document()
        for r in range(doc.map['H']):doc.map['back'][r][7]=1002
        doc.checkpoint()
        core.flood_fill(doc.map,self.catalog,'back',3,2,1001)
        self.assertEqual(doc.map['back'][3][0],1001)
        self.assertEqual(doc.map['back'][3][7],1002)
        self.assertEqual(doc.map['back'][3][8],0)
        doc.undo()
        self.assertEqual(doc.map['back'][3][0],0)

    def test_native_property_table_adds_elements_missing_from_python(self):
        raw=struct.pack('<II',2,1)+struct.pack('<IhhhhiiI',19030,2,1,-1,5,-1,256,2)+struct.pack('<II',3855,3855)
        parsed=assets.native_properties(raw,{})
        self.assertEqual(parsed[19030]['size'],[2,1])
        self.assertEqual(parsed[19030]['offset'],[-1,5])
        self.assertEqual(parsed[19030]['grid_attr'],[3855,3855])
        with self.assertRaises(ValueError):assets.native_properties(raw[:-1],{})

    def test_bun_bases_reject_wrong_mode_and_require_objective_registration(self):
        m=core.new_map()
        core.place(m,self.catalog,'fore',2,2,8009)
        self.assertTrue(core.validate(m,None,self.catalog)[0])
        m['mode']=3;m['bao']=[[2,2],[9,9]]
        self.assertFalse(core.validate(m,None,self.catalog)[0])
        m['bao']=[[1,2],[9,9]]
        self.assertTrue(core.validate(m,None,self.catalog)[0])

    def make_install_fixture(self,root,mode=12):
        (root/'map').mkdir()
        (root/'config').mkdir()
        (root/'Client.exe').write_bytes(b'unit-fixture-not-a-native-executable')
        (root/'.local-test-build').write_text('unit content fixture')
        m=core.new_map()
        m['mode']=mode
        if mode==3:m['bao']=[[2,2],[9,9]]
        (root/'map/fixture.map').write_bytes(core.encode_map(m))
        row=(1601 if mode==12 else 801,'pve' if mode==12 else 'bun','QA',99,99,4,'fixture.map','preview.img','',0,'',1,0)
        (root/'map/mapDesc.py').write_text('mapDesc=[\n'+repr(row)+',\n]\n',encoding='ascii')
        level=core.new_level(15,13)
        npc=ET.fromstring(next(t['xml'] for t in self.bundle.templates if t['id']==30033 and t['hp']==300))
        npc.find('NPCInfo').attrib.update(BornRow='6',BornCol='6')
        npc.find('NPCBounds').attrib.update(BeginRow='0',BeginCol='0',EndRow='12',EndCol='14')
        level.find('map/NPCs').append(npc)
        xml=core.encode_level(level)
        (root/'config/battlefield_map1601.dat').write_bytes(core.deflate(xml))
        (root/'config/GameCFG.ini').write_bytes(b'[battlefield_map1601]\r\nmapCfgSize='+str(len(xml)).encode()+b'\r\n[unrelated]\r\nkeep=1\r\n')
        return core.Document(m,level if mode==12 else None,'QA install fixture')

    def test_local_install_and_restore_preserve_original_bytes(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory)
            doc=self.make_install_fixture(root)
            original={p:p.read_bytes() for p in (root/'map/fixture.map',root/'config/battlefield_map1601.dat',root/'config/GameCFG.ini')}
            doc.level.find('map/NPCs/NPC1/NPCInfo').set('HP','200')
            core.place(doc.map,self.catalog,'mid',3,3,1002)
            backup=integration.install(doc,self.catalog,root,1601)
            meta=json.loads((backup/'restore.json').read_text('utf-8'))
            self.assertEqual(len(meta['files']),3)
            self.assertEqual(core.decode_map((root/'map/fixture.map').read_bytes())['mid'][3][3],1002)
            self.assertEqual(core.decode_level((root/'config/battlefield_map1601.dat').read_bytes()).find('map/NPCs/NPC1/NPCInfo').get('HP'),'200')
            self.assertEqual(integration.restore(root),1601)
            for p,raw in original.items():self.assertEqual(p.read_bytes(),raw)

    def test_restore_refuses_newer_edits_before_any_file_write(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory)
            doc=self.make_install_fixture(root)
            integration.install(doc,self.catalog,root,1601)
            cfg=root/'config/GameCFG.ini'
            cfg.write_bytes(cfg.read_bytes()+b'newer-user-edit=keep\r\n')
            before={p:p.read_bytes() for p in (root/'map/fixture.map',root/'config/battlefield_map1601.dat',cfg)}
            with self.assertRaises(ValueError):integration.restore(root)
            for p,raw in before.items():self.assertEqual(p.read_bytes(),raw)

    def test_competitive_install_only_changes_geometry(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory)
            doc=self.make_install_fixture(root,mode=3)
            cfg=(root/'config/GameCFG.ini').read_bytes()
            backup=integration.install(doc,self.catalog,root,801)
            self.assertEqual(len(json.loads((backup/'restore.json').read_text('utf-8'))['files']),1)
            self.assertEqual((root/'config/GameCFG.ini').read_bytes(),cfg)
            self.assertEqual(integration.restore(root),801)


def semantic(node):
    return (node.tag,dict(node.attrib),[semantic(n) for n in node])


if __name__=='__main__':
    unittest.main()
