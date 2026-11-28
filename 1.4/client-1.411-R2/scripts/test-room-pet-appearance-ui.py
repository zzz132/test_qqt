"""Room pet model synchronization: also executable in retail Python 2.3."""
try:
    import __builtin__ as builtins
except ImportError:
    import builtins
path='scripts/feature-ui/room_pet_state_fragment.py'
calls=[]
state={'screen':'room','owners':{0:1000001,1:1000002},'supported':1}
class Native:
    def room_pet_appearance_ready(self): return state['supported']
    def room_pet_appearance(self,seat,pet,level): calls.append(('model',seat,pet,level));return 1
class Room:
    def OnDenit(): calls.append(('denit',))
saved={}
for name in ('qqtRoomPetContext','qqtReceiveRoomPetAppearance'):
    saved[name]=getattr(builtins,name,None)
ns={'__builtins__':builtins.__dict__,'roomID':73,'uin':1000001,'isMeReady':0,
    'GetLocalUin':lambda:ns['uin'],
    'long':int,'Win_GetCurScreen':lambda:state['screen'],
    'getUinbySeatID':lambda seat:state['owners'].get(seat,0),
    'qqtNativeFeatures':Native(),'UI_children_room':Room,
    'qqtSendFeatureCommand':lambda channel,text:calls.append(('hello',channel,text)) or 1}
try:
    eval(compile(open(path).read(),path,'exec'),ns)
    pump=ns['qqtPumpRoomPetAppearance'];receive=ns['qqtReceiveRoomPetAppearance']
    pump();pump()
    assert len([x for x in calls if x[0]=='hello'])==1
    assert receive('human chat')==0
    assert receive('QQT_ROOM_PET_APPEARANCE|1|73|1000001|1|165|25914|7')==1
    assert calls[-1]==('model',0,25914,7)
    ns['isMeReady']=1 # Viewing room models while ready is not a mutation.
    receive('QQT_ROOM_PET_APPEARANCE|1|73|1000002|2|166|25002|1')
    assert ('model',1,25002,1) in calls
    receive('QQT_ROOM_PET_APPEARANCE|1|73|1000001|1|0|0|0')
    assert ('model',0,0,0) in calls
    before=len(calls)
    for message in ('QQT_ROOM_PET_APPEARANCE|1|74|1000001|1|166|25002|1',
        'QQT_ROOM_PET_APPEARANCE|1|73|1000003|1|166|25002|1',
        'QQT_ROOM_PET_APPEARANCE|1|73|1000001|9|166|25002|1',
        'QQT_ROOM_PET_APPEARANCE|1|73|1000001|1|0|25002|1',
        'QQT_ROOM_PET_APPEARANCE|1|73|1000001|1|166|25002|0',
        'QQT_ROOM_PET_APPEARANCE|1|73|1000001|1|166|-1|1',
        'QQT_ROOM_PET_APPEARANCE|2|73|1000001|1|166|25002|1'):
        assert receive(message)==1
    assert len(calls)==before
    state['owners'][1]=1000003 # Slot reused: never apply previous owner's pet.
    pump()
    assert 1 not in ns['qqtRoomPetAppearance']
    before=len(calls);state['screen']='game';pump()
    assert len(calls)==before
    Room.__dict__['OnDenit']()
    assert ns['qqtRoomPetAppearance']=={} and ns['qqtRoomPetAppearanceContext'] is None
    state['screen']='room';ns['roomID']=74;pump()
    assert len([x for x in calls if x[0]=='hello'])==2
    state['supported']=0;before=len(calls);pump()
    assert len(calls)==before
    print('PASS room pet appearance: local/peer switch, removal, owner/room validation, ready view, cleanup, one hello, unsupported native')
finally:
    for name,value in saved.items():
        if value is None: delattr(builtins,name)
        else: setattr(builtins,name,value)
