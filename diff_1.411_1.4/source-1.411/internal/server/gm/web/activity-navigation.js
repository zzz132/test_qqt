'use strict';
// Both activity editors share navigation only. Configs, complete history
// snapshots and player progress continue to use the existing GM endpoints.
window.GMActivityNavigation=(()=>{
 const clone=value=>JSON.parse(JSON.stringify(value));
 const node=(tag,text,className)=>{const n=document.createElement(tag);if(text!==undefined)n.textContent=text;if(className)n.className=className;return n;};
 const ended=c=>c.status==='published'&&Number.isFinite(Date.parse(c.claim_ends_at))&&Date.parse(c.claim_ends_at)>0&&Date.now()>=Date.parse(c.claim_ends_at);
 const phase=c=>ended(c)?'已结束':c.status!=='published'?'草稿':!c.display_enabled?'已隐藏':Date.now()<Date.parse(c.starts_at)?'待开始':'进行中';
 function summary(previous,current){
  if(!previous)return '创建初始配置';
  const groups=[['已发布公告',['notice']],['公告草稿',['notice_draft']],['名称与说明',['title','description']],['发布状态与开关',['status','display_enabled','claim_enabled','drop_enabled']],['活动时间',['starts_at','earn_ends_at','claim_ends_at','cleanup_at']],['签到与购买',['login','buy','convert']],['对局掉落',['drop_sources','boss_drops']],['探险掉落',['adventure']],['兑换奖励',['offers']],['清理材料',['cleanup_item_ids']],['抽奖规则与奖池',['lottery']]];
  const changed=groups.filter(([,keys])=>keys.some(k=>JSON.stringify(previous[k])!==JSON.stringify(current[k]))).map(([title])=>title);
  return changed.length?'修改'+changed.join('、'):'保存配置（规则未变）';
 }
 function create({onSelect,onCreate,lottery=false,lotteryKind='lottery'}){
  const lotteryName=({'bubble_lottery':'糖泡卡','wing_lottery':'翅膀卡'})[lotteryKind]||'欢乐星';
  const $=id=>document.getElementById(id),tree=$('activityNavigation'),detail=$('activityDetail'),creation=$('activityCreate'),overview=$('activityOverview');
  const historyCache=new Map();let configs=[],active=null,entry=null,section='current',expanded=null,showAll=false,dirty=false,copySource=null,creating=false;
  const latest=id=>configs.find(c=>c.id===id),group=kind=>configs.filter(c=>ended(c)===(kind==='history'));
  const isReadOnly=(c,e)=>Boolean(e?.readOnly||ended(latest(c.id)||c));
  function canLeave(){if(creating)return false;if(!dirty)return true;if(!window.confirm('当前配置有未保存的修改。切换后放弃这些修改，是否继续？'))return false;dirty=false;return true;}
  function markDirty(){if(active&&!isReadOnly(active,entry))dirty=true;}
  $('configFields').addEventListener('input',markDirty);$('configFields').addEventListener('change',markDirty);
  window.addEventListener('beforeunload',e=>{if(dirty){e.preventDefault();e.returnValue='';}});
  function show(mode){detail.hidden=mode!=='detail';creation.hidden=mode!=='create';overview.hidden=mode!=='overview';}
  function metadata(){
   if(!active)return;
   const current=latest(active.id)||active,old=isReadOnly(active,entry),saved=entry||historyCache.get(active.id)?.records?.find(r=>r.config.revision===active.revision);
   $('activityBreadcrumb').textContent=(lottery?lotteryName+'配置':'特殊活动管理')+' / '+(ended(current)?'历史活动':'当前活动')+' / '+current.title+' / 版本 '+active.revision;
   $('activityIdentity').textContent=active.id;
   $('activityVersionMeta').textContent=(old?'只读快照':'当前配置')+' · v'+active.revision+(saved?' · 保存于 '+GMActivityEditor.date(saved.saved_at)+' · '+(saved.actor||'未记录操作者'):'');
   $('historyNotice').textContent=old?'正在回看版本 '+active.revision+'（只读）'+(ended(current)?'；所属活动已结束':'')+'。查看旧记录不会覆盖当前配置。':'';
   $('latest').hidden=!old||ended(current);
   $('save').hidden=old;$('configFields').disabled=old;
  }
  function choose(c,e=null){onSelect(clone(c),e?clone(e):null);}
  function overviewList(){
   show('overview');overview.replaceChildren(node('h2',section==='history'?'历史活动':'当前活动'));
   overview.append(node('p',section==='history'?'往期活动与各自的完整配置记录继续保留，可只读回看或复制为新一期草稿。':'选择左侧活动进行配置，或创建新活动。','help'));
   const values=group(section);
   for(const c of values){const row=node('div',undefined,'activity-overview-entry'),text=node('div'),b=node('button','回看活动 →');b.type='button';text.append(node('strong',c.title),node('small',c.id+' · '+phase(c)+' · 最新版本 '+c.revision));b.onclick=()=>{if(canLeave())choose(c);};row.append(text,b);overview.append(row);}
   if(!values.length)overview.append(node('p',section==='history'?'暂无已结束的活动。':'暂无当前活动。','help'));
  }
  function recordsFor(c){
   const host=node('div',undefined,'activity-versions');host.id='versionList';host.setAttribute('aria-label',c.title+'编辑记录');
   const cache=historyCache.get(c.id),rows=cache?.records||[];
   host.append(node('p','本活动编辑记录'+(rows.length?' · '+rows.length+' 个版本':''),'activity-revision-caption'));
   if(!rows.length){const b=versionButton(c,null,true);host.append(b);host.append(node('p',cache?.error?'读取失败：'+cache.error:cache?.loading?'正在读取版本记录…':'暂无已保存记录','help'));}
   for(const [i,r] of (showAll?rows:rows.slice(0,3)).entries()){
    const previous=rows[i+1]?.config;
    host.append(versionButton(r.config,{...r,summary:summary(previous,r.config)},r.config.revision===c.revision));
   }
   if(rows.length>3){const b=node('button',showAll?'收起更早记录 ↑':'展开更早 '+(rows.length-3)+' 次记录 ↓','activity-more');b.type='button';b.onclick=()=>{showAll=!showAll;renderTree();};host.append(b);}
   const refresh=node('button',cache?.error?'重试读取记录':'刷新本活动记录','activity-more');refresh.type='button';refresh.disabled=!!cache?.loading;refresh.onclick=()=>refreshHistory(true);host.append(refresh);
   return host;
  }
  function versionButton(c,r,isLatest){
   const b=node('button',undefined,'activity-version');b.type='button';b.dataset.revision=c.revision;b.classList.toggle('selected',active?.id===c.id&&active.revision===c.revision);b.setAttribute('aria-current',String(active?.id===c.id&&active.revision===c.revision));
   b.append(node('strong','版本 '+c.revision+(isLatest?' · 当前配置':'')));
   if(r)b.append(node('small',GMActivityEditor.date(r.saved_at)),node('small',r.actor||''),node('small',r.summary));
   b.onclick=()=>{if(!canLeave())return;choose(c,r?{...r,readOnly:!isLatest||ended(latest(c.id)||c)}:null);};return b;
  }
  function renderTree(){
   tree.replaceChildren();
   for(const [key,label] of [['history','历史活动'],['create','创建活动'],['current','当前活动']]){
    const b=node('button',undefined,'activity-root');b.type='button';b.dataset.activitySection=key;b.classList.toggle('selected',section===key);b.setAttribute('aria-expanded',String(section===key));b.append(node('span',key==='create'?'＋':section===key?'▾':'▸','activity-chevron'),node('strong',label));if(key!=='create')b.append(node('small',String(group(key).length),'activity-count'));
    b.onclick=()=>{if(!canLeave())return;if(key==='create'){openCreate(null,true);return;}section=key;showAll=false;const c=latest(active?.id);if(c&&ended(c)===(key==='history'))choose(c);else if(key==='current'&&group(key).length)choose(group(key)[0]);else{expanded=null;renderTree();overviewList();}};tree.append(b);
    if(section!==key||key==='create')continue;
    const list=node('div',undefined,'activity-branches');list.id=key==='current'?'list':'pastList';
    for(const c of group(key)){
     const branch=node('div',undefined,'activity-branch'),button=node('button',undefined,'activity-parent');button.type='button';button.dataset.activityId=c.id;button.setAttribute('aria-expanded',String(expanded===c.id));const title=node('span');title.append(node('span',expanded===c.id?'▾':'▸','activity-chevron'),document.createTextNode(c.title));button.append(title,node('small',phase(c),'activity-phase'));button.onclick=()=>{if(!canLeave())return;if(active?.id===c.id&&expanded===c.id){expanded=null;renderTree();}else choose(c);};branch.append(button);
     if(expanded===c.id)branch.append(recordsFor(c));list.append(branch);
    }
    if(!group(key).length)list.append(node('p',key==='history'?'暂无历史活动':'暂无当前活动','help'));tree.append(list);
   }
  }
  async function refreshHistory(force=false){
   if(!active)return;const id=active.id,config=latest(id);if(!config)return;
   const old=historyCache.get(id);if(!force&&old?.revision===config.revision&&(old.loading||old.records))return;
   const cache={revision:config.revision,loading:true,records:old?.records,error:null};historyCache.set(id,cache);renderTree();
   try{const response=await fetch('/gm/api/activities/history?id='+encodeURIComponent(id),{credentials:'same-origin'});const records=await response.json();if(!response.ok)throw Error(records.error||'读取失败');if(!Array.isArray(records)||records.some(r=>r.config?.id!==id))throw Error('历史记录与所选活动不匹配');if(historyCache.get(id)!==cache||latest(id)?.revision!==cache.revision)return;cache.records=records.sort((a,b)=>b.config.revision-a.config.revision);cache.loading=false;}
   catch(error){if(historyCache.get(id)!==cache)return;cache.loading=false;cache.error=error.message;cache.records=null;}
   if(active?.id===id){renderTree();metadata();}
  }
  function activate(c,e=null){active=clone(c);entry=e?clone(e):null;section=ended(latest(c.id)||c)?'history':'current';expanded=c.id;dirty=false;show('detail');renderTree();metadata();refreshHistory();}
  function setConfigs(values,selectedId=null){
   configs=clone(values);
   for(const [id,cache] of historyCache)if(latest(id)?.revision!==cache.revision)historyCache.delete(id);
   if(selectedId&&latest(selectedId)){choose(latest(selectedId));return;}
   if(active&&latest(active.id)){
    // A list refresh must not silently replace the snapshot being reviewed.
    if(active.revision!==latest(active.id).revision&&entry?.readOnly)choose(active,entry);else choose(latest(active.id));return;
   }
   const c=group('current')[0]||configs[0];if(c)choose(c);else{section='current';renderTree();overviewList();}
  }
  function openCreate(source=null,skipGuard=false){
   if(!skipGuard&&!canLeave())return;copySource=source?clone(source):null;$('createStatus').textContent='';section='create';show('create');renderTree();
   $('createHeading').textContent=source?'复制为新一期草稿':'创建活动';$('copySource').textContent=source?'来源：'+source.title+' · 版本 '+source.revision+'。复制配置，不复制玩家进度和旧期编辑记录。':'使用独立活动编号创建草稿，完成配置后再发布。';
   $('newId').value='';$('newTitle').value=source?source.title+'（新一期）':lottery?'新一期'+lotteryName:'新活动';$('newKind').value=source?.kind||(lottery?lotteryKind:'exchange');$('newKind').disabled=!!source||lottery;$('newId').focus();
  }
  $('latest').onclick=()=>{if(canLeave()&&latest(active?.id))choose(latest(active.id));};
  $('copy').onclick=()=>{if(active)openCreate(active);};
  $('createForm').onsubmit=async e=>{
   e.preventDefault();if(creating)return;const id=$('newId').value.trim(),title=$('newTitle').value.trim();if(!$('createForm').reportValidity())return;
   if(!/^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$/.test(id)||!title){$('createStatus').textContent='请填写有效的活动名称与独立编号。';return;}
   creating=true;$('new').disabled=true;$('createStatus').textContent='正在创建草稿…';
   try{const saved=await onCreate({id,title,kind:$('newKind').value,source:copySource?clone(copySource):null});$('createStatus').textContent='';if(saved&&latest(saved.id))choose(latest(saved.id));}
   catch(error){$('createStatus').textContent=error.message;}
   finally{creating=false;$('new').disabled=false;}
  };
  document.querySelectorAll('[data-editor-tab]').forEach(button=>button.addEventListener('click',()=>{const tab=button.dataset.editorTab;document.querySelectorAll('[data-editor-tab]').forEach(b=>{const selected=b.dataset.editorTab===tab;b.classList.toggle('selected',selected);b.setAttribute('aria-selected',String(selected));});document.querySelectorAll('[data-editor-pane]').forEach(p=>p.hidden=p.dataset.editorPane!==tab);}));
  renderTree();
  return {activate,setConfigs,refresh:()=>refreshHistory(true),isReadOnly,markDirty,confirmLeave:canLeave,openCreate};
 }
 return {create,ended,phase,summary};
})();
