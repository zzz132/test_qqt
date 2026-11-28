"""Regression gates for the explicitly reviewed server-only DAT component."""
import importlib.util
import json
from pathlib import Path
import unittest

path = Path(__file__).with_name('package-local-server-snapshot.py')
spec = importlib.util.spec_from_file_location('qqt_server_mapdata_release', path)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class AdmissionTests(unittest.TestCase):
    def setUp(self):
        self.items = [dict(row, input='formal-input/'+Path(row['path']).name, expected_absent=True)
                      for row in module.required_catalog().values()]

    def approve(self, items, kind='Server', enabled=True):
        return module.approve_damage_names(kind, {'required_damage_mapdata': enabled}, items)

    def test_only_the_complete_reviewed_server_component_is_admitted(self):
        self.assertEqual(set(module.required_catalog()), set(self.approve(self.items)))
        self.assertFalse(self.approve([], enabled=False))
        self.assertFalse(self.approve([{'path':'runtime/client-patched/res/uiRes/icon/pet/pet131.img'}], enabled=False))

    def test_default_off_and_client_packages_cannot_admit_the_component(self):
        for kind, enabled in [('Client',True),('Server',False),('Server','true')]:
            with self.subTest(kind=kind, enabled=enabled), self.assertRaises(ValueError):
                self.approve(self.items, kind, enabled)

    def test_missing_duplicate_extra_and_excluded_map_are_rejected(self):
        invalid=[self.items[:-1], self.items+[self.items[0]],
                 self.items[:-1]+[dict(self.items[-1],path='runtime/client-patched/config/battlefield_map1647.dat')],
                 self.items+[dict(self.items[-1],path='runtime/client-patched/config/battlefield_map1805.dat')]]
        for items in invalid:
            with self.subTest(paths=[x['path'] for x in items[-2:]]), self.assertRaises(ValueError):
                self.approve(items)

    def test_content_identity_and_original_absence_cannot_be_enrolled(self):
        for change in [{'sha256':'0'*64},{'size':438},{'size':True},{'expected_absent':False}]:
            items=json.loads(json.dumps(self.items));items[0].update(change)
            with self.subTest(change=change), self.assertRaises(ValueError):
                self.approve(items)


if __name__ == '__main__':
    unittest.main()
