'use strict';
// View/edit the existing versioned activity draft; never write account counters.
const GMActivityBossEditor=(()=>{
 let selected='';
 const poolName=(s,c)=>c?.drop_sources?.find(q=>q.source===s)?.pool_name||({competitive:'竞技糖果池',boss5:'挑战糖果池',boss_high:'挑战礼盒池'})[s]||s;
 const node=(tag,text,cls)=>{const e=document.createElement(tag);if(text!==undefined)e.textContent=text;if(cls)e.className=cls;return e;};
 const hp=b=>b.hp||0;
 function migrate(c,catalog){
  const bosses=new Map(catalog.map(b=>[b.id,{boss_id:b.id,enabled:false,min_real_players:2,drops:[]}]));
  for(const d of c.drop_sources||[]){
   if(!['boss5','boss_high'].includes(d.source))continue;
   for(const id of new Set(d.boss_ids||[])){
    if(!bosses.has(id))bosses.set(id,{boss_id:id,enabled:false,min_real_players:d.min_real_players,drops:[]});
    const b=bosses.get(id);if(!b.drops.length)b.min_real_players=d.min_real_players;b.enabled=true;b.min_elapsed_seconds=Math.max(b.min_elapsed_seconds||0,d.min_elapsed_seconds||0);
    b.drops.push({id:d.source,enabled:true,item_id:d.item_id,chance_bps:d.chance_bps,quantity:d.quantity,saturday_quantity:d.saturday_quantity,sunday_quantity:d.sunday_quantity,quota_source:d.source,min_real_players:d.min_real_players===b.min_real_players?0:d.min_real_players});
   }
  }
  // The Halloween upgrade includes every known 5/10 HP encounter. Other events
  // keep their original selection when converted, rather than silently enabling it.
  if(c.id==='halloween-2026')for(const entry of catalog){
   const b=bosses.get(entry.id);if(b.drops.length||![5,10].includes(hp(entry)))continue;
   const source=hp(entry)===5?'boss5':'boss_high',q=(c.drop_sources||[]).find(d=>d.source===source);
   b.enabled=true;b.min_real_players=q?.min_real_players||2;b.min_elapsed_seconds=q?.min_elapsed_seconds||0;b.drops.push({id:source,enabled:true,quota_source:source,item_id:q?.item_id||(hp(entry)===5?32005:32006),chance_bps:q?.chance_bps??(hp(entry)===5?4000:6000),quantity:q?.quantity??2,saturday_quantity:q?.saturday_quantity,sunday_quantity:q?.sunday_quantity});
  }
  c.boss_drops={schema_version:1,bosses:[...bosses.values()]};
  c.drop_sources=c.drop_sources||[];
  for(const [source,item,limit] of [['boss5',32005,6],['boss_high',32006,8]])if(!c.drop_sources.some(d=>d.source===source))c.drop_sources.push({source,item_id:item,chance_bps:0,quantity:2,daily_limit:limit,min_real_players:2});
  for(const d of c.drop_sources){if(['boss5','boss_high'].includes(d.source))delete d.boss_ids;if(!d.pool_name)d.pool_name=poolName(d.source);}
 }
 function renderPools(root,c,catalog,h){
  root.replaceChildren();root.append(node('h3','每日共享额度'),node('p','每账号、每活动独立计数，北京时间 00:00 重置。成功拾取 1 个材料，消耗 1 个额度。','help'));
  const grid=node('div',undefined,'activity-pool-grid');
  for(const [i,q] of (c.drop_sources||[]).entries()){
   if(q.quota_source||!['competitive','boss5','boss_high'].includes(q.source))continue;
   const card=node('section',undefined,'activity-pool-card');card.dataset.pool=q.source;
   const title=node('div',undefined,'pool-card-heading'),image=node('img');image.className='pool-material-icon';image.alt='';image.hidden=true;title.append(image,node('h3',poolName(q.source,c)));card.append(title);
   GMActivityEditor.lookup(q.item_id).then(item=>{if(item?.image_url&&image.isConnected){image.src=item.image_url;image.hidden=false;image.alt=item.name;}}).catch(()=>{});
   const name=node('label','额度池名称'),text=node('input');text.type='text';text.value=poolName(q.source,c);text.maxLength=24;text.required=true;text.setAttribute('aria-label',q.source+'共享池名称');text.oninput=()=>h.editRule(['drop_sources',i,'pool_name'],text.value);name.append(text);card.append(name);
   const limit=node('label',q.source!=='competitive'&&c.boss_drops&&q.chance_bps===0?'个人每日上限（0 为不限）':'个人每日上限');limit.append(h.input(q.daily_limit,['drop_sources',i,'daily_limit'],q.source+'每日上限'));card.append(limit);
   const refs=(c.boss_drops?.bosses||[]).filter(b=>b.enabled&&b.drops?.some(d=>d.enabled&&d.quota_source===q.source));
   card.append(node('p',q.source==='competitive'?'全部非 BOSS 竞技模式':(c.boss_drops?refs.length+' 种 BOSS':'旧版 BOSS 规则')+(c.adventure?' ＋ 探险':'')+((c.drop_sources||[]).some(d=>d.quota_source===q.source)?' ＋ 普通竞技':''),'help'));
   card.append(h.actionButton(q.source==='competitive'?'普通竞技规则 →':'查看引用 BOSS →',()=>{if(q.source!=='competitive'&&refs.length)selected=refs[0].boss_id;h.syncRuleInputs();document.getElementById('editorTab-'+(q.source==='competitive'?'competitive':'boss')).click();const host=document.getElementById('bossDropEditor');if(q.source!=='competitive'){host.replaceChildren();render(host,h.readDraft(),catalog,h);}}));grid.append(card);
  }
  root.append(grid,node('p','池内不配置掉落概率、数量或真人数；请在对应玩法中修改。切换 BOSS、地图或配置版本不会重置本期当日额度。','boss-editor-note'));
  if(!grid.children.length)root.append(h.actionButton('创建挑战共享池',()=>h.mutateRules(d=>{d.drop_sources=d.drop_sources||[];for(const [source,item,limit] of [['boss5',32005,6],['boss_high',32006,8]])d.drop_sources.push({source,pool_name:poolName(source),item_id:item,chance_bps:0,quantity:2,daily_limit:limit,min_real_players:2});})));
  if(catalog){const known=catalog.filter(b=>[5,10].includes(hp(b))),enabled=known.filter(k=>c.boss_drops?.bosses?.some(b=>b.boss_id===k.id&&b.enabled&&b.drops?.some(e=>e.enabled&&e.chance_bps>0)));root.append(node('h3','BOSS 覆盖检查：'+enabled.length+' / '+known.length));for(const tier of [5,10]){const entries=known.filter(b=>hp(b)===tier);root.append(node('p',tier+' 血：'+entries.map(k=>k.name+(enabled.includes(k)?'':'（未启用有效掉落）')).join('、'),'help'));}}
 }
 function render(root,c,catalog,h){
  const {input,editRule,mutateRules,actionButton,syncRuleInputs,readDraft}=h;
  root.append(node('h3','逐 BOSS 活动掉落'));
  if(!c.boss_drops){
   root.append(node('p','旧版配置保留只读回看。转换后逐个 BOSS 编辑，已有规则和每日额度保留；万圣节将补齐全部五血、十血 BOSS。保存新版本后生效。','help'));
   const b=actionButton('转换为逐 BOSS 配置',()=>mutateRules(d=>migrate(d,catalog||[])));b.id='enableBossDrops';b.disabled=!catalog;root.append(b);return;
  }
  const ground=node('label','击杀后直接落地');const groundBox=node('input');groundBox.type='checkbox';groundBox.checked=!!c.boss_drops.ground;groundBox.onchange=()=>editRule(['boss_drops','ground'],groundBox.checked);ground.prepend(groundBox);root.append(ground);
  const known=new Map((catalog||[]).map(b=>[b.id,b]));for(const b of c.boss_drops.bosses||[])if(!known.has(b.boss_id))known.set(b.boss_id,{id:b.boss_id,name:b.boss_id,hp:0});
  const entries=[...known.values()].sort((a,b)=>hp(a)-hp(b)||a.name.localeCompare(b.name,'zh-CN'));
  if(!known.has(selected))selected=entries[0]?.id||'';
  const layout=node('div',undefined,'boss-editor-layout'),nav=node('div',undefined,'boss-editor-list'),detail=node('div',undefined,'boss-editor-detail');layout.append(nav,detail);root.append(layout);
  const choose=id=>{syncRuleInputs();selected=id;root.replaceChildren();render(root,readDraft(),catalog,h);};
  // Compact selector remains available on narrow screens and to keyboard users.
  const selector=node('select');selector.id='bossDropSelect';selector.setAttribute('aria-label','配置竞技 BOSS');
  let tier=-1;
  for(const k of entries){const b=c.boss_drops.bosses.find(b=>b.boss_id===k.id),active=b?.enabled&&b.drops?.some(d=>d.enabled&&d.chance_bps>0),label=k.name+(active?' · 已启用':' · 未启用');const opt=node('option',label);opt.value=k.id;selector.append(opt);
   if(tier!==hp(k)){tier=hp(k);nav.append(node('h4',tier?tier+' 血 BOSS':'其他配置'));}
   const button=actionButton(label,()=>choose(k.id));button.dataset.bossId=k.id;button.className=k.id===selected?'selected':'';button.setAttribute('aria-pressed',String(k.id===selected));nav.append(button);
  }
  selector.value=selected;selector.onchange=()=>choose(selector.value);root.insertBefore(selector,layout);
  const index=c.boss_drops.bosses.findIndex(b=>b.boss_id===selected),b=c.boss_drops.bosses[index];
  if(!b){if(selected)detail.append(actionButton('为此 BOSS 添加规则',()=>mutateRules(d=>d.boss_drops.bosses.push({boss_id:selected,enabled:true,min_real_players:2,drops:[]}))));return;}
  const base=['boss_drops','bosses',index],check=(label,value,path)=>{const row=node('label'),e=node('input');e.type='checkbox';e.checked=value;e.setAttribute('aria-label',label);e.onchange=()=>editRule(path,e.checked);row.append(e,document.createTextNode(label.startsWith('条目 ')?'启用条目':label));return row;};
  detail.append(node('h3',known.get(selected).name),node('p',selected+' · 每条掉落可以限定地图','help'));
  const fields=node('div',undefined,'boss-base-fields');fields.append(check('启用此 BOSS 掉落',b.enabled,[...base,'enabled']));
  const minimum=node('label','至少真人数（开局和击杀时，允许 1 人）');const humans=input(b.min_real_players,[...base,'min_real_players'],'BOSS 默认真人数',8);humans.min=1;minimum.append(humans);fields.append(minimum);const duration=node('label','本局须超过秒数（服务端计时，0=不限）');duration.append(input(b.min_elapsed_seconds||0,[...base,'min_elapsed_seconds'],'BOSS 最短对局秒数',900));fields.append(duration);detail.append(fields);
  (b.drops||[]).forEach((e,j)=>{
   const path=[...base,'drops',j],card=node('section',undefined,'boss-drop-card');card.dataset.bossEntry=e.id;
   const header=node('div',undefined,'boss-drop-heading');header.append(node('h4','掉落条目 '+(j+1)),check('条目 '+e.id+' 启用',e.enabled,[...path,'enabled']));card.append(header);
   card.append(input(e.item_id,[...path,'item_id'],'BOSS 材料编号',65535));
   const rows=node('div',undefined,'boss-drop-fields');
   function field(label,control){const l=node('label',label);l.append(control);rows.append(l);}
   if(e.map_id){const mapNames={217:'黄金甲外城',218:'黄金甲内城',310:'沙漠10',311:'爱的考验'};card.append(node('p',(mapNames[e.map_id]||'地图')+' · '+e.map_id,'help'));}
   field('地图编号（0 为不限）',input(e.map_id||0,[...path,'map_id'],'条目 '+e.id+' 地图编号',65535));
   field('独立概率 %',input(e.chance_bps,[...path,'chance_bps'],'条目 '+e.id+' 概率',100,100));
   field('平日全队数量',input(e.quantity,[...path,'quantity'],'条目 '+e.id+' 全队数量',32));
   field('周六总数',input(e.saturday_quantity,[...path,'saturday_quantity'],'条目 '+e.id+' 周六全队数量',32));
   field('周日总数',input(e.sunday_quantity,[...path,'sunday_quantity'],'条目 '+e.id+' 周日全队数量',32));
   const quota=node('select');quota.setAttribute('aria-label','条目 '+e.id+' 额度池');
   for(const q of (c.drop_sources||[]).filter(d=>['boss5','boss_high'].includes(d.source))){const o=node('option',poolName(q.source,c)+' · 每日 '+q.daily_limit);o.value=q.source;quota.append(o);}quota.value=e.quota_source;quota.onchange=()=>editRule([...path,'quota_source'],quota.value);field('共享额度池',quota);card.append(rows);
   const advanced=node('details'),summary=node('summary','更多设置');advanced.append(summary);const people=input(e.min_real_players||0,[...path,'min_real_players'],'条目 '+e.id+' 真人数覆盖',8);people.min=0;const pl=node('label','本条目真人数覆盖（0 = 遵循 BOSS 设置）');pl.append(people);advanced.append(pl,actionButton('移除条目',()=>mutateRules(d=>d.boss_drops.bosses[index].drops.splice(j,1))));card.append(advanced);detail.append(card);
  });
  if((b.drops||[]).length<8)detail.append(actionButton('看图添加掉落材料',()=>GMActivityEditor.choose({materialOnly:true,onSelect:item=>mutateRules(d=>{
   const target=d.boss_drops.bosses[index],drops=target.drops=target.drops||[];if(drops.length>=8)throw Error('每只 BOSS 最多 8 条材料');const qs=hp(known.get(selected))===10?'boss_high':'boss5',quota=d.drop_sources.find(q=>q.source===qs)||d.drop_sources.find(q=>['boss5','boss_high'].includes(q.source));if(!quota)throw Error('请先创建共享额度池');drops.push({id:'d'+Array.from(crypto.getRandomValues(new Uint32Array(3)),n=>n.toString(16).padStart(8,'0')).join(''),enabled:true,item_id:item.id,chance_bps:1000,quantity:2,quota_source:quota.source});
  })})));
  const copy=node('details');copy.append(node('summary','复制此规则到其他 BOSS'));const targets=[];
  for(const k of entries.filter(k=>k.id!==selected)){const label=node('label',k.name),box=node('input');box.type='checkbox';box.dataset.copyBoss=k.id;label.prepend(box);copy.append(label);targets.push(box);}
  copy.append(node('p','勾选目标后覆盖其掉落条目、真人数和最短对局秒数；保留目标自身的启用状态。','help'),actionButton('复制到勾选 BOSS',()=>{const ids=targets.filter(x=>x.checked).map(x=>x.dataset.copyBoss);if(!ids.length)throw Error('请先勾选目标 BOSS');mutateRules(d=>{const from=d.boss_drops.bosses.find(x=>x.boss_id===selected);for(const id of ids){let to=d.boss_drops.bosses.find(x=>x.boss_id===id);if(!to){to={boss_id:id,enabled:true};d.boss_drops.bosses.push(to);}to.min_real_players=from.min_real_players;to.min_elapsed_seconds=from.min_elapsed_seconds||0;to.drops=JSON.parse(JSON.stringify(from.drops||[]));}});}));detail.append(copy);
  detail.append(node('p','各条独立判定，不要求合计 100%。平日、周六、周日全队数量各最多 32 个；周末留空沿用平日，填 0 当天不投放。谁拾取归谁。共享上限在共享池管理中调整，正常结束时停止拾取，不额外加时。','boss-editor-note'));
 }
 return {render,renderPools,migrate};
})();
