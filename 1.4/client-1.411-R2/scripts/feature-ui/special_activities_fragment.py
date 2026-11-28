# coding: utf-8
# QQT_SPECIAL_ACTIVITIES_V1. Compiled into the retail uiShop payload.
# Only the authenticated native private-notice queue may call this receiver.
import time as qqtActivityTime
import __builtin__ as qqtActivityBuiltins

qqtActivityRoot = 'UI.shop.taskDlg.qqtActivities'
if not hasattr(qqtActivityBuiltins, 'qqtActivityAccounts'):
    qqtActivityBuiltins.qqtActivityAccounts = {}
    qqtActivityBuiltins.qqtActivitySerial = 0
qqtActivityAccount = 0
qqtActivityOpenFlag = 0
qqtActivityChannel = 'special'
qqtActivitySelected = ''
qqtActivityPage = 0
qqtActivityActionPage = 0
qqtActivityBalancePage = 0
qqtActivityPendingDirectory = globals().get('qqtActivityPendingDirectory',None)

def qqtActivityPendingPath(account):
    directory=qqtActivityPendingDirectory
    if directory is None:
        # Per-user storage also works for a read-only Program Files install.
        # Keep separate client installations from sharing transaction tokens.
        import nt
        base=nt.environ.get('LOCALAPPDATA',nt.environ.get('APPDATA',nt.getcwd()))
        parent=base+'/QQTang'
        directory=parent+'/activity-pending-%08x'%(hash(nt.getcwd().lower())&long('4294967295'))
        for path in (parent,directory):
            try:nt.mkdir(path)
            except OSError:pass
    return directory+'/qqt-activity-pending-%d.txt'%account

def qqtActivityTrace(request,event):
    # Optional bounded diagnostics; a logging failure must never block recovery.
    try:
        import os
        directory=os.path.join(os.getcwd(),'..','logs')
        if not os.path.isdir(directory):return
        path=os.path.join(directory,'activity-%d.log'%request['account'])
        if os.path.isfile(path) and os.path.getsize(path)>65536:
            if os.path.isfile(path+'.old'):os.remove(path+'.old')
            os.rename(path,path+'.old')
        handle=open(path,'a')
        try:handle.write('time=%.3f request=%s attempt=%d event=%s\n'%(qqtActivityTime.time(),request['token'],request.get('attempt',0),event))
        finally:handle.close()
    except Exception:pass

def qqtActivitySavePending(request):
    # Save before sending. An interrupted write cannot have sent a mutation;
    # overwriting is allowed only after the previous result is confirmed.
    handle=open(qqtActivityPendingPath(request['account']),'wb')
    try:
        handle.write(request['command']+'\n%d\n'%request.get('drawCost',0))
        handle.flush()
    finally:handle.close()

def qqtActivityLoadPending(account):
    try:
        handle=open(qqtActivityPendingPath(account),'rb')
    except IOError:
        import sys
        if getattr(sys.exc_info()[1],'errno',None)==2:return None
        raise
    try:
        try:record=handle.read(1025)
        finally:handle.close()
        if not record:return None
        if len(record)>1024 or not record.endswith('\n'):raise ValueError('pending record')
        lines=record.splitlines();args=lines[0].split()
        if len(lines)!=2 or len(args) not in (8,9) or args[:2]!=['/qqt','activities'] or args[3]!='act':raise ValueError('pending record')
        token,activity,action=args[2],args[4],args[5]
        if len(token)!=32 or token.strip('0123456789abcdef') or long(token[16:24],16)!=account:raise ValueError('pending account')
        if not qqtActivityKey(activity) or not qqtActivityKey(action):raise ValueError('pending action')
        if action not in ('signin','buy-candy','cashout','draw','free-draw') and not action.startswith('exchange-'):raise ValueError('pending action')
        if not qqtActivityNumber(args[6],9999) or not qqtActivityNumber(args[7],long('9999999999')):raise ValueError('pending quantity')
        if len(args)==9 and args[8]!='ui2':raise ValueError('pending format')
        return {'account':account,'token':token,'activity':activity,'command':lines[0],
                'drawCost':qqtActivityNumber(lines[1],long('9999999999')),'deadline':0,'autoRetries':0,'restored':True}
    except (ValueError,IndexError,OverflowError):raise ValueError('pending record')

def qqtActivityClearPending(request):
    try:
        path=qqtActivityPendingPath(request['account'])
        handle=open(path,'rb')
        try:command=handle.readline(1025).strip()
        finally:handle.close()
        # A late response must never clear another process's newer request.
        if command!=request['command']:return
        handle=open(path,'wb');handle.close()
    except IOError:pass

def qqtActivityAccountState():
    global qqtActivityAccount, qqtActivitySelected, qqtActivityPage, qqtActivityActionPage, qqtActivityScroll, qqtActivitySelection
    account = long(GetLocalUin())
    if account < 1 or account > long('4294967295'):
        qqtActivityAccount=0
        return None
    if account != qqtActivityAccount:
        qqtActivityAccount = account
        qqtActivitySelected = ''
        qqtActivityPage, qqtActivityActionPage = 0, 0
        qqtActivityScroll = qqtActivitySelection = 0
    states = qqtActivityBuiltins.qqtActivityAccounts
    if account not in states:
        states[account] = {'list': [], 'views': {}, 'reads': {}, 'pending': None,
                           'message': '', 'lastRead': '', 'frames': {}}
        try:states[account]['pending']=qqtActivityLoadPending(account)
        except (IOError,ValueError):
            states[account]['recoveryError']=True
            states[account]['message']='原交易核对记录暂不可读，请检查本地存储后重新打开。'
    return states[account]

def qqtActivityToken():
    qqtActivityBuiltins.qqtActivitySerial = (qqtActivityBuiltins.qqtActivitySerial + 1) % 4294967296
    return '%016x%08x%08x' % (long(qqtActivityTime.time() * 1000000), qqtActivityAccount, qqtActivityBuiltins.qqtActivitySerial)

def qqtActivityKey(value):
    return value and len(value) <= 160 and not value.strip('abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-.:')

def qqtActivityNumber(value, maximum=2147483647):
    if not value or len(value) > 12 or value.strip('0123456789'): raise ValueError('number')
    result = long(value)
    if result > maximum: raise ValueError('range')
    return result

def qqtActivityTimerPath():
    if qqtActivityChannel == 'lottery': return 'UI.shop.qqtLucky.timer'
    if qqtActivityChannel in ('bubble','wing'): return 'UI.shop.qqtBubble.timer'
    return qqtActivityRoot + '.timer'

def qqtActivityCanAct():
    if qqtActivityChannel == 'lottery': return Win_GetCurScreen() == 'shop'
    # The original task center is UI.shop.taskDlg, opened by the retail
    # shop task button. A lobby-only gate silently discards its clicks.
    return Win_GetCurScreen() == 'shop'

def qqtActivitySend(request):
    state = qqtActivityAccountState()
    if state is None or request['account'] != qqtActivityAccount: return
    mutation=state['pending'] is request
    request['attempt']=request.get('attempt',0)+1
    request['sentAt']=qqtActivityTime.time()
    timeout=12
    if mutation:timeout=min(12,4*(request.get('autoRetries',0)+1))
    request['deadline'] = request['sentAt'] + timeout
    qqtActivityTrace(request,'send')
    try:
        if not qqtSendFeatureCommand(0, request['command'], request['account']): raise RuntimeError('send')
    except Exception:
        request['deadline'] = 0
        request['retryAfter']=request['sentAt']+2
        state['message'] = '连接未确认，请恢复连接后重试同一请求。'
        qqtActivityTrace(request,'send_failed')
    if qqtActivityOpenFlag: Win_Timer(qqtActivityTimerPath(), 250)

def qqtActivityRecover(resume=False):
    state=qqtActivityAccountState()
    if state is None or not qqtActivityOpenFlag or not qqtActivityCanAct():return
    if state.get('recoveryError'):
        if not resume:return
        try:state['pending']=qqtActivityLoadPending(qqtActivityAccount)
        except (IOError,ValueError):
            state['message']='原交易核对记录暂不可读，请检查本地存储后重新打开。'
            return
        state.pop('recoveryError',None)
        state['message']=''
    request=state['pending'] or state.get('readRequest')
    if not request:return
    mutation=state['pending'] is request
    now=qqtActivityTime.time()
    if resume and mutation:
        request['autoRetries']=0
        request['deadline']=0
    if now<request.get('deadline',0) or now<request.get('retryAfter',0):return
    retries=request.get('autoRetries',0)
    if retries>=3:
        if mutation:state['message']='原请求仍待确认，请重试核对；其他奖项可继续查看。'
        else:state['message']='活动资料仍未读完，请点击重试。'
        return
    request['autoRetries']=retries+1
    request.pop('retryAfter',None)
    state['frames'].pop(request['token'],None)
    state['message']='正在自动重新读取活动资料。'
    if mutation:state['message']='正在自动核对原请求，不会重复扣除。'
    qqtActivityTrace(request,'auto_recover')
    qqtActivitySend(request)

