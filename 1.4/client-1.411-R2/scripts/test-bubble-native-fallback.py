"""Compiled production helper + installed native x86 range/FA4 instructions.
Offline: game storage, protected-value wrappers and terminal rendering/brick
virtual callbacks are fixtures. Native range and collision traversal are real.
"""
import importlib.util, struct, sys, unittest, json
from pathlib import Path
import argparse
ROOT=Path(__file__).resolve().parents[1]
parser=argparse.ArgumentParser()
parser.add_argument('--helper',type=Path,required=True)
parser.add_argument('--client',type=Path)
parser.add_argument('--legacy',action='store_true',help='Keep installed empty-packet fallback for identical negative-control assertions')
args,remaining=parser.parse_known_args();sys.argv=[sys.argv[0]]+remaining
spec=importlib.util.spec_from_file_location('keyboard',ROOT/'scripts/test-bubble-keyboard-capacity.py')
k=importlib.util.module_from_spec(spec);spec.loader.exec_module(k)
DATA=args.client.read_bytes() if args.client else k.base.FIXED
from unicorn.x86_const import *
from unicorn import UC_PROT_ALL

def dll(uc):
    data=args.helper.read_bytes();pe=struct.unpack_from('<I',data,0x3c)[0]
    opt=pe+24;size=struct.unpack_from('<I',data,opt+56)[0];base=struct.unpack_from('<I',data,opt+28)[0]
    uc.mem_map(base,(size+4095)&~4095,UC_PROT_ALL)
    uc.mem_write(base,data[:struct.unpack_from('<I',data,opt+60)[0]])
    table=opt+struct.unpack_from('<H',data,pe+20)[0]
    for i in range(struct.unpack_from('<H',data,pe+6)[0]):
        vsize,rva,rawsize,raw=struct.unpack_from('<IIII',data,table+40*i+8)
        if rawsize:uc.mem_write(base+rva,data[raw:raw+rawsize])
    exports=base+struct.unpack_from('<I',data,opt+96)[0]
    n=struct.unpack('<I',uc.mem_read(exports+24,4))[0]
    funcs,names,ords=struct.unpack('<III',uc.mem_read(exports+28,12));result={}
    for i in range(n):
        rva=struct.unpack('<I',uc.mem_read(base+names+4*i,4))[0]
        name=bytes(uc.mem_read(base+rva,80)).split(b'\0')[0].decode()
        ordinal=struct.unpack('<H',uc.mem_read(base+ords+2*i,2))[0]
        value=base+struct.unpack('<I',uc.mem_read(base+funcs+4*ordinal,4))[0]
        result[name]=value
    return result

