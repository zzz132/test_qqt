"""Peer-root recovery: compiled production helper + existing native x86 fixture.

--helper is required. --source-root selects the existing repo for fixture
imports when running this file from a candidate overlay. No game is started.
An old helper has no peer observer/tick exports; the identical acceptance
test then executes the shipped frame path and must fail to clear a peer root.
"""
from pathlib import Path
import argparse
import importlib.util
import struct
import sys
import unittest

parser=argparse.ArgumentParser(add_help=False)
parser.add_argument('--source-root',type=Path)
options,remaining=parser.parse_known_args()
ROOT=options.source_root or Path(__file__).resolve().parents[1]
sys.argv=[sys.argv[0]]+remaining
spec=importlib.util.spec_from_file_location('bubble_existing_fixture',ROOT/'scripts/test-bubble-native-fallback.py')
base=importlib.util.module_from_spec(spec);spec.loader.exec_module(base)
from unicorn import UC_PROT_NONE
from unicorn.x86_const import UC_X86_REG_EAX,UC_X86_REG_ESP,UC_X86_REG_EBP,UC_X86_REG_ESI,UC_X86_REG_EBX,UC_X86_REG_ECX,UC_X86_REG_EIP

class PeerWorld(base.World):
    def callback(self,uc,address,size,context):
        if address==0x606f32 and getattr(self,'skip_native_entry_resume',False):
            self.skip_native_entry_resume=False;return
        if address==0x606f32 and getattr(self,'authority_entry_hook',None):
            if getattr(self,'pending_address',0):self.pending_at_native.append(self.read32(self.pending_address))
            super().callback(uc,address,size,context)
            self.paused_authority_hook=self.authority_entry_hook
            self.authority_entry_hook=None
            uc.emu_stop();return
        if address==0x6075bf and getattr(self,'authority_return_hook',None):
            self.paused_authority_hook=self.authority_return_hook
            self.authority_return_hook=None
            uc.emu_stop();return
        if address==0x606f32 and getattr(self,'pending_address',0):
            self.pending_at_native.append(self.read32(self.pending_address))
        if address==0x5d3bd3 and hasattr(self,'grid_queries'):
            sp=uc.reg_read(UC_X86_REG_ESP)
            self.grid_queries.append((self.read32(sp+4)&65535,self.read32(sp+8)&65535))
        if address==0x5d388a and getattr(self,'native_inserting',None) is not None:
            bomb=self.read32(uc.reg_read(UC_X86_REG_ESP)+4)
            assert bomb==self.native_inserting
            self.live_bombs.append(bomb);self.sync_bombs()
            return
        super().callback(uc,address,size,context)
        if address==0x5d3bd3 and getattr(self,'missing_grid_list',False):
            uc.reg_write(UC_X86_REG_EAX,0)
    def __init__(self,host=False):
        super().__init__(host=host)
        self.pending_address=self.call_export('ReplayPendingAddress') or 0
        self.pending_at_native=[];self.grid_queries=[]
        self.authority_return_hook=None;self.authority_entry_hook=None;self.paused_authority_hook=None
        self.write32(self.SESSION+8,1)
        self.write32(self.MODE,0x7a429c)
        self.peer_stats=self.HEAP+0x9000
        self.write32(self.HOST,self.ACTOR_VTABLE)
        self.write32(self.HOST+0x400,self.peer_stats)
        self.uc.mem_write(self.HOST+0x328,struct.pack('<H',8))
        self.write32(self.peer_stats,0x7a1b7c)
        for offset,value in ((4,8),(0x90,0),(0x18,8)):self.write32(self.peer_stats+offset,value^0x1234)
        self.uc.mem_write(self.peer_stats+0x27c,struct.pack('<H',0x1234))
        self.write32(self.ACTORS+4,self.HOST)
        self.write32(self.SESSION+0x1310+0x1340,self.ACTORS+8)
    def host_message(self,records=None,bricks=None):
        super().host_message(records,bricks)
        self.resume_native_return()
    def resume_native_return(self):
        if getattr(self,'paused_authority_hook',None):
            # Pause at the original consumer's verified common epilogue, run
            # a fixture callback, then restore its exact registers and resume.
            # Neither the native body nor its return bytes are replaced.
            state=self.uc.context_save();ip=self.uc.reg_read(UC_X86_REG_EIP)
            assert ip in (0x606f32,0x6075bf)
            expected='83ec30535657' if ip==0x606f32 else '8b4df45f5e5b'
            assert bytes(self.uc.mem_read(ip,6))==bytes.fromhex(expected)
            stack=bytes(self.uc.mem_read(self.STACK,0x10000))
            packet=bytes(self.uc.mem_read(self.PACKET,0x489))
            action=self.paused_authority_hook;self.paused_authority_hook=None
            action(self)
            self.uc.mem_write(self.PACKET,packet)
            self.uc.mem_write(self.STACK,stack)
            self.uc.context_restore(state)
            self.skip_native_entry_resume=ip==0x606f32
            self.uc.emu_start(ip,self.STOP,count=1000000)
            assert self.uc.reg_read(UC_X86_REG_EIP)==self.STOP
    def call_export(self,name,*args):
        address=next((v for n,v in self.exports.items() if name in n),None)
        if address is None:return None
        sp=self.STACK+0x8000
        self.uc.reg_write(UC_X86_REG_ESP,sp)
        self.uc.mem_write(sp,struct.pack('<'+'I'*(len(args)+1),self.STOP,*args))
        self.uc.emu_start(address,self.STOP,count=1000000)
        self.resume_native_return()
        assert self.uc.reg_read(UC_X86_REG_ESP)==sp+4,'cdecl test bridge damaged stack'
        return self.uc.reg_read(UC_X86_REG_EAX)
    def pending(self):return self.call_export('ReplayPeerPending') or 0
    def seen(self):return self.read32(self.call_export('ReplaySeenCount'))
    def phase(self,phase):return self.call_export('ReplaySeenPhase',phase)
    def constructed(self,game=None):
        self.call_export('ReplaySceneConstructed',self.SESSION if game is None else game)
    def native_lcg(self):
        # Same-version original LCG thunk/body; no random-function stand-in.
        assert bytes(self.uc.mem_read(0x40f722,5))==bytes.fromhex('e9c92b0400')
        assert bytes(self.uc.mem_read(0x4523a2,2))==bytes.fromhex('8911')
        before=self.read32(self.SESSION+0x10)
        sp=self.STACK+0x8000
        self.write32(sp,self.STOP);self.uc.reg_write(UC_X86_REG_ESP,sp)
        self.uc.reg_write(UC_X86_REG_ECX,self.SESSION+0x10)
        self.uc.emu_start(0x40f722,self.STOP,count=1000)
        assert self.uc.reg_read(UC_X86_REG_EIP)==self.STOP
        assert self.uc.reg_read(UC_X86_REG_ESP)==sp+4
        expected=before
        for _ in range(3):expected=(expected*0x41c64e6d+0x3039)&0xffffffff
        assert self.read32(self.SESSION+0x10)==expected
        return expected
    def late_peer_reaches_creation(self,bomb):
        # Execute the existing native FA3 existence-query branch, stopping at
        # its factory boundary; no object is created by this observation.
        self.uc.mem_write(0x6084bf,base.DATA[0x2084bf:0x208739])
        self.uc.mem_write(0x5d3d74,base.DATA[0x1d3d74:0x1d3de8])
        sentinel=self.HEAP+0x25080
        self.write32(self.SESSION+0x2250+0x18,sentinel);self.write32(sentinel,sentinel)
        gate=next(v for n,v in self.exports.items() if 'ReplayPlacementExists' in n)
        self.uc.mem_write(0x608519,b'\xe8'+struct.pack('<i',gate-0x60851e))
        owner,power=struct.unpack('<HH',self.uc.mem_read(bomb+0x1c,4))
        row,col=self.coords(bomb)
        packet=struct.pack('<HIIBBHB',owner,self.read32(bomb+0x24),
                           self.read32(bomb+4),row,col,power,0)
        self.uc.mem_write(self.PACKET,packet)
        sp=self.STACK+0x8000;self.uc.reg_write(UC_X86_REG_ESP,sp)
        self.uc.reg_write(UC_X86_REG_ECX,self.RECEIVER)
        self.uc.mem_write(sp,struct.pack('<III',self.STOP,0xfa3,self.PACKET))
        self.uc.emu_start(0x6084bf,0x608526,count=1000000)
        assert self.uc.reg_read(UC_X86_REG_EIP) in (self.STOP,0x608526)
        return self.uc.reg_read(UC_X86_REG_EIP)==0x608526
    def observe(self,bomb,now=1000,enabled=True):
        owner,power=struct.unpack('<HH',self.uc.mem_read(bomb+0x1c,4))
        row,col=self.coords(bomb)
        packet=struct.pack('<HIIBBHB',owner,self.read32(bomb+0x24),self.read32(bomb+4),row,col,power,0)
        self.uc.mem_write(self.PACKET,packet)
        return self.call_export('ReplayPeerReceived',self.RECEIVER,0xfa3,self.PACKET,int(enabled),now)
    def peer(self,time=0xf1234567,style=1,row=4,col=5,power=2,now=1000,enabled=True,owner=8):
        bomb=self.BOMB+0x80*(len(self.live_bombs)+len(self.removed_bombs))
        self.write32(bomb+4,style)
        self.uc.mem_write(bomb+0x1c,struct.pack('<HH',owner,power))
        self.write32(bomb+0x24,time)
        self.uc.mem_write(bomb+0x28,struct.pack('<HH',row,col))
        self.live_bombs.append(bomb);self.sync_bombs()
        count=(struct.unpack('<H',self.uc.mem_read(self.peer_stats+0x27c,2))[0]^0x1234)+1
        self.uc.mem_write(self.peer_stats+0x27c,struct.pack('<H',count^0x1234))
        self.write32(self.peer_stats+0x90,count^0x1234)
        self.observe(bomb,now,enabled)
        return bomb
    def advance(self,now,enabled=True):
        # The original own-bubble frame path still runs, in addition to the
        # new ordinary scene tick. No keyboard placement is required for peers.
        self.frame(now)
        self.call_export('ReplayPeerTick',self.SESSION,int(enabled),now)
    def peer_record(self,bomb):
        owner,power=struct.unpack('<HH',self.uc.mem_read(bomb+0x1c,4))
        time=self.read32(bomb+0x24);row,col=self.coords(bomb)
        return struct.pack('<HI7B',owner,time,self.read32(bomb+4)&255,row,col,row-1,row+1,col-1,col+1)
    def peer_used(self):return struct.unpack('<H',self.uc.mem_read(self.peer_stats+0x27c,2))[0]^0x1234
    def native_peer_creation(self,style=1):
        # Execute the installed FA3 construction segment after factory return:
        # identity stores, real SetPosition, power stores and grid insertion.
        # Factory allocation, bounds accessors and grid storage are fixtures;
        # no Windows DLL, rendering or network is executed.
        bomb=self.BOMB;self.write32(bomb+4,style)
        self.uc.mem_write(self.PACKET,struct.pack('<HIIBBHB',8,0xf1234567,style,4,5,2,0))
        self.uc.mem_write(0x5c3795,b'\xb8\x0d\x00\x00\x00\xc3')
        self.uc.mem_write(0x5c378f,b'\xb8\x0f\x00\x00\x00\xc3')
        self.uc.mem_write(0x5d388a,b'\xc2\x0c\x00')
        self.uc.mem_write(self.STOP+0x470,b'\xb8\x01\x00\x00\x00\xc3')
        self.write32(0x7a1b7c+0x24,self.STOP+0x470)
        frame=self.STACK+0x9000;sp=self.STACK+0x8000
        self.write32(frame+8,self.SESSION+0x1310)
        self.uc.reg_write(UC_X86_REG_EBP,frame);self.uc.reg_write(UC_X86_REG_ESP,sp)
        self.uc.reg_write(UC_X86_REG_EAX,bomb);self.uc.reg_write(UC_X86_REG_ESI,self.PACKET)
        self.uc.reg_write(UC_X86_REG_EBX,self.HOST)
        self.native_inserting=bomb
        self.uc.emu_start(0x6085b6,0x608611,count=100000)
        assert self.uc.reg_read(UC_X86_REG_ESP)==sp,'Native FA3 construction damaged stack'
        assert self.live_bombs==[bomb] and self.coords(bomb)==(4,5)
        assert self.read32(bomb+0x24)==0xf1234567
        assert struct.unpack('<HH',self.uc.mem_read(bomb+0x1c,4))==(8,2)
        self.uc.mem_write(self.peer_stats+0x27c,struct.pack('<H',0x1235))
        self.write32(self.peer_stats+0x90,1^0x1234)
        return bomb

