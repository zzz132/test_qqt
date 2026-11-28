import importlib.util, json, struct, tempfile, unittest, zlib
from pathlib import Path

spec=importlib.util.spec_from_file_location('grass',Path(__file__).with_name('stage-hero-grass.py'))
grass=importlib.util.module_from_spec(spec);spec.loader.exec_module(grass)

class GrassTests(unittest.TestCase):
    def test_install_preserves_other_resources_and_restores_originals(self):
        manifest=json.loads((grass.ASSETS/'manifest.json').read_text())
        resources={row['resource']:(grass.ASSETS/row['original']).read_bytes() for row in manifest['tiles']}
        resources['object/mapElem/sculpture/elem6_stand.img']=b'unchanged decorated tile'
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);(root/'data').mkdir();index=bytearray();package=bytearray()
            for name,data in resources.items():
                path=name.replace('/','\\').encode();compressed=zlib.compress(data)
                index+=struct.pack('<H',len(path))+path+struct.pack('<4I',0,len(package),len(data),len(compressed));package+=compressed
            (root/'data/object.idx').write_bytes(struct.pack('<4I',100,len(resources),16,len(index))+index)
            (root/'data/object.pkg').write_bytes(package)
            grass.stage(root);grass.stage(root,check=True)
            for row in manifest['tiles']:
                raw=grass.archive.read_archive_resource(root,row['resource'])
                original=resources[row['resource']]
                self.assertEqual(raw[:68],original[:68])
                self.assertEqual(len(raw),len(original))
                self.assertEqual(struct.unpack_from('<I',raw,52)[0],3)
                self.assertEqual(raw[68+40*40*2:],bytes([32])*1600)
                image=grass.archive.decode_single_dimg(raw)
                self.assertEqual(image.size,(40,40));self.assertEqual(image.getextrema()[3],(255,255))
            self.assertEqual(grass.archive.read_archive_resource(root,'object/mapElem/sculpture/elem6_stand.img'),b'unchanged decorated tile')
            # Upgrade the exact broken BGRA package to the original map format.
            for row in manifest['tiles']:
                grass.archive.replace_archive_resource(root,row['resource'],grass.payload(grass.ASSETS/row['image'],legacy_bgra=True))
            grass.stage(root);grass.stage(root,check=True)
            for row in manifest['tiles']:
                self.assertEqual(grass.archive.read_archive_resource(root,row['resource'])[:68],resources[row['resource']][:68])
            grass.stage(root,restore=True)
            for name,data in resources.items():self.assertEqual(grass.archive.read_archive_resource(root,name),data)

if __name__=='__main__':unittest.main()
