"""Execute pinned retail collision/arbitration instructions offline, with the
production activity bridge machine code. No game process or network is opened.
Actor-action eligibility, scene lookup, extension callback and transport are
fixture boundaries; collision ordering, native item/position validation,
ordinary-item fallthrough and x86 stack cleanup execute as shipped.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import re
import struct

from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ESP

root = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('coins', root / 'scripts/test-native-boss-coin-receipts.py')
coins = importlib.util.module_from_spec(spec)
spec.loader.exec_module(coins)
allowed = {coins.CLIENT_SHA, 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'}
BRIDGES, CALLBACK, ACTION, ITEM_KIND = 0x30e0000, 0x30e1000, 0x87d188, 0x30e2000


class Probe(coins.Probe):
    def __init__(self, client):
        sha = hashlib.sha256(client.read_bytes()).hexdigest()
        assert sha in allowed, 'unsupported client'
        coins.CLIENT_SHA = sha
        super().__init__(client)
        self.native_callbacks = []
        self.eligible = True
        self.actions = 0
        self.local_dispatches = 0
        # CRT import boundaries: FISTP implements _ftol for integral fixture
        # coordinates; FABS implements the arbitrator's absolute-distance call.
        self.u.mem_write(BRIDGES+0x3000, bytes.fromhex('83ec08df3c248b04248b54240483c408c3'))
        self.u.mem_write(0x6200ce, b'\x68'+struct.pack('<I',BRIDGES+0x3000)+b'\xc3')
        self.u.mem_write(BRIDGES+0x3040, bytes.fromhex('dd442404d9e1c3'))
        self.u.mem_write(0x62038e, b'\x68'+struct.pack('<I',BRIDGES+0x3040)+b'\xc3')
        source = (root / 'native/qqt-features/activity_pickup_bridge.h').read_text(encoding='utf-8')
        initializer = source.split('code={', 1)[1].split('};', 1)[0]
        template = bytes(int(n, 0) for n in re.findall(r'0x[0-9a-f]+|\b0\b', initializer))
        for i, (site, end) in enumerate(((0x60c488, 0x60c511), (0x60568a, 0x605765), (0x605760, 0x605765))):
            original = bytes(self.u.mem_read(site, 5))
            assert original[0] == 0xe8 and site+5+struct.unpack_from('<i', original, 1)[0] == 0x5a2f4c
            code = bytearray(template)
            struct.pack_into('<I', code, 7, CALLBACK+i*16)
            struct.pack_into('<I', code, 26, end)
            self.u.mem_write(BRIDGES+i*64, bytes(code))
            self.u.mem_write(site, b'\xe8'+struct.pack('<i', BRIDGES+i*64-site-5))

    def boundary(self, uc, address, size, data):
        if address in (CALLBACK, CALLBACK+16, CALLBACK+32):
            body = self.get(uc.reg_read(UC_X86_REG_ESP)+4)
            raw = bytes(uc.mem_read(body, 14))
            player, _, item, _, _ = struct.unpack('<HIIHH', raw)
            handled = item in (32005, 32006, 33001, 34991)
            if handled and player < 1000:
                self.native_callbacks.append(('candidate' if address == CALLBACK else 'confirm', raw.hex()))
            self.ret(value=int(handled))
        elif address == ACTION:
            self.actions += 1
            self.ret(value=int(self.eligible))
        elif address == 0x60c518:  # unrelated embedded map-element collision
            self.ret(4)
        elif address == ITEM_KIND:
            self.ret(value=0)
        elif address == 0x87960b:
            self.local_dispatches += 1
            self.ret(8)
        else:
            super().boundary(uc, address, size, data)

    def scene(self, item, eligible=True, visible=1):
        self.sends=[];self.native_callbacks=[];self.actions=0;self.local_dispatches=0
        self.eligible=eligible
        self.u.mem_write(coins.DATA, bytes(0x10000))
        self.put(coins.LISTENER+4, coins.GAME)
        self.put(coins.GAME+0x4b34, coins.ACTOR)
        self.put(coins.GAME+0x4b34+12, coins.ACTOR)
        self.put(coins.GAME+0x1310+0x3824, coins.ACTOR)
        self.put(coins.CELL+4, coins.VECTOR);self.put(coins.CELL+8, coins.VECTOR+4)
        self.put(coins.VECTOR, coins.ITEM);self.put(coins.ITEM+0xc, item)
        self.u.mem_write(coins.ITEM+0x18, bytes([visible]))
        table=coins.DATA+0xa000
        self.put(coins.ITEM,table);self.put(table+0x18, ITEM_KIND)
        self.u.mem_write(coins.ACTOR+0x328,struct.pack('<H',1))
        self.u.mem_write(coins.ACTOR+0x338,struct.pack('<ff',100,140))
        self.put(coins.GAME+0x1310+0x3838,101)
        self.u.mem_write(coins.BODY,struct.pack('<HIIHH',1,101,item,100,140))

    def check(self):
        cases=[]
        for item in (32005,32006,33001,34991):
            for eligible,visible in ((True,1),(False,1),(True,0)):
                self.scene(item,eligible,visible)
                self.run(0x60c357,coins.LISTENER,[coins.ACTOR])
                assert len(self.native_callbacks)==int(eligible and visible==1), self.native_callbacks
                assert self.actions==1 and not self.sends and not self.local_dispatches
                assert self.u.mem_read(coins.ITEM+0x18,1)==bytes([visible])
                cases.append(dict(phase='collision',item=item,eligible=eligible,visible=visible,requests=len(self.native_callbacks)))
            for visible in (0,1):
                self.scene(item,visible=visible)
                self.run(0x60546b,coins.LISTENER,[0xfac,coins.BODY])
                assert len(self.native_callbacks)==visible
                assert not self.sends and not self.local_dispatches
                assert self.u.mem_read(coins.ITEM+0x18,1)==bytes([visible])
                cases.append(dict(phase='arbitrator',item=item,visible=visible,confirmations=len(self.native_callbacks)))
        for item in (81,82,83,84,85,93,94,451):
            self.scene(item)
            self.run(0x60546b,coins.LISTENER,[0xfac,coins.BODY])
            assert not self.native_callbacks
            assert [s['transport'] for s in self.sends]==['peer','TCP']
            assert self.local_dispatches==1
            cases.append(dict(phase='ordinary_arbitrator',item=item,native_transports=2))
        for distance in (0,300):
            self.scene(32005)
            host=coins.DATA+0xb000
            self.put(coins.GAME+0x4b34,host);self.put(coins.GAME+0x4b40,host)
            self.u.mem_write(coins.ACTOR+0x338,struct.pack('<ff',100+distance,140))
            self.run(0x60546b,coins.LISTENER,[0xfac,coins.BODY])
            assert len(self.native_callbacks)==int(distance==0)
            assert not self.sends and not self.local_dispatches
            cases.append(dict(phase='remote_collector',native_distance=distance,confirmations=len(self.native_callbacks)))
        return cases


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args()
    probe=Probe(args.client)
    cases=probe.check()
    report=dict(status='passed',cases=cases,limitations=__doc__)
    args.output.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print(json.dumps(dict(status='passed',cases=len(cases),output=str(args.output))))
