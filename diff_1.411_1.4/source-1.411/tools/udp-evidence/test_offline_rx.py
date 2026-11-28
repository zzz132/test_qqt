"""Pure synthetic regression for offline_rx.py; no native/runtime claims.

All exported keys/types below come from the supplied ordinary reader source.
A08 normal fixtures use the verified channel::Name(Code::Ok) == "Ok".
Legacy unavailable-shape negatives retain SyntheticOpaqueStatus as opaque
input text; they do not assert that the native reader emits that status.
ReconcileAll is represented only by its real exported post-reconcile shape.
No operating-system call, client process, DLL or prior test is executed here.
"""
import copy
import contextlib
import hashlib
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from offline_rx import analyze,main,safe_path,Invalid
CHANNELS=('receive','registration','receive-progress')
RX='receive'
REG='registration'
RCP='receive-progress'
ADV='COUNTERS_ADVANCED'
HOLD='COUNTERS_UNCHANGED_OBSERVED'
INC='UNCHANGED_INCOMPLETE'
DWELL='STAGE_RESIDENCE_OBSERVED'
CHANGE='STAGE_CHANGE_OBSERVED'
LOST='TERMINAL_ARRIVAL_DETAILS_UNKNOWN'
EVENTS=dict(zip(CHANNELS,('socket_observation_read','socket_registration_read','receive_call_progress_read')))
OPAQUE_STATUS='SyntheticOpaqueStatus'
PID=42000
CREATED='134106600000000000'
def common(channel,event,tick,created=CREATED,pid=PID):
  row=dict(event=event,pid=pid,observerTickMs=tick,gameApplication='Unknown',networkActivity='Unknown')
  if channel!=RX:
    row['channel']=channel
  if created is not None:
    row['created']=created
  return row
def attached(channel,tick=990,created=CREATED,pid=PID):
  row=common(channel,'reader_attached',tick,created,pid)
  row.update(createdSupplied=True,durationMs=6000,pollMs=1000,maxAgeMs=15000,waitMs=10,transportHeaderBytes=96,processAccess='QUERY_LIMITED_INFORMATION|SYNCHRONIZE',mappingAccess='FILE_MAP_READ')
  if channel==RCP:
    row.update(schema='RCP1',payloadBytes=3248,callCapacity=24,payloadHeaderBytes=176)
  else:
    row.update(schema='AutoRSO2OrRSO1' if channel==REG else 'AutoRSV2OrRSV1',payloadBytes=None,maximumPayloadBytes=4096,socketCapacity=16,payloadHeaderBytes=96 if channel==REG else 64)
  return row
def api_row(name,count):
  row=dict(api=name,entered=count,succeeded=count,failed=0,lastEnterSerial=count,lastCompleteSerial=count)
  row.update(completedRequestLength=1024 if count else None,completedRequestFlags=0 if count else None,completedResult=32 if count else None,completedError=0 if count else None)
  return row
def receive_socket(count=2,generation=1,socket='4096',slot=0):
  return dict(slot=slot,socket=socket,generation=generation,active=True,metadataKnownMask=0,localPort=None,peerPort=None,socketType=None,metadataAgeMsAtSourceSample=None,apis=[api_row(n,count if n=='RecvFrom' else 0)for n in('RecvFrom','Recv','MfcRecvFrom','MfcRecv')],latestBeginSerial=count,latestBeginApi='RecvFrom' if count else None,latestBeginRequestLength=1024 if count else None,latestBeginRequestFlags=0 if count else None,rawSucceeded=count,rawFailed=0,rawLastSerial=count,rawLastResult=32 if count else None,rawLastError=0 if count else None,controlSeen=dict(QUR=0,QRV=0,QRC=0,QDP=0),controlConsumed=0,decompressed=0,rejected=0,type2Returned=count,failedClose=0)
def registration_call(serial=1):
  return dict(known=True,completionKnown=True,historyRetainedButUnusable=False,serial=serial,window='8192',message=32769,mask=1,threadId=7,source='TenQQt',enteredAt='190',completedAt='200',result=0,wsaError=0,win32Error=0,successfulCancellationCall=False,windowOwner=dict(fieldsAvailable=True,known=True,threadId=7,processId=PID,callerMatchesSampledOwnerThread=True,sampledAt='180',queryError=0,currentWindowOwner='Unknown',meaning='BeforeCallSampleOnly;NoWindowLifetimeOrDispatchProof;CrossThreadRegistrationCanBeValid'))
