#!/usr/bin/env python3
"""RX-EVIDENCE-A07-R1: explicit-file, standard-library, offline observations only.
Python >=3.8. Does not reproduce a native reader or establish incident causation.
Presentation requires status Ok per channel::Result::ok() and Name(Code).
Exported validation, presentation and freshness remain mandatory gates.
"""
import argparse
import hashlib
import json
import os
import re
import stat
import sys

U32= (1<<32) -1
U64= (1<<64) -1
APIS= ('RecvFrom','Recv','MfcRecvFrom','MfcRecv')
PHASES= ('Unknown HookEntered BeforeGeneration AfterGeneration BeforePoll AfterPoll '
     'BeforeNative AfterNative BeforeCodec AfterCodec BeforeMetadata AfterMetadata '
     'BeforeReceivePublication AfterReceivePublication BeforeRegistrationPublication '
     'AfterRegistrationPublication WrapperExitReached Unwound ExitResultUnknown').split()
CHANNELS= ('receive','registration','receive-progress')
EVENTS=dict(zip(CHANNELS, ('socket_observation_read','socket_registration_read',
              'receive_call_progress_read')))
RCP_COUNTERS= ('droppedFull invalidInputs staleOperations lastCallId acceptedBegins '
        'normalExitBoundaries unwinds resets retiredCompleted resetInvalidatedActive '
        'phaseUpdates nativeStarted nativeReturned').split()
RX_COUNTERS= ('rawSucceeded rawFailed controlConsumed decompressed rejected '
       'type2Returned failedClose').split()
REG_COUNTERS= ('attempts succeeded failed successfulCancellationCalls failedClose').split()
LIMITS=dict(max_files=3,max_line_bytes=131072,max_file_bytes=8388608,
       max_total_bytes=25165824,max_records=20000,max_series=600,max_issues=200)


class Invalid(ValueError):
  def __init__(self,code,detail):
    super().__init__(detail)
    self.code,self.detail=code,detail


def fail(code,detail):
  raise Invalid(code,detail)


def field(obj,name,kind,nullable=False):
  if name not in obj:
    fail('MISSING_FIELD',name)
  x=obj[name]
  if x is None and nullable:
    return None
  ok=False
  if kind=='bool':
    ok=type(x)is bool
  elif kind in('u32','u64','i32'):
    lo,hi= (-(1<<31), (1<<31) -1)if kind=='i32'else(0,U32 if kind=='u32'else U64)
    ok=type(x)is int and lo<=x<=hi
  elif kind=='id':
    ok=type(x)is str and bool(re.fullmatch('0|[1-9][0-9]{0,19}',x))and int(x) <=U64
  elif kind=='str':
    ok=type(x)is str and len(x) <=2048
  elif kind=='list':
    ok=type(x)is list
  elif kind=='dict':
    ok=type(x)is dict
  if not ok:
    fail('BAD_FIELD_TYPE',name+':'+kind)
  return x


def fields(obj,names,kind,nullable=False):
  for name in names.split()if isinstance(names,str)else names:
    field(obj,name,kind,nullable)


def distinct(rows,keys,capacity):
  if len(rows) >capacity:
    fail('CAPACITY_EXCEEDED','exported rows')
  for key in keys:
    values= [r[key]for r in rows]
    if len(values) !=len(set(values)):
      fail('DUPLICATE_IDENTITY',key)


def object_pairs(pairs):
  d= {}
  for k,v in pairs:
    if k in d:
      fail('DUPLICATE_JSON_KEY',k)
    d[k] =v
  return d


def bounded_tree(x,depth=0):
  if depth>16:
    fail('JSON_DEPTH_LIMIT','nesting')
  if isinstance(x,float):
    fail('NON_READER_NUMBER','floating point')
  if isinstance(x,dict):
    for v in x.values():
      bounded_tree(v,depth+1)
  elif isinstance(x,list):
    for v in x:
      bounded_tree(v,depth+1)


def common(d,channel):
  if type(d)is not dict:
    fail('BAD_RECORD','object required')
  fields(d,'event','str')
  fields(d,'pid','u32')
  fields(d,'observerTickMs','u64')
  for k in('gameApplication','networkActivity'):
    if field(d,k,'str') !='Unknown':
      fail('NON_READER_ASSERTION',k)
  if channel=='receive':
    if 'channel'in d:
      fail('CHANNEL_MISMATCH','default receive has no channel field in this reader')
  elif field(d,'channel','str') !=channel:
    fail('CHANNEL_MISMATCH',channel)


def receive_row(r):
  fields(r,'slot generation metadataKnownMask latestBeginSerial rawLastSerial','u32')
  fields(r,'socket','id')
  fields(r,'active','bool')
  fields(r,'localPort peerPort metadataAgeMsAtSourceSample','u32',True)
  fields(r,'socketType latestBeginRequestLength latestBeginRequestFlags rawLastResult rawLastError','i32',True)
  field(r,'latestBeginApi','str',True)
  if r['slot'] >=16 or not r['generation']:
    fail('BAD_SOCKET_IDENTITY','slot/generation')
  for k in('localPort','peerPort'):
    if r[k]is not None and r[k] >65535:
      fail('BAD_PORT',k)
  if r['metadataKnownMask'] ==0 and any(r[k]is not None for k in('localPort','peerPort','socketType')):
    fail('BAD_METADATA','knownMask=0 with known value')
  fields(r,RX_COUNTERS,'u32')
  controls=field(r,'controlSeen','dict')
  fields(controls,'QUR QRV QRC QDP','u32')
  apis=field(r,'apis','list')
  if len(apis) !=4:
    fail('BAD_API_ARRAY','four API rows required')
  for a,name in zip(apis,APIS):
    if field(a,'api','str') !=name:
      fail('BAD_API_ARRAY','actual reader order')
    fields(a,'entered succeeded failed lastEnterSerial lastCompleteSerial','u32')
    fields(a,'completedRequestLength completedRequestFlags completedResult completedError','i32',True)
    completion= ('completedRequestLength','completedRequestFlags','completedResult','completedError')
    if bool(a['lastCompleteSerial']) !=all(a[k]is not None for k in completion):
      fail('BAD_COMPLETION_SHAPE',name)
    if not a['lastCompleteSerial']and any(a[k]is not None for k in completion):
      fail('BAD_COMPLETION_SHAPE',name)
  if bool(r['rawLastSerial']) != (r['rawLastResult']is not None and r['rawLastError']is not None):
    fail('BAD_COMPLETION_SHAPE','raw')
  if r['latestBeginSerial']:
    if r['latestBeginApi']not in APIS or r['latestBeginRequestLength']is None or r['latestBeginRequestFlags']is None:
      fail('BAD_BEGIN_SHAPE','latestBegin')
  elif any(r[k]is not None for k in('latestBeginApi','latestBeginRequestLength','latestBeginRequestFlags')):
    fail('BAD_BEGIN_SHAPE','latestBegin')


