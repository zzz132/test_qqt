'use strict';
(()=>{
const $=id=>document.getElementById(id);let configs=[],current=null,readOnly=false;
const requestedKind=new URLSearchParams(location.search).get('kind');
const wing=requestedKind==='wing_lottery';
const card=wing||requestedKind==='bubble_lottery';
const lotteryKind=card?requestedKind:'lottery';
const lotteryName=wing?'翅膀卡':card?'糖泡卡':'欢乐星';
const lotteryPath=path=>'lotteries'+path+(card?'?kind='+lotteryKind:'');
if(card){
 document.title=lotteryName+'配置';
 document.querySelector('.page-title').textContent=document.title;
 document.querySelector('.page-title + .help').textContent='每抽消耗一张'+lotteryName+'，可配置期限、每轮唯一和 S 保底。';
 const previousTab=document.querySelector('a[aria-current="page"]');
 previousTab.classList.remove('active');previousTab.removeAttribute('aria-current');
 const tab=document.querySelector(`[data-lottery-kind="${lotteryKind}"]`);
 tab.classList.add('active');tab.setAttribute('aria-current','page');
 $('newKind').options[0].textContent=lotteryName+'活动';$('newKind').options[0].value=lotteryKind;
 $('cardLotterySwitch').hidden=false;$('cardLotterySwitchTitle').textContent=lotteryName+'总开关';
 $('price').required=false;$('price').min='0';$('price').closest('label').hidden=true;
 $('pity').closest('label').firstChild.textContent='每轮 S 保底抽数';
 $('rare').closest('label').firstChild.textContent='保底目标（S 奖）';$('rare').disabled=true;
 const pane=$('editorPane-prizes');
 pane.querySelector('.help').textContent='只能有一款 S 奖，每轮限中一次。A 至 D 可各设多款并分别指定唯一。每项须选'+(wing?'已登记的翅膀、帽子、幻影或脚印':'可穿戴糖泡')+'，并设置有效天数。';
 pane.querySelectorAll('th')[2].textContent='有效天数';
 pane.querySelectorAll('th')[4].textContent='数量';
 $('transactionRows').closest('section').querySelector('h2').textContent='玩家'+lotteryName+'流水';
}
const versions=GMActivityNavigation.create({onSelect:select,onCreate:createActivity,lottery:true,lotteryKind});
let reloadSerial=0,transactionSerial=0;let noticeEditor=null,savedSnapshot=null,jsonPending=false,formDirty=false;
const clone=value=>JSON.parse(JSON.stringify(value));
const status=(s,error=false)=>{$('status').textContent=s;$('status').className=error?'error':'success';};
async function api(path,options={}){const r=await fetch('/gm/api/'+path,{credentials:'same-origin',...options});const data=await r.json();if(!r.ok)throw Error(data.error||data.message||JSON.stringify(data));return data;}
const time=v=>v&&!v.startsWith('0001-')?new Date(new Date(v).getTime()+8*3600000).toISOString().slice(0,16):'';
const grade=p=>wing?(p.grade||''):p.grade||({'frost-moon-cat':'S','purple-crystal':'A','blue-crystal':'B','cyan-crystal':'C','money':'D'})[p.id]||'D';
function number(id){const e=$(id);if(!e.checkValidity()||!Number.isInteger(e.valueAsNumber))throw Error('请检查数值：'+e.previousSibling?.textContent);return e.valueAsNumber;}
function refreshTargets(){
 const previous=$('rare').value||current?.lottery.rare_prize_id;
 $('rare').replaceChildren();
 const prizes=current?.lottery.prizes||[];
 for(const p of prizes){
  if(card&&p.grade!=='S')continue;
  const o=document.createElement('option');
  o.value=p.id;o.textContent=grade(p)+'奖 · '+p.title+' ('+p.id+')';$('rare').append(o);
 }
 $('rare').value=card?(prizes.find(p=>p.grade==='S')?.id||''):previous;
 estimate();
}
function estimate(){if(!current)return;const ps=current.lottery.prizes,total=ps.reduce((a,p)=>a+p.weight,0);$('total').textContent='概率合计 '+(total/100)+'%';$('total').className=total===10000?'success':'error';const rare=ps.find(p=>p.id===$('rare').value),n=$('pity').valueAsNumber,price=$('price').valueAsNumber,p=(rare?.weight||0)/10000;if(card){$('estimate').textContent='每轮第 '+(n||'N')+' 抽必出 S（若本轮尚未抽中或未永久拥有）。更改本期配置保留抽数和中奖记录。';return;}if(total!==10000||!(p>0&&p<=1)||!Number.isInteger(n)||n<1||!Number.isInteger(price)||price<1){$('estimate').textContent='完善概率、价格及保底目标后显示测算。';return;}if(ps.some(p=>p.unique_per_round)){$('estimate').textContent=`每账号独立轮次：唯一奖抽中后退出本轮；全部唯一奖抽齐自动进入下一轮。剩余奖按原权重重新分配概率，首次保底仍按整期累计，最迟第 ${n} 抽首次必得。动态奖池不使用固定概率平均花费公式。`;return;}const mean=(1-Math.pow(1-p,n))/p;$('estimate').textContent=`首次获得保底目标：平均约 ${mean.toFixed(2)} 抽，平均支付约 ${Math.round(mean*price).toLocaleString()} 糖币；最迟第 ${n} 抽，最多支付 ${(n*price).toLocaleString()} 糖币。金额未扣抽中的糖币奖励或出售道具所得。`;}
function field(p,key,value,type='text',options=[]){const e=document.createElement(type==='select'?'select':'input');e.dataset.field=key;if(type==='select'){for(const [v,label]of options){const o=document.createElement('option');o.value=v;o.textContent=label;e.append(o);}}else{e.type=type;if(type==='number'){e.min=key==='weight'?'0.01':'1';e.max=key==='weight'?'100':key==='item_id'?'65535':key==='duration_days'?'3650':key==='quantity'&&(p.reward.items||[]).length?'4294967295':'99999999';e.step=key==='weight'?'0.01':'1';}else e.maxLength=key==='id'?128:80;}e.value=String(value);e.addEventListener('input',()=>{if(readOnly||type==='number'&&!e.checkValidity())return;markFormDirty();const v=type==='number'?(wing&&e.value===''?0:e.valueAsNumber):e.value;if(key==='grade'||key==='title'||key==='id'||key==='duration_days'){p[key]=v;if(card&&key==='grade'){if(v==='S')p.unique_per_round=true;renderPrizes();return;}}else if(key==='weight')p.weight=Math.round(v*100);else if(key==='type'){p.reward=v==='money'?{money:5000}:{items:[{item_id:20055,quantity:5}]};renderPrizes();return;}else if(key==='item_id')p.reward.items[0].item_id=v;else if(key==='quantity'){if((p.reward.items||[]).length)p.reward.items[0].quantity=v;else p.reward.money=v;}refreshTargets();});return key==='item_id'?GMActivityEditor.itemField(e,{label:p.title+'奖品',onSelect:item=>{p.title=item.name;markFormDirty();renderPrizes();}}):e;}
function renderPrizes(){const body=$('prizes');body.replaceChildren();current.lottery.prizes.forEach((p,i)=>{const tr=document.createElement('tr');function cell(...children){const td=document.createElement('td');td.append(...children);tr.append(td);}cell(field(p,'grade',grade(p),'select',(wing?['','S','A','B','C','D']:['S','A','B','C','D']).map(v=>[v,v?v+'奖':'请选择'])));cell(field(p,'id',p.id),field(p,'title',p.title));const money=!!p.reward.money,items=p.reward.items||[],combined=items.length>1||money&&items.length;
if(card){cell(field(p,'duration_days',p.duration_days||(wing?'':180),'number'));cell(field(p,'item_id',items[0]?.item_id||0,'number'));cell(document.createTextNode('1'));}
else if(combined){cell(document.createTextNode('组合奖励（在高级配置编辑）'));cell(document.createTextNode(items.map(x=>x.item_id+' × '+x.quantity).join('、')||'—'));cell(document.createTextNode(money?'糖币 × '+p.reward.money:'—'));}
else{cell(field(p,'type',money?'money':'item','select',[['item','物品'],['money','糖币']]));cell(money?document.createTextNode('—'):field(p,'item_id',items[0]?.item_id||0,'number'));cell(field(p,'quantity',money?p.reward.money:items[0]?.quantity||0,'number'));}
cell(field(p,'weight',wing&&!p.weight?'':p.weight/100,'number'));const unique=document.createElement('input');unique.type='checkbox';unique.checked=!!p.unique_per_round;unique.disabled=card&&p.grade==='S';unique.setAttribute('aria-label',p.title+'每轮限中一次');unique.onchange=()=>{if(readOnly)return;p.unique_per_round=unique.checked;markFormDirty();estimate();};cell(unique);const remove=document.createElement('button');remove.textContent='移除';remove.onclick=()=>{if(readOnly)return;markFormDirty();current.lottery.prizes.splice(i,1);renderPrizes();};cell(remove);body.append(tr);});refreshTargets();}
function markFormDirty(){if(readOnly)return;formDirty=true;versions.markDirty();updateJSONState();}
function updateJSONState(){if(!current)return;$('jsonState').textContent=(readOnly?'只读配置快照 · v'+savedSnapshot.revision:jsonPending?'JSON 有未应用修改；请先校验并应用，或放弃这些修改。':formDirty?'未保存的页面草稿 · 基于 v'+savedSnapshot.revision:'已保存配置 · v'+savedSnapshot.revision)+' · '+current.id;}
function renderForm(){
 const c=current;$('title').value=c.title;$('publication').value=c.status;$('display').checked=c.display_enabled;$('claim').checked=c.claim_enabled;$('starts').value=time(c.starts_at);$('ends').value=time(c.claim_ends_at);$('price').value=c.lottery.price;$('pity').value=c.lottery.first_rare_pity||(wing?'':0);$('description').value=c.description||'';$('rare').replaceChildren();renderPrizes();
 noticeEditor=window.GMActivityNotice.mount($('noticeEditor'),c,{readOnly,onDirty:markFormDirty,onSaved:async saved=>{await reload(saved.id);status('公告已保存为版本 '+saved.revision+'；草稿不影响玩家，已发布内容在客户端打开或刷新后读取。');}});
}
function select(c,entry=null){readOnly=versions.isReadOnly(c,entry);versions.activate(c,entry);savedSnapshot=clone(c);current=clone(c);jsonPending=false;formDirty=false;$('heading').textContent=c.title;++transactionSerial;$('transactionRows').textContent='';renderForm();$('rules').readOnly=readOnly;$('applyJSON').disabled=readOnly;$('resetJSON').disabled=readOnly;refreshJSON();}
function collectDraft(){
 if(readOnly||!formDirty)return clone(savedSnapshot);
 if(document.querySelector('#prizes input:invalid'))throw Error('奖池中有无效数值，请先修正后再查看或导出 JSON');
 const c=clone(current),readTime=(id,original)=>$(id).value===time(original)?original:$(id).value?$(id).value+':00+08:00':'0001-01-01T00:00:00Z';
 Object.assign(c,{title:$('title').value,status:$('publication').value,display_enabled:$('display').checked,claim_enabled:$('claim').checked,description:$('description').value,starts_at:readTime('starts',c.starts_at),claim_ends_at:readTime('ends',c.claim_ends_at)});
 if(c.claim_ends_at!==current.claim_ends_at)c.earn_ends_at=c.claim_ends_at;
 Object.assign(c.lottery,{price:card?0:number('price'),first_rare_pity:wing&&$('pity').value===''?0:number('pity'),rare_prize_id:$('rare').value});
 if(noticeEditor)noticeEditor.apply(c);return c;
}
function refreshJSON(){if(jsonPending)return;$('rules').value=JSON.stringify(collectDraft(),null,2);updateJSONState();}
function applyJSON(){
 if(readOnly)throw Error('历史版本只读，请返回当前配置');
 let c;try{c=JSON.parse($('rules').value);}catch(e){throw Error('JSON 格式错误：'+e.message);}
 GMLotteryConfig.validate(c,savedSnapshot);current=clone(c);renderForm();jsonPending=false;markFormDirty();
 // Remounting the notice editor must not allow publishing against an unsaved config.
 $('configFields').dispatchEvent(new Event('change',{bubbles:true}));refreshJSON();status('JSON 已应用到页面草稿；点击“保存新版本”后才提交服务端。');
}
function exportJSON(){
 if(!current)throw Error('请选择活动');
 if(!jsonPending)refreshJSON();
 let c;try{c=JSON.parse($('rules').value);}catch(e){throw Error('JSON 格式错误，请修正后再导出：'+e.message);}
 const draft=!readOnly&&(formDirty||jsonPending);return {text:JSON.stringify(c,null,2)+'\n',filename:savedSnapshot.id+'-v'+savedSnapshot.revision+(draft?'-draft':'')+'.json',draft};
}
async function reload(selectedId=null){const serial=++reloadSerial;const values=(await api(lotteryPath('')));if(serial!==reloadSerial)return;configs=values;versions.setConfigs(configs,selectedId);status('已载入 '+configs.length+' 期'+lotteryName);}
async function createActivity({id,title,kind,source}){
 const all=await api('activities');if(all.some(c=>c.id===id))throw Error('这个编号已被其他活动使用，请填写新编号');
 let c=source?JSON.parse(JSON.stringify(source)):{id,title,kind,revision:0,status:'draft',display_enabled:false,claim_enabled:false,drop_enabled:false,starts_at:'0001-01-01T00:00:00Z',earn_ends_at:'0001-01-01T00:00:00Z',claim_ends_at:'0001-01-01T00:00:00Z',offers:[]};
 if(!source){delete c.offers;const template=await api(lotteryPath('/template'));c.lottery=template.lottery;c.description=template.description;}
 Object.assign(c,{id,title,kind:lotteryKind,revision:0,status:'draft',display_enabled:false,claim_enabled:false,drop_enabled:false});
 const saved=await api(lotteryPath(''),{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(c)});await reload(saved.id);status('已创建草稿，版本 '+saved.revision+'；旧期配置、版本和玩家进度保留。');return saved;
}
function bind(id,fn){$(id).onclick=async()=>{const b=$(id);b.disabled=true;try{await fn();}catch(e){status(e.message,true);}finally{b.disabled=false;}};}
bind('reload',async()=>{if(versions.confirmLeave())await reload();});
bind('save',async()=>{
 if(readOnly||current&&versions.isReadOnly(current))throw Error('历史版本只读，请选择左侧当前配置');
 if(!current)throw Error('请选择活动');
 if(jsonPending)throw Error('JSON 有未应用修改，请先点击“校验并应用到页面草稿”');
 if(document.querySelector('#configFields input:invalid'))throw Error('请检查标红的奖项数值、价格或保底次数');
 const c=GMLotteryConfig.validate(collectDraft(),savedSnapshot);
 const saved=await api(lotteryPath(''),{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(c)});await reload(saved.id);status('已保存版本 '+saved.revision+'；当期玩家抽数和中奖记录保持不变。');
});

bind('template',async()=>{if(readOnly)throw Error('历史版本只读');if(!current)throw Error('请选择活动');const selected=current;const template=await api(lotteryPath('/template'));if(readOnly||current!==selected)return;markFormDirty();current.lottery=JSON.parse(JSON.stringify(template.lottery));current.description=template.description;$('price').value=current.lottery.price;$('pity').value=current.lottery.first_rare_pity||(wing?'':0);$('description').value=current.description;$('rare').replaceChildren();renderPrizes();status(card?'已载入'+lotteryName+'模板；保存后生效，玩家进度保留。':'已载入默认奖池、5000糖币与200抽首次保底；点击保存新版本后生效，历史与玩家进度保留。');});

bind('add',async()=>{if(readOnly)throw Error('历史版本只读');markFormDirty();if(!current)throw Error('请选择活动');if(current.lottery.prizes.length>=32)throw Error('最多32个奖项');let i=1;while(current.lottery.prizes.some(p=>p.id==='prize-'+i))i++;current.lottery.prizes.push({id:'prize-'+i,title:'新增奖项',grade:wing?'':'D',weight:wing?0:100,...(card?{duration_days:wing?0:180,reward:{items:[{item_id:wing?0:1138,quantity:1}]}}:{reward:{money:5000}})});renderPrizes();});

bind('transactions',async()=>{if(!current)throw Error('请选择活动');const id=current.id,serial=++transactionSerial;const rows=await api('activities/transactions?id='+encodeURIComponent(id)+'&uin='+encodeURIComponent($('uin').value.trim()));if(serial===transactionSerial&&current?.id===id)$('transactionRows').textContent=JSON.stringify(rows,null,2);});
$('configFields').addEventListener('input',markFormDirty);
$('configFields').addEventListener('change',markFormDirty);
$('rules').addEventListener('input',()=>{if(readOnly)return;jsonPending=true;markFormDirty();});
// Capture runs before the shared tab navigation, so pending JSON is never discarded.
document.querySelector('.activity-editor-tabs').addEventListener('click',event=>{
 const tab=event.target.closest('[data-editor-tab]');if(!tab||!current)return;
 try{
  if(jsonPending&&tab.dataset.editorTab!=='advanced')throw Error('请先应用 JSON，或点击“放弃未应用的 JSON 修改”，再切换配置分区');
  if(tab.dataset.editorTab==='advanced')refreshJSON();
 }catch(e){event.preventDefault();event.stopImmediatePropagation();status(e.message,true);}
},true);
bind('applyJSON',async()=>applyJSON());
bind('resetJSON',async()=>{if(readOnly)return;jsonPending=false;refreshJSON();status('已放弃未应用的 JSON 修改；保留页面草稿。');});
bind('copyJSON',async()=>{
 const value=exportJSON();
 if(navigator.clipboard&&window.isSecureContext)await navigator.clipboard.writeText(value.text);
 else{$('rules').focus();$('rules').select();if(!document.execCommand('copy'))throw Error('浏览器不支持自动复制，请选中 JSON 后按 Ctrl+C，或使用下载按钮');}
 status('已复制'+(value.draft?'未保存草稿':'所选配置')+' JSON。');
});
bind('downloadJSON',async()=>{
 const value=exportJSON(),url=URL.createObjectURL(new Blob([value.text],{type:'application/json;charset=utf-8'})),link=document.createElement('a');
 link.href=url;link.download=value.filename;document.body.append(link);link.click();link.remove();setTimeout(()=>URL.revokeObjectURL(url),1000);status('已导出 '+value.filename+'；'+(value.draft?'这是未保存草稿。':'这是所选版本的配置。'));
});
for(const id of ['price','pity','rare'])$(id).addEventListener('input',estimate);
if(card){
 const toggle=$('cardLotteryEnabled'),save=$('saveCardLotterySwitch'),message=$('cardLotterySwitchStatus');
 let saved;
 const show=enabled=>{saved=enabled;toggle.checked=enabled;toggle.disabled=false;save.disabled=true;message.textContent=enabled?'已开启':'已关闭';};
 toggle.addEventListener('change',()=>{save.disabled=toggle.checked===saved;});
 api(lotteryPath('/switch')).then(data=>show(data.enabled)).catch(e=>{message.textContent=e.message;});
 save.onclick=async()=>{
  const enabled=toggle.checked;save.disabled=true;toggle.disabled=true;
  try{
   const data=await api(lotteryPath('/switch'),{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({enabled})});
   show(data.enabled);
  }catch(e){toggle.disabled=false;save.disabled=false;message.textContent=e.message;}
 };
}
reload().catch(e=>status(e.message,true));
})();
