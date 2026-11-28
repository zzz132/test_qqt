"""Run the room route mapping and all UI syntax on the client's Python 2.3."""
import argparse
import importlib.util
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def verify(client):
    installer = module('forest', ROOT/'scripts/install-lost-forest.py')
    patcher = module('feature_ui', ROOT/'scripts/patch-python23-feature-ui.py')
    script = 'import marshal\nf = open(u%s,"rb")\nf.read(8)\nexec marshal.load(f)\nf.close()\n' % ascii(str(client/'map/mapDesc.pyc'))
    script += '''
GameType = 2
calls = []
def filterMap(kind): return [row for row in mapDesc if row[1] == 'pve' and row[12] == 3]
def UserSelMapInRoom(mapID, routeID): calls.append((mapID, routeID))
'''
    fragment = (ROOT/'scripts/feature-ui/adventure_routes_fragment.py').read_text(encoding='utf-8')
    # UTF-8 authored file contains only ASCII code and comments.
    script += 'exec %r\n' % fragment.replace('coding: utf-8', 'coding: ascii')
    script += '''
rows = filterMap('pve')
expected = (1601,1607,1612,1616,1623,1628,1633,1800,1637,1640,1643,1646,1649)
assert tuple([row[0] for row in rows]) == expected
for index in range(len(rows)):
    mapID = rows[index][0]
    UserSelMapInRoom(mapID, index + 1)
    expectedRoute = (1,2,3,4,5,6,7,13,8,9,10,11,12)[index]
    assert calls[-1] == (mapID, expectedRoute)
    assert continueId == expectedRoute
GameType = 0
UserSelMapInRoom(101,0)
assert calls[-1] == (101,0)
print 'PASS: 13 routes; Lost Forest after route 7; snow routes keep 8..12; competitive unchanged.'
'''
    for name in ('uiMain', 'uiRoom', 'uiSelRoom', 'uiSelSect', 'uiGame', 'uiShop', 'uiLogin', 'uiLogo'):
        script += 'compile(%r,%r,"exec")\n' % (patcher.payload_for(ROOT/'scripts/feature-ui'/(name+'.py')).decode('ascii'), name)
    script += "print 'PASS: all 8 updated UI payloads compile on original Python 2.3.'\n"
    installer.run_python23(client, script)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client', type=Path)
    verify(parser.parse_args().client.resolve())