def capacity_tables(d):
  tables=field(d,'capacityTables','list')
  if d['payloadValidation'] =='ValidRSV2':
    if[t.get('table')for t in tables] != ['QURTransportHistory','SocketGenerations']:
      fail('BAD_CAPACITY_TABLES','two independent named tables')
  elif tables:
    fail('BAD_CAPACITY_TABLES','only RSV2 presents tables')
  for t in tables:
    fields(t,'table','str')
    fields(t,'known countsUsable','bool')
    fields(t,'flags','u32')
    fields(t,'sampledAt firstFullAt','id',True)
    fields(t,'capacity sampleToPublicationMs sampleAgeMs occupancy peak releasedSlots capacityRefusals logicalAdmissionsSinceConstruction','u64',True)
    fields(t,'fresh firstFullSeen','bool',True)
    if t['countsUsable']:
      if not t['known']or t['fresh']is not True:
        fail('BAD_CAPACITY_TABLES','unusable counts claimed')
      if any(t[k]is None for k in('occupancy','capacity','peak','releasedSlots','capacityRefusals')):
        fail('BAD_CAPACITY_TABLES','missing presented count')
      if t['occupancy'] >t['peak']or t['peak'] >t['capacity']:
        fail('BAD_CAPACITY_TABLES','occupancy/peak/capacity')
    # Numeric flag definitions are outside the allowed inputs; no bit guesses.


def registration_call(c,legacy,published):
  fields(c,'known completionKnown historyRetainedButUnusable','bool')
  fields(c,'serial message threadId win32Error','u32',True)
  fields(c,'mask result wsaError','i32',True)
  fields(c,'window enteredAt completedAt','id',True)
  fields(c,'source','str',True)
  fields(c,'successfulCancellationCall','bool',True)
  owner=field(c,'windowOwner','dict')
  fields(owner,'fieldsAvailable known','bool')
  fields(owner,'threadId processId queryError','u32',True)
  fields(owner,'callerMatchesSampledOwnerThread','bool',True)
  fields(owner,'sampledAt','id',True)
  fields(owner,'meaning','str')
  if field(owner,'currentWindowOwner','str') !='Unknown'or owner['fieldsAvailable'] ==legacy:
    fail('BAD_OWNER_SHAPE','legacy/Unknown')
  entry= ('serial','window','message','mask','threadId','source','enteredAt')
  end= ('completedAt','result','wsaError','win32Error','successfulCancellationCall')
  if c['known']:
    if any(c[k]is None for k in entry)or not c['serial']:
      fail('BAD_REGISTRATION_HISTORY','missing known entry')
    if c['source']not in('Unknown','TenQQt','MFC','WS2_32','WSOCK32','Other'):
      fail('BAD_REGISTRATION_HISTORY','source')
  elif c['completionKnown']or any(c[k]is not None for k in entry):
    fail('BAD_REGISTRATION_HISTORY','unknown entry has facts')
  if c['completionKnown']:
    if any(c[k]is None for k in end)or int(c['completedAt']) <int(c['enteredAt']):
      fail('BAD_REGISTRATION_HISTORY','completion')
    if c['successfulCancellationCall'] != (c['result'] ==0 and c['mask'] ==0):
      fail('BAD_REGISTRATION_HISTORY','cancellation')
  elif any(c[k]is not None for k in end):
    fail('BAD_REGISTRATION_HISTORY','unknown completion has facts')
  if owner['known']:
    if legacy or not c['known']or not owner['threadId']or not owner['processId']or owner['queryError'] !=0:
      fail('BAD_OWNER_SHAPE','known owner')
    if owner['callerMatchesSampledOwnerThread'] != (owner['threadId'] ==c['threadId']):
      fail('BAD_OWNER_SHAPE','caller match')
  elif any(owner[k]is not None for k in('threadId','processId','callerMatchesSampledOwnerThread')):
    fail('BAD_OWNER_SHAPE','unknown owner has identity')
  for k in('enteredAt','completedAt'):
    if c[k]is not None and int(c[k]) >published:
      fail('TIME_REGRESSION','registration later than publication')
  if owner['sampledAt']is not None:
    if not c['known']or int(owner['sampledAt']) >int(c['enteredAt']):
      fail('TIME_REGRESSION','owner sample later than entry')


def registration_row(r,d):
  fields(r,'slot observationGeneration observedInFlight','u32')
  fields(r,REG_COUNTERS,'u32')
  fields(r,'socket','id')
  fields(r,'retainedObservationRow lifetimeKnown successfulCloseObserved orderUnknown incomplete','bool')
  fields(r,'observedLifetimeStartedAt','id',True)
  if r['slot'] >=16 or not r['observationGeneration']:
    fail('BAD_SOCKET_IDENTITY','registration slot/generation')
  if r['lifetimeKnown'] != (r['observedLifetimeStartedAt']is not None):
    fail('BAD_LIFETIME','historical creation')
  if r['observedLifetimeStartedAt']is not None and int(r['observedLifetimeStartedAt']) >int(d['publishedTick']):
    fail('TIME_REGRESSION','lifetime later than publication')
  if r['retainedObservationRow']and r['successfulCloseObserved']:
    fail('BAD_LIFETIME','retained row claims successful close')
  if field(r,'effectiveOperatingSystemRegistration','str') !='Unknown':
    fail('NON_READER_ASSERTION','OS registration')
  for key in('lastAttempt','lastObservedSuccessfulRegistration'):
    registration_call(field(r,key,'dict'),d['payloadValidation'] =='ValidRSO1',int(d['publishedTick']))
    if r[key]['serial']is not None and r[key]['serial'] >d['lastCallSerial']:
      fail('BAD_SERIAL','registration call > header')
  success=r['lastObservedSuccessfulRegistration']
  if success['known']and(not success['completionKnown']or success['result'] !=0 or r['orderUnknown']or r['incomplete']):
    fail('BAD_REGISTRATION_HISTORY','unusable successful history')
  if d['incomplete']and(r['lifetimeKnown']or r['lastAttempt']['known']or success['known']):
    fail('BAD_REGISTRATION_HISTORY','global loss invalidates Known')
  if not d['overflow']and(r['succeeded'] +r['failed'] >r['attempts']or r['successfulCancellationCalls'] >r['succeeded']):
    fail('BAD_REGISTRATION_HISTORY','counter bounds')


