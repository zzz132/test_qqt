"""Resource transform and failure-path regressions; no game process access."""
import importlib.util
from pathlib import Path
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location('milk', Path(__file__).with_name('stage-expired-milk.py'))
milk = importlib.util.module_from_spec(spec)
spec.loader.exec_module(milk)

XML = b'''<?xml version="1.0" encoding="gb2312"?>\r\r
<PropSet>\r\r
  <ID20031 custom="untouched"><TriggerState><HP>-300</HP></TriggerState></ID20031>\r\r
  <ID20032 Name="milk" Tier="1" Description="">\r\r
    <UnPickUpState LifeTime="10000" />\r\r
    <PickedUpState PropNum="1" InitialInterval="0" GameMode="2" />\r\r
    <PrepareState PrepareTime="1000" PrepareAnim="guoqiniunai.eff" />\r\r
    <TriggerState AffectTime="60000" RestorePlayerAttr="1">\r\r
      <PVEBombPower>1000</PVEBombPower>\r\r
      <UnchainProps>20048,20038,20027</UnchainProps>\r\r
      <SetCurPercentHP>0.3</SetCurPercentHP>\r\r
    </TriggerState>\r\r
  </ID20032>\r\r
  <ID20038><TriggerState><BombResumeSpeed>50</BombResumeSpeed></TriggerState></ID20038>\r\r
</PropSet>\r\r
'''
ADDITION = b'      <ForbidUseProps>20032</ForbidUseProps>\r\r\n'


def sizes(length):
    return b'[game]\r\nlimitfps=1024\r\n[battlefield_map1650]\r\nmapCfgSize=12345\r\n[prop]\r\npropCfgSize=' + str(length).encode() + b'\r\n[other]\r\nkeep=1\r\n'


def create(root, xml=XML):
    (root / 'config').mkdir()
    (root / milk.RESOURCE).write_bytes(milk.encode(xml))
    (root / milk.SIZES).write_bytes(sizes(len(xml)))


class ExpiredMilk(unittest.TestCase):
    def test_only_self_prohibition_is_added(self):
        patched = milk.patch(XML)
        self.assertEqual(patched.replace(ADDITION, b'', 1), XML)
        self.assertEqual(patched.count(ADDITION), 1)
        self.assertTrue(milk.definition(patched))
        self.assertEqual(milk.patch(patched), patched)

    def test_real_container_and_size_pair_are_idempotent(self):
        with tempfile.TemporaryDirectory(prefix='qqt-milk-') as tmp:
            root = Path(tmp)
            create(root)
            result = milk.stage(root)
            self.assertEqual(set(result['changed']), {milk.RESOURCE, milk.SIZES})
            patched = milk.decode((root / milk.RESOURCE).read_bytes())
            self.assertEqual(patched.replace(ADDITION, b'', 1), XML)
            self.assertEqual((root / milk.SIZES).read_bytes(), sizes(len(patched)))
            self.assertEqual(milk.stage(root)['changed'], [])

    def test_unsupported_contracts_fail_before_writes(self):
        bad = [XML.replace(b'AffectTime="60000"', b'AffectTime="5000"'),
               XML.replace(b'<PVEBombPower>1000', b'<PVEBombPower>9000'),
               XML.replace(b'RestorePlayerAttr="1"', b'RestorePlayerAttr="0"'),
               XML.replace(b'</TriggerState>\r\r\n  </ID20032>',
                           b'<ForbidUseProps>20039</ForbidUseProps></TriggerState>\r\r\n  </ID20032>'),
               XML.replace(b'</PropSet>', milk.MILK.search(XML)[0] + b'</PropSet>')]
        for xml in bad:
            with self.subTest(xml=xml), tempfile.TemporaryDirectory(prefix='qqt-milk-') as tmp:
                root = Path(tmp)
                create(root, xml)
                before = {p.name: p.read_bytes() for p in (root / 'config').iterdir()}
                with self.assertRaises(ValueError):
                    milk.stage(root)
                self.assertEqual({p.name: p.read_bytes() for p in (root / 'config').iterdir()}, before)

    def test_size_mismatch_and_duplicate_size_are_rejected(self):
        for content in (sizes(len(XML) + 1), sizes(len(XML)).replace(b'[other]', b'propCfgSize=1\r\n[other]')):
            with self.subTest(content=content), tempfile.TemporaryDirectory(prefix='qqt-milk-') as tmp:
                root = Path(tmp)
                create(root)
                (root / milk.SIZES).write_bytes(content)
                before = (root / milk.RESOURCE).read_bytes()
                with self.assertRaises((ValueError, milk.configparser.Error)):
                    milk.stage(root)
                self.assertEqual((root / milk.RESOURCE).read_bytes(), before)
                self.assertEqual((root / milk.SIZES).read_bytes(), content)

    def test_second_replace_failure_restores_both_inputs(self):
        with tempfile.TemporaryDirectory(prefix='qqt-milk-') as tmp:
            root = Path(tmp)
            create(root)
            before = {p.name: p.read_bytes() for p in (root / 'config').iterdir()}
            real_replace = milk.os.replace
            calls = 0

            def replace(source, target):
                nonlocal calls
                calls += 1
                if calls == 2:
                    raise OSError('fixture: second file is locked')
                return real_replace(source, target)

            with mock.patch.object(milk.os, 'replace', side_effect=replace):
                with self.assertRaises(OSError):
                    milk.stage(root)
            self.assertEqual({p.name: p.read_bytes() for p in (root / 'config').iterdir()}, before)

    def test_decoder_rejects_truncated_or_oversized_data(self):
        encoded = milk.encode(XML)
        for bad in (b'', b'0', encoded[:-2], b'0' * (milk.LIMIT + 1)):
            with self.subTest(length=len(bad)), self.assertRaises((ValueError, milk.zlib.error)):
                milk.decode(bad)

    def test_release_verifier_rejects_missing_policy_and_wrong_size(self):
        spec = importlib.util.spec_from_file_location('player_verifier', Path(__file__).with_name('verify-player-client.py'))
        verifier = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(verifier)
        with tempfile.TemporaryDirectory(prefix='qqt-milk-') as tmp:
            root = Path(tmp)
            create(root)
            with self.assertRaisesRegex(ValueError, 'can still be used'):
                verifier.verify_expired_milk(root)
            milk.stage(root)
            self.assertTrue(verifier.verify_expired_milk(root)['non_stacking'])
            (root / milk.SIZES).write_bytes(sizes(len(XML)))
            with self.assertRaisesRegex(ValueError, 'does not match'):
                verifier.verify_expired_milk(root)


if __name__ == '__main__':
    unittest.main()