def qqtActivityRead(activity='', offset=None):
    state = qqtActivityAccountState()
    if state is None: return
    token = qqtActivityToken()
    listAction = 'list'
    if qqtActivityChannel == 'lottery': listAction = 'lotteries'
    if qqtActivityChannel == 'bubble': listAction = 'bubble-lotteries'
    if qqtActivityChannel == 'wing': listAction = 'wing-lotteries'
    command = '/qqt activities ' + token + ' ' + listAction
    if activity: command = '/qqt activities ' + token + ' view ' + activity
    else:
        if offset is None:
            offset = 0
            state['listDraft'] = []
        state['listOffset'] = offset
        if offset: command += ' %d' % offset
    if activity and qqtActivityChannel in ('special','lottery'): command += ' ui2'
    # Only the latest read may replace a view; delayed prior pages are ignored.
    state['reads'] = {token: activity}
    state['lastRead'] = token
    # Navigating or reopening must not discard a partially received mutation.
    pending=state['pending'];saved=None
    if pending:saved=state['frames'].get(pending['token'])
    state['frames'] = {}
    if saved is not None:state['frames'][pending['token']]=saved
    request = {'account': qqtActivityAccount, 'token': token, 'command': command, 'activity': activity}
    state['readRequest'] = request
    qqtActivitySend(request)

def qqtActivityParse(body):
    result = {'activities': [], 'actions': [], 'quotas': [], 'prizes': [], 'balances': [], 'result': None, 'rules': [], 'quota-items': {}}
    if len(body) > 10240 or '\x00' in body: raise ValueError('payload')
    for line in body.split('\n'):
        if not line: continue
        fields = line.split('\t')
        kind = fields[0]
        if kind == 'activity' and len(fields) == 5:
            if not qqtActivityKey(fields[1]): raise ValueError('activity')
            result['activities'].append(fields[1:])
        elif kind == 'more' and len(fields) == 2:
            if 'more' in result: raise ValueError('more')
            result['more'] = qqtActivityNumber(fields[1],4096)
        elif kind == 'state' and len(fields) == 7:
            if 'state' in result or not qqtActivityKey(fields[1]): raise ValueError('state')
            qqtActivityNumber(fields[3], long('9999999999'))
            result['state'] = fields[1:]
        elif kind == 'dates' and len(fields)==4:
            result['dates']=map(lambda v:qqtActivityNumber(v,long('9999999999')),fields[1:])
        elif kind == 'cashout-window' and len(fields)==3:
            result['cashout-window']=map(lambda v:qqtActivityNumber(v,long('9999999999')),fields[1:])
        elif kind == 'quota-item' and len(fields)==4:
            result['quota-items'][fields[1]]=(qqtActivityNumber(fields[2],65535),fields[3])
        elif kind == 'rule-page' and len(fields)==5:
            if not qqtActivityKey(fields[1]):raise ValueError('rule activity')
            result['rule-page']=(fields[1],fields[2],qqtActivityNumber(fields[3],100000),qqtActivityNumber(fields[4],100000))
        elif kind == 'rule-title' and len(fields)==2:
            result['rule-title']=fields[1]
        elif kind == 'rule-emphasis' and len(fields)==2:
            result.setdefault('rule-emphasis',[]).append(qqtActivityNumber(fields[1],8))
        elif kind == 'rule' and len(fields)==3:
            result['rules'].append((qqtActivityNumber(fields[1],1),fields[2]))
            if len(result['rules'])>9:raise ValueError('rule page')
        elif kind == 'wallet' and len(fields) == 4:
            result['wallet'] = map(qqtActivityNumber, fields[1:])
        elif kind == 'balance' and len(fields) == 3:
            result['balances'].append((qqtActivityNumber(fields[1],65535),qqtActivityNumber(fields[2])))
        elif kind == 'quota' and len(fields) == 5:
            result['quotas'].append((fields[1], fields[2], qqtActivityNumber(fields[3]), qqtActivityNumber(fields[4])))
        elif kind == 'action' and len(fields) == 11:
            if not qqtActivityKey(fields[1]): raise ValueError('action')
            numbers = map(qqtActivityNumber, fields[3:10])
            if numbers[-1] > 1: raise ValueError('enabled')
            result['actions'].append((fields[1], fields[2]) + tuple(numbers) + (fields[10],))
        elif kind == 'lottery' and len(fields) == 7:
            numbers = map(qqtActivityNumber, fields[1:])
            if numbers[1] > 10000 or numbers[4] > 1 or numbers[5] > 1: raise ValueError('lottery')
            result['lottery'] = numbers
        elif kind == 'lottery-round' and len(fields)==2:
            result['lotteryRound']=qqtActivityNumber(fields[1])
        elif kind == 'lottery-free' and len(fields)==3:
            if 'dailyFree' in result:raise ValueError('daily free draw')
            resetMS=qqtActivityNumber(fields[2],86400000)
            if not resetMS:raise ValueError('daily free reset')
            result['dailyFree']=(qqtActivityNumber(fields[1],1),qqtActivityTime.clock()+resetMS/1000.0)
        elif kind == 'bubble' and len(fields)==8:
            if 'bubble' in result:raise ValueError('bubble')
            bounds=(long('4294967295'),long('4294967295'),long('4294967295'),1,1,1,long('9223372036854775807'))
            result['bubble']=[qqtActivityNumber(fields[i+1],bounds[i]) for i in range(7)]
        elif kind == 'bubble-prize' and len(fields)==9:
            rows=result.setdefault('bubble-prizes',[])
            if len(rows)>=32 or fields[3] not in ('S','A','B','C','D'):raise ValueError('bubble prize')
            rows.append((qqtActivityNumber(fields[1],65535),fields[2],fields[3],qqtActivityNumber(fields[4],3650),
                qqtActivityNumber(fields[5],1),qqtActivityNumber(fields[6],10000),qqtActivityNumber(fields[7],10000),qqtActivityNumber(fields[8],2)))
        elif kind == 'bubble-award' and len(fields)==7:
            awards=result.setdefault('bubble-awards',[])
            if len(awards)>=10 or qqtActivityNumber(fields[1],9)!=len(awards) or fields[4] not in ('S','A','B','C','D'):
                raise ValueError('bubble award')
            awards.append((qqtActivityNumber(fields[2],65535),fields[3],fields[4],qqtActivityNumber(fields[5],3650),qqtActivityNumber(fields[6],1)))
        elif kind == 'card-kind' and len(fields)==2:
            if 'card-kind' in result or fields[1]!='wing':raise ValueError('card kind')
            result['card-kind']=fields[1]
        elif kind == 'prize-state' and len(fields)==6:
            if not qqtActivityKey(fields[1]):raise ValueError('prize state')
            result.setdefault('prizeStates',{})[fields[1]]=(qqtActivityNumber(fields[2],1),qqtActivityNumber(fields[3],1),qqtActivityNumber(fields[4],10000),qqtActivityNumber(fields[5],10000))
        elif kind == 'prize' and len(fields) in (6,7):
            result['prizes'].append((fields[1], fields[2], qqtActivityNumber(fields[3]), qqtActivityNumber(fields[4]), qqtActivityNumber(fields[5], 10000)))
            if len(fields) == 7:
                if fields[6] not in ('S','A','B','C','D'): raise ValueError('grade')
                result['prizes'][-1] += (fields[6],)
        elif kind == 'draw-batch' and len(fields)==3:
            if 'draw-batch' in result or fields[1]!='10':raise ValueError('batch')
            result['draw-batch']=(10,qqtActivityNumber(fields[2]))
        elif kind == 'draw-item' and len(fields)==7:
            draws=result.setdefault('draw-items',[])
            if len(draws)>=10 or qqtActivityNumber(fields[1],9)!=len(draws) or not qqtActivityKey(fields[2]):raise ValueError('draw item')
            draws.append((fields[2],fields[3],qqtActivityNumber(fields[4],65535),qqtActivityNumber(fields[5]),qqtActivityNumber(fields[6],1)))
        elif kind == 'draw-result' and len(fields) == 3:
            if not qqtActivityKey(fields[1]): raise ValueError('prize id')
            result['draw-result'] = (fields[1],qqtActivityNumber(fields[2],1))
        elif kind == 'result' and len(fields) == 5:
            result['result'] = (qqtActivityNumber(fields[1], 1), fields[2], qqtActivityNumber(fields[3]), qqtActivityNumber(fields[4]))
        else:
            raise ValueError('row')
    if len(result['activities']) > 64 or len(result['actions']) > 64 or len(result['quotas']) > 8 or len(result['prizes']) > 32 or len(result['balances']) > 64:
        raise ValueError('rows')
    if 'draw-batch' in result or 'draw-items' in result:
        if 'draw-batch' not in result or len(result.get('draw-items',[]))!=10 or 'draw-result' not in result:raise ValueError('incomplete batch')
        if result['draw-result']!=(result['draw-items'][-1][0],result['draw-items'][-1][4]):raise ValueError('batch final')
    return result