def progress_row(r,d):
  fields(r,'slot api threadId outcome nativeOrdinal nativeStarted nativeReturned','u32')
  fields(r,'scope callId socket enteredTick','id')
  fields(r,'phaseTick exitTick','id',True)
  fields(r,'requestedLength requestedFlags lastNativeResult lastNativeWinsock finalResult finalWinsock','i32',True)
  fields(r,'lastNativeWin32 finalWin32','u32',True)
  fields(r,'observedActive','bool')
  if field(r,'phase','str')not in PHASES[1:]:
    fail('BAD_PHASE','actual exported phase name')
  if field(r,'operatingSystemPendingState','str') !='Unknown':
    fail('NON_READER_ASSERTION','OS pending')
  if r['slot'] >=24 or r['api']not in(1,2,3,4)or not r['threadId']or int(r['callId']) ==0 or r['scope'] !=d['scope']:
    fail('BAD_CALL_IDENTITY','slot/api/scope/id')
  if r['requestedLength']is None or r['requestedFlags']is None:
    fail('BAD_FIELD_TYPE','requested parameters')
  if r['outcome']not in(0,1,2,3):
    fail('BAD_OUTCOME','outcome')
  for prefix in('lastNative','final'):
    keys= (prefix+'Result',prefix+ ('Winsock'if prefix=='lastNative'else 'Winsock'),prefix+'Win32')
    if any(r[k]is None for k in keys)and not all(r[k]is None for k in keys):
      fail('BAD_RESULT_SHAPE',prefix)
  if r['observedActive']:
    if r['outcome']or r['exitTick']is not None or r['finalResult']is not None or r['phase']in PHASES[16:]:
      fail('BAD_TERMINAL_SHAPE','active call')
  else:
    if r['outcome'] ==0 or r['phase'] !=PHASES[15+r['outcome']]:
      fail('BAD_TERMINAL_SHAPE','terminal phase')
    if r['outcome'] ==1 and r['finalResult']is None:
      fail('BAD_TERMINAL_SHAPE','normal boundary lacks result')
    if r['outcome']in(2,3)and r['finalResult']is not None:
      fail('BAD_TERMINAL_SHAPE','unknown/unwound outcome carries final result')
  if int(r['enteredTick']) ==0:
    fail('BAD_CALL_TIMESTAMP','zero entry')
  lost= (d['lossBits'] &512 and not r['observedActive']and r['outcome'] ==3 and
      r['phaseTick']is None and r['exitTick']is None and r['finalResult']is None)
  if r['phaseTick']is None and not lost:
    fail('BAD_TERMINAL_SHAPE','missing phaseTick requires lost-end exception')
  for k in('enteredTick','phaseTick','exitTick'):
    if r[k]is not None and int(r[k]) >int(d['publishedTick']):
      fail('TIME_REGRESSION','call later than publication')
  if not d['lossBits'] &64:
    for k in('phaseTick','exitTick'):
      if r[k]is not None and int(r[k]) <int(r['enteredTick']):
        fail('TIME_REGRESSION','call before entry')