class World(k.KeyboardRuntime):
    BRICK= k.KeyboardRuntime.HEAP+0x34000
    VTABLE= k.KeyboardRuntime.HEAP+0x29000
    DESTROY=k.KeyboardRuntime.STOP+0x400
    BLOCK=k.KeyboardRuntime.STOP+0x410
    DESTRUCTIBLE=k.KeyboardRuntime.STOP+0x420
    GRID=k.KeyboardRuntime.HEAP+0x30000
    RESULT=k.KeyboardRuntime.HEAP+0x2f000
    def __init__(self,new=None,host=False):
        if new is None:new=not args.legacy
        super().__init__(DATA,host)
        self.uc.mem_write(0x6075d0,DATA[0x2075d0:0x207760])
        self.uc.mem_write(0x5d865c,b'\xc2\x08\x00')
        self.uc.mem_write(0x5d51b0,b'\xc2\x08\x00')
        self.uc.mem_write(self.DESTROY,b'\xc3')
        self.uc.mem_write(self.BLOCK,b'\x31\xc0\xc2\x0c\x00')
        self.uc.mem_write(self.DESTRUCTIBLE,b'\xb0\x01\xc3')
        self.write32(self.VTABLE+0x30,self.BLOCK);self.write32(self.VTABLE+0x34,self.DESTRUCTIBLE)
        self.write32(self.VTABLE+0x40,self.DESTROY)
        self.write32(self.SESSION+0x2250+0x44,self.SESSION+0x1310)
        self.write32(self.SESSION+0x1310+0x3b78,15);self.write32(self.SESSION+0x1310+0x3b7c,13)
        for layer in (0x213c,0x2188):
            self.write32(self.SESSION+layer+0x18,13);self.write32(self.SESSION+layer+4,15)
            table=self.GRID+(0 if layer==0x213c else 0x1000)
            self.write32(self.SESSION+layer+0x30,table)
            for row in range(13):self.write32(table+4*row,table+0x100+row*0x40)
        self.bricks={};self.upper_bricks={};self.next_brick=0;self.destroyed=[];self.packets=[];self.range_calls=[];self.bad_vector=False
        self.add_brick(4,6)
        self.exports=dll(self.uc)
        self.helper=next(v for n,v in self.exports.items() if 'ReplayFallback' in n)
        self.authority=next(v for n,v in self.exports.items() if 'ReplayAuthority' in n)
        self.new=new
        if new:
            self.uc.mem_write(0x6229fb,b'\xe8'+struct.pack('<i',self.helper-0x622a00))
            self.uc.mem_write(0x622a0a,bytes.fromhex('89450090909090'))
    def add_brick(self,row,col,kind=5,upper=False):
        address=self.BRICK+self.next_brick*0x80;self.next_brick+=1
        self.write32(address,self.VTABLE);self.write32(address+4,kind)
        self.uc.mem_write(address+8,struct.pack('<HH',row,col))
        (self.upper_bricks if upper else self.bricks)[(row,col)]=address
        self.write32(self.GRID+(0x1000 if upper else 0)+0x100+row*0x40+col*4,address)
        return address
    def callback(self,uc,address,size,context):
        if address==self.STOP:uc.emu_stop();return
        sp=uc.reg_read(UC_X86_REG_ESP)
        if address==0x606f32:
            frame=uc.reg_read(UC_X86_REG_EBP)
            self.packets.append(bytes(uc.mem_read(self.read32(frame+12),0x489)))
        if address==0x5d476f:
            self.range_calls.append((self.read32(sp+4),self.read32(sp+8)))
        if address==0x5d51b0:
            result=self.read32(sp+4);key=self.read32(self.read32(sp+8));row=key>>16;col=key&65535
            occupied=any(self.coords(b)==(row,col) for b in self.live_bombs)
            self.write32(result,self.HEAP+0x25004 if occupied else self.HEAP+0x25000)
            uc.reg_write(UC_X86_REG_EAX,result);return
        if address==0x5d3bd3:
            row,col=self.read32(sp+4)&65535,self.read32(sp+8)&65535
            bombs=[b for b in self.live_bombs if self.coords(b)==(row,col)]
            # Each lookup has stable storage until the next lookup; native
            # caller copies/read-only walks it synchronously.
            self.write32(self.LIST+4,self.LIST+0x100);self.write32(self.LIST+8,self.LIST+0x100+4*len(bombs))
            for i,b in enumerate(bombs):self.write32(self.LIST+0x100+4*i,b)
            if self.bad_vector:self.write32(self.LIST+8,self.LIST+0x101)
            uc.reg_write(UC_X86_REG_EAX,self.LIST);return
        if address==0x5d865c:
            row,col=self.read32(sp+4)&65535,self.read32(sp+8)&65535
            layer=uc.reg_read(UC_X86_REG_ECX)-self.SESSION
            uc.reg_write(UC_X86_REG_EAX,(self.bricks if layer==0x213c else self.upper_bricks).get((row,col),0));return
        if address==self.DESTROY:
            b=uc.reg_read(UC_X86_REG_ECX)
            for upper,bricks in enumerate((self.bricks,self.upper_bricks)):
                key=next((c for c,a in bricks.items() if a==b),None)
                if key is not None:
                    del bricks[key];self.destroyed.append(key)
                    self.write32(self.GRID+upper*0x1000+0x100+key[0]*0x40+key[1]*4,0)
            return
        super().callback(uc,address,size,context)
    def coords(self,b):return struct.unpack('<HH',self.uc.mem_read(b+0x28,4))
    def keyboard_success(self,client_time=123456,style=1,row=4,col=5,power=2):
        b=super().keyboard_success(client_time,style)
        self.uc.mem_write(b+0x28,struct.pack('<HH',row,col));self.uc.mem_write(b+0x1e,struct.pack('<H',power))
        slot=k.base.bubble.STATE_VA+12+20*((self.read32(k.base.bubble.STATE_VA)-1)%32)
        self.uc.mem_write(slot+14,bytes((row,col)))
        return b
    def late_placement_reaches_creation(self,client_time=123456):
        # Execute the real FA3 EH prologue, coordinate/identity extraction and
        # existence-query branch. Stop immediately before factory creation.
        self.uc.mem_write(0x6084bf,DATA[0x2084bf:0x208739])
        self.uc.mem_write(0x5d3d74,DATA[0x1d3d74:0x1d3de8])
        sentinel=self.HEAP+0x25080
        self.write32(self.SESSION+0x2250+0x18,sentinel);self.write32(sentinel,sentinel)
        if self.new:
            gate=next(v for n,v in self.exports.items() if 'ReplayPlacementExists' in n)
            self.uc.mem_write(0x608519,b'\xe8'+struct.pack('<i',gate-0x60851e))
        packet=struct.pack('<HIIBBHB',self.PLAYER_ID,client_time,1,4,5,2,0)
        self.uc.mem_write(self.PACKET,packet)
        sp=self.STACK+0x8000;self.uc.reg_write(UC_X86_REG_ESP,sp)
        self.uc.reg_write(UC_X86_REG_ECX,self.RECEIVER)
        self.uc.mem_write(sp,struct.pack('<III',self.STOP,0xfa3,self.PACKET))
        self.uc.emu_start(0x6084bf,0x608526,count=1000000)
        assert self.uc.reg_read(UC_X86_REG_EIP) in (self.STOP,0x608526), "FA3 execution budget exhausted"
        return self.uc.reg_read(UC_X86_REG_EIP)==0x608526
    def host_message(self,records=None,bricks=None):
        packet=bytearray(0x489)
        if records is None:records=[struct.pack('<HI7B',self.PLAYER_ID,self.CLIENT_TIME,1,4,5,3,5,4,6)]
        packet[6]=len(records)
        for i,r in enumerate(records):packet[7+13*i:20+13*i]=r
        if bricks is None:bricks=[(5,4,6)]
        packet[0x347]=len(bricks)
        for i,b in enumerate(bricks):struct.pack_into('<HBB',packet,0x348+4*i,*b)
        self.uc.mem_write(self.PACKET,bytes(packet));sp=self.STACK+0x8000
        self.uc.reg_write(UC_X86_REG_ESP,sp);self.uc.reg_write(UC_X86_REG_ECX,self.RECEIVER)
        self.uc.mem_write(sp,struct.pack('<III',self.STOP,0xfa4,self.PACKET))
        self.uc.emu_start(self.authority if self.new else 0x606f28,self.STOP,count=1000000)
        assert bytes(self.uc.mem_read(self.PACKET,len(packet)))==packet,'Incoming authority mutated'
    def frame(self,now):
        self.now=now;sp=self.STACK+0x8000
        self.uc.reg_write(UC_X86_REG_ESP,sp);self.write32(sp,self.STOP)
        self.uc.emu_start(k.base.bubble.hook_labels()['every-frame'],self.STOP,count=1000000)
        assert self.uc.reg_read(UC_X86_REG_ESP)==sp+4