def registration_socket(count=1,generation=7,socket='4096',slot=0):
  return dict(slot=slot,socket=socket,observationGeneration=generation,retainedObservationRow=True,lifetimeKnown=True,successfulCloseObserved=False,observedLifetimeStartedAt='50',orderUnknown=False,incomplete=False,attempts=count,succeeded=count,failed=0,successfulCancellationCalls=0,failedClose=0,observedInFlight=0,lastAttempt=registration_call(count),lastObservedSuccessfulRegistration=registration_call(count),effectiveOperatingSystemRegistration='Unknown')
PHASES=('BeforeNative','BeforeCodec','BeforeMetadata','BeforeReceivePublication','BeforeRegistrationPublication')
UPDATES=dict(zip(PHASES,(5,7,9,11,13)))
def progress_call(phase='BeforeNative',call_id='1',scope='2',phase_tick=150):
  returned=phase!='BeforeNative'
  terminal=phase=='WrapperExitReached'
  lost=phase=='ExitResultUnknown'
  return dict(slot=0,scope=scope,callId=call_id,socket='4096',api=1,threadId=7,requestedLength=1024,requestedFlags=0,phase=phase,enteredTick='100',phaseTick=None if lost else str(phase_tick),exitTick=str(phase_tick)if terminal else None,observedActive=not terminal and(not lost),outcome=3 if lost else 1 if terminal else 0,nativeOrdinal=1,nativeStarted=1,nativeReturned=int(returned and(not lost)),lastNativeResult=32 if returned and(not lost)else None,lastNativeWinsock=0 if returned and(not lost)else None,lastNativeWin32=0 if returned and(not lost)else None,finalResult=32 if terminal else None,finalWinsock=0 if terminal else None,finalWin32=0 if terminal else None,operatingSystemPendingState='Unknown')
def read(channel,tick=1000,sequence=1,observation=1,count=2,generation=None,phase='BeforeNative',created=CREATED,pid=PID):
  row=common(channel,EVENTS[channel],tick+10,created,pid)
  row.update(observation=observation,status='Ok',win32Error=0,processAlive=True,stopped=False,transportSnapshotValid=True,sourceAgeMs=10,publicationAgeMs=8,sourceFresh=True,publicationFresh=True,sequence=str(sequence),sourceSampleTick=str(tick),publishedTick=str(tick+2),payloadValidation={RX:'ValidRSV1',REG:'ValidRSO2',RCP:'ValidRCP1'}[channel],sequenceState='New',isNewPublication=True,isNewSourceSample=True,scopeChanged=False,countersPresented=True,enabled=True,incomplete=False)
  if channel==RCP:
    call=progress_call(phase)
    row.update(scope='2',lossBits=512 if phase=='ExitResultUnknown' else 0,droppedContentionLowerBound=0,droppedFull='0',invalidInputs='0',staleOperations='0',lastCallId='1',acceptedBegins='1',normalExitBoundaries='1' if phase=='WrapperExitReached' else '0',unwinds='0',resets='1',retiredCompleted='0',resetInvalidatedActive='0',phaseUpdates=str(UPDATES.get(phase,15)),nativeStarted='1',nativeReturned=str(call['nativeReturned']),activeObserved=int(call['observedActive']),calls=[call],counterMeaning='PositiveObservedCumulativeFacts;IncompleteMayBeLowerBound;NotOSPending;NotFDREAD;NotNetworkDelta;NotGameApplication',exitMeaning='WrapperExitReachedIsNormalExitBoundary;NotProofRETOrCallerDispatch')
    row['incomplete']=bool(row['lossBits'])
  else:
    gen=generation if generation is not None else 7 if channel==REG else 1
    row.update(scope=1,reportedIncomplete=False,overflow=False,droppedContention=0,droppedFull=0,staleTokens=0,invalidInputs=0,lastCallSerial=count,lastSlotGeneration=gen,capacityTables=[],tableCounterMeaning='CumulativeWithinProducerTableLifetime;IndependentSamples;NotPendingPackets;NotNetworkActivity;NotGameApplication',tableClockMeaning='SampleTickBeforeTryLock;FirstFullTickBeforeMutationLock;NotExactMutationTime')
    if channel==RX:
      row.update(sockets=[receive_socket(count,gen)],counterMeaning='CumulativeWithinScopeAndSocketGeneration;IncompleteMayBeLowerBound;NotNetworkDelta;NotGameApplication')
    else:
      row.update(sockets=[registration_socket(count,gen)],coverageKnownMask=3,coverageInstalledMask=3,coverageRecordedAt='90',counterMeaning='ObservedOriginalCallHistoryWithinScopeAndIndependentObservationGeneration;IncompleteMayBeLowerBound;NotEffectiveOSState;NotGameApplication',coverageMeaning='OnlyTenQQtWS2AndPinnedMFCWSOCK32Imports;OtherModulesAndNotificationAPIsUnknown',registrationClockMeaning='CallEntryAndCompletionAreObservedBounds;SourceSampleTickPrecedesTryLock;CoverageMetadataIsIndependent',effectiveOperatingSystemRegistration='Unknown')
  return row