def read_record(d,channel):
  fields(d,'created','id')
  fields(d,'observation win32Error','u32')
  fields(d,'status payloadValidation sequenceState counterMeaning','str')
  fields(d,'processAlive stopped','bool',True)
  fields(d,'transportSnapshotValid isNewPublication isNewSourceSample scopeChanged countersPresented','bool')
  fields(d,'sourceFresh publicationFresh enabled incomplete','bool',True)
  fields(d,'sourceAgeMs publicationAgeMs','u64',True)
  fields(d,'sequence sourceSampleTick publishedTick','id',True)
  field(d,'scope','id'if channel=='receive-progress'else 'u32',True)
  if not d['pid']or not int(d['created'])or not d['observation']:
    fail('BAD_PROCESS_IDENTITY','pid/created/observation')
  rows=field(d,'calls'if channel=='receive-progress'else 'sockets','list')
  if channel!='receive-progress':
    fields(d,'reportedIncomplete overflow','bool',True)
    fields(d,'tableCounterMeaning tableClockMeaning','str')
    field(d,'capacityTables','list')
  else:
    fields(d,'exitMeaning','str')
  if d['transportSnapshotValid']:
    if any(d[k]is None for k in('sequence','sourceSampleTick','publishedTick','sourceAgeMs','publicationAgeMs','sourceFresh','publicationFresh')):
      fail('BAD_TRANSPORT_SHAPE','valid transport lacks fields')
    if int(d['sourceSampleTick']) >int(d['publishedTick'])or int(d['publishedTick']) >d['observerTickMs']:
      fail('TIME_REGRESSION','source <= publication <= observer')
  elif any(d[k]is not None for k in('sequence','sourceSampleTick','publishedTick','sourceAgeMs','publicationAgeMs','sourceFresh','publicationFresh')):
    fail('BAD_TRANSPORT_SHAPE','invalid transport carries times')
  if not d['countersPresented']:
    if rows or(channel!='receive-progress'and d['capacityTables']):
      fail('BAD_PRESENTATION_SHAPE','unusable sample presents rows')
    return False
  if d['status'] !='Ok':
    fail('BAD_PRESENTATION_GATE','status must be Ok')
  validations= {'receive': ('ValidRSV1','ValidRSV2'),'registration': ('ValidRSO1','ValidRSO2'),
         'receive-progress': ('ValidRCP1',)}
  if not all(d[k]is True for k in('transportSnapshotValid','sourceFresh','publicationFresh','processAlive','enabled','isNewPublication')):
    fail('BAD_PRESENTATION_GATE','fresh/alive/enabled/publication')
  if d['stopped']is not False or d['payloadValidation']not in validations[channel]or d['sequenceState'] !='New'or d['scope']is None or int(d['scope']) ==0 or d['incomplete']is None:
    fail('BAD_PRESENTATION_GATE','payload/sequence/scope')
  if channel=='receive-progress':
    fields(d,'lossBits droppedContentionLowerBound activeObserved','u32')
    fields(d,RCP_COUNTERS,'id')
    if d['lossBits'] & ~1023:
      fail('UNKNOWN_LOSS_BITS','RCP1')
    expected=bool(d['lossBits']or d['droppedContentionLowerBound']or int(d['droppedFull'])or int(d['invalidInputs'])or int(d['resetInvalidatedActive']))
    if d['incomplete'] !=expected:
      fail('BAD_LOSS_SHAPE','RCP incomplete')
    for r in rows:
      progress_row(r,d)
    distinct(rows, ('slot','callId'),24)
    if d['activeObserved'] !=sum(r['observedActive']for r in rows):
      fail('BAD_ACTIVE_COUNT','RCP rows')
    if any(int(r['callId']) >int(d['lastCallId'])for r in rows):
      fail('BAD_CALL_IDENTITY','callId > lastCallId')
  else:
    fields(d,'droppedContention droppedFull staleTokens invalidInputs lastCallSerial lastSlotGeneration','u32')
    expected=bool(d['reportedIncomplete']or d['overflow']or d['droppedContention']or d['droppedFull']or d['staleTokens']or d['invalidInputs'])
    if d['incomplete'] !=expected:
      fail('BAD_LOSS_SHAPE','receive/registration incomplete')
    for r in rows:
      receive_row(r)if channel=='receive'else registration_row(r,d)
      if channel=='receive':
        serials= [r['latestBeginSerial'],r['rawLastSerial']]
        serials+= [a[k]for a in r['apis']for k in('lastEnterSerial','lastCompleteSerial')]
        if any(n>d['lastCallSerial']for n in serials):
          fail('BAD_SERIAL','receive row serial > header')
    generation='generation'if channel=='receive'else 'observationGeneration'
    distinct(rows, ('slot',generation),16)
    if len({(r['socket'],r[generation])for r in rows}) !=len(rows):
      fail('DUPLICATE_IDENTITY','socket/generation')
    if any(r[generation] >d['lastSlotGeneration']for r in rows):
      fail('BAD_SOCKET_IDENTITY','generation > lastSlotGeneration')
    capacity_tables(d)
    if channel=='registration':
      fields(d,'coverageKnownMask coverageInstalledMask','u32')
      fields(d,'coverageRecordedAt','id')
      fields(d,'coverageMeaning registrationClockMeaning','str')
      if field(d,'effectiveOperatingSystemRegistration','str') !='Unknown':
        fail('NON_READER_ASSERTION','effective registration')
      if d['coverageKnownMask'] & ~3 or d['coverageInstalledMask'] & ~d['coverageKnownMask']:
        fail('BAD_COVERAGE','only two observed import coverage bits')
      if int(d['coverageRecordedAt']) >int(d['publishedTick']):
        fail('TIME_REGRESSION','coverage later than publication')
  return True


def envelope(d,channel):
  common(d,channel)
  event=d['event']
  if event==EVENTS[channel]:
    return 'sample',read_record(d,channel)
  if event=='reader_attached':
    fields(d,'created','id')
    fields(d,'createdSupplied','bool')
    fields(d,'durationMs pollMs maxAgeMs waitMs payloadHeaderBytes transportHeaderBytes','u64')
    fields(d,'schema processAccess mappingAccess','str')
    if channel=='receive-progress':
      fields(d,'payloadBytes callCapacity','u32')
      if(d['schema'],d['payloadBytes'],d['callCapacity'],d['payloadHeaderBytes']) != ('RCP1',3248,24,176):
        fail('UNSUPPORTED_ABI','RCP attachment')
    else:
      fields(d,'payloadBytes','u32',True)
      fields(d,'maximumPayloadBytes socketCapacity','u32')
      expected='AutoRSV2OrRSV1'if channel=='receive'else 'AutoRSO2OrRSO1'
      header=64 if channel=='receive'else 96
      if d['schema'] !=expected or d['payloadBytes']is not None or d['maximumPayloadBytes'] !=4096 or d['socketCapacity'] !=16 or d['payloadHeaderBytes'] !=header:
        fail('UNSUPPORTED_ABI','receive/registration attachment')
    if not d['pid']or not int(d['created'])or d['transportHeaderBytes'] !=96 or not 1<=d['maxAgeMs'] <=60000:
      fail('BAD_ATTACHMENT','identity/ABI/age')
    return 'attached',False
  if event=='reader_complete':
    fields(d,'created','id')
    fields(d,'elapsedMs observations newPublications repeatedPublications presentedPublications exitCode','u64')
    fields(d,'processAlive','bool',True)
    return 'complete',False
  errors= ('arguments_rejected','process_pin_failed','identity_failed','identity_rejected',
       'image_failed','image_rejected','reader_open_failed',
       'reader_legacy_open_failed','process_wait_failed')
  if event in errors:
    fields(d,'status','str')
    fields(d,'win32Error','u32')
    fields(d,'readerOpenStage','str',True)
    fields(d,'processAlive stopped','bool',True)
    if field(d,'countersPresented','bool')or field(d,'calls'if channel=='receive-progress'else 'sockets','list'):
      fail('BAD_ERROR_SHAPE','diagnostic contains presented facts')
    if 'created'in d:
      fail('BAD_ERROR_SHAPE','Error() does not export created')
    return 'diagnostic',False
  fail('UNKNOWN_EVENT',event)


def vector(row,channel):
  if channel=='receive':
    v= {k:row[k]for k in RX_COUNTERS}
    v.update({'controlSeen.'+k:n for k,n in row['controlSeen'].items()})
    for a in row['apis']:
      v.update({a['api'] +'.'+k:a[k]for k in('entered','succeeded','failed')})
    return v
  if channel=='registration':
    return{k:row[k]for k in REG_COUNTERS}
  return{k:int(row[k])for k in RCP_COUNTERS}


