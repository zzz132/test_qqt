'use strict';
(()=>{const $=id=>document.getElementById(id);let current=null;let configs=[];let bundles=[];let adventureCatalog=null;let bossCatalog=null;let selectedRoute=0;let readOnly=false;
const versions=GMActivityNavigation.create({onSelect:select,onCreate:createActivity,lottery:false});
let reloadSerial=0,transactionSerial=0;let noticeEditor=null;
const status=(text,error=false)=>{$('status').textContent=text;$('status').className=error?'error':'success';};
async function api(path,options={}){const r=await fetch('/gm/api/'+path,{credentials:'same-origin',...options});const v=await r.json();if(!r.ok)throw Error(v.error||v.message||JSON.stringify(v));return v;}
function localTime(v){if(!v||v.startsWith('0001-'))return '';return new Date(new Date(v).getTime()+8*3600000).toISOString().slice(0,16);}
function readTime(id){return $(id).value?$(id).value+':00+08:00':'0001-01-01T00:00:00Z';}
function deadlinePreview(c){
 const parts=[];
 if(c.cleanup_item_ids?.length||c.cleanup_at&&!c.cleanup_at.startsWith('0001-'))parts.push('材料清理：'+localTime(c.cleanup_at).replace('T',' '));
 if(c.convert)parts.push('材料换糖币：'+localTime(c.convert.starts_at).replace('T',' ')+' 至 '+localTime(c.convert.ends_at).replace('T',' '));
 $('deadlinePreview').textContent=parts.join('；');
}
function linkDeadline(c){
 if(c.kind==='lottery'||!$('claimEnds').value)return;
 const end=readTime('claimEnds');
 if(c.cleanup_item_ids?.length||c.cleanup_at&&!c.cleanup_at.startsWith('0001-')){c.cleanup_at=end;$('cleanup').value=localTime(end);}
 if(c.convert){
  const last=new Date(new Date(end).getTime()-1+8*3600000);
  let start=last.toISOString().slice(0,10)+'T00:00:00+08:00';
  const activityStart=readTime('starts');if(new Date(start)<new Date(activityStart))start=activityStart;
  c.convert.starts_at=start;c.convert.ends_at=end;
 }
 c.claim_ends_at=end;deadlinePreview(c);
}
$('claimEnds').addEventListener('change',()=>{if(readOnly||!current)return;versions.markDirty();try{const c=JSON.parse($('rules').value);linkDeadline(c);$('rules').value=JSON.stringify(c,null,2);}catch(e){status('请先修正完整规则：'+e.message,true);}});
function routeAdventureView(c){
 c=JSON.parse(JSON.stringify(c));
 for(const r of c.adventure?.routes||[]){
  if(r.candy||r.gift_box)continue;
  const zero=(r.levels||[]).filter(l=>l.difficulty===0);
  if(zero.length===1){r.candy=zero[0].candy;r.gift_box=zero[0].gift_box;delete r.levels;}
 }
 return c;
}
function select(c,entry=null){readOnly=versions.isReadOnly(c,entry);if(!readOnly)c=routeAdventureView(c);versions.activate(c,entry);current=JSON.parse(JSON.stringify(c));$('heading').textContent=c.title;++transactionSerial;$('transactionRows').textContent='';$('title').value=c.title;$('publication').value=c.status;$('display').checked=c.display_enabled;$('claim').checked=c.claim_enabled;$('drop').checked=c.drop_enabled;for(const [a,b]of Object.entries({starts:'starts_at',earnEnds:'earn_ends_at',claimEnds:'claim_ends_at',cleanup:'cleanup_at'}))$(a).value=localTime(c[b]);$('rules').value=JSON.stringify(c,null,2);deadlinePreview(c);renderRules(c);renderAdventure(c);noticeEditor=window.GMActivityNotice.mount($('noticeEditor'),c,{readOnly,onDirty:()=>versions.markDirty(),onSaved:async saved=>{await reload(saved.id);status('公告已保存为版本 '+saved.revision+'；草稿不影响玩家，已发布内容在客户端打开或刷新后读取。');}});}
function editRule(path,value){if(readOnly)return;versions.markDirty();try{const c=JSON.parse($('rules').value);let obj=c;for(const key of path.slice(0,-1))obj=obj[key];obj[path[path.length-1]]=value;$('rules').value=JSON.stringify(c,null,2);}catch(e){status('请先修正完整规则：'+e.message,true);}}
function readRuleNumber(e){
 if(e.dataset.optional==='true'&&e.value===''&&!e.validity.badInput)return undefined;
 if(!e.checkValidity()||!Number.isFinite(e.valueAsNumber))throw Error('请输入有效的'+e.getAttribute('aria-label'));
 return Math.round(e.valueAsNumber*Number(e.dataset.ruleScale));
}
function ruleNumericInput(value,path,label,max=99999999,scale=1,min=0){
 const e=document.createElement('input');e.type='number';e.min=String(min);e.max=String(max);e.step=scale===100?'0.01':'1';
 const optional=['saturday_quantity','sunday_quantity'].includes(path[path.length-1]);
 e.value=optional&&value==null?'':String(value/scale);
 if(optional){e.placeholder='沿用平日';e.dataset.optional='true';}
 e.setAttribute('aria-label',label);e.dataset.rulePath=JSON.stringify(path);e.dataset.ruleScale=String(scale);
 e.oninput=e.onchange=()=>{try{editRule(path,readRuleNumber(e));}catch(err){status(err.message,true);}};
 return e;
}
function renderRules(c){
 const root=$('ruleEditor');root.replaceChildren();
 function input(value,path,label,max=99999999,scale=1){
  const last=path[path.length-1],e=ruleNumericInput(value,path,label,max,scale,last==='min_real_players'?1:0);
  return last==='item_id'?GMActivityEditor.itemField(e,{label:label.replace(/编号$/,''),materialOnly:path[0]==='drop_sources'||path[0]==='boss_drops'}):e;
 }
 function table(title,headers,rows,target=root){const h=document.createElement('h3');h.textContent=title;target.append(h);const wrap=document.createElement('div');wrap.className='rule-table';const t=document.createElement('table'),head=document.createElement('tr');for(const s of headers){const th=document.createElement('th');th.textContent=s;head.append(th);}t.append(head);for(const row of rows){const tr=document.createElement('tr');for(const val of row){const td=document.createElement('td');if(val instanceof Node)td.append(val);else td.textContent=String(val);tr.append(td);}t.append(tr);}wrap.append(t);target.append(wrap);}
 const amounts=items=>(items||[]).map(x=>x.item_id+' × '+x.quantity).join('、');
 const carrier=c.carrier||{competitive_enabled:true,boss_enabled:true,adventure_enabled:true,competitive_delay_seconds:120};
 const carrierBox=document.createElement('fieldset');
 const carrierTitle=document.createElement('legend');carrierTitle.textContent='活动彩雀投放';carrierBox.append(carrierTitle);
 const carrierHelp=document.createElement('p');carrierHelp.className='help';carrierHelp.textContent='彩雀与普通飞鸟独立运行。三种来源均从地图左侧完整飞向右侧，约 3 秒飞完，经过对应落点时投放。普通竞技到指定秒数仅判定一次；竞技 BOSS 击杀及探险最终通关保持原结束时间。未设置过彩雀的历史配置按 120 秒及三种来源启用运行。';carrierBox.append(carrierHelp);
 function setCarrier(key,value){mutateRules(d=>{d.carrier=Object.assign({},carrier,d.carrier||{},{[key]:value});});}
 for(const [key,label] of [['competitive_enabled','普通竞技'],['boss_enabled','竞技 BOSS'],['adventure_enabled','探险最终关']]){const row=document.createElement('label'),box=document.createElement('input');box.type='checkbox';box.checked=carrier[key];box.setAttribute('aria-label','彩雀'+label);box.onchange=()=>setCarrier(key,box.checked);row.append(box,document.createTextNode(label));carrierBox.append(row);}
 const delayLabel=document.createElement('label');delayLabel.append('普通竞技开局后秒数');const delay=document.createElement('input');delay.type='number';delay.min='1';delay.max='900';delay.step='1';delay.value=carrier.competitive_delay_seconds;delay.setAttribute('aria-label','彩雀竞技触发秒数');delay.onchange=()=>{if(delay.checkValidity())setCarrier('competitive_delay_seconds',Number(delay.value));};delayLabel.append(delay);carrierBox.append(delayLabel);root.append(carrierBox);
 const competitive=$('competitiveEditor');competitive.replaceChildren();
 const ordinary=(c.drop_sources||[]).map((d,i)=>({d,i})).filter(({d})=>d.source==='competitive');
 if(ordinary.length)table('普通竞技飞鸟掉落',['材料','概率 %','平日全队数量','周六总数','周日总数','至少真人数','最早投放秒','最晚投放秒'],ordinary.map(({d,i})=>[
 input(d.item_id,['drop_sources',i,'item_id'],'竞技掉落材料',65535),input(d.chance_bps,['drop_sources',i,'chance_bps'],'竞技掉落概率',100,100),input(d.quantity,['drop_sources',i,'quantity'],'竞技全队数量',32),
 input(d.saturday_quantity,['drop_sources',i,'saturday_quantity'],'竞技周六全队数量',32),
 input(d.sunday_quantity,['drop_sources',i,'sunday_quantity'],'竞技周日全队数量',32),input(d.min_real_players,['drop_sources',i,'min_real_players'],'竞技至少真人数',8),input(d.delay_min_seconds,['drop_sources',i,'delay_min_seconds'],'竞技最早投放秒',600),input(d.delay_max_seconds,['drop_sources',i,'delay_max_seconds'],'竞技最晚投放秒',600)]),competitive);
 if(ordinary.length){const note=document.createElement('p');note.className='help';note.textContent='周末留空沿用平日，填 0 当天不投放。';competitive.append(note);}
 const helpers={input,editRule,mutateRules,actionButton,syncRuleInputs,readDraft:()=>JSON.parse($('rules').value)};
 GMActivityBossEditor.renderPools($('poolEditor'),c,bossCatalog,helpers);
 const bossRoot=$('bossDropEditor');bossRoot.replaceChildren();
 GMActivityBossEditor.render(bossRoot,c,bossCatalog,helpers);
 const basic=[];if(c.login)basic.push(['每日签到',input(c.login.item_id,['login','item_id'],'签到材料编号',65535),input(c.login.quantity,['login','quantity'],'签到数量'),'-','每天 1 次']);
 if(c.buy)basic.push(['购买材料',input(c.buy.item_id,['buy','item_id'],'购买材料编号',65535),'1',input(c.buy.unit_price,['buy','unit_price'],'购买单价'),input(c.buy.daily_limit,['buy','daily_limit'],'每日购买上限')]);
 if(c.convert)basic.push(['材料换糖币',input(c.convert.item_id,['convert','item_id'],'折算材料编号',65535),'1',input(c.convert.unit_money,['convert','unit_money'],'每个材料折算糖币'),'按兑换时间开放']);
 if(basic.length)table('签到、购买与折算',['规则','材料编号','数量','糖币 / 每份','限制'],basic);
 const offers=$('offerEditor');offers.replaceChildren();renderOffers(c,offers,input);
 if(c.cleanup_item_ids?.length){const title=document.createElement('h3');title.textContent='到期清理的活动材料';root.append(title);const list=document.createElement('div');c.cleanup_item_ids.forEach((id,i)=>{const row=document.createElement('div');row.className='activity-amount-row';const e=input(id,['cleanup_item_ids',i],'清理材料',65535);row.append(GMActivityEditor.itemField(e,{label:'清理材料',materialOnly:true}),actionButton('移除',()=>mutateRules(c=>c.cleanup_item_ids.splice(i,1))));list.append(row);});root.append(list,actionButton('看图添加清理材料',()=>GMActivityEditor.choose({materialOnly:true,onSelect:item=>mutateRules(c=>{if(!c.cleanup_item_ids.includes(item.id))c.cleanup_item_ids.push(item.id);})})));}

 if(c.lottery){table('欢乐星设置',['每抽糖币','首次保底次数'],[[input(c.lottery.price,['lottery','price'],'每抽糖币'),input(c.lottery.first_rare_pity,['lottery','first_rare_pity'],'首次保底次数')]]);table('抽奖奖池（概率合计必须为 100%）',['奖品','概率 %','内容'],c.lottery.prizes.map((p,i)=>[p.title+(p.id===c.lottery.rare_prize_id?' · 首次保底目标':''),input(p.weight,['lottery','prizes',i,'weight'],p.title+'概率',100,100),amounts(p.reward.items)+(p.reward.money?' 糖币 × '+p.reward.money:'')]));}
}
function actionButton(title,fn){const b=document.createElement('button');b.type='button';b.textContent=title;b.onclick=()=>{if(readOnly)return;try{fn();}catch(e){status(e.message,true);}};return b;}
function mutateRules(fn){if(readOnly)return;versions.markDirty();syncRuleInputs();const c=JSON.parse($('rules').value);fn(c);$('rules').value=JSON.stringify(c,null,2);renderRules(c);renderAdventure(c);}
function renderOffers(c,root,input){
 const h=document.createElement('h3');h.textContent='兑换与礼包奖励';root.append(h);
 for(const [i,o] of (c.offers||[]).entries()){
  const card=document.createElement('div');card.className='activity-offer';
  const header=document.createElement('div');header.className='activity-offer-header';const title=document.createElement('input');title.value=o.title;title.maxLength=80;title.setAttribute('aria-label','奖励名称 '+o.id);title.oninput=()=>editRule(['offers',i,'title'],title.value);header.append(title,actionButton('移除兑换项',()=>mutateRules(c=>c.offers.splice(i,1))));card.append(header);
  const settings=document.createElement('div');settings.className='activity-offer-columns';
  const limit=document.createElement('label');limit.append('每账号每期兑换上限',input(o.max_per_period||1,['offers',i,'max_per_period'],o.title+'本期兑换上限',9999));limit.lastChild.min='1';
  const duration=document.createElement('label');duration.append('有效天数（0 为永久）',input(o.duration_days||0,['offers',i,'duration_days'],o.title+'有效天数',3650));
  settings.append(limit,duration);card.append(settings);
  const columns=document.createElement('div');columns.className='activity-offer-columns';
  for(const isCost of [true,false]){
   const section=document.createElement('div'),heading=document.createElement('h4');heading.textContent=isCost?'消耗材料（不填为免费领取）':'获得道具';section.append(heading);
   const items=isCost?(o.costs||[]):(o.reward.items||[]),base=isCost?['offers',i,'costs']:['offers',i,'reward','items'];
   items.forEach((item,j)=>{const row=document.createElement('div');row.className='activity-amount-row';const label=o.title+(isCost?'消耗材料':'奖励道具')+(j+1);const qty=input(item.quantity,[...base,j,'quantity'],label+'数量');qty.min='1';row.append(input(item.item_id,[...base,j,'item_id'],label,65535),'×',qty,actionButton('移除',()=>mutateRules(c=>{const a=isCost?c.offers[i].costs:c.offers[i].reward.items;a.splice(j,1);})));section.append(row);});
   section.append(actionButton(isCost?'看图添加消耗':'看图添加奖励',()=>GMActivityEditor.choose({onSelect:item=>mutateRules(c=>{const offer=c.offers[i];let a;if(isCost){a=offer.costs=offer.costs||[];}else{a=offer.reward.items=offer.reward.items||[];}a.push({item_id:item.id,quantity:1});})})));
   if(!isCost){const money=document.createElement('label');money.className='activity-money';money.append('另加糖币',input(o.reward.money||0,['offers',i,'reward','money'],o.title+'奖励糖币'));section.append(money);}
   columns.append(section);
  }
  card.append(columns);root.append(card);
 }
 root.append(actionButton('看图新增兑换 / 礼包奖励',()=>GMActivityEditor.choose({onSelect:item=>mutateRules(c=>{c.offers=c.offers||[];let n=1;while(c.offers.some(o=>o.id==='reward-'+n))n++;c.offers.push({id:'reward-'+n,title:item.name,costs:[],reward:{items:[{item_id:item.id,quantity:1}]},once_per_period:true});})})));
}
$('rules').onchange=()=>{if(readOnly)return;versions.markDirty();try{const c=JSON.parse($('rules').value);renderRules(c);renderAdventure(c);}catch(e){status('规则 JSON 格式错误：'+e.message,true);}};
async function reload(selectedId=null){const serial=++reloadSerial;const values=(await api('activities')).filter(c=>!['lottery','bubble_lottery','wing_lottery'].includes(c.kind));if(serial!==reloadSerial)return;configs=values;versions.setConfigs(configs,selectedId);status('已载入 '+configs.length+' 个活动');}
async function createActivity({id,title,kind,source}){
 const all=await api('activities');if(all.some(c=>c.id===id))throw Error('这个编号已被其他活动使用，请填写新编号');
 let c=source?JSON.parse(JSON.stringify(source)):{id,title,kind,revision:0,status:'draft',display_enabled:false,claim_enabled:false,drop_enabled:false,starts_at:'0001-01-01T00:00:00Z',earn_ends_at:'0001-01-01T00:00:00Z',claim_ends_at:'0001-01-01T00:00:00Z',offers:[]};

 Object.assign(c,{id,title,kind,revision:0,status:'draft',display_enabled:false,claim_enabled:false,drop_enabled:false});
 const saved=await api('activities',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(c)});await reload(saved.id);status('已创建草稿，版本 '+saved.revision+'；旧期配置、版本和玩家进度保留。');return saved;
}
function bind(id,fn){$(id).onclick=async()=>{const b=$(id);b.disabled=true;try{await fn();}catch(e){status(e.message,true);}finally{b.disabled=false;}};}
bind('reload',async()=>{if(versions.confirmLeave())await reload();});bind('save',async()=>{if(readOnly||current&&versions.isReadOnly(current))throw Error('历史版本只读，请选择左侧当前配置');syncRuleInputs();if(document.querySelector('#configFields input:invalid'))throw Error('请先修正标红或超出范围的数值');if(!current)throw Error('请先选择或新建活动');const c=JSON.parse($('rules').value);if(c.id!==current.id||c.revision!==current.revision)throw Error('请勿修改当前编号/版本；新一期请使用复制按钮');Object.assign(c,{title:$('title').value,status:$('publication').value,display_enabled:$('display').checked,claim_enabled:$('claim').checked,drop_enabled:$('drop').checked,starts_at:readTime('starts'),earn_ends_at:readTime('earnEnds'),claim_ends_at:readTime('claimEnds'),cleanup_at:readTime('cleanup')});if(new Date(c.claim_ends_at).getTime()!==new Date(current.claim_ends_at).getTime())linkDeadline(c);if(noticeEditor)noticeEditor.apply(c);const saved=await api('activities',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(c)});await reload(saved.id);status('保存成功，版本 '+saved.revision+'；玩家进度保持不变');});