def unavailable(row,status='Win32Failure',stale=False,rejected=None):
  row=copy.deepcopy(row)
  channel=row.get('channel',RX)
  row.update(status=status,countersPresented=False)
  if stale:
    row.update(sourceFresh=False,publicationFresh=False,sourceAgeMs=16010,publicationAgeMs=16008,observerTickMs=int(row['sourceSampleTick'])+16010)
  elif rejected:
    row.update(payloadValidation=rejected,sequenceState='Rejected',isNewPublication=False,isNewSourceSample=False,scopeChanged=False,scope=None,enabled=None,incomplete=None)
  else:
    row.update(stopped=None,transportSnapshotValid=False,sequenceState='Unavailable',payloadValidation='Unavailable',isNewPublication=False,isNewSourceSample=False,scopeChanged=False)
    for key in('sourceAgeMs','publicationAgeMs','sourceFresh','publicationFresh','sequence','sourceSampleTick','publishedTick','scope','enabled','incomplete'):
      row[key]=None
  if channel==RCP:
    for key in('lossBits','droppedContentionLowerBound','droppedFull','invalidInputs','staleOperations','lastCallId','acceptedBegins','normalExitBoundaries','unwinds','resets','retiredCompleted','resetInvalidatedActive','phaseUpdates','nativeStarted','nativeReturned','activeObserved'):
      row.pop(key)
    row['calls']=[]
  else:
    for key in('droppedContention','droppedFull','staleTokens','invalidInputs','lastCallSerial','lastSlotGeneration','coverageKnownMask','coverageInstalledMask','coverageRecordedAt','coverageMeaning','registrationClockMeaning','effectiveOperatingSystemRegistration'):
      row.pop(key,None)
    row.update(sockets=[],capacityTables=[])
    if not stale:
      row.update(reportedIncomplete=None,overflow=None)
  return row
def capture(channel,rows,exit_code=None):
  created=rows[0]['created']if rows else CREATED
  pid=rows[0]['pid']if rows else PID
  ticks=[r['observerTickMs']for r in rows]or[1000]
  start=min(ticks)-20
  head=attached(channel,max(1,start),created,pid)
  done=common(channel,'reader_complete',max(ticks)+20,created,pid)
  presented=sum((r['countersPresented']for r in rows))
  done.update(elapsedMs=done['observerTickMs']-head['observerTickMs'],observations=len(rows),newPublications=sum((r['isNewPublication']for r in rows)),repeatedPublications=sum((r['sequenceState']=='Repeated' for r in rows)),presentedPublications=presented,exitCode=(0 if presented else 3)if exit_code is None else exit_code,processAlive=True)
  head['durationMs']=done['elapsedMs']if len(rows)>1 else 0
  return[head]+rows+[done]