def stage_group(phase):
  for token,name in(('Native','native'), ('Codec','codec'), ('Metadata','metadata'),
            ('ReceivePublication','receive_publication_tail'),
            ('RegistrationPublication','registration_publication_tail'),
            ('Generation','generation'), ('Poll','poll')):
    if token in phase:
      return name
  return 'terminal'if phase in PHASES[16:]else 'entry'


def safe_path(path):
  s=os.fspath(path)
  if not isinstance(s,str)or not s or '\x00'in s or '://'in s or s.startswith(('\\\\','//')):
    fail('NONLOCAL_PATH','explicit local regular file required')
  # A Windows alternate data stream is not a standalone JSONL file.
  if ':'in s[2:]or(':'in s and not re.match('^[A-Za-z]:[\\\\/]',s)):
    fail('NONLOCAL_PATH','device/stream/URI')
  path=os.path.abspath(s)
  if path.replace('\\','/').startswith(('/proc/','/sys/','/dev/')):
    fail('NONLOCAL_PATH','process/kernel/device virtual paths are excluded')
  return path


def analyze(specs,limits=None):
  cap=dict(LIMITS)
  for k,v in(limits or{}).items():
    if k not in cap or type(v)is not int or not 1<=v<=cap[k]:
      raise ValueError('limits may only lower positive hard caps')
    cap[k] =v
  out=dict(schema='qqt.offline_rx.summary.v1',status='OBSERVATIONS_ONLY',
       root_cause='Unknown',game_application='Unknown',os_pending='Unknown',
       network_activity='Unknown',strong_conclusion=False,limits=cap,
       files=[],missing_channels=[],issues=[],issues_total=0,issues_omitted=0,
       series=dict(receive=[],registration=[],progress=[],progress_totals=[]),
       series_omitted=0,comparison_basis='Adjacent compatible new source samples within one explicit file only')
  def issue(fi,line,code,detail):
    out['status'] ='UNKNOWN'
    out['issues_total'] +=1
    if len(out['issues']) <cap['max_issues']:
      out['issues'].append(dict(file=fi,line=line,code=code,detail=detail))
    else:
      out['issues_omitted'] +=1
  windows= {}
  def emit(bucket,item):
    identity_key=json.dumps(item['identity'],sort_keys=True)
    key= (bucket,item['file'],identity_key,item['kind'],item.get('phase'),item.get('complete'))
    old=windows.get(key)
    if old is not None and old['last_line'] ==item['first_line']and old.get('phase_tick') ==item.get('phase_tick'):
      old['last_line'],old['end_observer_tick'],old['end_source_tick'] =item['last_line'],item['end_observer_tick'],item['end_source_tick']
      old['duration_ms'] =old['end_observer_tick'] -old['start_observer_tick']
      old['source_span_ms'] =int(old['end_source_tick']) -int(old['start_source_tick'])
      old['samples'] +=1
      for k,n in item.get('deltas', {}).items():
        old['deltas'][k] =old['deltas'].get(k,0) +n
      changing_end_fields= ('active_at_end','local_port','metadata_age_ms_at_source',
        'order_unknown','lifetime_known','last_successful_history','observed_active',
        'outcome','terminal_tick','final_result','last_native_result')
      for k in changing_end_fields:
        if k in item:
          old[k] =item[k]
      return
    if sum(len(x)for x in out['series'].values()) >=cap['max_series']:
      out['series_omitted'] +=1
      if out['series_omitted'] ==1:
        issue(item['file'],item['last_line'],'REPORT_LIMIT','series cap; omitted count retained')
      return
    out['series'][bucket].append(item)
    windows[key] =item

  def base(fi,a,b,identity,kind):
    return dict(file=fi,identity=identity,kind=kind,first_line=a['_line'],last_line=b['_line'],
          samples=2,start_observer_tick=a['observerTickMs'],end_observer_tick=b['observerTickMs'],
          start_source_tick=a['sourceSampleTick'],end_source_tick=b['sourceSampleTick'],
          duration_ms=b['observerTickMs'] -a['observerTickMs'],
          source_span_ms=int(b['sourceSampleTick']) -int(a['sourceSampleTick']),
          duration_basis='Matching published observations; not uninterrupted execution time',
          complete=not(a['incomplete']or b['incomplete']))

  def delta(fi,line,va,vb):
    if any(vb[k] <va[k]for k in va):
      issue(fi,line,'COUNTER_REGRESSION','reset/wrap/identity ambiguity; no modulo repair')
      return None
    if any(n in(U32,U64)for n in list(va.values()) +list(vb.values())):
      issue(fi,line,'COUNTER_SATURATION','no exact delta at saturation')
      return None
    return{k:vb[k] -va[k]for k in va}

  def compare(fi,channel,a,b):
    # Only this pair's new events are staged (at most 24 calls plus totals).
    # Existing windows are untouched until every applicable row validates.
    pending=[]
    if a['scope'] !=b['scope']:
      issue(fi,b['_line'],'SCOPE_CHANGE','separate observer scopes; no cross-scope delta')
      return
    if int(b['sourceSampleTick']) <=int(a['sourceSampleTick'])or int(b['publishedTick']) <=int(a['publishedTick']):
      issue(fi,b['_line'],'TIME_REGRESSION','source/publication not advancing')
      return False
    ident=dict(pid=b['pid'],created=b['created'],scope=b['scope'])
    if channel=='receive-progress':
      dv=delta(fi,b['_line'],vector(a,channel),vector(b,channel))
      if dv is None:
        return False
      if dv is not None:
        kind='COUNTERS_ADVANCED'if any(dv.values())else('UNCHANGED_INCOMPLETE'if a['incomplete']or b['incomplete']else 'COUNTERS_UNCHANGED_OBSERVED')
        item=base(fi,a,b,ident,kind)
        item.update(deltas=dv,meaning='Core-lifetime observed cumulative changes; not a sender/receiver or game-application count')
        pending.append(('progress_totals',item))
      old= {r['callId']:r for r in a['calls']}
      for r in b['calls']:
        if r['callId']not in old:
          continue
        p=old[r['callId']]
        immutable= ('slot','scope','socket','api','threadId','requestedLength','requestedFlags','enteredTick')
        if any(p[k] !=r[k]for k in immutable):
          issue(fi,b['_line'],'DUPLICATE_IDENTITY','callId reused with conflicting parameters')
          return False
        if not p['observedActive']and p!=r:
          issue(fi,b['_line'],'TERMINAL_MUTATION','terminal call cannot mutate or become active with the same identity')
          return False
        if p['nativeReturned'] ==r['nativeReturned']and any(p[k] !=r[k]for k in('lastNativeResult','lastNativeWinsock','lastNativeWin32')):
          issue(fi,b['_line'],'DUPLICATE_IDENTITY','native result changed without a newly observed return')
          return False
        if p['phaseTick']is not None and r['phaseTick']is not None and int(r['phaseTick']) <int(p['phaseTick']):
          issue(fi,b['_line'],'TIME_REGRESSION','phase timestamp decreased')
          return False
        counts= ('nativeOrdinal','nativeStarted','nativeReturned')
        nd=delta(fi,b['_line'], {k:p[k]for k in counts}, {k:r[k]for k in counts})
        if nd is None:
          return False
        if(a['lossBits'] |b['lossBits']) &64:
          issue(fi,b['_line'],'TIME_REGRESSION','RCP TickOrderUnknown; no duration conclusion')
          continue
        cid=dict(ident,callId=r['callId'],socket=r['socket'],api=r['api'],threadId=r['threadId'])
        same=all(p[k] ==r[k]for k in('phase','phaseTick','observedActive','outcome') +counts)
        if r['outcome'] ==3:
          kind='TERMINAL_ARRIVAL_DETAILS_UNKNOWN'
        elif same and r['observedActive']:
          kind='STAGE_RESIDENCE_OBSERVED'
        elif same:
          kind='RETAINED_TERMINAL_ROW'
        else:
          kind='STAGE_CHANGE_OBSERVED'
        item=base(fi,a,b,cid,kind)
        item.update(phase=r['phase'],previous_phase=p['phase'],phase_tick=r['phaseTick'],
              stage_group=stage_group(r['phase']),deltas=nd,observed_active=r['observedActive'],
              outcome=r['outcome'],terminal_tick=r['exitTick'],final_result=r['finalResult'],
              last_native_result=r['lastNativeResult'],os_pending='Unknown',
              meaning='Last recorded stage across samples; not OS pending, lock state, syscall hang, RET or caller dispatch')
        pending.append(('progress',item))
    else:
      header_counts= ('lastCallSerial','lastSlotGeneration','droppedContention','droppedFull','staleTokens','invalidInputs')
      if any(b[k] <a[k]for k in header_counts):
        issue(fi,b['_line'],'COUNTER_REGRESSION','same-scope header counter/serial decreased')
        return False
      gen='generation'if channel=='receive'else 'observationGeneration'
      old= {(r['socket'],r[gen]):r for r in a['sockets']}
      old_handle= {r['socket']:r[gen]for r in a['sockets']}
      for r in b['sockets']:
        key= (r['socket'],r[gen])
        if key not in old:
          if r['socket']in old_handle:
            issue(fi,b['_line'],'GENERATION_CHANGE','numeric handle reused; independent generation boundary')
          continue
        p=old[key]
        if p['slot'] !=r['slot']:
          issue(fi,b['_line'],'DUPLICATE_IDENTITY','same socket/generation migrated slot')
          return False
        if channel=='receive':
          serial_a= [p['latestBeginSerial'],p['rawLastSerial']] + [x[k]for x in p['apis']for k in('lastEnterSerial','lastCompleteSerial')]
          serial_b= [r['latestBeginSerial'],r['rawLastSerial']] + [x[k]for x in r['apis']for k in('lastEnterSerial','lastCompleteSerial')]
        else:
          serial_a= [p[k]['serial']for k in('lastAttempt','lastObservedSuccessfulRegistration')]
          serial_b= [r[k]['serial']for k in('lastAttempt','lastObservedSuccessfulRegistration')]
        if any(x is not None and y is not None and y<x for x,y in zip(serial_a,serial_b)):
          issue(fi,b['_line'],'COUNTER_REGRESSION','same-identity historical serial decreased')
          return False
        dv=delta(fi,b['_line'],vector(p,channel),vector(r,channel))
        if dv is None:
          return False
        complete=not(a['incomplete']or b['incomplete']or r.get('incomplete',False)or p.get('incomplete',False))
        kind='COUNTERS_ADVANCED'if any(dv.values())else('COUNTERS_UNCHANGED_OBSERVED'if complete else 'UNCHANGED_INCOMPLETE')
        rid=dict(ident,socket=r['socket'], **{gen:r[gen]})
        item=base(fi,a,b,rid,kind)
        item.update(deltas=dv,complete=complete,meaning='Observed cumulative changes only; no specific sender, receiver or game application')
        if channel=='receive':
          item.update(active_at_end=r['active'],local_port=r['localPort'],
                metadata_age_ms_at_source=r['metadataAgeMsAtSourceSample'])
          if not p['active']or not r['active']:
            item['kind'] ='RETAINED_OR_INACTIVE_OBSERVATION'
        else:
          h=r['lastObservedSuccessfulRegistration']
          item.update(order_unknown=r['orderUnknown'],lifetime_known=r['lifetimeKnown'],
                last_successful_history=h,effective_os_registration='Unknown')
        pending.append((channel,item))
    for bucket,item in pending:
      emit(bucket,item)
    return True

  if len(specs) >cap['max_files']:
    issue(None,None,'FILE_LIMIT','too many explicit inputs; no files opened')
    return out
  channels_seen,paths_seen,inodes_seen,hashes_seen=set(),set(),set(),set()
  hashed_bytes,total_records=0,0
  all_identities,channel_ranges=set(), {}
  for fi, (channel,given_path)in enumerate(specs):
    f=dict(index=fi,channel=channel,path=os.fspath(given_path),bytes=None,sha256=None,
        hash_complete=False,records=0,valid_records=0,invalid_records=0,missing_fields=0,
        missing_records=0,unparsed_records=0,usable_samples=0,unusable_samples=0,
        read_complete=False,export_complete=False)
    out['files'].append(f)
    try:
      if channel not in CHANNELS or channel in channels_seen:
        fail('DUPLICATE_IDENTITY','one file per explicit channel per invocation')
      channels_seen.add(channel)
      path=safe_path(given_path)
      if not path.lower().endswith('.jsonl'):
        fail('EXPECTED_JSONL_FILE','input must be an explicitly named exported .jsonl file')
      norm=os.path.normcase(path)
      if norm in paths_seen:
        fail('DUPLICATE_INPUT','same explicit path')
      paths_seen.add(norm)
      before=os.lstat(path)
      if not stat.S_ISREG(before.st_mode):
        fail('NONREGULAR_FILE','no symlink, pipe or device input')
      f['bytes'] =before.st_size
      if before.st_size>cap['max_file_bytes']or hashed_bytes+before.st_size>cap['max_total_bytes']:
        fail('BYTE_LIMIT','not read; whole-file SHA unavailable')
      fd=os.open(path,os.O_RDONLY|getattr(os,'O_BINARY',0) |getattr(os,'O_NOFOLLOW',0) |getattr(os,'O_NONBLOCK',0))
      with os.fdopen(fd,'rb')as stream:
        opened=os.fstat(stream.fileno())
        if not stat.S_ISREG(opened.st_mode)or(opened.st_dev,opened.st_ino) != (before.st_dev,before.st_ino):
          fail('INPUT_CHANGED','identity changed during open')
        data=stream.read(cap['max_file_bytes'] +1)
        after=os.fstat(stream.fileno())
      if len(data) >cap['max_file_bytes']or hashed_bytes+len(data) >cap['max_total_bytes']:
        fail('BYTE_LIMIT','file grew beyond cap; SHA not claimed')
      hashed_bytes+=len(data)
      f.update(bytes=len(data),sha256=hashlib.sha256(data).hexdigest(),hash_complete=True,read_complete=True)
      if(opened.st_size,opened.st_mtime_ns,opened.st_ctime_ns) != (after.st_size,after.st_mtime_ns,after.st_ctime_ns)or len(data) !=after.st_size:
        fail('INPUT_CHANGED','metadata changed while hashing')
      inode= (after.st_dev,after.st_ino)
      if inode in inodes_seen or f['sha256']in hashes_seen:
        fail('DUPLICATE_INPUT','same file identity or bytes')
      inodes_seen.add(inode)
      hashes_seen.add(f['sha256'])
    except(OSError,Invalid)as exc:
      if isinstance(exc,FileNotFoundError):
        f['missing_records'] +=1
      issue(fi,None,exc.code if isinstance(exc,Invalid)else 'FILE_MISSING_OR_UNREADABLE',exc.detail if isinstance(exc,Invalid)else type(exc).__name__)
      continue
    lines=data.splitlines(keepends=True)
    f['records'] =len(lines)
    f['trailing_newline'] =not data or data.endswith(b'\n')
    attached,completed,identity,prev,wire_prev=None,None,None,None,None
    observer_prev,observation_prev=None,0
    actual_reads=new_count=repeat_count=presented_count=0
    for line_number,raw in enumerate(lines,1):
      if total_records>=cap['max_records']:
        f['unparsed_records'] =len(lines) -line_number+1
        issue(fi,line_number,'RECORD_LIMIT','remaining lines counted but not parsed')
        break
      total_records+=1
      try:
        if len(raw) >cap['max_line_bytes']:
          fail('LINE_LIMIT','line exceeds byte cap')
        d=json.loads(raw.decode('utf-8'),object_pairs_hook=object_pairs,
               parse_constant=lambda x:fail('NONFINITE_JSON',x))
        bounded_tree(d)
        kind,usable=envelope(d,channel)
        d['_line'] =line_number
        if observer_prev is not None and d['observerTickMs'] <observer_prev:
          fail('TIME_REGRESSION','observer clock decreased; no wrap adjustment')
        observer_prev=d['observerTickMs']
        if 'created'in d:
          ident= (d['pid'],d['created'])
          if identity is not None and identity!=ident:
            fail('IDENTITY_MISMATCH','PID/creation changed inside pinned-reader file')
          identity=ident
          all_identities.add(ident)
        if completed is not None:
          fail('AMBIGUOUS_EXPORT','records after reader_complete')
        if kind=='attached':
          if attached is not None or actual_reads:
            fail('DUPLICATE_IDENTITY','multiple/late reader_attached')
          attached=d
        elif kind=='complete':
          completed=d
        elif kind=='diagnostic':
          issue(fi,line_number,'READER_ERROR',d['event'] +':'+d['status'])
          prev=None
        else:
          actual_reads+=1
          new_count+=d['isNewPublication']
          repeat_count+=d['sequenceState'] =='Repeated'
          presented_count+=d['countersPresented']
          if d['observation'] !=observation_prev+1:
            issue(fi,line_number,'OBSERVATION_GAP','nonconsecutive reader observation ordinal')
            prev=None
          observation_prev=d['observation']
          if d['transportSnapshotValid']and d['payloadValidation'].startswith('Valid'):
            if wire_prev is not None:
              if int(d['sequence']) <int(wire_prev['sequence'])or int(d['sourceSampleTick']) <int(wire_prev['sourceSampleTick']):
                fail('TIME_REGRESSION','publication sequence/source decreased')
              if d['sequence'] ==wire_prev['sequence']and d['isNewPublication']:
                fail('DUPLICATE_IDENTITY','reused publication identity')
              if int(d['scope']) <int(wire_prev['scope']):
                fail('SCOPE_CHANGE','scope regressed')
            wire_prev=d
          if usable and attached is not None and max(d['sourceAgeMs'],d['publicationAgeMs']) >attached['maxAgeMs']:
            fail('BAD_FRESHNESS','reader declared fresh beyond configured maxAge')
          if usable:
            f['usable_samples'] +=1
            if d['isNewSourceSample']:
              bounds=channel_ranges.setdefault(channel, [int(d['sourceSampleTick']),int(d['sourceSampleTick'])])
              bounds[1] =int(d['sourceSampleTick'])
            else:
              issue(fi,line_number,'NO_NEW_SOURCE_SAMPLE','publication alone is not a fresh business sample')
            compared=None
            if prev is not None and d['isNewSourceSample']and prev['isNewSourceSample']:
              compared=compare(fi,channel,prev,d)
            prev=d if d['isNewSourceSample']and compared is not False else None
            f['last_presented'] =dict(line=line_number,pid=d['pid'],created=d['created'],scope=d['scope'],
              source_tick=d['sourceSampleTick'],published_tick=d['publishedTick'],incomplete=d['incomplete'])
            if channel=='receive-progress':
              f['last_presented']['calls'] = [{k:r[k]for k in('callId','scope','socket','phase','phaseTick','observedActive','outcome','nativeOrdinal','nativeStarted','nativeReturned','lastNativeResult','lastNativeWinsock','lastNativeWin32','finalResult','finalWinsock','finalWin32','exitTick')}for r in d['calls']]
              if d['lossBits'] &64:
                issue(fi,line_number,'TIME_REGRESSION','exported TickOrderUnknown')
              if d['lossBits'] &512:
                issue(fi,line_number,'TERMINAL_DETAILS_LOST','terminal result/time and native return remain Unknown')
          else:
            f['unusable_samples'] +=1
            issue(fi,line_number,'UNUSABLE_SAMPLE',d['status'] +'/'+d['payloadValidation'] +'/'+d['sequenceState'])
            prev=None
        f['valid_records'] +=1
      except(Invalid,ValueError,TypeError,KeyError,UnicodeError,RecursionError)as exc:
        f['invalid_records'] +=1
        code=exc.code if isinstance(exc,Invalid)else 'INVALID_JSON_OR_SHAPE'
        if code=='MISSING_FIELD':
          f['missing_fields'] +=1
        issue(fi,line_number,code,exc.detail if isinstance(exc,Invalid)else type(exc).__name__)
        prev=None
    if attached is None:
      f['missing_records'] +=1
      issue(fi,None,'MISSING_ATTACHED','capture configuration unavailable')
    if completed is None:
      f['missing_records'] +=1
      issue(fi,None,'MISSING_COMPLETE','export not known to contain reader tail')
    elif(completed['observations'],completed['newPublications'],completed['repeatedPublications'],completed['presentedPublications']) != (actual_reads,new_count,repeat_count,presented_count):
      issue(fi,completed['_line'],'SUMMARY_COUNT_MISMATCH','reader tail does not match parsed observations')
    if completed is not None and completed['exitCode'] !=0:
      issue(fi,completed['_line'],'READER_EXIT',str(completed['exitCode']))
    f['export_complete'] = (attached is not None and completed is not None and not f['invalid_records']and not f['unparsed_records']and
      completed['observations'] ==actual_reads and completed['newPublications'] ==new_count and
      completed['repeatedPublications'] ==repeat_count and completed['presentedPublications'] ==presented_count)
  out['missing_channels'] = [c for c in CHANNELS if not any(f['channel'] ==c and f['usable_samples']for f in out['files'])]
  for c in out['missing_channels']:
    issue(None,None,'MISSING_CHANNEL',c+': no usable sample; no zero-fill')
  if len(all_identities) !=1:
    issue(None,None,'IDENTITY_MISMATCH','no unique matching exported PID/creation identity')
  overlap=None
  if len(channel_ranges) ==3 and len(all_identities) ==1:
    lo,hi=max(v[0]for v in channel_ranges.values()),min(v[1]for v in channel_ranges.values())
    if lo<=hi:
      overlap= [str(lo),str(hi)]
    else:
      issue(None,None,'NO_TIME_OVERLAP','three source-sample envelopes do not overlap')
  out['association'] =dict(exported_process_identities=[dict(pid=p,created=c)for p,c in sorted(all_identities)],
    source_envelope_overlap=overlap,continuous_coverage='Unknown',machine_identity='Unknown',
    socket_lifetime_across_channels='Unknown',cross_channel_generation='Unknown',
    rule='Matching PID/created and overlapping exported clocks are candidate grouping only; never equate receive generation, registration generation or RCP scope/callId')
  out['totals'] = {k:sum(f[k]for f in out['files'])for k in('records','valid_records','invalid_records','missing_fields','missing_records','unparsed_records','usable_samples','unusable_samples')}
  out['totals']['bytes_hashed'] =hashed_bytes
  out['limitations'] = ["No raw-ABI or native execution verification; reader's exported validation gates are inputs, not cryptographic attestations.",
    'A complete JSONL export does not mean complete publisher history; busy, retired slots, historical loss and omitted stages can remain.',
    'No interpolation across missing/busy/repeated/invalid records, files, identities, scopes or generations.',
    'Publication freshness is historical at read time, not freshness at the time of this offline analysis; no UTC/boot/host anchor is inferred.',
    'Counter growth and WrapperExitReached do not prove a specific sender/receiver application or caller dispatch. All OS, application and root-cause claims remain Unknown.']
  return out


