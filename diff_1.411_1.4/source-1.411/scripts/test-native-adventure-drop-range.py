"""Execute original x86 death-producer branches through the compiled range bridge.

No game process, server, network or database is opened. Actor lookup, its bounds
getter and the final native cell selector are explicit boundary doubles; the
original branch, stack-body construction and compiled production bridge execute.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_EBX, UC_X86_REG_ECX, UC_X86_REG_EDX, UC_X86_REG_EBP, UC_X86_REG_ESI, UC_X86_REG_EDI, UC_X86_REG_ESP, UC_X86_REG_EIP

BASE, STACK, DATA = 0x400000, 0x2000000, 0x3000000
WORLD, GAME, RULE, ACTOR, VTABLE, BOUNDS, LIST = [DATA+x for x in (0, 0x5000, 0xa000, 0xb000, 0xc000, 0xd000, 0xe000)]
GET_BOUNDS, THUNK = DATA+0xf0000, DATA+0xf1000
FRAME, SP = STACK+0x80000, STACK+0x70000
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'


class Probe:
    def __init__(self, client, harness, metadata):
        raw = client.read_bytes()
        assert hashlib.sha256(raw).hexdigest() == CLIENT_SHA, 'unreviewed Client.exe input'
        self.image = pefile.PE(data=raw)
        self.meta = metadata
        self.uc = Uc(UC_ARCH_X86, UC_MODE_32)
        self.load(self.image)
        native = pefile.PE(data=harness.read_bytes())
        assert native.OPTIONAL_HEADER.ImageBase == metadata['image_base']
        self.load(native)
        self.uc.mem_map(STACK, 0x100000)
        self.uc.mem_map(DATA, 0x100000)
        self.uc.hook_add(UC_HOOK_CODE, self.boundary)
        self.context = self.uc.context_save()
        for site in metadata['sites']:
            assert bytes(self.uc.mem_read(site['guard'], 10)).hex() == site['guard_hex']
            assert bytes(self.uc.mem_read(site['geometry'], 26)).hex() == site['geometry_hex']
            call = bytes(self.uc.mem_read(site['call'], 5))
            assert call[0] == 0xe8 and site['call']+5+struct.unpack('<i',call[1:])[0] == 0x5b8574

    def load(self, pe):
        base = pe.OPTIONAL_HEADER.ImageBase
        self.uc.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage+4095)&~4095)
        self.uc.mem_write(base, pe.get_memory_mapped_image())

    def put(self, address, value):
        self.uc.mem_write(address, struct.pack('<I', value&0xffffffff))

    def get(self, address):
        return struct.unpack('<I', self.uc.mem_read(address, 4))[0]

    def ret(self, args=0, value=0):
        sp = self.uc.reg_read(UC_X86_REG_ESP)
        self.uc.reg_write(UC_X86_REG_EAX, value)
        self.uc.reg_write(UC_X86_REG_EIP, self.get(sp))
        self.uc.reg_write(UC_X86_REG_ESP, sp+4+args)

    def boundary(self, uc, address, size, unused):
        if address in self.ends:
            self.stopped = address
            uc.emu_stop()
        elif address == GET_BOUNDS:
            assert uc.reg_read(UC_X86_REG_ECX) == ACTOR
            self.bounds_calls += 1
            self.ret(value=BOUNDS)
        elif address == 0x5a287f:
            assert uc.reg_read(UC_X86_REG_ECX) == WORLD
            ident = self.get(uc.reg_read(UC_X86_REG_ESP)+4)&0xffff
            self.lookup_ids.append(ident)
            assert ident == self.victim
            self.ret(4, ACTOR)
        elif address == 0x5b8574:
            assert uc.reg_read(UC_X86_REG_ECX) == WORLD
            sp = uc.reg_read(UC_X86_REG_ESP)
            result, count, left, top, width, height = struct.unpack('<IIiiii', uc.mem_read(sp+4,24))
            self.selected.append({'count': count, 'rect': [left,top,width,height], 'result': result})
            self.ret(24,result)

    def run(self, site, case, count, patched):
        uc = self.uc
        uc.context_restore(self.context)
        uc.mem_write(DATA, bytes(0x10000))
        uc.mem_write(FRAME-0x1000, bytes(0x2000))
        uc.mem_write(SP-0x2000, bytes(0x4000))
        self.victim = case.get('victim',30001)
        self.lookup_ids, self.selected = [], []
        self.bounds_calls, self.stopped = 0, None
        fallback = {0x5b5533:0x5b556c,0x602753:0x60278b,0x60625c:0x606294,0x60e08c:0x60e0c6}[site['call']]
        self.ends = {site['call']+5, fallback+5}
        mode = case.get('mode',12)
        columns, rows = case.get('map',[15,13])
        bounds = case.get('bounds',[0,0,columns,rows])
        x, y = case.get('position',[260,220])
        self.put(WORLD+0x37f8,GAME); self.put(WORLD+0x3b78,columns); self.put(WORLD+0x3b7c,rows)
        self.put(GAME+0x4ea4,RULE); self.put(RULE+4,GAME); self.put(RULE+8,mode)
        self.put(ACTOR,VTABLE); self.put(ACTOR+0x328,self.victim); self.put(ACTOR+0x3fc,WORLD)
        self.put(VTABLE+0xb8,GET_BOUNDS); uc.mem_write(BOUNDS,struct.pack('<iiii',*bounds))
        self.put(self.meta['select_variable'],0x5b8574); self.put(self.meta['lookup_variable'],0x5a287f)
        body = FRAME+site['body_offset']
        if site['killed']:
            uc.mem_write(body,struct.pack('<HIHhhB',case.get('killer',1),0x11223344,self.victim,x,y,count))
        else:
            uc.mem_write(body,struct.pack('<HIhhB',self.victim,0x11223344,x,y,count))
        before_body = bytes(uc.mem_read(body,16))
        self.put(FRAME+8,WORLD); self.put(FRAME+12,WORLD); self.put(FRAME-0x14,WORLD)
        for register,value in [(UC_X86_REG_EBP,FRAME),(UC_X86_REG_ESP,SP),(UC_X86_REG_EAX,RULE),
                               (UC_X86_REG_EDX,0),(UC_X86_REG_EBX,WORLD),(UC_X86_REG_ESI,ACTOR),(UC_X86_REG_EDI,ACTOR)]:
            uc.reg_write(register,value)
        if site['call'] == 0x602753:
            uc.reg_write(UC_X86_REG_EBX,ACTOR); uc.reg_write(UC_X86_REG_EDI,RULE)
        elif site['call'] == 0x60e08c:
            uc.reg_write(UC_X86_REG_ESI,WORLD); uc.reg_write(UC_X86_REG_EBX,LIST)
            self.put(WORLD+0x133c,0); self.put(LIST,ACTOR)
        if patched:
            target = self.meta['select_killed' if site['killed'] else 'select_death']
            uc.mem_write(THUNK,b'\x8d\x95'+struct.pack('<i',site['body_offset'])+b'\xe9'+struct.pack('<I',(target-THUNK-11)&0xffffffff))
            uc.mem_write(site['call'],b'\xe8'+struct.pack('<I',(THUNK-site['call']-5)&0xffffffff))
        else:
            uc.mem_write(site['call'],b'\xe8'+struct.pack('<i',0x5b8574-site['call']-5))
        # This probe reuses one emulator for before/after controls. Unicorn's
        # translated blocks must be invalidated after changing a call/thunk.
        uc.ctl_remove_cache(site['guard'],site['call']+5)
        uc.ctl_remove_cache(THUNK,THUNK+11)
        uc.emu_start(site['guard'],0,timeout=2_000_000,count=20000)
        assert self.stopped in self.ends and len(self.selected)==1, (hex(site['call']),case,self.selected)
        assert uc.reg_read(UC_X86_REG_ESP)==SP, 'x86 selector/bridge stack imbalance'
        assert bytes(uc.mem_read(body,16))==before_body, 'death body was modified'
        assert bytes(uc.mem_read(site['geometry'],26)).hex()==site['geometry_hex'], 'original producer geometry overwritten'
        item = self.selected[0]
        assert item['count']==count
        item.update({'lookup_ids':self.lookup_ids[:], 'bounds_calls':self.bounds_calls})
        return item


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    for name in ['client','harness','callbacks','output']:
        parser.add_argument('--'+name,type=Path,required=True)
    args=parser.parse_args()
    args.output.mkdir(parents=True,exist_ok=True)
    metadata=json.loads(args.callbacks.read_text(encoding='utf-8-sig'))
    p=Probe(args.client,args.harness,metadata)
    cases=[
        {'name':'ordinary_npc_centre','expected':[3,2,7,7]},
        {'name':'npc_30000','victim':30000,'expected':[3,2,7,7]},
        {'name':'npc_custom_31051','victim':31051,'expected':[3,2,7,7]},
        {'name':'top_left','position':[0,0],'expected':[0,0,7,7]},
        {'name':'bottom_right','position':[580,500],'expected':[11,9,4,4]},
        {'name':'tiny_map','map':[3,2],'position':[60,20],'expected':[0,0,3,2]},
        {'name':'active_region','bounds':[4,3,5,4],'expected':[4,3,5,4]},
        {'name':'room_player_1','victim':1},
        {'name':'room_player_8','victim':8},
        {'name':'unknown_lower_namespace','victim':29999},
        {'name':'invalid_sentinel','victim':65535},
        {'name':'competitive_rule_1','mode':1},
        {'name':'competitive_rule_2','mode':2},
        {'name':'other_rule_8','mode':8},
        {'name':'npc_killer_player_victim','victim':1,'killer':30001},
    ]
    records=[]
    for site in metadata['sites']:
        for case in cases:
            for count in [0,1,25,49,64]:
                before=p.run(site,case,count,False)
                after=p.run(site,case,count,True)
                wanted=case.get('expected') if count>0 else None
                if wanted is not None:
                    assert after['rect']==wanted, (hex(site['call']),case,count,before,after)
                    assert before['rect'][2:]==[5,5]
                    assert after['lookup_ids']==[case.get('victim',30001)]
                    columns,rows=case.get('map',[15,13])
                    left,top,width,height=after['rect']
                    assert 0<=left<left+width<=columns and 0<=top<top+height<=rows
                else:
                    assert before['rect']==after['rect'] and not after['lookup_ids'], (case,before,after)
                records.append({'site':hex(site['call']),'case':case['name'],'count':count,'before':before,'after':after})
    result={'status':'PASS','before_after_cases':len(records),'executions_before_and_after':len(records)*2,
        'input_client_sha256':hashlib.sha256(args.client.read_bytes()).hexdigest(),
        'compiled_harness_sha256':hashlib.sha256(args.harness.read_bytes()).hexdigest(),
        'scope':'Actual original rule guard, geometry, EBP death-body handoff, emitted thunk and compiled production fastcall bridge execute. Final cell selector, actor lookup and bounds getter are doubles. Not whole death-function/game or live multiplayer execution.',
        'original_cell_selector_unchanged':True,'game_started':False,'server_started':False,'installed':False,'records':records}
    (args.output/'native-producer-result.json').write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print('PASS original x86 producers: %d before/after cases (%d executions); 4 paths, FA7/FA9 victim identity, bounds, count, mode isolation and stack balance'%(len(records),len(records)*2))


if __name__=='__main__':
    main()
