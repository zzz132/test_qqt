"""Regression tests for the pet-border copy in scripts/build-release.ps1.

The archived pet art lives inside data/object.pkg, so object/ui/pet does not
exist in a fresh client. The reviewed border loop used to pass a directory that
did not exist as Copy-Item -Destination, so PowerShell wrote the four borders
one after another into a single file named "pet" (8972 bytes, last frame red).
That stray file then blocked the HD staging directory.

These tests slice the real pet-border block out of build-release.ps1, run it
with pwsh in a temporary workspace/target, and check: four files land in the
created directory, a re-run is idempotent, and an existing non-empty file at
object/ui/pet fails clearly without being modified. No release, install or
server tree is touched.
"""
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / 'scripts/build-release.ps1'
PWSH = shutil.which('pwsh')
COLORS = ('blue', 'black', 'orange', 'red')


def pet_border_block():
    text = BUILD.read_text(encoding='utf-8')
    start = text.index("$petBorderSource = Join-Path $workspace 'assets\\client-ui\\object\\ui\\pet'")
    end = text.index("$uiDirectory = Join-Path $targetClient 'res\\uiRes'", start)
    return text[start:end]


class PetBorderCopyTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.workspace = self.root / 'workspace'
        self.target = self.root / 'target'
        self.source = self.workspace / 'assets/client-ui/object/ui/pet'
        self.source.mkdir(parents=True)
        self.expected = {}
        for number, color in enumerate(COLORS):
            data = bytes([number]) * 64 + color.encode('ascii')
            (self.source / ('qqt_pet_border_%s.img' % color)).write_bytes(data)
            self.expected['qqt_pet_border_%s.img' % color] = data
        self.target.mkdir()

    def run_block(self, target=None):
        target = target or self.target
        script = self.root / 'pet-border.ps1'
        script.write_text("$ErrorActionPreference = 'Stop'\n"
                          "$workspace = '%s'\n$targetClient = '%s'\n%s\n"
                          % (str(self.workspace).replace("'", "''"),
                             str(target).replace("'", "''"), pet_border_block()),
                          encoding='utf-8-sig')
        return subprocess.run([PWSH, '-NoProfile', '-NonInteractive', '-File', str(script)],
                              capture_output=True, text=True, encoding='utf-8', errors='replace')

    def staged(self, target=None):
        directory = (target or self.target) / 'object/ui/pet'
        return {p.name: p.read_bytes() for p in directory.iterdir()}

    def test_four_border_files_are_written_into_a_new_directory(self):
        result = self.run_block()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue((self.target / 'object/ui/pet').is_dir())
        self.assertEqual(self.staged(), self.expected)
        self.assertFalse((self.target / 'object/ui/pet/qqt_pet_border_blue.img').is_dir())

    def test_rerun_is_idempotent(self):
        self.assertEqual(self.run_block().returncode, 0)
        result = self.run_block()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.staged(), self.expected)

    def test_non_empty_file_at_pet_path_fails_without_modification(self):
        conflict = self.target / 'object/ui/pet'
        conflict.parent.mkdir(parents=True)
        blocker = b'QQF\x1aDIMG-not-a-placeholder'
        conflict.write_bytes(blocker)
        result = self.run_block()
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((result.stdout + result.stderr).strip())
        self.assertEqual(conflict.read_bytes(), blocker)
        self.assertFalse(any(self.target.glob('object/ui/pet/*.img')))
        self.assertFalse((self.target / 'object/ui/pet/qqt_pet_border_blue.img').exists())


if __name__ == '__main__':
    unittest.main(verbosity=2)