# Rule requests share only authenticated packet transport. Each owner keeps its
# own request/frames, account, generation, configuration and rule snapshot.
qqtRulesRoutes={}

def qqtRulesCancel(owner):
    request=owner.request
    if request:
        route=qqtRulesRoutes.get(request['token'])
        if route and route[0] is owner:del qqtRulesRoutes[request['token']]
    owner.request=None

def qqtRulesSend(owner,kind,offset=0):
    qqtRulesCancel(owner)
    qqtActivityBuiltins.qqtActivitySerial=(qqtActivityBuiltins.qqtActivitySerial+1)%4294967296
    token='%016x%08x%08x'%(long(qqtActivityTime.time()*1000000),owner.account,qqtActivityBuiltins.qqtActivitySerial)
    command='/qqt activities '+token+' view '+owner.activity
    if kind=='rules':command='/qqt activities %s rules %s %d %s notice-v1'%(token,owner.activity,offset,owner.revision)
    request={'token':token,'account':owner.account,'activity':owner.activity,'revision':owner.revision,
        'generation':owner.generation,'kind':kind,'offset':offset,'frames':{},'deadline':qqtActivityTime.time()+12,'command':command}
    owner.request=request;qqtRulesRoutes[token]=(owner,request)
    try:
        if not qqtSendFeatureCommand(0,command,owner.account):raise RuntimeError('send')
    except Exception:owner.fail('连接未确认，请点击刷新重试。')

def qqtRulesDispatch(message):
    fields=message.split('|')
    if len(fields)!=6 or fields[0]!='QQTACT1':return 0
    route=qqtRulesRoutes.get(fields[2])
    if not route:return 0
    owner,request=route
    if long(GetLocalUin())!=request['account'] or Win_GetCurScreen()!='shop':
        owner.close(False);return 1
    if fields[1]!=str(request['account']):return 1
    if not owner.opened or owner.request is not request or owner.generation!=request['generation']:
        qqtRulesRoutes.pop(fields[2],None);return 1
    if qqtActivityTime.time()>=request['deadline']:
        owner.fail('读取未完成，请点击刷新重试。');return 1
    try:
        part=qqtActivityNumber(fields[3],64);total=qqtActivityNumber(fields[4],64);encoded=fields[5]
        if part<1 or total<1 or part>total or not encoded or len(encoded)>320 or len(encoded)%2 or encoded.strip('0123456789abcdefABCDEF'):return 1
        frames=request['frames']
        if frames.get('total',total)!=total or part in frames and frames[part]!=encoded:return 1
        frames['total']=total;frames[part]=encoded
        if len(frames)!=total+1:return 1
        chunks=[]
        for index in range(1,total+1):
            value=frames[index]
            chunks.append(''.join([chr(int(value[pos:pos+2],16)) for pos in range(0,len(value),2)]))
        parsed=qqtActivityParse(''.join(chunks))
        qqtRulesCancel(owner)
        owner.receive(parsed,request)
    except (ValueError,KeyError,OverflowError):owner.fail('规则读取失败，请点击刷新重试。')
    return 1

def qqtRulesAppendPage(draft,parsed,request):
    # Pure page assembly: all data is supplied by the owning window. Final
    # server pages overlap because offsets are clamped to total minus nine.
    page=parsed.get('rule-page');lines=parsed['rules']
    if not page or page[:2]!=(request['activity'],request['revision']):raise ValueError('rule context')
    offset,total=page[2:];overlap=len(draft['rules'])-offset
    if not (offset==request['offset'] and 0<=total<=1024 and 0<=offset<=max(0,total-9)
        and len(lines)==min(9,total-offset) and 0<=overlap<=len(lines)
        and draft.get('total',total)==total and draft['rules'][offset:]==lines[:overlap]
        and not [i for i in parsed.get('rule-emphasis',[]) if i>=len(lines)]):raise ValueError('rule page')
    result={'total':total,'rule-page':(page[0],page[1],0,total),'rules':draft['rules']+lines[overlap:],
        'rule-emphasis':draft['rule-emphasis'][:]}
    title=parsed.get('rule-title',draft.get('rule-title',''))
    if title:result['rule-title']=title
    for index in parsed.get('rule-emphasis',[]):
        absolute=offset+index
        if absolute not in result['rule-emphasis']:result['rule-emphasis'].append(absolute)
    nextOffset=None
    if len(result['rules'])<total:nextOffset=min(len(result['rules']),total-9)
    return result,nextOffset

def qqtActivityDrawPending(request):
    return request and request['command'].split()[5] in ('draw','free-draw')

def qqtReceiveActivities(message):
    global qqtActivitySelected, qqtActivityPage
    if not message.startswith('QQTACT1|'): return 0
    if qqtRulesDispatch(message):return 1
    state = qqtActivityAccountState()
    if state is None: return 1
    fields = message.split('|')
    if len(fields) != 6 or fields[1] != str(qqtActivityAccount): return 1
    token = fields[2]
    pending = state['pending']
    mutation = pending and pending['token'] == token
    if not mutation and token not in state['reads']: return 1
    try:
        part = qqtActivityNumber(fields[3], 64)
        total = qqtActivityNumber(fields[4], 64)
        encoded = fields[5]
        if part < 1 or total < 1 or part > total or not encoded or len(encoded) > 320 or len(encoded) % 2 or encoded.strip('0123456789abcdefABCDEF'):
            return 1
        frames = state['frames'].setdefault(token, {})
        firstPart=not frames
        if frames.get('total', total) != total: return 1
        frames['total'] = total
        if part in frames and frames[part] != encoded: return 1
        frames[part] = encoded
        if mutation and firstPart:qqtActivityTrace(pending,'result_first_part total=%d'%total)
        if len(frames) != total + 1: return 1
        chunks = []
        for index in range(1, total + 1):
            value = frames[index]
            chunks.append(''.join([chr(int(value[pos:pos+2], 16)) for pos in range(0, len(value), 2)]))
        parsed = qqtActivityParse(''.join(chunks))
        expected = ''
        if mutation: expected = pending['activity']
        else: expected = state['reads'][token]
        completeView = 'state' in parsed and 'wallet' in parsed
        nextList = None
        if expected:
            if 'state' in parsed and parsed['state'][0] != expected: return 1
            if not completeView and parsed['result'] is None: return 1
            if mutation and parsed['result'] is None: return 1
            if mutation and parsed['result'] and parsed['result'][0] and qqtActivityDrawPending(pending):
                ten=' draw 10 ' in pending['command']
                if ten != ('draw-batch' in parsed):return 1
                if ' free-draw ' in pending['command'] and 'draw-result' not in parsed:return 1
                if 'bubble' in parsed or 'bubble-awards' in parsed:
                    if len(parsed.get('bubble-awards',[])) != (1+9*ten):return 1
            if completeView:
                state['views'][expected] = parsed
            elif expected in state['views']: del state['views'][expected]
        else:
            draft = state.get('listDraft',[])
            if parsed['result'] is not None and not parsed['result'][0]: draft = []
            known = dict([(row[0],1) for row in draft])
            for row in parsed['activities']:
                if row[0] not in known:
                    draft.append(row)
                    known[row[0]] = 1
            if len(draft)>4096: raise ValueError('activity list')
            state['listDraft'] = draft
            if 'more' in parsed:
                nextList = parsed['more']
                if nextList <= state.get('listOffset',0) or not parsed['activities']: raise ValueError('list cursor')
            else:
                state['list'] = draft
                qqtActivitySelected = ''
                qqtActivityPage = 0
        del state['frames'][token]
        if mutation:
            qqtActivityTrace(pending,'result_assembled parts=%d elapsed_ms=%d'%(total,int((qqtActivityTime.time()-pending.get('sentAt',qqtActivityTime.time()))*1000)))
            qqtActivityClearPending(pending)
            if parsed.get('bubble-awards'):
                state.setdefault('cardResults',{})[parsed.get('card-kind','bubble')]=(parsed['bubble-awards'], parsed.get('bubble'))
            if parsed['result'] and parsed['result'][0] and 'draw-result' in parsed:
                state.setdefault('drawResults',{})[expected] = parsed['draw-result']
                state.setdefault('drawResultTokens',{})[expected] = token
                state.setdefault('drawBatches',{}).pop(expected,None)
                if 'draw-batch' in parsed:
                    state['drawBatches'][expected]={'token':token,'cost':parsed['draw-batch'][1],'items':parsed['draw-items']}
                else:
                    prize,guaranteed=parsed['draw-result']
                    item,quantity=parsed['result'][2:4]
                    state['drawBatches'][expected]={'token':token,'cost':pending.get('drawCost',0),
                        'items':[(prize,'',item,quantity,guaranteed)]}
            state['pending'] = None
            # A read issued before this mutation must not roll its balances back.
            state['reads'] = {}
            state['readRequest'] = None
        else:
            del state['reads'][token]
            state['readRequest'] = None
            if completeView and parsed['result'] is None and not state['pending']:
                state['message'] = ''
        if parsed['result'] is not None:
            result = parsed['result']
            state['message'] = result[1]
            if result[0] and result[3]:
                state['message'] += '：%s ×%d' % (qqtActivityMaterialName(result[2]),result[3])
        if nextList is not None:
            qqtActivityRead('',nextList)
            return 1
        if qqtActivityOpenFlag:
            if expected and not completeView:
                # Hidden/closed activities and transport/storage failures may
                # return only a terminal result. Never keep a stale price or
                # hold the account's mutation lock forever after that result.
                qqtActivityRead()
                qqtActivityRender()
            elif mutation and qqtActivitySelected and qqtActivitySelected not in state['views']:
                qqtActivityRead(qqtActivitySelected)
                qqtActivityRender()
            elif not expected and state['list']:
                qqtActivityChoose(0)
            else:
                qqtActivityRender()
    except (ValueError, KeyError, OverflowError):
        if mutation:qqtActivityTrace(pending,'result_rejected')
    return 1

