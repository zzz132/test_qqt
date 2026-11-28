"""Exercise repeated legacy UI payload execution without recursive wrappers."""
from pathlib import Path
source = (Path(__file__).parent/'feature-ui'/'newbie_roles_fragment.py').read_text(encoding='utf-8')
calls = []
ns = {'long':int}
exec("def updatePlayer(): calls.append(('player',))\ndef updatePlayer2(): calls.append(('player2',))\ndef ui_NotifyRoomSeatChange(seat): calls.append(('seat',seat))", {'calls':calls}, ns)
exec(source,ns)
first = [ns[name] for name in ('updatePlayer','updatePlayer2','ui_NotifyRoomSeatChange')]
for count in range(10): exec(source,ns)
assert first == [ns[name] for name in ('updatePlayer','updatePlayer2','ui_NotifyRoomSeatChange')]
ns['qqtOriginalUpdatePlayer'] = lambda: (_ for _ in ()).throw(AssertionError('mutable global alias was used'))
ns['qqtOriginalUpdatePlayer2'] = ns['qqtOriginalUpdatePlayer']
ns['qqtOriginalNotifyRoomSeatChange'] = ns['qqtOriginalUpdatePlayer']
ns['updatePlayer'](); ns['updatePlayer2'](); ns['ui_NotifyRoomSeatChange'](3)
assert calls == [('player',),('player2',),('seat',3)],calls
assert ns['qqtNewbieNameColor'](0x200000)==ns['qqtNewbieGreen']
assert ns['qqtNewbieNameColor'](0x400000)==ns['qqtNewbieBlue']
assert ns['qqtNewbieNameColor'](0x800000)==ns['qqtNewbiePurple']
assert ns['qqtNewbieNameColor'](0x800000|0x10000) is None
assert ns['qqtNewbieNameColor'](0x100000|0x20000|0x80000)==ns['qqtNewbiePurple']
assert ns['qqtNewbieNameColor'](0x100000|0x40000) is None
assert ns['qqtNewbieNameColor'](0x20000) is None
print('PASS: repeated shared-namespace loading, immutable original callbacks, exact single delegation, staff colour priority')