class PeerChecks(unittest.TestCase):
    def test_live_grid_arbitrator_handoff_keeps_original_bubble_deadline(self):
        w=PeerWorld();b=w.peer(time=101,now=1000)
        w.write32(w.SESSION+0x4b40,w.HEAP+0x2a000)
        w.advance(2000)
        self.assertEqual(w.pending(),1,'handoff forgot a still-live peer bubble')
        self.assertEqual(w.live_bombs,[b]);self.assertEqual(w.packets,[])
        w.advance(4999);self.assertEqual(w.pending(),1)
        w.advance(5000)
        self.assertEqual(w.pending(),0);self.assertEqual(w.live_bombs,[])
        self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.removed_bombs),1)
        self.assertEqual(len(w.packets),1);self.assertEqual(w.sent,[])

    def test_becoming_native_host_pauses_peer_timer_without_forgetting_it(self):
        w=PeerWorld();b=w.peer(time=101,now=1000)
        w.write32(w.SESSION+0x4b40,w.PLAYER)
        w.advance(2000)
        self.assertEqual(w.pending(),1)
        w.advance(6000)
        self.assertEqual(w.live_bombs,[b]);self.assertEqual(w.packets,[])
        w.write32(w.SESSION+0x4b40,w.HOST)
        w.advance(6001)
        self.assertEqual(w.pending(),0);self.assertEqual(w.live_bombs,[])
        self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.packets),1)

    def test_unbound_arbitrator_pauses_without_discarding_live_bubble(self):
        w=PeerWorld();b=w.peer(time=101,now=1000)
        w.write32(w.SESSION+0x4b40,0);w.advance(2000);w.advance(6000)
        self.assertEqual(w.pending(),1);self.assertEqual(w.live_bombs,[b])
        self.assertEqual(w.packets,[])
        w.write32(w.SESSION+0x4b40,w.HOST);w.advance(6001)
        self.assertEqual(w.pending(),0);self.assertEqual(w.live_bombs,[])
        self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.packets),1)

    def test_role_handoff_keeps_retired_identity_and_reentrant_consumption(self):
        for during in (False,True):
            with self.subTest(during=during):
                w=PeerWorld();b=w.peer(time=101,now=1000);record=w.peer_record(b)
                def handoff(world):
                    world.write32(world.SESSION+0x4b40,world.HEAP+0x2a000)
                    world.call_export('ReplayPeerTick',world.SESSION,1,2000)
                if during:w.authority_return_hook=handoff
                w.advance(5000)
                if not during:handoff(w)
                self.assertEqual(w.pending(),0);self.assertEqual(w.seen(),1)
                self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.removed_bombs),1)
                self.assertFalse(w.late_peer_reaches_creation(b))
                younger=w.peer(time=102,now=5001,row=8,col=9)
                w.host_message(records=[record],bricks=[])
                self.assertEqual(w.packets[-1][6],0)
                self.assertEqual(w.live_bombs,[younger]);self.assertEqual(w.peer_used(),1)
                w.advance(9001)
                self.assertEqual(w.pending(),0);self.assertEqual(w.peer_used(),0)
                self.assertEqual(len(w.removed_bombs),2);self.assertEqual(w.sent,[])

    def test_native_FA3_construction_and_insertion_precede_timer(self):
        w=PeerWorld();b=w.native_peer_creation()
        self.assertTrue(w.observe(b))
        self.assertEqual(w.pending(),1)
        w.advance(4999);self.assertEqual(w.packets,[])
        w.advance(5000);self.assertEqual(w.live_bombs,[])
        self.assertEqual(w.peer_used(),0);self.assertEqual(w.sent,[])
    def test_acceptance_peer_root_expires_without_any_local_placement(self):
        w=PeerWorld();bomb=w.peer()
        self.assertEqual(w.read32(base.k.base.bubble.STATE_VA),0)
        w.advance(4999);self.assertEqual(w.packets,[])
        w.advance(5000)
        self.assertEqual(w.live_bombs,[],"A teammate root still remains after four seconds with no own placement")
        self.assertEqual(len(w.packets),1)
        self.assertEqual(struct.unpack_from('<H',w.packets[0],7)[0],8)
        self.assertEqual(list(w.packets[0][16:20]),[3,5,4,6])
        self.assertNotIn((4,6),w.bricks)
        self.assertEqual(w.capacity(),w.LIMIT)
        self.assertEqual(w.peer_used(),0)
        self.assertEqual(w.sent,[])
        self.assertEqual(w.pending(),0)
    def test_duplicate_observation_does_not_restart_four_second_wait(self):
        w=PeerWorld();b=w.peer();w.observe(b,3000)
        self.assertEqual(w.pending(),1)
        w.advance(5000);self.assertEqual(w.live_bombs,[])
    def test_failed_native_receipt_without_grid_object_never_arms(self):
        w=PeerWorld();b=w.peer();w.live_bombs=[];w.sync_bombs()
        # Clear the first successful observation, then submit the same FA3
        # identity after a failed/ignored native placement with no object.
        w.call_export('ReplayPeerTick',w.SESSION,0,1000)
        self.assertFalse(w.observe(b))
        self.assertEqual(w.pending(),0)
        w.advance(5000);self.assertEqual(w.packets,[])
    def test_normal_host_explosion_cancels_peer_timer(self):
        w=PeerWorld();b=w.peer();w.host_message(records=[w.peer_record(b)])
        self.assertEqual(w.pending(),0)
        w.advance(5000);self.assertEqual(len(w.packets),1)
        self.assertEqual(w.peer_used(),0);self.assertEqual(w.sent,[])
    def test_authority_keeps_timer_until_native_consumption_returns(self):
        w=PeerWorld();b=w.peer();w.host_message(records=[w.peer_record(b)],bricks=[])
        self.assertEqual(w.pending_at_native,[1])
        self.assertEqual(w.pending(),0);self.assertEqual(w.live_bombs,[])
        w.advance(5000);self.assertEqual(len(w.packets),1)
        self.assertEqual(w.peer_used(),0);self.assertEqual(w.sent,[])
    def test_missing_first_owner_keeps_later_peer_original_deadline(self):
        w=PeerWorld();b=w.peer()
        missing=struct.pack('<HI7B',55,0x12345678,1,2,2,1,3,1,3)
        record=w.peer_record(b)
        w.host_message(records=[missing,record],bricks=[])
        self.assertEqual(len(w.packets),1)
        self.assertEqual(w.packets[0][6],2)
        self.assertEqual(w.packets[0][7:33],missing+record)
        self.assertEqual(w.pending(),1);self.assertEqual(w.live_bombs,[b])
        w.advance(4999);self.assertEqual(len(w.packets),1)
        w.advance(5000)
        self.assertEqual(w.pending(),0);self.assertEqual(w.live_bombs,[])
        self.assertEqual([p[6] for p in w.packets],[2,1])
        self.assertEqual(w.peer_used(),0);self.assertEqual(w.sent,[])
    def test_inconclusive_postconsumer_lookup_retains_timer_without_refresh(self):
        for kind in ('null_list','invalid_vector','unreadable_list','unreadable_vector','unreadable_object'):
            with self.subTest(kind=kind):
                w=PeerWorld();b=w.peer()
                def obscure(world):
                    if kind=='null_list':world.missing_grid_list=True
                    elif kind=='invalid_vector':world.bad_vector=True
                    elif kind=='unreadable_list':world.call_export('ReplayUnreadable',world.LIST,12)
                    else:
                        # A different object enters the queried cell after the
                        # original object was consumed. Its identity is unknown.
                        ghost=world.BOMB+0x80
                        world.uc.mem_write(ghost+0x28,struct.pack('<HH',4,5))
                        world.live_bombs=[ghost];world.sync_bombs()
                        if kind=='unreadable_vector':world.call_export('ReplayUnreadable',world.LIST+0x100,4)
                        else:world.call_export('ReplayUnreadable',ghost+0x1c,0x10)
                w.authority_return_hook=obscure
                w.host_message(records=[w.peer_record(b)],bricks=[])
                self.assertEqual(w.pending(),1);self.assertEqual(len(w.packets),1)
                w.missing_grid_list=False;w.bad_vector=False
                w.call_export('ReplayUnreadable',0,0)
                w.live_bombs=[];w.sync_bombs()
                w.advance(4999);self.assertEqual(w.pending(),1)
                w.advance(5000);self.assertEqual(w.pending(),0)
                self.assertEqual(len(w.packets),1);self.assertEqual(w.peer_used(),0)
    def test_constructor_and_nested_context_aba_never_scan_new_scene_timers(self):
        for change in ('constructed','map_roundtrip','game_roundtrip'):
            with self.subTest(change=change):
                w=PeerWorld();b=w.peer();queries=[]
                def replace(world):
                    if change=='constructed':world.constructed()
                    elif change=='map_roundtrip':
                        address=base.k.base.bubble.CURRENT_MAP_VA
                        old=world.read32(address);world.write32(address,1602)
                        world.call_export('ReplayPeerTick',world.SESSION,1,2000)
                        world.write32(address,old)
                        world.call_export('ReplayPeerTick',world.SESSION,1,2000)
                    else:
                        address=base.k.base.bubble.CURRENT_GAME_VA
                        world.write32(address,0)
                        world.call_export('ReplayPeerTick',world.SESSION,1,2000)
                        world.write32(address,world.SESSION)
                    world.peer(time=0xf1234567,now=2000)
                    queries.append(len(world.grid_queries))
                w.authority_return_hook=replace
                w.host_message(records=[w.peer_record(b)],bricks=[])
                self.assertEqual(w.pending(),1)
                self.assertEqual(len(w.grid_queries),queries[0])
                self.assertEqual(len(w.packets),1)
                w.advance(5999);self.assertEqual(w.pending(),1)
                w.advance(6000);self.assertEqual(w.pending(),0)
                self.assertEqual(w.live_bombs,[]);self.assertEqual(w.peer_used(),0)
    def test_partial_native_fallback_chain_retries_legal_tail_once(self):
        w=PeerWorld();a=w.peer(time=101,row=4,col=5,power=3)
        absent=w.peer(time=102,owner=55,row=4,col=6,power=3)
        b=w.peer(time=103,row=4,col=7,power=3)
        records=[w.peer_record(p) for p in (a,absent,b)]
        # Owner55 models a departed actor. Only the two owner8 placements
        # occupy the still-present owner's encrypted capacity counter.
        w.uc.mem_write(w.peer_stats+0x27c,struct.pack('<H',2^0x1234))
        w.write32(w.peer_stats+0x90,2^0x1234)
        w.advance(5000)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.pending(),0)
        self.assertEqual(w.peer_used(),0);self.assertEqual(w.seen(),3)
        self.assertEqual([p[6] for p in w.packets],[3,1])
        self.assertEqual([struct.unpack_from('<I',p,9)[0] for p in w.packets],[101,103])
        self.assertEqual(len(w.removed_bombs),3);self.assertEqual(w.sent,[])
        for _ in range(2):
            w.host_message(records=records,bricks=[])
            self.assertEqual(w.packets[-1][6],0)
            self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.removed_bombs),3)
        self.assertFalse(w.late_peer_reaches_creation(b))
        w.advance(20000);self.assertEqual(len(w.packets),4)
    def test_fallback_unknown_root_retries_without_discarding_prior_seen(self):
        for prior in (False,True):
            with self.subTest(prior=prior):
                w=PeerWorld();w.peer(time=101)
                if prior:w.call_export('ReplayRemember',8,101,4,5)
                def obscure(world):world.call_export('ReplayUnreadable',world.LIST,12)
                w.authority_return_hook=obscure
                w.advance(5000)
                self.assertEqual(w.pending(),1);self.assertEqual(w.live_bombs,[])
                self.assertEqual(w.seen(),1)
                self.assertEqual(w.phase(0),int(prior))
                self.assertEqual(w.phase(1),0)
                self.assertEqual(w.phase(2),int(not prior))
                self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.packets),1)
                w.call_export('ReplayUnreadable',0,0)
                w.advance(5001);self.assertEqual(w.pending(),0)
                self.assertEqual(len(w.packets),1)
                self.assertEqual(w.phase(0),1);self.assertEqual(w.phase(2),0)
    def test_fallback_rebuild_cannot_expire_newer_same_key_timer_in_old_tick(self):
        w=PeerWorld();w.peer(time=101);queries=[]
        def replace(world):
            world.constructed();world.peer(time=101,now=6000)
            queries.append(len(world.grid_queries))
        w.authority_return_hook=replace
        w.advance(5000)
        self.assertEqual(w.pending(),1);self.assertEqual(len(w.live_bombs),1)
        self.assertEqual(w.seen(),0);self.assertEqual(w.peer_used(),1)
        self.assertEqual(len(w.grid_queries),queries[0])
        self.assertEqual(len(w.packets),1)
        w.advance(9999);self.assertEqual(w.pending(),1)
        w.advance(10000)
        self.assertEqual(w.pending(),0);self.assertEqual(w.live_bombs,[])
        self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.packets),2)
    def test_unknown_consumption_then_late_authority_cannot_refund_new_bubble(self):
        w=PeerWorld();a=w.peer(time=101);record=w.peer_record(a)
        def obscure(world):world.call_export('ReplayUnreadable',world.LIST,12)
        w.authority_return_hook=obscure
        w.advance(5000)
        self.assertEqual(w.pending(),1);self.assertEqual(w.live_bombs,[])
        self.assertEqual(w.peer_used(),0)
        w.call_export('ReplayUnreadable',0,0)
        b=w.peer(time=102,now=5001,row=8,col=9)
        self.assertEqual(w.peer_used(),1)
        self.assertFalse(w.late_peer_reaches_creation(a))
        w.add_brick(8,10,3)
        w.host_message(records=[record],bricks=[(3,8,10)])
        self.assertEqual(w.packets[-1][6],0)
        self.assertEqual(w.live_bombs,[b]);self.assertEqual(w.peer_used(),1)
        self.assertNotIn((8,10),w.bricks)
        w.advance(9001)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.peer_used(),0)
        self.assertEqual(len(w.removed_bombs),2);self.assertEqual(w.sent,[])
    def test_uncertain_present_tail_accepts_authority_once_even_at_full_ledger(self):
        w=PeerWorld();w.peer(time=101,row=4,col=5,power=3)
        w.peer(time=102,owner=55,row=4,col=6,power=3)
        tail=w.peer(time=103,now=4000,row=4,col=7,power=3)
        record=w.peer_record(tail)
        w.uc.mem_write(w.peer_stats+0x27c,struct.pack('<H',2^0x1234))
        w.write32(w.peer_stats+0x90,2^0x1234)
        def obscure(world):world.call_export('ReplayUnreadable',world.LIST,12)
        w.authority_return_hook=obscure;w.advance(5000)
        self.assertEqual(w.live_bombs,[tail]);self.assertEqual(w.peer_used(),1)
        self.assertEqual(w.phase(2),3);self.assertEqual(w.phase(1),0)
        w.write32(w.call_export('ReplaySeenCount'),4096)
        w.call_export('ReplayUnreadable',0,0)
        w.host_message(records=[record],bricks=[])
        self.assertEqual(w.packets[-1][6],1)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.peer_used(),0)
        self.assertEqual(w.seen(),4096);self.assertEqual(w.phase(1),0)
        w.host_message(records=[record],bricks=[])
        self.assertEqual(w.packets[-1][6],0);self.assertEqual(w.peer_used(),0)
        self.assertFalse(w.late_peer_reaches_creation(tail))
    def test_uncertain_unknown_filters_only_its_record_and_preserves_sections(self):
        w=PeerWorld();a=w.peer(time=101);a_record=w.peer_record(a)
        def obscure(world):world.call_export('ReplayUnreadable',world.LIST,12)
        w.authority_return_hook=obscure;w.advance(5000)
        b=w.peer(time=102,now=5001,row=8,col=9)
        c=w.peer(time=103,now=5001,row=10,col=10)
        b_record=w.peer_record(b)
        w.add_brick(7,8,3)
        w.host_message(records=[a_record,b_record],bricks=[(3,7,8)])
        self.assertEqual(w.packets[-1][6],1)
        self.assertEqual(w.packets[-1][7:20],b_record)
        self.assertEqual(w.live_bombs,[c]);self.assertEqual(w.peer_used(),1)
        self.assertNotIn((7,8),w.bricks)
        self.assertEqual(w.phase(2),1);self.assertEqual(w.phase(1),0)
        for _ in range(2):
            w.host_message(records=[a_record],bricks=[])
            self.assertEqual(w.packets[-1][6],0)
            self.assertEqual(w.peer_used(),1);self.assertEqual(w.phase(2),1)
        w.call_export('ReplayUnreadable',0,0)
        w.host_message(records=[a_record],bricks=[])
        self.assertEqual(w.packets[-1][6],0);self.assertEqual(w.phase(2),0)
        self.assertEqual(w.peer_used(),1)
        w.advance(9001)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.peer_used(),0)
    def test_uncertain_existing_key_retries_at_full_ledger_without_extra_reservation(self):
        w=PeerWorld();w.peer(time=101,row=4,col=5,power=3)
        w.peer(time=102,owner=55,row=4,col=6,power=3)
        tail=w.peer(time=103,now=4000,row=4,col=7,power=3)
        w.uc.mem_write(w.peer_stats+0x27c,struct.pack('<H',2^0x1234))
        w.write32(w.peer_stats+0x90,2^0x1234)
        def obscure(world):world.call_export('ReplayUnreadable',world.LIST,12)
        w.authority_return_hook=obscure;w.advance(5000)
        self.assertEqual(w.live_bombs,[tail]);self.assertEqual(w.phase(2),3)
        w.write32(w.call_export('ReplaySeenCount'),4096)
        w.call_export('ReplayUnreadable',0,0)
        w.advance(8000)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.pending(),0)
        self.assertEqual(w.peer_used(),0);self.assertEqual(w.seen(),4096)
        self.assertEqual(w.phase(1),0);self.assertEqual(w.phase(2),0)
        self.assertEqual([p[6] for p in w.packets],[3,1])
    def test_same_key_reentrant_authority_respects_reservation_and_new_timer(self):
        w=PeerWorld();a=w.peer(time=101);record=w.peer_record(a);created=[]
        def reenter(world):
            created.append(world.peer(time=102,now=5001,row=8,col=9))
            world.host_message(records=[record],bricks=[])
            self.assertEqual(world.packets[-1][6],0)
            self.assertEqual(world.peer_used(),1)
        w.authority_return_hook=reenter
        w.advance(5000)
        self.assertEqual(w.live_bombs,created);self.assertEqual(w.peer_used(),1)
        self.assertEqual(w.pending(),1);self.assertEqual(w.phase(1),0)
        self.assertEqual([p[6] for p in w.packets],[1,0])
        w.advance(9000);self.assertEqual(w.live_bombs,created)
        w.advance(9001)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.peer_used(),0)
        self.assertEqual(len(w.removed_bombs),2)
    def test_uncertain_retry_locks_existing_key_before_native_consumer_entry(self):
        w=PeerWorld();w.peer(time=101,row=4,col=5,power=3)
        w.peer(time=102,owner=55,row=4,col=6,power=3)
        tail=w.peer(time=103,now=4000,row=4,col=7,power=3)
        record=w.peer_record(tail)
        w.uc.mem_write(w.peer_stats+0x27c,struct.pack('<H',2^0x1234))
        w.write32(w.peer_stats+0x90,2^0x1234)
        def obscure(world):world.call_export('ReplayUnreadable',world.LIST,12)
        w.authority_return_hook=obscure;w.advance(5000)
        self.assertEqual(w.live_bombs,[tail]);self.assertEqual(w.phase(2),3)
        w.write32(w.call_export('ReplaySeenCount'),4096)
        w.call_export('ReplayUnreadable',0,0)
        def reenter(world):
            world.host_message(records=[record],bricks=[])
            self.assertEqual(world.packets[-1][6],0)
            self.assertEqual(world.live_bombs,[tail]);self.assertEqual(world.peer_used(),1)
        w.authority_entry_hook=reenter
        w.advance(8000)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.peer_used(),0)
        self.assertEqual(w.pending(),0);self.assertEqual(w.seen(),4096)
        self.assertEqual(w.phase(1),0);self.assertEqual(w.phase(2),0)
        self.assertEqual([p[6] for p in w.packets],[3,1,0])
        self.assertEqual(len(w.removed_bombs),3);self.assertEqual(w.sent,[])
    def test_late_and_duplicate_host_records_never_refund_twice(self):
        w=PeerWorld();b=w.peer();record=w.peer_record(b);w.advance(5000)
        w.add_brick(3,7,8)
        for _ in range(3):w.host_message(records=[record],bricks=[(8,3,7)])
        self.assertEqual([p[6] for p in w.packets],[1,0,0,0])
        self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.removed_bombs),1)
        self.assertNotIn((3,7),w.bricks)
    def test_native_chain_from_peer_clears_younger_local_bubble_once(self):
        w=PeerWorld();w.peer();w.advance(3000)
        w.keyboard_success(123456,row=5,col=5)
        w.advance(5000)
        self.assertEqual(w.packets[0][6],2)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.capacity(),w.LIMIT)
        self.assertEqual(w.peer_used(),0)
        w.advance(9000);self.assertEqual(len(w.packets),1)
        self.assertEqual(len(w.sent),1)
    def test_existing_own_fallback_still_works(self):
        w=PeerWorld();w.keyboard_success();w.advance(5000)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.capacity(),w.LIMIT)
        self.assertEqual(len(w.packets),1)
    def test_pending_retry_never_partially_deletes(self):
        w=PeerWorld();w.peer();w.bad_vector=True;w.advance(5000)
        self.assertEqual(w.packets,[]);self.assertEqual(len(w.live_bombs),1)
        self.assertEqual(w.pending(),1)
        w.bad_vector=False;w.advance(5001)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.pending(),0)
    def test_scene_map_head_clock_and_local_changes_discard_pending(self):
        for address,value in [(base.k.base.bubble.CURRENT_MAP_VA,1602),
                              (PeerWorld.SESSION+0x2258,PeerWorld.HEAP+0x26000),
                              (PeerWorld.SESSION+0x4b48,0),
                              (PeerWorld.SESSION+0x4b34,PeerWorld.HEAP+0x28000)]:
            with self.subTest(address=hex(address)):
                w=PeerWorld();w.peer();w.write32(address,value);w.advance(5000)
                self.assertEqual(w.pending(),0);self.assertEqual(w.packets,[])
    def test_native_lcg_changes_preserve_pending_until_exact_deadline(self):
        w=PeerWorld();w.peer()
        for now in range(1100,4900,100):
            w.native_lcg();w.write32(w.SESSION+0x4b48,now);w.advance(now)
            self.assertEqual(w.pending(),1);self.assertEqual(w.packets,[])
        w.native_lcg();w.write32(w.SESSION+0x4b48,4999);w.advance(4999)
        self.assertEqual(w.pending(),1);self.assertEqual(w.packets,[])
        w.write32(w.SESSION+0x4b48,5000);w.advance(5000)
        self.assertEqual(w.pending(),0);self.assertEqual(w.live_bombs,[])
        self.assertEqual(len(w.packets),1);self.assertEqual(w.peer_used(),0)
    def test_native_lcg_then_stall_jump_recovers_once_and_keeps_retired_identity(self):
        w=PeerWorld();b=w.peer();record=w.peer_record(b)
        for _ in range(8):w.native_lcg()
        w.write32(w.SESSION+0x4b48,120000);w.advance(120000)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(w.pending(),0)
        self.assertEqual(w.seen(),1);self.assertEqual(w.peer_used(),0)
        self.assertEqual(len(w.removed_bombs),1);self.assertEqual(len(w.packets),1)
        for now in (120001,180000,300000):
            w.native_lcg();w.write32(w.SESSION+0x4b48,now);w.advance(now)
            w.host_message(records=[record],bricks=[])
            self.assertEqual(w.packets[-1][6],0)
            self.assertEqual(w.peer_used(),0);self.assertEqual(len(w.removed_bombs),1)
            self.assertFalse(w.late_peer_reaches_creation(b))
        self.assertEqual([packet[6] for packet in w.packets],[1,0,0,0])
        self.assertEqual(w.sent,[])
    def test_same_address_same_fields_construction_clears_pending_immediately(self):
        w=PeerWorld();w.peer()
        before=bytes(w.uc.mem_read(w.SESSION,0x5000))
        self.assertEqual(w.pending(),1);w.constructed()
        self.assertEqual(bytes(w.uc.mem_read(w.SESSION,0x5000)),before)
        self.assertEqual(w.pending(),0);self.assertEqual(w.seen(),0)
        w.advance(5000);self.assertEqual(w.packets,[])
    def test_same_address_same_fields_construction_clears_retired_identity(self):
        w=PeerWorld();b=w.peer();w.advance(5000)
        self.assertEqual(w.seen(),1);self.assertFalse(w.late_peer_reaches_creation(b))
        before=bytes(w.uc.mem_read(w.SESSION,0x5000));w.constructed()
        self.assertEqual(bytes(w.uc.mem_read(w.SESSION,0x5000)),before)
        self.assertEqual(w.seen(),0);self.assertTrue(w.late_peer_reaches_creation(b))
    def test_null_construction_notification_keeps_existing_timer(self):
        w=PeerWorld();w.peer();w.constructed(0)
        self.assertEqual(w.pending(),1);w.advance(5000)
        self.assertEqual(w.live_bombs,[]);self.assertEqual(len(w.packets),1)
    def test_departed_scene_is_not_dereferenced(self):
        w=PeerWorld();w.peer();w.write32(base.k.base.bubble.CURRENT_GAME_VA,0)
        w.uc.mem_protect(w.SESSION,0x10000,UC_PROT_NONE)
        w.call_export('ReplayPeerTick',w.SESSION,1,5000)
        self.assertEqual(w.pending(),0);self.assertEqual(w.packets,[])
    def test_host_competitive_practice_and_nonplayer_controls(self):
        for mode in ['host','competitive','practice','npc','special13','special14']:
            with self.subTest(mode=mode):
                w=PeerWorld(host=mode=='host')
                if mode=='competitive':w.write32(w.MODE,0x7a3f24)
                w.peer(enabled=mode!='practice',owner=30001 if mode=='npc' else 8,style=13 if mode=='special13' else 14 if mode=='special14' else 1)
                w.advance(5000,enabled=mode!='practice')
                self.assertEqual(w.packets,[]);self.assertEqual(w.pending(),0)
    def test_wall_clock_wrap_still_waits_exact_four_seconds(self):
        w=PeerWorld();start=0xffffff00;w.peer(now=start)
        w.advance((start+3999)&0xffffffff);self.assertEqual(w.packets,[])
        w.advance((start+4000)&0xffffffff);self.assertEqual(w.live_bombs,[])
    def test_remotely_timestamped_bubble_uses_local_observation_clock(self):
        for remote in [0,0xf1234567]:
            with self.subTest(timestamp=remote):
                w=PeerWorld();w.peer(time=remote);w.advance(4999)
                self.assertEqual(w.packets,[])
                w.advance(5000);self.assertEqual(w.live_bombs,[])

if __name__=='__main__':unittest.main(verbosity=2)