qqtActivityBuiltins.qqtReceiveActivities = qqtReceiveActivities

def qqtActivityQuantity():
    try: return qqtActivityNumber(Win_GetText(qqtActivityPath('quantity')).strip(), 9999)
    except ValueError: return 0

def qqtActivityAct(key, quantity=1):
    state = qqtActivityAccountState()
    if state is None or not qqtActivityOpenFlag or not qqtActivitySelected or state['pending'] or state.get('recoveryError'): return
    if not qqtActivityCanAct():
        state['message'] = '请返回商城任务中心领取、兑换或抽奖。'
        qqtActivityRender()
        return
    view = state['views'].get(qqtActivitySelected)
    if not view: return
    allowed = 0
    if key == 'draw':
        lottery = view.get('lottery')
        allowed = qqtActivityChannel == 'lottery' and lottery and lottery[5] and quantity in (1,10)
        if qqtActivityChannel in ('bubble','wing'):
            bubble=view.get('bubble')
            allowed=bubble and bubble[5] and quantity in (1,10) and bubble[0]>=quantity
    elif key == 'free-draw':
        allowed=qqtActivityChannel=='lottery' and quantity==1 and qqtLuckyFreeAvailable(view)
    else:
        for action in view['actions']:
            if action[0] == key and action[8]: allowed = 1
    if not allowed or quantity < 1 or quantity > 9999: return
    token = qqtActivityToken()
    request = {'account': qqtActivityAccount, 'token': token, 'activity': qqtActivitySelected,
               'command': '/qqt activities %s act %s %s %d %s' % (token, qqtActivitySelected, key, quantity, view['state'][1])}
    if key=='draw' and lottery:request['drawCost']=lottery[0]*quantity
    if qqtActivityChannel in ('special','lottery'): request['command'] += ' ui2'
    try:qqtActivitySavePending(request)
    except IOError:
        state['message']='无法保存交易核对记录，本次未发送，请检查本地存储权限。'
        qqtActivityRender()
        return
    state['pending'] = request
    state['reads'] = {}
    state['readRequest'] = None
    state['message'] = '正在等待服务器确认，请勿重复操作。'
    qqtActivitySend(request)
    qqtActivityRender()

def qqtActivityClickAction(index):
    state = qqtActivityAccountState()
    if state is None: return
    view = state['views'].get(qqtActivitySelected)
    pos = qqtActivityActionPage * 10 + index
    if not view or pos >= len(view['actions']): return
    action = view['actions'][pos]
    quantity = 1
    if action[0] in ('buy-candy', 'cashout'): quantity = qqtActivityQuantity()
    if not quantity:
        state['message'] = '请输入 1 到 9999 的数量。'
        qqtActivityRender()
        return
    qqtActivityAct(action[0], quantity)

def qqtActivityRetry(this=None):
    state = qqtActivityAccountState()
    if state is None: return
    if state.get('recoveryError'):
        qqtActivityRecover(True);qqtActivityRender();return
    request = state['pending'] or state.get('readRequest')
    if request and qqtActivityTime.time() >= request['deadline']:
        request['autoRetries']=0
        request.pop('retryAfter',None)
        state['message'] = '正在查询原请求，重试不会重复扣除。'
        state['frames'].pop(request['token'], None)
        qqtActivitySend(request)
        qqtActivityRender()

def qqtActivityChoose(index):
    global qqtActivitySelected, qqtActivityActionPage, qqtActivityBalancePage, qqtActivityScroll, qqtActivitySelection
    state = qqtActivityAccountState()
    if state is None: return
    pos = qqtActivityPage * 6 + index
    if pos < 0 or pos >= len(state['list']): return
    if qqtActivityChannel=='special':qqtSpecialRulesClose()
    else:qqtLuckyRulesClose()
    qqtActivitySelected = state['list'][pos][0]
    qqtActivityScroll = qqtActivitySelection = 0
    qqtActivityActionPage = 0
    qqtActivityBalancePage = 0
    qqtActivityRead(qqtActivitySelected)
    qqtActivityRender()

