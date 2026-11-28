"""Verify the real 1650 battlefield variant without changing the source."""
from pathlib import Path
import hashlib
import importlib.util
import tempfile
import unittest

ROOT=Path(__file__).resolve().parents[1]
spec=importlib.util.spec_from_file_location('events_install',ROOT/'scripts/install-contests.py')
module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)


class EventMap(unittest.TestCase):
    def test_boss_attributes_skills_and_geometry_remain_unchanged(self):
        source=(ROOT/'deployment/9yue15/runtime/client-patched/config/battlefield_map1650.dat').read_bytes()
        xml=module.decode(source)
        transformed=module.boss_only(xml)
        self.assertEqual(module.decode(module.encode(transformed)),transformed)
        self.assertNotIn(b'NPCID="30111"',transformed)
        self.assertEqual(transformed.count(b'NPCID="30104"'),1)
        for value in (b'Defense="10000"',b'HP="30000"',b'Harm="2500"',b'SkiLLID="21099"',b'SkiLLID="21107"',b'ox="4" oy="1" w="12" h="11"'):
            self.assertIn(value,transformed)
        with tempfile.TemporaryDirectory(prefix='qqt-events-map-') as tmp:
            client=Path(tmp);(client/'config').mkdir();(client/'map').mkdir()
            (client/'config/battlefield_map1650.dat').write_bytes(source)
            (client/'config/GameCFG.ini').write_bytes(b'[battlefield_map1650]\r\nmapCfgSize='+str(len(xml)).encode()+b'\r\n')
            desc=b"mapDesc = [\r\n(1650, 'pve', 'snow', 15, 13, 8, 'snow2.map', 'snow2.img', 'song.ogg', 0, '', 1, 3),\r\n]\r\n"
            (client/'map/mapDesc.py').write_bytes(desc)
            before=hashlib.sha256(source).hexdigest()
            module.install(client,compile_bytecode=False)
            first={p:hashlib.sha256(p.read_bytes()).hexdigest() for p in (client/'config/battlefield_map1900.dat',client/'map/mapDesc.py',client/'config/GameCFG.ini')}
            module.install(client,compile_bytecode=False)
            self.assertEqual(first,{p:hashlib.sha256(p.read_bytes()).hexdigest() for p in first})
            self.assertEqual(hashlib.sha256((client/'config/battlefield_map1650.dat').read_bytes()).hexdigest(),before)
            self.assertEqual((client/'qqt-events-backup/map/mapDesc.py').read_bytes(),desc)
            module.verify(client)

    def test_another_route_cannot_be_silently_overwritten(self):
        bad=b"mapDesc = [\n(1650,'pve','snow',15,13,8,'snow2.map','x.img','s.ogg',0,'',1,3),\n(1900,'pve','other',15,13,8,'other.map','x.img','s.ogg',0,'',1,3),\n]\n"
        with self.assertRaises(ValueError):module.descriptor(bad)


if __name__=='__main__':unittest.main()
