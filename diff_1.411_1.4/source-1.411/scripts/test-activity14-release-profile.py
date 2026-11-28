"""Guard the actual server PE build metadata at the snapshot boundary."""
import importlib.util
from pathlib import Path
import unittest

path = Path(__file__).with_name('package-local-server-snapshot.py')
spec = importlib.util.spec_from_file_location('activity_release_adapter', path)
adapter = importlib.util.module_from_spec(spec)
spec.loader.exec_module(adapter)
SOURCE = 'a' * 40
TAGS = 'onnxruntime,qqt_release_no_halloween,qqt_release_activity14'


def metadata(tags=TAGS, source=SOURCE, clean=True):
    return ('server.exe: go1.27.1\n\tbuild\t-tags=' + tags +
            '\n\tbuild\tvcs.revision=' + source +
            '\n\tbuild\tvcs.modified=' + ('false' if clean else 'true') + '\n')


class ActivityReleaseProfileTests(unittest.TestCase):
    def test_approved_source_and_exact_tags(self):
        result = adapter.validate_activity14_build_info(metadata(), SOURCE)
        self.assertEqual(result['profile'], 'approved14')
        self.assertFalse(result['server_executed'])

    def test_old_profile_cannot_silently_disable_lucky_star(self):
        with self.assertRaises(ValueError):
            adapter.validate_activity14_build_info(
                metadata('onnxruntime,qqt_release_no_halloween'), SOURCE)

    def test_missing_exclusion_duplicate_or_test_tag_is_rejected(self):
        for tags in ('onnxruntime,qqt_release_activity14', TAGS + ',qqt_effect_test',
                     TAGS + ',qqt_release_activity14'):
            with self.subTest(tags=tags), self.assertRaises(ValueError):
                adapter.validate_activity14_build_info(metadata(tags), SOURCE)

    def test_wrong_revision_dirty_or_missing_metadata_is_rejected(self):
        for text in (metadata(source='b' * 40), metadata(clean=False), 'unidentified PE'):
            with self.subTest(text=text), self.assertRaises(ValueError):
                adapter.validate_activity14_build_info(text, SOURCE)

    def test_legacy_snapshot_and_unknown_profile_are_separate(self):
        self.assertEqual(adapter.review_activity_release_profile({}, {}), {'required': False})
        with self.assertRaises(ValueError):
            adapter.review_activity_release_profile({}, {'required_activity_release_profile': 'unknown'})


if __name__ == '__main__':
    unittest.main()