class Checks(unittest.TestCase):
    def test_old_new_difference_control(self):
        for new in (False,True):
            w=World(new);w.keyboard_success();w.frame(5000)
            self.assertEqual(list(w.packets[0][16:20]),[3,5,4,6] if new else [0,0,0,0])
            self.assertEqual((4,6) not in w.bricks,new)
            self.assertEqual(w.capacity(),w.LIMIT)
            self.assertEqual(len(w.sent),1)
            if new:self.assertEqual(len(w.range_calls),4)
    def test_two_brick_layers_same_cell_and_kind_are_both_consumed(self):
        w=World();w.add_brick(4,6,upper=True);w.keyboard_success();w.frame(5000)
        self.assertEqual(w.packets[0][0x347],2)
        self.assertEqual(w.bricks,{});self.assertEqual(w.upper_bricks,{})
        self.assertEqual(w.destroyed,[(4,6),(4,6)])
    def test_ordinary_actor_path_uses_live_object_style_and_capacity(self):
        w=World();w.keyboard_success()
        w.write32(w.SLOT,0);w.ordinary()
        w.frame(4999);self.assertEqual(w.packets,[])
        w.frame(5000);self.assertEqual(w.packets[0][13],1)
        self.assertEqual(w.capacity(),w.LIMIT);self.assertEqual(len(w.removed_bombs),1)
        self.assertEqual(len(w.sent),2)
    def test_scene_map_and_head_changes_clear_prediction_ledger(self):
        for field,value in ((k.base.bubble.CURRENT_MAP_VA,1602),(World.SESSION+k.base.bubble.GRID_HEAD_OFFSET,World.HEAP+0x26000)):
            w=World();w.keyboard_success();w.frame(5000)
            w.write32(field,value);w.keyboard_success();w.host_message()
            self.assertEqual(w.packets[-1][6],1);self.assertEqual(w.capacity(),w.LIMIT)
    def test_scene_destroyed_before_timeout_never_dereferences_departed_scene(self):
        w=World();w.keyboard_success();w.write32(k.base.bubble.CURRENT_GAME_VA,0)
        w.frame(5000);self.assertEqual(w.packets,[]);self.assertEqual(len(w.live_bombs),1)
    def test_acceptance_late_fa3_does_not_recreate_retired_bubble(self):
        w=World();w.keyboard_success();w.frame(5000)
        self.assertFalse(w.late_placement_reaches_creation())
        self.assertEqual(w.capacity(),w.LIMIT)
    def test_late_fa3_new_identity_and_new_scene_are_allowed(self):
        w=World();w.keyboard_success();w.frame(5000)
        self.assertTrue(w.late_placement_reaches_creation(123457))
        w.write32(w.SESSION+0x4b48,0)
        self.assertTrue(w.late_placement_reaches_creation())
    def test_acceptance_blast_bounds(self):
        w=World();w.keyboard_success();w.frame(5000)
        self.assertEqual(list(w.packets[0][16:20]),[3,5,4,6])
    def test_acceptance_brick_destroyed(self):
        w=World();w.keyboard_success();w.frame(5000)
        self.assertNotIn((4,6),w.bricks)
    def test_brick_batches_have_only_one_bubble_section(self):
        w=World()
        # A cross of ordinary bubbles connects all four sides of this map.
        w.bricks.clear();w.write32(w.GRID+0x100+4*0x40+6*4,0)
        for row,col in ([(6,c) for c in range(1,14)]+[(r,7) for r in range(1,12) if r!=6]):
            w.keyboard_success(123456+len(w.live_bombs),row=row,col=col,power=16)
        cells=[(r,c) for r in (0,12) for c in range(1,14)]+[(r,c) for c in (0,14) for r in range(1,12)]
        for row,col in cells:w.add_brick(row,col)
        w.frame(5000)
        self.assertEqual([p[6] for p in w.packets],[23,0])
        self.assertEqual([p[0x347] for p in w.packets],[32,16])
        self.assertEqual(len(w.destroyed),48);self.assertEqual(w.capacity(),w.LIMIT)
        self.assertEqual(len(w.removed_bombs),23)
    def test_empty_bricks_emit_exactly_one_fa4(self):
        w=World();w.bricks.clear();w.write32(w.GRID+0x100+4*0x40+6*4,0)
        w.keyboard_success();w.frame(5000)
        self.assertEqual(len(w.packets),1);self.assertEqual(w.packets[0][0x347],0)
    def test_same_scene_tick_rollback_resets_prediction_ledger(self):
        w=World();w.keyboard_success();w.frame(5000)
        w.write32(w.SESSION+0x4b48,0)
        w.keyboard_success();w.host_message()
        self.assertEqual(w.packets[-1][6],1);self.assertEqual(w.capacity(),w.LIMIT)
    def test_prediction_ledger_full_refuses_without_eviction(self):
        w=World();w.keyboard_success();w.frame(5000)
        address=next(v for n,v in w.exports.items() if 'ReplaySeenCount' in n)
        sp=w.STACK+0x8000;w.uc.reg_write(UC_X86_REG_ESP,sp);w.write32(sp,w.STOP)
        w.uc.emu_start(address,w.STOP,count=100)
        count=w.uc.reg_read(UC_X86_REG_EAX);w.write32(count,4096)
        w.keyboard_success(123457);w.frame(9000)
        self.assertEqual(w.read32(count),4096);self.assertEqual(len(w.packets),1)
        self.assertEqual(len(w.live_bombs),1);self.assertEqual(w.capacity(),w.LIMIT-1)
        self.assertFalse(w.late_placement_reaches_creation())
        self.assertTrue(w.late_placement_reaches_creation(123458))
        w.host_message();self.assertEqual(w.packets[-1][6],0)
    def test_misaligned_vector_refuses_without_partial_effects(self):
        w=World();w.keyboard_success();w.bad_vector=True;w.frame(5000)
        self.assertEqual(w.packets,[]);self.assertEqual(len(w.live_bombs),1)
        self.assertEqual(w.read32(w.SLOT),1)
    def test_late_and_repeated_authority_preserves_extra_brick(self):
        w=World();w.keyboard_success();w.frame(5000)
        w.add_brick(3,7,8)
        for i in range(3):w.host_message(bricks=[(5,4,6),(8,3,7)])
        self.assertEqual(w.destroyed,[(4,6),(3,7)])
        self.assertEqual(w.capacity(),w.LIMIT);self.assertEqual(len(w.removed_bombs),1)
    def test_indestructible_wall_stops_native_ray_without_brick_record(self):
        w=World();w.uc.mem_write(w.DESTRUCTIBLE,b'\x31\xc0\xc3')
        w.keyboard_success(power=5);w.frame(5000)
        self.assertEqual(list(w.packets[0][16:20]),[0,8,1,5])
        self.assertEqual(w.packets[0][0x347],0);self.assertIn((4,6),w.bricks)
    def test_more_than_64_connected_bubbles_defers_before_any_deletion(self):
        w=World();w.keyboard_success(power=16)
        w.bricks.clear();w.write32(w.GRID+0x100+4*0x40+6*4,0)
        cells=[(r,c) for r in range(1,6) for c in range(1,14) if (r,c)!=(4,5)]
        for i,(row,col) in enumerate(cells):
            b=w.HEAP+0x38000+i*0x40
            w.write32(b+4,1);w.uc.mem_write(b+0x1c,struct.pack('<HH',7,16))
            w.write32(b+0x24,200000+i);w.uc.mem_write(b+0x28,struct.pack('<HH',row,col))
            w.live_bombs.append(b)
        w.sync_bombs();w.frame(5000)
        self.assertEqual(len(w.live_bombs),65);self.assertEqual(w.packets,[])
        self.assertEqual(w.read32(w.SLOT),1);self.assertEqual(w.capacity(),w.LIMIT-1)
    def test_native_power_bounds_and_brick_stop(self):
        w=World();w.keyboard_success(power=5);w.frame(5000)
        self.assertEqual(list(w.packets[0][16:20]),[0,8,1,6])
        self.assertEqual(len(w.range_calls),4)
    def test_foreign_chain_bubble_uses_its_own_owner_and_capacity(self):
        w=World();w.keyboard_success()
        b=w.BOMB+0x80
        w.write32(b+4,1);w.uc.mem_write(b+0x1c,struct.pack('<HH',8,2))
        w.write32(b+0x24,123457);w.uc.mem_write(b+0x28,struct.pack('<HH',5,5))
        w.live_bombs.append(b);w.sync_bombs()
        stats=w.HEAP+0x9000
        w.write32(w.HOST,w.ACTOR_VTABLE);w.write32(w.HOST+0x400,stats)
        w.uc.mem_write(w.HOST+0x328,struct.pack('<H',8));w.write32(stats,0x7a1b7c)
        for offset,value in ((4,8),(0x90,1),(0x18,8)):w.write32(stats+offset,value^0x1234)
        w.uc.mem_write(stats+0x27c,struct.pack('<H',0x1235))
        w.write32(w.ACTORS+4,w.HOST);w.write32(w.SESSION+0x1310+0x1340,w.ACTORS+8)
        w.frame(5000)
        self.assertEqual(w.packets[0][6],2)
        self.assertEqual(struct.unpack_from('<H',w.packets[0],20)[0],8)
        self.assertEqual(w.capacity(),w.LIMIT);self.assertEqual(len(w.removed_bombs),2)
        self.assertEqual(struct.unpack('<H',w.uc.mem_read(stats+0x27c,2))[0]^0x1234,0)
        self.assertEqual(w.read32(k.base.bubble.STATE_VA),1,'Foreign bubble never arms local timer')
    def test_chain_records_all_before_native_deletion(self):
        w=World();w.keyboard_success();w.keyboard_success(123457,row=5,col=5,power=3)
        w.frame(5000)
        self.assertEqual(w.packets[0][6],2)
        self.assertEqual(w.capacity(),w.LIMIT);self.assertEqual(len(w.removed_bombs),2)
        self.assertEqual(len(w.range_calls),8);self.assertEqual(len(w.sent),2)
        w.host_message(records=[w.packets[0][7:20],w.packets[0][20:33]])
        self.assertEqual(w.packets[-1][6],0);self.assertEqual(w.capacity(),w.LIMIT)
    def test_host_and_normal_authority_control(self):
        for host in (False,True):
            w=World(host=host);w.keyboard_success();w.host_message();w.frame(9000)
            self.assertEqual(w.capacity(),w.LIMIT);self.assertEqual(len(w.packets),1)
            self.assertEqual(w.range_calls,[])
    def test_new_bubble_same_cell_survives_old_authority(self):
        w=World();w.keyboard_success();w.frame(5000);w.keyboard_success(123457)
        w.host_message();self.assertEqual(len(w.live_bombs),1);self.assertEqual(w.capacity(),w.LIMIT-1)
    def test_special_chain_refuses_without_partial_deletion_and_retries(self):
        w=World();w.keyboard_success(style=13);w.frame(5000)
        self.assertEqual(len(w.live_bombs),1);self.assertEqual(w.packets,[])
        self.assertEqual(w.read32(w.SLOT),1);self.assertEqual(w.capacity(),w.LIMIT-1)

if __name__=='__main__':unittest.main(verbosity=2)