class OfflineRxSynthetic(unittest.TestCase):
  def setUp(self):
    self.temp=tempfile.TemporaryDirectory(prefix='a07r1-synthetic-')
    self.addCleanup(self.temp.cleanup)
    self.base=Path(self.temp.name)
    self.ordinal=0
  def run_capture(self,captures,tails=None,limits=None):
    specs=[]
    before={}
    for channel,records in captures:
      self.ordinal+=1
      path=self.base/('case_%d.jsonl'%self.ordinal)
      data=b''.join(((json.dumps(r,ensure_ascii=False,separators=(',',':'))+'\n').encode('utf-8')for r in records))
      data+=(tails or{}).get(channel,b'')
      path.write_bytes(data)
      before[str(path)]=data
      specs.append((channel,path))
    result=analyze(specs,limits=limits)
    for path,data in before.items():
      self.assertEqual(Path(path).read_bytes(),data,'input was modified')
    self.assert_unknown(result)
    return(result,before)
  def assert_unknown(self,result):
    for field in('root_cause','game_application','os_pending'):
      self.assertEqual(result[field],'Unknown')
  def kinds(self,result,name):
    return[r['kind']for r in result['series'][name]]
  def one(self,channel,*rows,exit_code=None):
    return self.run_capture([(channel,capture(channel,list(rows),exit_code))])[0]
  def has_issue(self,result,code):
    self.assertIn(code,[i['code']for i in result['issues']])
  def test_01_advance(self):
    caps=[]
    for ch in CHANNELS:
      a=read(ch)
      b=read(ch,tick=2000,sequence=2,observation=2,count=3,phase='WrapperExitReached' if ch==RCP else 'BeforeNative')
      if ch==RCP:
        b['calls'][0].update(phaseTick='1950',exitTick='1950')
      caps.append((ch,capture(ch,[a,b])))
    result,data=self.run_capture(caps)
    self.assertEqual(result['missing_channels'],[])
    self.assertEqual(len(result['files']),3)
    for report,(_,raw)in zip(result['files'],data.items()):
      self.assertEqual(report['bytes'],len(raw))
      self.assertEqual(report['sha256'],hashlib.sha256(raw).hexdigest())
      self.assertEqual(report['valid_records'],4)
      self.assertEqual(report['invalid_records'],0)
      self.assertEqual(report['usable_samples'],2)
    self.assertIn(ADV,self.kinds(result,RX))
    self.assertIn(ADV,self.kinds(result,REG))
    self.assertIn(CHANGE,self.kinds(result,'progress'))
  def test_02_plateau(self):
    result=self.one(RX,read(RX),read(RX,tick=2000,sequence=2,observation=2))
    self.assertIn(HOLD,self.kinds(result,RX))
  def test_03_five_stages(self):
    for phase in PHASES:
      with self.subTest(phase=phase):
        a=read(RCP,phase=phase)
        b=read(RCP,tick=2000,sequence=2,observation=2,phase=phase)
        result=self.one(RCP,a,b)
        self.assertIn(DWELL,self.kinds(result,'progress'))
        intervals=[r for r in result['series']['progress']if r['kind']==DWELL]
        self.assertTrue(any((r['duration_ms']==1000 for r in intervals)))
        self.assertTrue(all((r['phase']==phase for r in intervals)))
  def test_04_fresh_no_work(self):
    caps=[(ch,capture(ch,[read(ch),read(ch,tick=2000,sequence=2,observation=2)]))for ch in CHANNELS]
    result,_=self.run_capture(caps)
    self.assertIn(HOLD,self.kinds(result,RX))
    self.assertIn(DWELL,self.kinds(result,'progress'))
  def test_05_no_rcp(self):
    result,_=self.run_capture([(ch,capture(ch,[read(ch)]))for ch in CHANNELS[:2]])
    self.assertIn(RCP,result['missing_channels'])
    self.assertEqual(result['series']['progress'],[])
  def test_06_created_mixed(self):
    a,b=(read(RX),read(RX,tick=2000,sequence=2,observation=2,created=str(int(CREATED)+1)))
    result=self.one(RX,a,b)
    self.has_issue(result,'IDENTITY_MISMATCH')
    self.assertNotIn(HOLD,self.kinds(result,RX))
  def test_07_generation(self):
    a,b=(read(RX),read(RX,tick=2000,sequence=2,observation=2,count=4,generation=2))
    result=self.one(RX,a,b)
    self.assertNotIn(ADV,self.kinds(result,RX))
  def test_08_generation_independent(self):
    caps=[(ch,capture(ch,[read(ch),read(ch,tick=2000,sequence=2,observation=2,count=3)]))for ch in CHANNELS[:2]]
    result,_=self.run_capture(caps)
    self.assertIn(ADV,self.kinds(result,RX))
    self.assertIn(ADV,self.kinds(result,REG))
  def test_09_stale(self):
    ch=RCP
    result=self.one(ch,unavailable(read(ch),stale=True,status=OPAQUE_STATUS))
    self.assertEqual(result['files'][0]['usable_samples'],0)
    self.assertEqual(result['series']['progress'],[])
  def test_10_diagnostic_failure(self):
    for ch in CHANNELS:
      with self.subTest(channel=ch):
        result=self.one(ch,unavailable(read(ch)),exit_code=4)
        self.assertEqual(result['files'][0]['usable_samples'],0)
        self.assertEqual(sum((len(v)for v in result['series'].values())),0)
  def test_11_busy_unavailable(self):
    ch=RCP
    row=unavailable(read(ch),status=OPAQUE_STATUS)
    row['stopped']=False
    result=self.one(ch,row)
    self.assertEqual(result['files'][0]['usable_samples'],0)
  def test_12_counter_wrap(self):
    a=read(RX)
    a['sockets'][0]['rawSucceeded']=4294967295
    b=read(RX,tick=2000,sequence=2,observation=2)
    result=self.one(RX,a,b)
    self.has_issue(result,'COUNTER_REGRESSION')
    self.assertNotIn(ADV,self.kinds(result,RX))
  def test_13_observer_backwards(self):
    a,b=(read(RX),read(RX,tick=2000,sequence=2,observation=2))
    b['observerTickMs']=900
    result=self.one(RX,a,b)
    self.has_issue(result,'TIME_REGRESSION')
    self.assertNotIn(HOLD,self.kinds(result,RX))
  def test_14_source_rejected(self):
    ch=RCP
    a=read(ch)
    b=unavailable(read(ch,tick=900,sequence=2,observation=2),rejected='ProgressSourceRegressed',status=OPAQUE_STATUS)
    b['observerTickMs']=2010
    result=self.one(ch,a,b,exit_code=4)
    self.assertEqual(result['files'][0]['usable_samples'],1)
    self.assertNotIn(DWELL,self.kinds(result,'progress'))
  def test_15_lost_terminal(self):
    ch=RCP
    a=read(ch)
    b=read(ch,tick=2000,sequence=2,observation=2,phase='ExitResultUnknown')
    b['droppedContentionLowerBound']=1
    b['lossBits']=513
    b['phaseUpdates']=str(int(a['phaseUpdates'])+1)
    result=self.one(ch,a,b)
    self.assertIn(LOST,self.kinds(result,'progress'))
  def test_16_duplicate_call(self):
    ch=RCP
    a=read(ch)
    a['calls'].append(copy.deepcopy(a['calls'][0]))
    a['calls'][1]['slot']=1
    a['activeObserved']=2
    result=self.one(ch,a)
    self.has_issue(result,'DUPLICATE_IDENTITY')
  def test_17_missing_identity(self):
    a=read(RX)
    rows=capture(RX,[a])
    del rows[1]['created']
    result,_=self.run_capture([(RX,rows)])
    self.assertGreater(result['files'][0]['missing_fields'],0)
    self.assertEqual(result['files'][0]['usable_samples'],0)
  def test_18_bad_json(self):
    result,_=self.run_capture([(RX,capture(RX,[read(RX)]))],tails={RX:b'{broken\n'})
    self.assertGreater(result['files'][0]['invalid_records'],0)
    self.assertEqual(result['status'],'UNKNOWN')
  def test_19_duplicate_key(self):
    result,_=self.run_capture([(RX,[])],tails={RX:b'{"event":"reader_attached","event":"reader_complete"}\n'})
    self.assertGreater(result['files'][0]['invalid_records'],0)
  def test_20_loss_plateau(self):
    a,b=(read(RX),read(RX,tick=2000,sequence=2,observation=2))
    for r in(a,b):
      r.update(incomplete=True,reportedIncomplete=True,droppedContention=1)
    result=self.one(RX,a,b)
    self.assertIn(INC,self.kinds(result,RX))
    self.assertNotIn(HOLD,self.kinds(result,RX))
  def test_21_no_complete(self):
    rows=capture(RX,[read(RX)])[:-1]
    result,_=self.run_capture([(RX,rows)])
    self.assertEqual(result['status'],'UNKNOWN')
    self.assertTrue(result['issues'])
  def test_22_repeated(self):
    ch=RCP
    a=read(ch)
    b=unavailable(read(ch,tick=1000,sequence=1,observation=2),stale=True,status=OPAQUE_STATUS)
    b.update(observerTickMs=2010,sourceAgeMs=1010,publicationAgeMs=1008,sourceFresh=True,publicationFresh=True,sequenceState='Repeated',isNewPublication=False,isNewSourceSample=False)
    result=self.one(ch,a,b)
    self.assertEqual(result['files'][0]['usable_samples'],1)
    self.assertNotIn(DWELL,self.kinds(result,'progress'))
  def test_23_scope_change(self):
    ch=RCP
    a,b=(read(ch),read(ch,tick=2000,sequence=2,observation=2))
    b.update(scope='3',scopeChanged=True,resets='2')
    b['calls'][0].update(scope='3',callId='2',enteredTick='1600',phaseTick='1700')
    b.update(lastCallId='2',acceptedBegins='2',resetInvalidatedActive='1',incomplete=True,lossBits=32)
    result=self.one(ch,a,b)
    self.assertNotIn(DWELL,self.kinds(result,'progress'))
  def test_24_tick_unknown(self):
    ch=RCP
    a,b=(read(ch),read(ch,tick=2000,sequence=2,observation=2))
    b.update(lossBits=64,incomplete=True)
    b['calls'][0]['phaseTick']='50'
    result=self.one(ch,a,b)
    self.assertNotIn(DWELL,self.kinds(result,'progress'))
  def test_25_migrated_slot(self):
    for ch in CHANNELS:
      with self.subTest(channel=ch):
        rows=[read(ch,tick=1000*n,sequence=n,observation=n) for n in(1,2,3)]
        for row in rows[1:]:row['calls' if ch==RCP else 'sockets'][0]['slot']=1
        result=self.one(ch,*rows)
        self.has_issue(result,'DUPLICATE_IDENTITY')
        self.assertFalse(result['series']['progress' if ch==RCP else ch])
  def test_26_receive_serial(self):
    for bad_row in(False,True):
      with self.subTest(row_above_header=bad_row):
        a,b=read(RX),read(RX,tick=2000,sequence=2,observation=2)
        a['lastCallSerial']=10
        b['lastCallSerial']=1 if bad_row else 9
        result=self.one(RX,a,b)
        self.has_issue(result,'BAD_SERIAL' if bad_row else 'COUNTER_REGRESSION')
        self.assertFalse(result['series'][RX])
  def test_27_rcp_header_regression(self):
    rows=[read(RCP,tick=1000*n,sequence=n,observation=n) for n in(1,2,3)]
    for row in rows[1:]:row['acceptedBegins']='0'
    result=self.one(RCP,*rows)
    self.has_issue(result,'COUNTER_REGRESSION')
    self.assertNotIn(DWELL,self.kinds(result,'progress'))
  def test_28_impossible_final(self):
    for outcome in(0,2,3):
      with self.subTest(outcome=outcome):
        a=read(RCP)
        r=a['calls'][0]
        r.update(outcome=outcome,observedActive=not outcome,finalResult=32,finalWinsock=0,finalWin32=0)
        if outcome:r.update(phase='Unwound' if outcome==2 else 'ExitResultUnknown',exitTick='150')
        a['activeObserved']=int(not outcome)
        result=self.one(RCP,a)
        self.assertGreater(result['files'][0]['invalid_records'],0)
        self.assertEqual(result['files'][0]['usable_samples'],0)
  def test_29_phase_tick_updated(self):
    rows=[read(RCP,tick=1000*n,sequence=n,observation=n) for n in(1,2,3)]
    for n,row in enumerate(rows):row['calls'][0]['phaseTick']=str(150+n*10)
    result=self.one(RCP,*rows)
    self.assertNotIn(DWELL,self.kinds(result,'progress'))
    changes=[r for r in result['series']['progress'] if r['kind']==CHANGE]
    self.assertEqual(len(changes),2)
    self.assertTrue(all(r['duration_ms']==1000 for r in changes))
  def test_30_input_limits(self):
    _,data=self.run_capture([(ch,capture(ch,[read(ch)])) for ch in CHANNELS[:2]])
    specs=list(zip(CHANNELS,data))
    values={'max_line_bytes':16,'max_file_bytes':len(next(iter(data.values())))-1,
            'max_total_bytes':max(map(len,data.values())),'max_records':1}
    for limit,value in values.items():
      with self.subTest(limit=limit):
        result=analyze(specs,limits={limit:value})
        self.assert_unknown(result)
        self.assertEqual(result['status'],'UNKNOWN')
        self.has_issue(result,{'max_line_bytes':'LINE_LIMIT','max_records':'RECORD_LIMIT'}.get(limit,'BYTE_LIMIT'))
    for path,raw in data.items():self.assertEqual(Path(path).read_bytes(),raw)
  def test_31_cli_explicit_output(self):
    _,data=self.run_capture([(ch,capture(ch,[read(ch)])) for ch in CHANNELS])
    args=[]
    for flag,path in zip(('--receive','--registration','--progress'),data):args.extend((flag,path))
    def invoke(tail):
      out,err=io.StringIO(),io.StringIO()
      with contextlib.redirect_stdout(out),contextlib.redirect_stderr(err):code=main(args+tail)
      return code,out.getvalue(),err.getvalue()
    code,stdout,stderr=invoke([])
    self.assertEqual(code,0)
    self.assert_unknown(json.loads(stdout))
    self.assertEqual(stderr,'')
    output=self.base/'explicit-new-summary.json'
    code,stdout,stderr=invoke(['--output',str(output)])
    self.assertEqual(code,0)
    self.assert_unknown(json.loads(output.read_text()))
    saved=output.read_bytes()
    for path in(str(output),next(iter(data))):
      code,stdout,stderr=invoke(['--output',path])
      self.assertEqual(code,2)
      self.assertIn('OUTPUT_NOT_CREATED',stderr)
    for tail in([args[0],args[1]],['--output',str(output),'--output',str(output)]):
      with self.assertRaises(SystemExit) as failure:
        with contextlib.redirect_stdout(io.StringIO()),contextlib.redirect_stderr(io.StringIO()):main(args+tail)
      self.assertEqual(failure.exception.code,2)
    self.assertEqual(output.read_bytes(),saved)
    for path,raw in data.items():self.assertEqual(Path(path).read_bytes(),raw)
  def test_32_terminal_identity(self):
    for revive in(False,True):
      with self.subTest(revive=revive):
        rows=[read(RCP,tick=1000*n,sequence=n,observation=n,phase='WrapperExitReached') for n in(1,2,3)]
        for n,row in enumerate(rows[1:],1):
          r=row['calls'][0]
          if revive:
            r.update(observedActive=True,outcome=0,phase='BeforeNative',phaseTick='500',exitTick=None,
                     finalResult=None,finalWinsock=None,finalWin32=None)
            row['activeObserved']=1
            row['phaseUpdates']=str(int(rows[0]['phaseUpdates'])+1)
          else:r['finalResult']=32+n
        result=self.one(RCP,*rows)
        self.has_issue(result,'TERMINAL_MUTATION')
        self.assertEqual(result['series']['progress'],[])
  def test_33_explicit_regular_jsonl(self):
    if os.name=='posix':
      for path in('/proc/not-a-process.jsonl','/sys/not-a-source.jsonl','/dev/not-a-device.jsonl'):
        with self.assertRaises(Invalid):safe_path(path)
    for path in(r'\\server\share\case.jsonl',r'\\.\NUL',r'\\?\C:\case.jsonl',
                r'C:\case.jsonl:stream','file:///C:/case.jsonl','https://example.invalid/case.jsonl'):
      with self.assertRaises(Invalid):safe_path(path)
    path=self.base/'ordinary.txt'
    path.write_text('{}\n')
    before=path.read_bytes()
    result=analyze([(RX,path)])
    self.has_issue(result,'EXPECTED_JSONL_FILE')
    self.assertEqual(path.read_bytes(),before)
if __name__=='__main__':
  unittest.main(verbosity=2)