async function loadBundles(){const content=await api('activity-content');bundles=content.current?.catalog?.bundles||[];$('bundle').replaceChildren();for(const b of bundles){const option=document.createElement('option');option.value=b.id;option.textContent=b.name+' · '+b.items.map(i=>i.item_id+'×'+i.quantity).join('、');$('bundle').append(option);}}
bind('addBundle',async()=>{if(readOnly)throw Error('历史版本只读');versions.markDirty();if(!current)throw Error('请先选择活动');const b=bundles.find(b=>b.id===$('bundle').value);if(!b)throw Error('请先在活动资源页发布礼包');const c=JSON.parse($('rules').value);c.offers=c.offers||[];const id='bundle-'+b.id;if(c.offers.some(o=>o.id===id))throw Error('本期已经配置此礼包');const raw=$('bundleCostId').value.trim(),cost=Number(raw),quantity=Number($('bundleCostQty').value);if(raw&&(!Number.isInteger(cost)||cost<1||cost>65535||!Number.isInteger(quantity)||quantity<1||quantity>9999))throw Error('请填写有效的材料编号和数量');c.offers.push({id,title:b.name,costs:raw?[{item_id:cost,quantity}]:[],reward:{items:JSON.parse(JSON.stringify(b.items))},once_per_period:true});$('rules').value=JSON.stringify(c,null,2);renderRules(c);status('礼包已加入规则，保存后生效');});