def qqtActivityTurn(direction, actions=0):
    global qqtActivityPage, qqtActivityActionPage
    state = qqtActivityAccountState()
    if state is None: return
    if actions:
        view = state['views'].get(qqtActivitySelected, {'actions': []})
        entries = view['actions']
        if view.get('lottery'): entries = view.get('prizes',[])
        qqtActivityActionPage = max(0, min((max(1, len(entries))-1)//10, qqtActivityActionPage + direction))
    else:
        qqtActivityPage = max(0, min((max(1, len(state['list']))-1)//6, qqtActivityPage + direction))
    qqtActivityRender()

def qqtActivityRefresh(this=None):
    state = qqtActivityAccountState()
    if state is None: return
    if state['pending']:
        state['message'] = '有一笔操作等待确认，请使用查询/重试。'
    else:
        state['message'] = '正在刷新活动…'
        qqtActivityRead(qqtActivitySelected)
    qqtActivityRender()

def qqtActivityMaterialName(item):
    names = {0:'糖币',32005:'糖果',32006:'礼盒',32738:'星星'}
    if item in names: return names[item]
    info=globals().get('itemList',{}).get(item)
    if info is None:
        try:
            import itemCFG
            info=itemCFG.itemList.get(item)
        except ImportError:pass
    if info is not None:return info[2]
    return '材料%d' % item


def qqtActivityNextBalance():
    global qqtActivityBalancePage
    qqtActivityBalancePage += 1
    qqtActivityRender()

qqtActivityScroll = 0
qqtActivitySelection = 0
qqtActivitySavedVisibility = {}
qqtActivityScrollUpdating = 0
qqtTaskRoot = 'UI.shop.taskDlg'

def qqtActivityIcon(item):
    if not item:return 'object/ui/lucky/coin.img'
    info=globals().get('itemList',{}).get(item)
    if info is None:
        try:
            import itemCFG
            info=itemCFG.itemList.get(item)
        except ImportError:pass
    if info is None:return 'res/uires/shop/salou.img'
    return 'res/uires/icon/%s/%s%d.img'%(info[0],info[0],info[1])


def qqtActivitySetIcon(path,item,size):
    qqtActivityDrawIcon(path,qqtActivityIcon(item),size,size)

def qqtActivitySelectRow(index):
    global qqtActivitySelection
    qqtActivitySelection = qqtActivityScroll + index
    qqtActivityRender()

def qqtActivityExchange():
    state=qqtActivityAccountState()
    if state is None:return
    actions=qqtActivitySpecialActions(state['views'].get(qqtActivitySelected,{}))
    if qqtActivitySelection>=len(actions):return
    action=actions[qqtActivitySelection]
    quantity=1
    if action[0]=='cashout':quantity=qqtActivityQuantity()
    if quantity:qqtActivityAct(action[0],quantity)
    else:
        state['message']='请输入 1 到 9999 的数量。'
        qqtActivityRender()

def qqtActivityScrolled():
    global qqtActivityScroll
    if qqtActivityScrollUpdating: return
    qqtActivityScroll = max(0,int(Win_GetPos(qqtActivityPath('scroll'))))
    qqtActivityRender()

def qqtActivityNextPeriod():
    state = qqtActivityAccountState()
    if state is None or not state['list']: return
    ids = [row[0] for row in state['list']]
    index = 0
    if qqtActivitySelected in ids: index = (ids.index(qqtActivitySelected)+1)%len(ids)
    # Shared protocol helper uses a six-entry list offset.
    global qqtActivityPage
    qqtActivityPage = index//6
    qqtActivityChoose(index%6)

def qqtActivityEither(condition,yes,no):
    if condition: return yes
    return no

def qqtActivityTick(this):
    if not qqtActivityOpenFlag:
        Win_Timer(this,0)
        return
    if not qqtActivityCanAct() or (qqtActivityChannel=='special' and not Win_IsVisible(qqtTaskRoot)):
        qqtActivityClose()
        return
    previous=qqtActivityAccount
    if qqtActivityAccountState() is None: return qqtActivityClose()
    if previous!=qqtActivityAccount: qqtActivityRead()
    qqtActivityRecover(previous!=qqtActivityAccount)
    drain=getattr(qqtActivityBuiltins,'qqtDrainAdventureNotices',None)
    if drain: drain()
    qqtActivityRender()
    Win_Timer(this,250)

def qqtActivityTaskVisibility(special):
    global qqtActivitySavedVisibility
    if special:
        if not qqtActivitySavedVisibility:
            for name in qqtNormalTaskNames:
                qqtActivitySavedVisibility[name]=Win_IsVisible(qqtTaskRoot+'.'+name)
        for name in qqtNormalTaskNames: Win_ShowWidget(qqtTaskRoot+'.'+name,0)
    else:
        for name,value in qqtActivitySavedVisibility.items(): Win_ShowWidget(qqtTaskRoot+'.'+name,value)
        qqtActivitySavedVisibility={}
    Win_ShowWidget(qqtActivityRoot,special)
    Win_SetImg(qqtTaskRoot,qqtActivityEither(special,'object/ui/task/qqt_task_background.img','object/ui/task/qqt_normal_background.img'))
    # The shared tabs replace the original crown/title strip.
    for name in ('taskMark','taskTitle'):
        if name in qqtNormalTaskNames:Win_ShowWidget(qqtTaskRoot+'.'+name,0)
    Win_SetDrawColor(qqtTaskRoot+'.qqtNormal',*qqtActivityEither(special,(37,134,187,255),(255,255,255,255)))
    Win_SetDrawColor(qqtTaskRoot+'.qqtSpecial',*qqtActivityEither(special,(255,255,255,255),(37,134,187,255)))
    Win_SetImg(qqtTaskRoot+'.qqtNormal',qqtActivityEither(not special,'object/ui/task/qqt_tab_active.img','object/ui/task/qqt_tab.img'))
    Win_SetImg(qqtTaskRoot+'.qqtSpecial',qqtActivityEither(special,'object/ui/task/qqt_tab_active.img','object/ui/task/qqt_tab.img'))

def qqtActivityOpen(this=None):
    global qqtActivityOpenFlag,qqtActivityChannel,qqtActivityScroll,qqtActivitySelection
    if Win_GetCurScreen()!='shop': return
    if qqtActivityAccountState() is None: return
    if qqtActivityChannel in ('lottery','bubble','wing'): qqtActivityClose()
    qqtActivityChannel='special'
    qqtSpecialRulesClose()
    # Capture the original task dialog; never capture a second shop panel.
    ui_setCapture(qqtTaskRoot)
    qqtActivityOpenFlag=1
    qqtActivityAccountState().pop('exchangeScrollRange',None)
    qqtActivityScroll=qqtActivitySelection=0
    qqtActivityTaskVisibility(1)
    Win_SetText(qqtActivityPath('quantity'),'1')
    qqtActivityRead()
    qqtActivityRecover(True)
    qqtActivityRender()
    Win_Timer(qqtActivityRoot+'.timer',250)

def qqtActivityClose(this=None):
    global qqtActivityOpenFlag
    if qqtActivityChannel=='lottery': qqtLuckyHide()
    elif qqtActivityChannel in ('bubble','wing'): qqtBubbleHide()
    else:qqtSpecialRulesClose()
    qqtActivityOpenFlag=0
    Win_ShowWidget(qqtActivityRoot+'.selector',0)
    qqtActivityTaskVisibility(0)
    Win_Timer(qqtActivityRoot+'.timer',0)

def qqtActivityNormal(this=None):
    qqtActivityClose()
    ui_setCapture(qqtTaskRoot)

qqtActivityTitleColor=(22,44,62,255)
qqtActivityBodyColor=(45,61,72,255)
qqtActivityMutedColor=(90,104,113,255)
qqtActivityValueColor=(126,73,12,255)
qqtActivityWarningColor=(153,58,36,255)

def qqtActivityPath(name):
    if name in ('activity','activityTitle','arrow','rules','refresh','retry','balanceNext','balance0','balance1','material0','material1','materialIcon0','materialIcon1','dropEnd','claimEnd'):
        return qqtActivityRoot+'.overview.'+name
    if name in ('signinIcon','signinName','signinStatus','claim','buyIcon','buyName','buyStatus','buy','quotaNext') or name.startswith('quota'):
        return qqtActivityRoot+'.daily.'+name
    if name in ('go','icon','heading','cost','limit','quantity','quantityLabel','scroll','status','rewardTitle') or name.startswith('row'):
        return qqtActivityRoot+'.exchange.'+name
    return qqtActivityRoot+'.'+name

def qqtActivityShort(s,cells):
    # Keep whole GBK characters. Full names/conditions remain in the rules.
    if len(s)<=cells:return s
    pos=0
    while pos<len(s):
        n=1
        if ord(s[pos])>=128:n=2
        if pos+n>max(0,cells-2):break
        pos+=n
    return s[:pos]+'…'


def qqtActivitySpecialActions(view):
    rows=[]
    for a in view.get('actions',[]):
        if a[0] in ('signin','buy-candy','draw'):continue
        if a[0]=='cashout':
            window=view.get('cashout-window')
            if window and not (window[0]<=long(view['state'][2])<window[1]):continue
        rows.append(a)
    return rows

def qqtActivityDirect(key):
    qqtActivityAct(key,1)

def qqtActivityExchange():
    state=qqtActivityAccountState()
    if state is None:return
    actions=qqtActivitySpecialActions(state['views'].get(qqtActivitySelected,{}))
    if qqtActivitySelection>=len(actions):return
    a=actions[qqtActivitySelection];quantity=1
    if a[0]=='cashout':quantity=qqtActivityQuantity()
    qqtActivityAct(a[0],quantity)

def qqtActivityDate(value):
    return qqtActivityTime.strftime('%m/%d %H:%M',qqtActivityTime.gmtime(long(value)+28800))

# Independent 特殊活动 rules controller. No business state is stored in
# qqtActivityAccounts or selected through the other page's active channel.
class QQTSpecialRulesController:
    def __init__(self):
        self.root='UI.shop.taskDlg.qqtActivities.rulesDialog';self.opened=False;self.generation=0
        self.account=0;self.activity='';self.revision='';self.title='特殊活动'
        self.request=None;self.draft=None;self.data=None;self.message=''
        self.offset=0;self.scrollRange=None;self.updating=False

    def open(self):
        if not qqtActivityOpenFlag or qqtActivityChannel!='special' or not qqtActivitySelected:return
        account=long(GetLocalUin())
        if account<1 or account>long('4294967295'):return
        if self.opened and self.account==account and self.activity==qqtActivitySelected:
            ui_setCapture(self.root);return
        self.close(False)
        self.account=account;self.activity=qqtActivitySelected;self.opened=True
        Win_ShowWidget(self.root,1);ui_setCapture(self.root)
        self.refresh()

    def close(self,capture=True):
        wasOpen=self.opened
        qqtRulesCancel(self);self.generation+=1;self.opened=False
        self.account=0;self.activity='';self.revision='';self.title='特殊活动'
        self.draft=None;self.data=None;self.message='';self.offset=0;self.scrollRange=None
        Win_ShowWidget(self.root,0)
        if capture and wasOpen and qqtActivityOpenFlag and qqtActivityChannel=='special' and Win_GetCurScreen()=='shop':
            ui_setCapture('UI.shop.taskDlg')

    def refresh(self):
        if not self.opened:return
        if long(GetLocalUin())!=self.account or Win_GetCurScreen()!='shop':
            self.close(False);return
        qqtRulesCancel(self);self.generation+=1
        self.draft=None;self.data=None;self.revision='';self.offset=0;self.scrollRange=None
        self.message='正在刷新活动配置…'
        qqtRulesSend(self,'view');self.render()

    def read(self,offset):
        self.message='正在读取当前活动规则…'
        qqtRulesSend(self,'rules',offset);self.render()

    def receive(self,parsed,request):
        if not self.opened or self.account!=request['account'] or self.generation!=request['generation'] or self.activity!=request['activity']:return
        if parsed['result']:
            self.fail(parsed['result'][1]);return
        if request['kind']=='view':
            record=parsed.get('state')
            if not record or record[0]!=self.activity:raise ValueError('rule configuration')
            self.revision=record[1];self.title=record[3]
            self.draft={'rules':[],'rule-emphasis':[]}
            self.read(0);return
        if request['revision']!=self.revision:raise ValueError('rule revision')
        self.draft,nextOffset=qqtRulesAppendPage(self.draft,parsed,request)
        if nextOffset is not None:
            self.read(nextOffset);return
        self.data=self.draft;self.draft=None;self.message=''
        self.render()

    def fail(self,message):
        qqtRulesCancel(self);self.draft=None;self.data=None;self.message=message
        self.render()

    def scroll(self):
        if not self.opened or self.updating or self.request or self.data is None:return
        self.offset=max(0,int(Win_GetPos(self.root+'.scroll')))
        self.render()

    def tick(self):
        if not self.opened:return
        if long(GetLocalUin())!=self.account or Win_GetCurScreen()!='shop':
            self.close(False);return
        if self.request and qqtActivityTime.time()>=self.request['deadline']:
            self.fail('读取未完成，请点击刷新重试。');return
        self.render()

    def render(self):
        if not self.opened:return
        if long(GetLocalUin())!=self.account:
            self.close(False);return
        data=self.data or {};lines=data.get('rules',[])
        self.offset=max(0,min(self.offset,max(0,len(lines)-9)))
        title=data.get('rule-title',qqtActivityShort(self.title,30)+' · 规则')
        Win_SetText(self.root+'.title',title)
        for i in range(9):
            index=self.offset+i;caption='';color=qqtActivityMutedColor
            if index<len(lines):
                heading,caption=lines[index]
                if heading:color=qqtActivityTitleColor
                if index in data.get('rule-emphasis',[]):color=qqtActivityWarningColor
            if self.message:
                caption=''
                if i==0:caption=qqtActivityShort(self.message,42)
            Win_SetText(self.root+'.line'+str(i),caption)
            Win_SetDrawColor(self.root+'.line'+str(i),*color)
        self.updating=True
        try:
            limit=max(1,len(lines)-9)
            if self.scrollRange!=limit:
                Win_SetRange(self.root+'.scroll',limit);self.scrollRange=limit
            if Win_GetPos(self.root+'.scroll')!=self.offset:Win_SetPos(self.root+'.scroll',self.offset)
        finally:self.updating=False
        scroll=bool(len(lines)>9 and not self.message)
        Win_EnableWidget(self.root+'.scroll',scroll)
        Win_ShowWidget(self.root+'.scroll',scroll);Win_ShowWidget(self.root+'.hint',scroll)

qqtSpecialRules=QQTSpecialRulesController()
def qqtSpecialRulesOpen():qqtSpecialRules.open()
def qqtSpecialRulesClose(this=None):qqtSpecialRules.close()
def qqtSpecialRulesScroll():qqtSpecialRules.scroll()
def qqtSpecialRulesRefresh():qqtSpecialRules.refresh()
def qqtSpecialRulesRender():qqtSpecialRules.tick()

def qqtActivityRender():
    global qqtActivityScroll,qqtActivitySelection,qqtActivityScrollUpdating
    if qqtActivityChannel=='lottery':return qqtLuckyRender()
    if qqtActivityChannel in ('bubble','wing'):return qqtBubbleRender()
    if not qqtActivityOpenFlag:return
    state=qqtActivityAccountState()
    if state is None:return
    view=state['views'].get(qqtActivitySelected,{})
    path=qqtActivityPath
    title='暂无开放活动'
    if state['list']:title='正在读取活动…'
    if view:title=view['state'][3]
    multiple=len(state['list'])>1
    for name in ('activity','arrow'):Win_ShowWidget(path(name),multiple)
    Win_ShowWidget(path('activityTitle'),not multiple)
    Win_SetText(path('activity'),qqtActivityShort(title,20))
    Win_SetText(path('activityTitle'),qqtActivityShort(title,23))
    Win_EnableWidget(path('rules'),bool(view))
    Win_EnableWidget(path('refresh'),not state['pending'])
    balances=view.get('balances',[])
    if not balances and view:balances=[(32005,view['wallet'][1]),(32006,view['wallet'][2])]
    offset=(qqtActivityBalancePage%max(1,(len(balances)+1)//2))*2
    for i in range(2):
        exists=offset+i<len(balances)
        for key in ('materialIcon','material','balance'):Win_ShowWidget(path(key+str(i)),exists)
        if exists:
            item,n=balances[offset+i]
            qqtActivitySetIcon(path('materialIcon'+str(i)),item,23)
            Win_SetText(path('material'+str(i)),qqtActivityShort(qqtActivityMaterialName(item),5))
            Win_SetText(path('balance'+str(i)),str(n))
    Win_ShowWidget(path('balanceNext'),len(balances)>2)
    dates=view.get('dates')
    Win_SetText(path('dropEnd'),qqtActivityEither(dates,'掉落至 '+qqtActivityDate(dates and dates[1] or 0),''))
    Win_SetText(path('claimEnd'),qqtActivityEither(dates,'兑换至 '+qqtActivityDate(dates and dates[2] or 0),''))
    bykey=dict([(a[0],a) for a in view.get('actions',[])])
    can=not state['pending'] and not state.get('recoveryError') and qqtActivityCanAct()
    for key,names in [('signin',('signinIcon','signinName','signinStatus','claim')),('buy-candy',('buyIcon','buyName','buyStatus','buy'))]:
        row=bykey.get(key)
        for n in names:Win_ShowWidget(path(n),bool(row))
        if not row:continue
        qqtActivitySetIcon(path(names[0]),row[4],18)
        if key=='signin':
            caption='%s ×%d'%(qqtActivityMaterialName(row[4]),row[5])
            status=qqtActivityEither(row[6],'已领取','未领取')
            button=qqtActivityEither(row[6],'已领取','领取')
        else:
            caption='%d糖币/个'%row[3];status='已购 %d/%d'%(row[6],row[7]);button='购买'
        Win_SetText(path(names[1]),qqtActivityShort(caption,15))
        Win_SetText(path(names[2]),qqtActivityShort(status,12))
        Win_SetText(path(names[3]),button)
        Win_EnableWidget(path(names[3]),bool(row[8] and can and (key=='signin' or view['wallet'][0]>=row[3])))
    quotas=view.get('quotas',[]);metadata=view.get('quota-items',{})
    for i in range(3):
        exists=i<len(quotas)
        for n in ('quotaName','quotaValue','quotaLimit'):Win_ShowWidget(path(n+str(i)),exists)
        if exists:
            q=quotas[i];label=q[1]
            if q[0] in metadata:
                item,prefix=metadata[q[0]];label=prefix+qqtActivityMaterialName(item)
            Win_SetText(path('quotaName'+str(i)),qqtActivityShort(label,12))
            Win_SetText(path('quotaValue'+str(i)),str(q[2]))
            Win_SetText(path('quotaLimit'+str(i)),'/ '+str(q[3]))
    actions=qqtActivitySpecialActions(view)
    qqtActivitySelection=max(0,min(qqtActivitySelection,max(0,len(actions)-1)))
    qqtActivityScroll=max(0,min(qqtActivityScroll,max(0,len(actions)-3)))
    qqtActivityScrollUpdating=1
    try:
        limit=max(1,len(actions)-3)
        if state.get('exchangeScrollRange')!=limit:
            Win_SetRange(path('scroll'),limit);state['exchangeScrollRange']=limit
        if Win_GetPos(path('scroll'))!=qqtActivityScroll:Win_SetPos(path('scroll'),qqtActivityScroll)
    finally:qqtActivityScrollUpdating=0
    Win_ShowWidget(path('scroll'),len(actions)>3)
    Win_SetText(path('rewardTitle'),'奖励兑换（%d）'%len(actions))
    for i in range(3):
        rowpath=path('row'+str(i));index=qqtActivityScroll+i;exists=index<len(actions)
        Win_ShowWidget(rowpath,exists)
        if exists:
            row=actions[index]
            Win_SetImg(rowpath,qqtActivityEither(index==qqtActivitySelection,'object/ui/task/qqt_reward_selected.img','object/ui/task/qqt_reward_row.img'))
            Win_SetText(rowpath+'.name',qqtActivityShort(row[1],22))
            note='免费'
            if row[3]:note='%d %s'%(row[3],qqtActivityMaterialName(row[2]))
            Win_SetText(rowpath+'.cost',qqtActivityShort(note,9))
            qqtActivitySetIcon(rowpath+'.icon',row[4],26)
    for name in ('icon','heading','cost','limit','go'):Win_ShowWidget(path(name),bool(actions))
    variable=0
    if actions:
        row=actions[qqtActivitySelection];variable=row[0]=='cashout'
        qqtActivitySetIcon(path('icon'),row[4],43)
        Win_SetText(path('heading'),qqtActivityShort(row[1]+' ×'+str(row[5]),33))
        Win_SetText(path('limit'),'本期已兑 %d/%d'%(row[6],row[7]))
        owned=dict(balances).get(row[2],0)
        if not row[2]:owned=view['wallet'][0]
        missing=max(0,row[3]-owned)
        caption='免费领取'
        if row[3]:caption='%s %d %s'%(qqtActivityEither(missing,'还差','需要'),missing or row[3],qqtActivityMaterialName(row[2]))
        Win_SetText(path('cost'),qqtActivityShort(caption,20))
        Win_SetDrawColor(path('cost'),*qqtActivityEither(missing,qqtActivityWarningColor,qqtActivityValueColor))
        button='兑换'
        if not row[8]:button=qqtActivityEither(row[7] and row[6]>=row[7],'已兑换','未开放')
        elif missing:button='材料不足'
        Win_SetText(path('go'),button)
        Win_EnableWidget(path('go'),bool(can and row[8] and not missing))
    for name in ('quantity','quantityLabel'):Win_ShowWidget(path(name),variable)
    Win_ShowWidget(path('limit'),bool(actions) and not variable)
    Win_EnableWidget(path('quantity'),can)
    request=state['pending'] or state.get('readRequest')
    retry=request and qqtActivityTime.time()>=request['deadline']
    Win_ShowWidget(path('retry'),bool(retry));Win_ShowWidget(path('refresh'),not retry)
    message=state['message']
    if retry and state['pending'] and state['pending'].get('autoRetries',0)>=3:message='结果待核对，请重试；不会重复扣除。'
    elif retry:message='正在核对原请求，不会重复扣除。'
    Win_SetText(path('status'),qqtActivityShort(message,43))
    Win_ShowWidget(path('status'),bool(message));Win_ShowWidget(path('rewardTitle'),not message)
    qqtSpecialRulesRender()

class QQTActivityLabel(TLabel):
    initlayer=2;textsize=12;textEdgeType=-1;textstyle=24;drawcolor=qqtActivityBodyColor;caption=''

def qqtActivityLabel(rect,caption='',color=qqtActivityBodyColor):
    class Label(QQTActivityLabel):pass
    Label.rect,Label.caption,Label.drawcolor=rect,caption,color
    return Label

def qqtActivityImage(rect,image='',draw=None):
    class Picture(TStatic):initlayer=1
    Picture.rect,Picture.bkimage=rect,image
    if draw is not None:
        Picture.bkimage=image or 'res/uires/shop/salou.img'
        Picture.bkImgDrawRect=(0,0,draw,draw)
    return Picture

def qqtActivityButton(rect,caption,callback,tab=0):
    class Button(TButton):
        initlayer=3;bkimage='object/ui/task/qqt_white64.img'
        framescheme=[(0,0,0,0,0,0,1,1)]
        drawcolor=(23,74,108,255);textEdgeType=-1;textsize=12
        textstyle=dt_center|dt_vcenter
        def OnClick(this):callback()
    if tab:Button.bkimage='object/ui/task/qqt_tab.img'
    Button.rect,Button.caption=rect,caption
    return Button

def qqtActivityScrollWidget(rect,callback):
    class Scroll(TVScroll):
        range=0;pos=0;initlayer=3
        class children:
            class spinup(TSpinDec):rect=(0,-19,16,17);bkimage='object/ui/task/qqt_scroll_up.img';framescheme=[(0,0,2,2,3,3,1,1)]
            class spindown(TSpinInc):bkimage='object/ui/task/qqt_scroll_down.img';framescheme=[(0,0,2,2,3,3,1,1)]
            class blockbtn(TScrollBtn):rect=(0,0,16,25);bkimage='object/ui/task/qqt_scroll_thumb.img';framescheme=[(0,0,0,0,0,0,0,0)]
    Scroll.rect=rect;Scroll.OnPosChange=callback
    Scroll.bkimage='object/ui/task/qqt_scroll_track%d.img'%rect[3]
    Scroll.children.spindown.rect=(0,rect[3]+3,16,17)
    return Scroll

class QQTSpecialActivities(TStatic):
    rect=(0,0,400,500);visible=0;initlayer=3
    class children:
        class overview(TStatic):
            rect=(61,74,287,89);bkimage='object/ui/task/qqt_overview.img'
            class children:pass
        class daily(TStatic):
            rect=(61,169,287,130);bkimage='object/ui/task/qqt_daily.img'
            class children:pass
        class exchange(TStatic):
            rect=(61,305,287,194);bkimage='object/ui/task/qqt_rewards.img'
            class children:pass
        class timer(TStatic):rect=(0,0,1,1);visible=0;OnTimer=qqtActivityTick
        class rulesDialog(TStatic):
            rect=(28,119,368,326);visible=0;initlayer=100;bkimage='object/ui/task/qqt_rules_dialog.img'
            class children:pass

q=QQTSpecialActivities.children.overview.children
q.activityTitle=qqtActivityLabel((12,12,142,14),'',qqtActivityTitleColor)
q.activity=qqtActivityButton((8,5,145,25),'',qqtActivityNextPeriod);q.activity.bkimage='object/ui/task/qqt_white145.img'
q.arrow=qqtActivityImage((133,9,17,17),'object/ui/task/qqt_scroll_down.img')
q.rules=qqtActivityButton((160,5,68,25),'活动规则',qqtSpecialRulesOpen);q.rules.bkimage='object/ui/task/qqt_white68.img'
q.refresh=qqtActivityButton((234,5,43,25),'刷新',qqtActivityRefresh);q.refresh.bkimage='object/ui/task/qqt_white43.img'
q.retry=qqtActivityButton((234,5,43,25),'重试',qqtActivityRetry);q.retry.bkimage='object/ui/task/qqt_white43.img'
q.balanceNext=qqtActivityButton((136,37,17,23),'>',qqtActivityNextBalance);q.balanceNext.bkimage='object/ui/task/qqt_white17.img'
for i,x in enumerate((12,154)):
    setattr(q,'materialIcon'+str(i),qqtActivityImage((x,36,23,23),draw=23))
    setattr(q,'material'+str(i),qqtActivityLabel((x+29,42,32,14),'',qqtActivityMutedColor))
    setattr(q,'balance'+str(i),qqtActivityLabel((x+65,42,49,14),'',qqtActivityValueColor))
q.dropEnd=qqtActivityLabel((12,68,132,14),'',qqtActivityMutedColor)
q.claimEnd=qqtActivityLabel((154,68,132,14),'',qqtActivityMutedColor)
q=QQTSpecialActivities.children.daily.children
q.title=qqtActivityLabel((12,6,100,14),'每日获取',qqtActivityTitleColor)
for stem,y in [('signin',26),('buy',53)]:
    setattr(q,stem+'Icon',qqtActivityImage((12,y,18,18),draw=18))
    setattr(q,stem+'Name',qqtActivityLabel((35,y+3,94,14)))
    setattr(q,stem+'Status',qqtActivityLabel((133,y+3,72,14),'',qqtActivityMutedColor))
q.claim=qqtActivityButton((211,23,64,25),'领取',lambda:qqtActivityDirect('signin'))
q.buy=qqtActivityButton((211,50,64,25),'购买',lambda:qqtActivityDirect('buy-candy'))
for i in range(3):
    x=12+i*90
    setattr(q,'quotaName'+str(i),qqtActivityLabel((x,89,82,14),'',qqtActivityMutedColor))
    setattr(q,'quotaValue'+str(i),qqtActivityLabel((x,107,30,14),'',qqtActivityValueColor))
    setattr(q,'quotaLimit'+str(i),qqtActivityLabel((x+32,107,50,14),'',qqtActivityMutedColor))
q=QQTSpecialActivities.children.exchange.children
q.rewardTitle=qqtActivityLabel((12,7,150,14),'奖励兑换',qqtActivityTitleColor)
q.status=qqtActivityLabel((12,7,263,14),'',qqtActivityWarningColor)
q.icon=qqtActivityImage((12,139,43,43),draw=43)
q.heading=qqtActivityLabel((64,133,207,14),'',qqtActivityTitleColor)
q.limit=qqtActivityLabel((64,151,128,14),'',qqtActivityMutedColor)
q.cost=qqtActivityLabel((64,171,128,14),'',qqtActivityValueColor)
q.quantityLabel=qqtActivityLabel((64,151,30,14),'数量',qqtActivityMutedColor)
class QQTActivityQuantity(TEdit):rect=(100,148,50,20);caption='1';maxchar=4
q.quantity=QQTActivityQuantity
q.go=qqtActivityButton((201,157,74,28),'兑换',qqtActivityExchange)
q.go.bkimage='object/ui/task/qqt_exchange74.img';q.go.drawcolor=(255,242,194,255)
q.scroll=qqtActivityScrollWidget((266,47,16,55),qqtActivityScrolled)
def qqtActivityActionRow(index):
    class Row(TButton):
        rect=(7,27+index*32,257,30);initlayer=2;bkimage='object/ui/task/qqt_reward_row.img'
        framescheme=[(0,0,0,0,0,0,0,0)]
        def OnClick(this):qqtActivitySelectRow(index)
        class children:pass
    Row.children.icon=qqtActivityImage((4,2,26,26),draw=26)
    Row.children.name=qqtActivityLabel((35,9,146,14))
    Row.children.cost=qqtActivityLabel((196,9,58,14))
    # Retail LABELs receive pointer hits by default. Static children return
    # the parent row from native hit-testing, including name/cost/icon clicks.
    Row.children.name.style=32768
    Row.children.cost.style=32768
    return Row
for i in range(3):setattr(q,'row'+str(i),qqtActivityActionRow(i))
q=QQTSpecialActivities.children.rulesDialog.children
q.title=qqtActivityLabel((38,37,277,14),'活动规则',(255,255,255,255))
q.cross=qqtActivityButton((321,30,22,22),'',qqtSpecialRulesClose);q.cross.bkimage='object/ui/common/btn_cross.img';q.cross.framescheme=[(0,0,2,2,3,3,1,1)]
q.confirm=qqtActivityButton((286,277,44,32),'',qqtSpecialRulesClose);q.confirm.bkimage='object/ui/common/btn_confirm.img';q.confirm.framescheme=[(0,0,2,2,3,3,1,1)]
q.refresh=qqtActivityButton((236,277,43,25),'刷新',qqtSpecialRulesRefresh);q.refresh.bkimage='object/ui/task/qqt_white43.img'
q.footer=qqtActivityLabel((38,284,190,14),'以本期服务器配置为准。',qqtActivityMutedColor)
q.hint=qqtActivityLabel((38,237,270,14),'滚动查看完整规则',(255,255,255,255))
q.scroll=qqtActivityScrollWidget((315,92,16,115),qqtSpecialRulesScroll)
for i in range(9):setattr(q,'line'+str(i),qqtActivityLabel((38,75+i*17,267,14)))

# Preserve the native window, task buttons and callbacks. The original task
# name moves below the shared tabs so it remains visible in the normal view.
qqtNormalTask=UI_children_shop.children.taskDlg
qqtNormalTaskNames=[]
if not getattr(qqtNormalTask,'qqtSpecialActivitiesInstalled',0):
    qqtNormalTask.qqtSpecialActivitiesInstalled=1
    for name,widget in qqtNormalTask.children.__dict__.items():
        if name.startswith('__') or not hasattr(widget,'rect') or name=='crossBtn':continue
        qqtNormalTaskNames.append(name)
    if hasattr(qqtNormalTask.children,'taskName'):
        qqtNormalTask.children.taskName.rect=(146,74,205,14)
        qqtNormalTask.children.taskName.textsize=12
        qqtNormalTask.children.taskName.drawcolor=qqtActivityTitleColor
    qqtNormalTask.children.qqtActivities=QQTSpecialActivities
    qqtNormalTask.children.qqtNormal=qqtActivityButton((61,35,138,28),'常规任务',qqtActivityNormal,1)
    qqtNormalTask.children.qqtSpecial=qqtActivityButton((210,35,138,28),'特殊活动',qqtActivityOpen,1)
    qqtNormalTask.children.qqtNormal.bkimage='object/ui/task/qqt_tab_active.img'
    qqtNormalTask.children.qqtNormal.drawcolor=(255,255,255,255)

qqtTaskOldShow=qqtNormalTask.__dict__.get('OnSelfShow')
qqtTaskOldHide=qqtNormalTask.__dict__.get('OnSelfHide')

def qqtTaskShow(*args):
    # Native task replies re-show this same window. Repeated show preserves
    # the selected activity and its read instead of navigating to normal.
    if qqtActivityOpenFlag and qqtActivityChannel=='lottery':qqtActivityClose()
    result=None
    if qqtTaskOldShow:result=qqtTaskOldShow(*args)
    qqtActivityTaskVisibility(bool(qqtActivityOpenFlag and qqtActivityChannel=='special'))
    return result

def qqtTaskHide(*args):
    # Clear at the real close boundary, including a close/reopen before the
    # 250ms activity timer gets another chance to run.
    if qqtActivityOpenFlag and qqtActivityChannel=='special':qqtActivityClose()
    if qqtTaskOldHide:return qqtTaskOldHide(*args)
qqtNormalTask.OnSelfShow=qqtTaskShow
qqtNormalTask.OnSelfHide=qqtTaskHide


def qqtWrapTaskRefresh(original):
    def refresh(*args):
        result=original(*args)
        if qqtActivityOpenFlag and qqtActivityChannel=='special':qqtActivityTaskVisibility(1)
        elif 'taskMark' in qqtNormalTaskNames:Win_ShowWidget(qqtTaskRoot+'.taskMark',0)
        return result
    return refresh
for qqtTaskRefreshName in ('UpdateTaskSysUi','UpdateCurTaskPanel'):
    if qqtTaskRefreshName in globals():globals()[qqtTaskRefreshName]=qqtWrapTaskRefresh(globals()[qqtTaskRefreshName])

# Original list controls form an actual activity dropdown, not a cycling button.
qqtActivitySelectorPage=0
qqtActivitySelectorRoot=qqtActivityRoot+'.selector'
def qqtActivitySelectorClose():
    Win_ShowWidget(qqtActivitySelectorRoot,0)
    if qqtActivityOpenFlag:ui_setCapture(qqtTaskRoot)
def qqtActivitySelectorRender():
    state=qqtActivityAccountState()
    if state is None:return
    for i in range(5):
        index=qqtActivitySelectorPage*5+i;path=qqtActivitySelectorRoot+'.entry'+str(i)
        Win_ShowWidget(path,index<len(state['list']))
        if index<len(state['list']):Win_SetText(path,qqtActivityShort(state['list'][index][2],40))
    Win_EnableWidget(qqtActivitySelectorRoot+'.previous',qqtActivitySelectorPage>0)
    Win_EnableWidget(qqtActivitySelectorRoot+'.next',(qqtActivitySelectorPage+1)*5<len(state['list']))
def qqtActivitySelectorOpen():
    global qqtActivitySelectorPage
    state=qqtActivityAccountState()
    if state is None or len(state['list'])<2:return
    ids=[r[0] for r in state['list']]
    qqtActivitySelectorPage=0
    if qqtActivitySelected in ids:qqtActivitySelectorPage=ids.index(qqtActivitySelected)//5
    qqtActivitySelectorRender();Win_ShowWidget(qqtActivitySelectorRoot,1);ui_setCapture(qqtActivitySelectorRoot)
def qqtActivitySelectorTurn(direction):
    global qqtActivitySelectorPage
    state=qqtActivityAccountState()
    if state is None:return
    qqtActivitySelectorPage=max(0,min((max(1,len(state['list']))-1)//5,qqtActivitySelectorPage+direction))
    qqtActivitySelectorRender()
def qqtActivitySelectorChoose(index):
    global qqtActivityPage
    index+=qqtActivitySelectorPage*5
    qqtActivityPage=index//6
    qqtActivitySelectorClose();qqtActivityChoose(index%6)
class QQTActivitySelector(TStatic):
    rect=(61,108,287,174);visible=0;initlayer=80;bkimage='object/ui/task/qqt_selector.img'
    class children:pass
def qqtActivitySelectorRow(index):
    return qqtActivityButton((10,8+index*27,267,25),'',lambda:qqtActivitySelectorChoose(index))
for i in range(5):
    row=qqtActivitySelectorRow(i);row.bkimage='object/ui/task/qqt_selector_row.img'
    setattr(QQTActivitySelector.children,'entry'+str(i),row)
q=QQTActivitySelector.children
q.previous=qqtActivityButton((12,145,43,25),'上一页',lambda:qqtActivitySelectorTurn(-1));q.previous.bkimage='object/ui/task/qqt_white43.img'
q.next=qqtActivityButton((61,145,43,25),'下一页',lambda:qqtActivitySelectorTurn(1));q.next.bkimage='object/ui/task/qqt_white43.img'
q.close=qqtActivityButton((232,145,43,25),'关闭',qqtActivitySelectorClose);q.close.bkimage='object/ui/task/qqt_white43.img'
QQTSpecialActivities.children.selector=QQTActivitySelector
QQTSpecialActivities.children.overview.children.activity.OnClick=lambda this:qqtActivitySelectorOpen()
