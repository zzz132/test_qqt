from pathlib import Path
import importlib.util,tempfile,unittest,struct,zlib,os,subprocess,sys
spec=importlib.util.spec_from_file_location('balance',Path(__file__).with_name('build-client-balance-assets.py'));m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
class OriginalEgg(unittest.TestCase):
 def test_real_archive_and_hardlinks(self):
  with tempfile.TemporaryDirectory() as tmp:
   r=Path(tmp);client=r/'client';(client/'data').mkdir(parents=True)
   old=m.original_pet_bytes();other=b'untouched resource';parts=[zlib.compress(old),zlib.compress(other)];entries=[];pos=0
   for name,data,raw in zip([m.PET_DROP_RESOURCE,'object\\other.img'],parts,[old,other]):
    n=name.encode();entries.append(struct.pack('<H',len(n))+n+struct.pack('<4I',0,pos,len(raw),len(data)));pos+=len(data)
   body=b''.join(entries);idx=client/'data/object.idx';pkg=client/'data/object.pkg';idx.write_bytes(struct.pack('<4I',100,2,16,len(body))+body);pkg.write_bytes(b''.join(parts))
   loose=client/Path(m.PET_DROP_RESOURCE.replace('\\','/'));loose.parent.mkdir(parents=True);loose.write_bytes(b'previous loose')
   originals={}
   for target in [idx,pkg,loose]:
    alias=r/(target.name+'.baseline');os.link(target,alias);originals[alias]=alias.read_bytes()
   m.build_pet_drop(client)
   self.assertEqual(m.read_archive_resource(client,m.PET_DROP_RESOURCE),old);self.assertEqual(loose.read_bytes(),old)
   self.assertEqual(m.read_archive_resource(client,'object\\other.img'),other)
   for alias,data in originals.items():self.assertEqual(alias.read_bytes(),data)
 def test_bad_input_no_write(self):
  with tempfile.TemporaryDirectory() as tmp:
   r=Path(tmp);png=r/'wrong.png';png.write_bytes(b'\x89PNG\r\n\x1a\n');target=r/'target'
   with self.assertRaises(ValueError):m.build_pet_drop(target,png)
   self.assertFalse(target.exists())
 def test_candidate_boundary(self):
  with tempfile.TemporaryDirectory() as tmp:
   root=Path(tmp)/'outside';p=subprocess.run([sys.executable,str(Path(__file__).with_name('stage-original-pet-egg.py')),'--client-root',str(root),'--report',str(Path(tmp)/'report.json')],capture_output=True)
   self.assertNotEqual(p.returncode,0);self.assertFalse(root.exists())
if __name__=='__main__':unittest.main(verbosity=2)