bind('transactions',async()=>{if(!current)throw Error('请选择活动');const id=current.id,serial=++transactionSerial;const rows=await api('activities/transactions?id='+encodeURIComponent(id)+'&uin='+encodeURIComponent($('uin').value.trim()));if(serial===transactionSerial&&current?.id===id)$('transactionRows').textContent=JSON.stringify(rows,null,2);});
function syncRuleInputs(){
 const c=JSON.parse($('rules').value);
 for(const e of document.querySelectorAll('input[data-rule-path]')){
  const path=JSON.parse(e.dataset.rulePath);let obj=c;for(const key of path.slice(0,-1))obj=obj[key];obj[path[path.length-1]]=readRuleNumber(e);
 }
 $('rules').value=JSON.stringify(c,null,2);
}
function renderAdventure(c){
 const root=$('adventureFields');root.replaceChildren();$('addAdventure').hidden=!!c.adventure;
 if(!c.adventure)return;
 const a=c.adventure;
 const materials=document.createElement('div');materials.className='boss-base-fields';
 const slots=[];
 for(const [source,kind] of [['boss5','candy'],['boss_high','gift_box']]){
  const i=(c.drop_sources||[]).findIndex(d=>d.source===source);if(i<0)continue;
  const d=c.drop_sources[i],name=d.item_id===32005?'糖果':d.item_id===32006?'礼盒':d.pool_name||'材料 '+d.item_id;
  slots.push([kind,name]);
  const label=document.createElement('label'),input=ruleNumericInput(d.item_id,['drop_sources',i,'item_id'],'探险'+name+'材料',65535,1,1);
  label.append('探险'+name+'材料',GMActivityEditor.itemField(input,{label:'探险材料',materialOnly:true}));materials.append(label);
 }
 root.append(materials);
 const check=(text,value,path)=>{const label=document.createElement('label'),e=document.createElement('input');e.type='checkbox';e.checked=value;e.onchange=()=>editRule(path,e.checked);label.append(e,document.createTextNode(text));return label;};
 root.append(check('开启探险活动掉落',a.enabled,['adventure','enabled']));

 const humans=document.createElement('label');humans.append('开局与最终通关时至少真人数 ',ruleNumericInput(a.min_real_players,['adventure','min_real_players'],'探险至少真人数',8,1,1));root.append(humans);
 const pick=document.createElement('select');pick.setAttribute('aria-label','探险路线');
 for(const r of a.routes){const opt=document.createElement('option');opt.value=r.route_id;opt.textContent=(adventureCatalog?.routes.find(x=>x.id===r.route_id)?.name||'路线 '+r.route_id)+(r.enabled?'':'（已关闭）');pick.append(opt);}
 if(!a.routes.some(r=>r.route_id===selectedRoute))selectedRoute=a.routes[0]?.route_id;
 pick.value=selectedRoute;pick.onchange=()=>{syncRuleInputs();selectedRoute=Number(pick.value);renderAdventure(JSON.parse($('rules').value));};root.append(pick);
 const index=a.routes.findIndex(r=>r.route_id===selectedRoute);if(index<0)return;const route=a.routes[index];
 root.append(check('开放本路线',route.enabled,['adventure','routes',index,'enabled']));
 const table=document.createElement('table');table.className='adventure-table';const head=document.createElement('tr');for(const title of ['材料','掉落概率 %','平日全队数量','周六总数','周日总数']){const th=document.createElement('th');th.textContent=title;head.append(th);}table.append(head);
 const effective=routeAdventureView({adventure:{routes:[route]}}).adventure.routes[0];
 for(const [kind,label] of slots){
  const tr=document.createElement('tr'),td=document.createElement('td');td.textContent=label;tr.append(td);
  for(const [field,caption] of [['chance_bps','概率'],['quantity','全队数量'],['saturday_quantity','周六全队数量'],['sunday_quantity','周日全队数量']]){
   const cell=document.createElement('td'),prob=field==='chance_bps',rule=effective[kind];
   if(!rule)cell.textContent='缺少路线配置';
   else if(readOnly)cell.textContent=rule[field]==null?'沿用平日':rule[field]/(prob?100:1);
   else cell.append(ruleNumericInput(rule[field],['adventure','routes',index,kind,field],label+caption,prob?100:32,prob?100:1));
   tr.append(cell);
  }table.append(tr);
 }
 if(readOnly&&route.levels?.length){
  const legacy=document.createElement('details'),title=document.createElement('summary');title.textContent='原始难度配置（已停用，仅供历史回看）';legacy.append(title);
  const note=document.createElement('p');note.className='help';note.textContent='上方为原难度 0 对应的路线数值。复制为新一期时沿用该数值，历史记录不修改。';legacy.append(note);
  for(const l of route.levels){const row=document.createElement('p');row.textContent=`难度 ${l.difficulty}：糖果 ${l.candy.chance_bps/100}% × ${l.candy.quantity}；礼盒 ${l.gift_box.chance_bps/100}% × ${l.gift_box.quantity}`;legacy.append(row);}root.append(legacy);
 }
 const wrap=document.createElement('div');wrap.className='rule-table';wrap.append(table);root.append(wrap);
 const note=document.createElement('p');note.className='help';note.textContent='周末留空沿用平日，填 0 当天不投放。';root.append(note);
}
bind('addAdventure',async()=>{if(readOnly)throw Error('历史版本只读');versions.markDirty();if(!current||!adventureCatalog)throw Error('请先选择活动');const c=JSON.parse($('rules').value);if(c.adventure)throw Error('已有配置，请直接编辑');if(!['boss5','boss_high'].every(s=>c.drop_sources?.some(d=>d.source===s)))throw Error('请先创建挑战糖果池和挑战礼盒池');c.adventure=JSON.parse(JSON.stringify(adventureCatalog.template));$('rules').value=JSON.stringify(c,null,2);renderAdventure(c);status('已载入 13 条路线配置，沿用原难度 0 的数值；保存后生效。');});
async function loadAdventure(){adventureCatalog=await api('activities/adventure-template');if(current)renderAdventure(JSON.parse($('rules').value));}
const bundleCost=$('bundleCostId'),bundleCostAnchor=document.createElement('span');bundleCost.replaceWith(bundleCostAnchor);bundleCostAnchor.replaceWith(GMActivityEditor.itemField(bundleCost,{label:'礼包消耗材料'}));
async function loadBosses(){bossCatalog=await api('activities/boss-catalog');if(current)renderRules(JSON.parse($('rules').value));}
for(const key of ['pools','boss','competitive'])$('editorTab-'+key).addEventListener('click',()=>{if(!current)return;try{if(!readOnly)syncRuleInputs();renderRules(JSON.parse($('rules').value));}catch(e){status(e.message,true);}});
Promise.all([reload(),loadBundles(),loadAdventure(),loadBosses()]).catch(e=>status(e.message,true));})();
