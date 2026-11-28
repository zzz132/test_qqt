"""Regression checks for the native battlefield-size registration requirement."""
import configparser
import hashlib
import importlib.util
from pathlib import Path
import unittest
import tempfile
import xml.etree.ElementTree as ET
import zlib

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('forest', ROOT/'scripts/install-lost-forest.py')
forest = importlib.util.module_from_spec(spec)
spec.loader.exec_module(forest)


class ForestInstallTests(unittest.TestCase):
    def test_all_five_native_lengths_and_preserved_settings(self):
        original = b'[public]\r\nwindowmode=1\r\n[battlefield_map1623]\r\nmapCfgSize=6814\r\n'
        sizes = {mid: forest.battlefield_size((forest.ASSETS/'config'/('battlefield_map%d.dat' % mid)).read_bytes())
                 for mid in forest.MAP_IDS}
        actual = forest.register_battlefield_sizes(original, sizes)
        self.assertTrue(actual.startswith(original))
        parsed = configparser.ConfigParser()
        parsed.read_string(actual.decode('ascii'))
        # Expanded GBK byte counts of the user's final 2026-10-15 DAT files. The native
        # loader needs these counts, not Unicode characters or compressed sizes.
        expected = {1800: 6849, 1801: 5689, 1802: 8928, 1803: 8642, 1804: 6817}
        for mid, size in expected.items():
            self.assertEqual(parsed.getint('battlefield_map%d' % mid, 'mapCfgSize'), size)
        self.assertEqual(forest.register_battlefield_sizes(actual, sizes), actual)

    def test_final_stage_uses_final_damage_and_retains_historical_input(self):
        raw = (forest.ASSETS/'sources/20261012-battlefield_map1627.xml').read_bytes()
        self.assertEqual(hashlib.sha256(raw).hexdigest(),
                         '35ddbce669aaff5bbf7e5c2db5de2a27da80c141defc5bcd5c6f8f6bc122443d')
        current = ET.fromstring((forest.ASSETS/'xml/battlefield_map1804.xml').read_bytes().decode('gbk'))
        npcs = current.findall('./map/NPCs/*/NPCInfo')
        self.assertEqual([int(n.get('NPCID')) for n in npcs], list(range(31032, 31040)))
        self.assertEqual([int(n.get('Harm')) for n in npcs], [6000, 6000, 500, 600, 300, 400, 500, 600])
        self.assertEqual(int(npcs[3].get('Speed')), 2)

    def test_upgrade_stale_and_missing_lengths(self):
        original = (b'[BattleField_Map1800]\n;keep\nmapCfgSize = 1\nother=7\n'
                    b'[battlefield_map1801]\n;empty\n[unrelated]\nvalue=9\n')
        expected = (b'[BattleField_Map1800]\n;keep\nmapCfgSize = 6839\nother=7\n'
                    b'[battlefield_map1801]\n;empty\nmapCfgSize=5973\n[unrelated]\nvalue=9\n')
        self.assertEqual(forest.register_battlefield_sizes(original, {1800: 6839, 1801: 5973}), expected)

    def test_ambiguous_registration_rejected(self):
        for data in (b'[battlefield_map1800]\n[battlefield_map1800]\n',
                     b'[battlefield_map1800]\nmapCfgSize=1\nmapCfgSize=2\n'):
            with self.assertRaises(ValueError):
                forest.register_battlefield_sizes(data, {1800: 6839})

    def test_final_section_without_newline(self):
        self.assertEqual(forest.register_battlefield_sizes(b'[battlefield_map1800]', {1800: 6839}),
                         b'[battlefield_map1800]\nmapCfgSize=6839\n')

    def test_corrupt_dat_rejected_before_install(self):
        with self.assertRaises(ValueError):
            forest.battlefield_size(b'')
        with self.assertRaises(zlib.error):
            forest.battlefield_size(b'not a battlefield')

    def test_release_verifier_rejects_old_empty_map_package(self):
        with tempfile.TemporaryDirectory() as tmp:
            client = Path(tmp)
            (client/'config').mkdir()
            for mid in forest.MAP_IDS:
                name = 'battlefield_map%d.dat' % mid
                (client/'config'/name).write_bytes((forest.ASSETS/'config'/name).read_bytes())
            ini = client/'config/GameCFG.ini'
            ini.write_bytes(b'[public]\nwindowmode=1\n')
            with self.assertRaisesRegex(ValueError, '1800'):
                forest.verify_battlefield_sizes(client)
            sizes = {mid: forest.battlefield_size((client/'config'/('battlefield_map%d.dat' % mid)).read_bytes())
                     for mid in forest.MAP_IDS}
            ini.write_bytes(forest.register_battlefield_sizes(ini.read_bytes(), sizes))
            self.assertEqual(forest.verify_battlefield_sizes(client), sizes)


if __name__ == '__main__':
    unittest.main()
