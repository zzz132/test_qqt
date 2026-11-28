"""Retired difficulty captions must stay hidden without per-frame errors."""
import ast
from pathlib import Path
source=(Path(__file__).parent/'feature-ui'/'room_preview_fragment.py').read_text(encoding='utf-8')
tree=ast.parse(source)
function=next(node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name=='qqtRoomPreviewPaint')
calls=[]
state={'values':{123:(1,9)},'unsupported':1,'pending':1,'shown':{},'captions':{}}
ns={'qqtRoomPreviewState':state,'Win_ShowWidget':lambda *args:calls.append(('show',)+args),'Win_SetText':lambda *args:calls.append(('text',)+args)}
exec(compile(ast.Module(body=[function],type_ignores=[]),'<room-preview>','exec'),ns)
ns['qqtRoomPreviewPaint']()
assert len(calls)==16 and all(row[-1] in (0,'') for row in calls)
for unused in range(100):ns['qqtRoomPreviewPaint']()
assert len(calls)==16
state['shown'],state['captions']={},{}
ns['qqtRoomPreviewPaint']()
assert len(calls)==32
print('PASS: all eight retired labels hidden and cleared, cached values never displayed, redraw is idempotent, room reentry resets')
