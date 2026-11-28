"""Run the profile-badge animation fragment in the installed Python 2.3.

The fragment is the exact text that `scripts/patch-adventure-profile-frames.py`
inserts into uiMain; this test only proves the attribute contract and the badge
path selection, not engine-side frame advance.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    icons = (ROOT / 'scripts/feature-ui/adventure_icons_fragment.py').read_text(encoding='utf-8')
    icon_path = icons[icons.index('def qqtAdventureIconPath('):icons.index('def qqtAdventureChatRibbonPath(')]
    stats = (ROOT / 'scripts/feature-ui/adventure_tier_data.py').read_text(encoding='utf-8')
    stats = stats[stats.index('qqtAdventureTierStats = ('):]
    profile = (ROOT / 'scripts/feature-ui/adventure_profile_icon_fragment.py').read_text(
        encoding='utf-8').replace('coding: utf-8', 'coding: ascii')
    script = '''# coding: ascii
long = int
class TStatic: pass
class Static: pass
class TLevelIcon: pass
class TLabel: pass
class Holder: pass
class QQTAdventureTierLabel(TLevelIcon): pass
class QQTAdventureLevelValue(TLabel): pass
class QQTAdventureCourageLabel(TLabel): pass
qqtAdventureTierChildren = Holder()
uiPlayerInfoDlg = 'UI.playerInfo'
uiPveInfoDlg = 'UI.pveInfo'
class GameInfo: m_dwExtPoint = 0
class Detail: m_stGameInfo = GameInfo()
detail = Detail()
def GetPlayerDetail(): return detail
def Win_IsVisible(widget): return 1
draws = []
def Win_SetImg(widget, image): draws.append((widget, image))
def qqtUpdateAdventureProfile(): pass
%s
%s
%s
assert QQTAdventureProfileIcon.framescheme == [(0, 99, 0, 99, 0, 99, 0, 99)], QQTAdventureProfileIcon.framescheme
assert QQTAdventureProfileIcon.framespeed == 0.15, QQTAdventureProfileIcon.framespeed
assert QQTAdventureProfileIcon.loopspeed == 4.0, QQTAdventureProfileIcon.loopspeed
assert QQTAdventureProfileIcon.rect == (38, 0, 25, 25)
for projected, path in ((400, ''),
                        (573, 'object/ui/level/medal/001.img'),
                        (96000, 'object/ui/level/medal/009.img'),
                        # The profile reads the native courage projection
                        # (level 30 base + 100,000,000 per level), never the
                        # 64-bit balance.
                        (1328326799, 'object/ui/level/adventure/039.img'),
                        (1428326799, 'object/ui/level/adventure/040.img')):
    detail.m_stGameInfo.m_dwExtPoint = projected
    qqtUpdateAdventureProfile()
    assert draws[-1] == (uiPveInfoDlg + '.qqtRankIcon', path), (projected, draws[-1])
assert len(draws) == 5
print 'PASS: Python 2.3 profile badge declares the HUD frame contract and selects 039/040 for the top courage tiers'
''' % (icon_path, stats, profile)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    shell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
                    str(ROOT / 'scripts/run-python23.ps1'), '-PythonDll', str(args.client_root / 'python23.dll'),
                    '-ScriptFile', str(args.output.resolve())], check=True)


if __name__ == '__main__':
    main()
