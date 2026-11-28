"""Exercise release-profile rejection without copying resources or starting a game."""
from pathlib import Path
import copy
import importlib.util
import unittest

spec = importlib.util.spec_from_file_location('package_recipe', Path(__file__).with_name('package-peer-diagnostics-full.py'))
recipe = importlib.util.module_from_spec(spec)
spec.loader.exec_module(recipe)

def config():
    return dict(installation_channel='formal', include_portable_diagnostics=False,
        installer_app_id=recipe.FORMAL_APP_ID, baseline_manifest_sha256=recipe.FORMAL_UNLIMITED_BASELINE_SHA,
        formal_revision=recipe.FORMAL_REVISION_INSPECTION_REPORT, release_version='1.31.0.0',
        launcher_compatibility=10, client_build=3,
        overlays=[dict(path=name, **pin) for name, pin in recipe.FORMAL_131_INSPECTION_REPORT.items()])

class ReleaseProfileTests(unittest.TestCase):
    def test_only_core_changes_from_current_formal(self):
        self.assertEqual([name for name, pin in recipe.FORMAL_131_INSPECTION_REPORT.items()
                          if pin != recipe.FORMAL_131_NPC_PEER_SPEED[name]], ['runtime/bin/qqt-launcher-core.exe'])
        self.assertEqual(recipe.profile(config())['installation_channel'], 'formal')

    def test_old_or_unknown_core_is_rejected(self):
        for pin in [recipe.FORMAL_131_NPC_PEER_SPEED['runtime/bin/qqt-launcher-core.exe'],
                    dict(bytes=18425344, sha256='0'*64)]:
            candidate = config()
            next(row for row in candidate['overlays'] if row['path']=='runtime/bin/qqt-launcher-core.exe').update(pin)
            with self.assertRaises(ValueError): recipe.profile(candidate)

    def test_gameplay_change_is_rejected(self):
        candidate = config()
        next(row for row in candidate['overlays'] if row['path'].endswith('qqtfeatures.pyd'))['sha256'] = '0'*64
        with self.assertRaises(ValueError): recipe.profile(candidate)

    def test_inconsistent_version_is_rejected(self):
        for field, value in [('launcher_compatibility', 9), ('client_build', 2), ('release_version', '1.3.0.0')]:
            candidate = config(); candidate[field] = value
            with self.assertRaises(ValueError): recipe.profile(candidate)

    def test_reporter_does_not_change_payload_file_set(self):
        self.assertEqual(set(recipe.FORMAL_131_INSPECTION_REPORT), set(recipe.FORMAL_131_NPC_PEER_SPEED))
        self.assertFalse(any('key.pem' in name or 'receiver' in name for name in recipe.FORMAL_131_INSPECTION_REPORT))

class AuxHitProfileTests(unittest.TestCase):
    def candidate(self):
        result = config()
        result.update(formal_revision=recipe.FORMAL_REVISION_AUX_HIT_POSITION,
                      overlays=[dict(path=name, **pin) for name, pin in recipe.FORMAL_131_AUX_HIT_POSITION.items()])
        return result

    def test_exact_installed_pair_retains_other_formal_leaves(self):
        self.assertEqual([name for name, pin in recipe.FORMAL_131_AUX_HIT_POSITION.items()
                          if pin != recipe.FORMAL_131_INSPECTION_REPORT[name]],
                         ['runtime/client-patched/qqtfeatures.pyd', 'runtime/bin/qqt-launcher-core.exe'])
        self.assertEqual(recipe.profile(self.candidate())['installation_channel'], 'formal')

    def test_mixed_old_and_new_pairs_are_rejected(self):
        for name in ('runtime/client-patched/qqtfeatures.pyd', 'runtime/bin/qqt-launcher-core.exe'):
            result = self.candidate()
            next(row for row in result['overlays'] if row['path'] == name).update(recipe.FORMAL_131_INSPECTION_REPORT[name])
            with self.assertRaises(ValueError):
                recipe.profile(result)

    def test_current_pair_cannot_claim_prior_inspection_only_revision(self):
        result = self.candidate()
        result['formal_revision'] = recipe.FORMAL_REVISION_INSPECTION_REPORT
        with self.assertRaises(ValueError):
            recipe.profile(result)

    def test_prior_seat_limited_pair_is_rejected(self):
        previous = {
            'runtime/client-patched/qqtfeatures.pyd': '567968686757b66d7dc4eeca0be8634bab85cadf267fd4f027ede318569977ef',
            'runtime/bin/qqt-launcher-core.exe': '590d5aab1d1f09fd005620daa02433207bf0ee475298e21b72e28bcd1d046c1d',
        }
        for name, digest in previous.items():
            result = self.candidate()
            next(row for row in result['overlays'] if row['path'] == name)['sha256'] = digest
            with self.assertRaises(ValueError):
                recipe.profile(result)

if __name__ == '__main__':
    unittest.main()