class SinglePath(argparse.Action):
  def __call__(self,parser,namespace,values,option_string=None):
    if getattr(namespace,self.dest,None)is not None:
      parser.error('duplicate explicit path option: '+option_string)
    setattr(namespace,self.dest,values)


def main(argv=None):
  p=argparse.ArgumentParser(description=__doc__)
  p.add_argument('--receive',metavar='EXPORTED_JSONL',action=SinglePath)
  p.add_argument('--registration',metavar='EXPORTED_JSONL',action=SinglePath)
  p.add_argument('--progress',metavar='EXPORTED_JSONL',action=SinglePath)
  p.add_argument('--output',metavar='NEW_JSON_FILE',action=SinglePath,help='exclusive create; default stdout')
  args=p.parse_args(argv)
  specs= [(c,path)for c,path in zip(CHANNELS, (args.receive,args.registration,args.progress))if path is not None]
  if not specs:
    p.error('at least one explicit input is required; no discovery')
  report=analyze(specs)
  payload=json.dumps(report,ensure_ascii=False,indent=2,allow_nan=False) +'\n'
  if args.output:
    try:
      output=safe_path(args.output)
      if os.path.normcase(output)in{os.path.normcase(safe_path(path))for _,path in specs}:
        raise FileExistsError('output is an input')
      with open(output,'x',encoding='utf-8',newline='\n')as stream:
        stream.write(payload)
    except(OSError,Invalid)as exc:
      print(json.dumps(dict(error='OUTPUT_NOT_CREATED',reason=type(exc).__name__),ensure_ascii=False),file=sys.stderr)
      return 2
  else:
    sys.stdout.write(payload)
  return 0 if report['status'] =='OBSERVATIONS_ONLY'else 2


if __name__=='__main__':
  sys.exit(main())
