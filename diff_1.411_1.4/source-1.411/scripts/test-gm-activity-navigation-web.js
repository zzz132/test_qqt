'use strict';
// Real embedded-page scripts against a loopback-only in-memory GM fixture.
// No installed game, live GM service, account database or grant endpoint.
// node scripts/test-gm-activity-navigation-web.js <browser.exe> <QA-output> [lottery-template.json] [--card-navigation-only]
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),http=require('node:http'),net=require('node:net'),os=require('node:os'),path=require('node:path');
const {spawn}=require('node:child_process');
const clone=x=>JSON.parse(JSON.stringify(x));
const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
async function poll(check,label,timeout=15000){const until=Date.now()+timeout;while(Date.now()<until){if(await check())return;await pause(25);}throw Error('timeout: '+label);}
async function main(){
 const [browserPath,outputPath,...options]=process.argv.slice(2);assert(browserPath&&outputPath,'provide browser executable and QA output directory');
 const cardNavigationOnly=options.includes('--card-navigation-only');
 const templatePath=options.find(value=>value!=='--card-navigation-only');
 const output=path.resolve(outputPath);
 await fs.mkdir(output,{recursive:true});
 const tempRoot=await fs.realpath(os.tmpdir());
 const profile=await fs.mkdtemp(path.join(tempRoot,'qqt-gm-browser-'));
 const realProfile=await fs.realpath(profile);
 const web=path.resolve(__dirname,'../internal/server/gm/web');
 const webAssets=new Map(await Promise.all((await fs.readdir(web))
  .filter(file=>/^[a-z-]+\.(html|css|js)$/.test(file))
  .map(async file=>[file,await fs.readFile(path.join(web,file))])));
 const base={revision:2,status:'published',display_enabled:true,claim_enabled:true,drop_enabled:true,starts_at:'2026-01-01T00:00:00+08:00',earn_ends_at:'2099-11-14T00:00:00+08:00',claim_ends_at:'2099-11-17T00:00:00+08:00'};
 const halloween={...base,id:'halloween-2026',title:'万圣节活动',kind:'exchange',cleanup_at:'2099-11-17T00:00:00+08:00',cleanup_item_ids:[32005,32006],drop_sources:[{source:'competitive',item_id:32005,chance_bps:2500,quantity:2,daily_limit:8,min_real_players:2,delay_min_seconds:60,delay_max_seconds:120}],login:{item_id:32005,quantity:1},offers:[{id:'background',title:'背景',costs:[{item_id:32005,quantity:20}],reward:{items:[{item_id:32001,quantity:1}]},once_per_period:true}]};
 halloween.convert={item_id:32005,unit_money:2000,starts_at:'2099-11-16T00:00:00+08:00',ends_at:base.claim_ends_at};
 halloween.drop_sources.push({source:'boss5',min_elapsed_seconds:30,item_id:32005,chance_bps:4000,quantity:2,daily_limit:6,min_real_players:1,boss_ids:['sailor']},{source:'boss_high',item_id:32006,chance_bps:6000,quantity:2,daily_limit:8,min_real_players:2,boss_ids:['sailor','ghost_griffin']});
 const gift={...base,id:'new-version-gift',title:'新版本礼包',kind:'gift',revision:1,status:'draft',offers:[],claim_ends_at:'2020-01-01T00:00:00+08:00'};
 halloween.adventure={enabled:true,min_real_players:1,routes:[1,2].map(route_id=>({route_id,enabled:true,levels:Array.from({length:10},(_,i)=>({difficulty:9-i,candy:{chance_bps:1700+route_id+(9-i)*100,quantity:2+9-i},gift_box:{chance_bps:4300+route_id+(9-i)*100,quantity:3+9-i}}))}))};
 const past={...clone(halloween),id:'past-event',title:'往期活动',claim_ends_at:'2020-11-17T00:00:00+08:00',earn_ends_at:'2020-11-14T00:00:00+08:00'};
 const lucky={...base,id:'lucky-star-2026',title:'欢乐星',kind:'lottery',lottery:{price:5000,first_rare_pity:200,rare_prize_id:'frost-moon-cat',prizes:[{id:'frost-moon-cat',title:'霜月猫爵卡',grade:'S',weight:50,reward:{items:[{item_id:28083,quantity:1}]}},{id:'purple-crystal',title:'紫水晶',grade:'A',weight:1950,reward:{items:[{item_id:20057,quantity:5}]}},{id:'blue-crystal',title:'蓝水晶',grade:'B',weight:3500,reward:{items:[{item_id:20056,quantity:5}]}},{id:'cyan-crystal',title:'青水晶',grade:'C',weight:4000,reward:{items:[{item_id:20055,quantity:5}]}},{id:'money',title:'糖币',grade:'D',weight:500,reward:{money:5000}}]}};
 const luckyTemplate=templatePath?JSON.parse(await fs.readFile(templatePath,'utf8')):clone(lucky);
 const bubbleTemplate={kind:'bubble_lottery',title:'糖泡卡',status:'draft',
  lottery:{price:0,first_rare_pity:20,rare_prize_id:'bubble-1621',prizes:[
   {id:'bubble-1621',title:'七星龙珠',grade:'S',weight:200,duration_days:180,unique_per_round:true,reward:{items:[{item_id:1621,quantity:1}]}},
   {id:'bubble-1138',title:'可乐糖泡',grade:'A',weight:9800,duration_days:180,reward:{items:[{item_id:1138,quantity:1}]}}
  ]}};
 const wing={...base,id:'wing-card-draft',title:'翅膀卡',kind:'wing_lottery',status:'draft',revision:1,
  display_enabled:false,claim_enabled:false,drop_enabled:false,lottery:{price:0,first_rare_pity:0,rare_prize_id:'',prizes:[
   {id:'wing-1863',title:'六翼天使翅膀',weight:0,reward:{items:[{item_id:1863,quantity:1}]}},
   {id:'wing-2005',title:'朱雀翅膀',weight:0,reward:{items:[{item_id:2005,quantity:1}]}},
   {id:'wing-84',title:'搞鬼便便帽',weight:0,reward:{items:[{item_id:84,quantity:1}]}}
  ]}};
 const switches={bubble_lottery:true,wing_lottery:false};
 const configs=new Map([halloween,gift,past,lucky,wing].map(c=>[c.id,clone(c)])),histories=new Map();
 for(const c of configs.values()){const versions=[];for(let n=c.revision;n>0;n--){const snapshot=clone(c);snapshot.revision=n;if(n===1){snapshot.title=c.title+'初版';if(snapshot.lottery)snapshot.lottery.price=6000;}versions.push({config:snapshot,actor:n===1?'system:defaults':'GM-test',saved_at:'2026-10-23T10:19:00Z'});}histories.set(c.id,versions);}
 const originals=clone(Object.fromEntries(histories)),writes=[],requests=[];let failSave=false,delayGift=false;
 const png=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=','base64');
 const items=[32005,32006,32001,28083,20055,20056,20057].map(id=>({id,name:({32005:'万圣节糖果',32006:'万圣南瓜礼盒',32001:'活动背景',28083:'霜月猫爵卡'})[id]||'水晶'+id,kind:'account-item',activity_material:id===32005||id===32006,has_image:true,image_url:'/gm/api/items/'+id+'/image'}));
 for(const prize of luckyTemplate.lottery.prizes)for(const item of prize.reward.items||[])if(!items.some(x=>x.id===item.item_id))items.push({id:item.item_id,name:prize.title,kind:'account-item',has_image:true,image_url:'/gm/api/items/'+item.item_id+'/image'});
 const fixture=http.createServer(async(req,res)=>{try{
  const url=new URL(req.url,'http://127.0.0.1');requests.push(req.method+' '+url.pathname);let raw='';for await(const chunk of req)raw+=chunk;const input=raw?JSON.parse(raw):null;let data;
  if(url.pathname==='/gm/api/activities'||url.pathname==='/gm/api/lotteries'){
   if(req.method==='PUT'){writes.push(clone(input));if(failSave){res.writeHead(409).end(JSON.stringify({error:'活动配置已更新，请刷新后重试'}));return;}const previous=configs.get(input.id);if(input.revision!==(previous?.revision||0)){res.writeHead(409).end(JSON.stringify({error:'revision conflict'}));return;}data={...clone(input),revision:input.revision+1};configs.set(data.id,clone(data));histories.set(data.id,[{config:clone(data),actor:'GM-test',saved_at:'2026-10-23T11:00:00Z'},...(histories.get(data.id)||[])]);
   }else data=[...configs.values()].filter(c=>url.pathname.endsWith('/activities')||c.kind===(url.searchParams.get('kind')||'lottery'));
  }else if(url.pathname==='/gm/api/lotteries/switch'){
   const kind=url.searchParams.get('kind');if(req.method==='PUT')switches[kind]=input.enabled;data={enabled:switches[kind]};
  }else if(url.pathname==='/gm/api/lotteries/template'){data=clone(({wing_lottery:wing,bubble_lottery:bubbleTemplate})[url.searchParams.get('kind')]||luckyTemplate);}
  else if(url.pathname==='/gm/api/activities/history'){const id=url.searchParams.get('id');data=clone(histories.get(id)||[]);if(delayGift&&id===gift.id){delayGift=false;await pause(220);}}
  else if(url.pathname==='/gm/api/activity-content')data={current:{catalog:{bundles:[]}}};
  else if(url.pathname==='/gm/api/activities/boss-catalog')data=[{id:'sailor',name:'水手',hp:5},{id:'ghost_griffin',name:'鬼仆',hp:10},{id:'first_mate',name:'大副',hp:10},{id:'hook',name:'虎克船长',hp:10},{id:'rooney',name:'鲁尼',hp:10},{id:'christmas_griffin',name:'圣诞老人',hp:10},{id:'great_nian',name:'大年兽',hp:10},{id:'thief_griffin',name:'格里芬',hp:5},{id:'little_nian',name:'小年兽',hp:5},{id:'cristiano',name:'小小罗',hp:5}];
  else if(url.pathname==='/gm/api/activities/adventure-template')data={routes:[{id:1,name:'魔法王国1'},{id:2,name:'魔法王国2'}],template:{enabled:true,min_real_players:2,routes:[]}};
  else if(url.pathname==='/gm/api/activities/transactions'){data=[{activity_id:url.searchParams.get('id'),marker:'delayed transaction'}];await pause(220);}
  else if(/^\/gm\/api\/items\/\d+\/image$/.test(url.pathname)){res.writeHead(200,{'Content-Type':'image/png'}).end(png);return;}
  else if(url.pathname==='/gm/api/items'){const ids=url.searchParams.get('ids')?.split(',').map(Number),q=url.searchParams.get('q')||'';const found=items.filter(i=>(!ids||ids.includes(i.id))&&(!q||String(i.id).includes(q)||i.name.includes(q))&&(!url.searchParams.get('activity_materials')||i.activity_material));data={items:found,total:found.length,kinds:['account-item']};}
  else {const file=url.pathname.replace(/^\/gm\//,''),asset=webAssets.get(file);if(!asset){res.writeHead(404).end();return;}res.setHeader('Content-Type',file.endsWith('.js')?'text/javascript':file.endsWith('.css')?'text/css':'text/html');res.setHeader('Content-Security-Policy',"default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'");res.end(asset);return;}
  res.setHeader('Content-Type','application/json');res.end(JSON.stringify(data));
 }catch(e){res.writeHead(500).end(JSON.stringify({error:e.message}));}});
 await new Promise(resolve=>fixture.listen(0,'127.0.0.1',resolve));const origin='http://127.0.0.1:'+fixture.address().port;
 const reserve=net.createServer();await new Promise(resolve=>reserve.listen(0,'127.0.0.1',resolve));const debugPort=reserve.address().port;await new Promise(resolve=>reserve.close(resolve));
 const browser=spawn(browserPath,[
  '--headless','--disable-gpu','--disable-extensions','--disable-background-networking',
  '--no-first-run','--no-default-browser-check','--user-data-dir='+profile,
  '--remote-debugging-address=127.0.0.1','--remote-debugging-port='+debugPort,'about:blank'
 ],{stdio:'ignore',windowsHide:true});let socket;
 const browserClosed=new Promise(resolve=>browser.once('close',resolve));
 try{
  let pages;await poll(async()=>{try{pages=await(await fetch('http://127.0.0.1:'+debugPort+'/json/list')).json();return pages.some(p=>p.type==='page');}catch{return false;}},'browser startup',45000);
  socket=new WebSocket(pages.find(p=>p.type==='page').webSocketDebuggerUrl);await new Promise((resolve,reject)=>{socket.addEventListener('open',resolve,{once:true});socket.addEventListener('error',reject,{once:true});});
  let serial=0;const pending=new Map(),errors=[];let acceptDialogs=true;
  const command=(method,params={})=>new Promise((resolve,reject)=>{const id=++serial;pending.set(id,{resolve,reject});socket.send(JSON.stringify({id,method,params}));});
  socket.addEventListener('message',event=>{const msg=JSON.parse(event.data);if(msg.method==='Runtime.exceptionThrown')errors.push(msg.params.exceptionDetails.text);if(msg.method==='Page.javascriptDialogOpening')command('Page.handleJavaScriptDialog',{accept:acceptDialogs}).catch(e=>errors.push(e.message));const callback=pending.get(msg.id);if(callback){pending.delete(msg.id);msg.error?callback.reject(Error(msg.error.message)):callback.resolve(msg.result);}});
  const evaluate=async expression=>{const r=await command('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});assert(!r.exceptionDetails,JSON.stringify(r.exceptionDetails));return r.result.value;};
  const click=selector=>evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const fill=(selector,value)=>evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});e.value=${JSON.stringify(value)};e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));})()`);
  const loaded=id=>poll(()=>evaluate(`document.getElementById('activityIdentity')?.textContent===${JSON.stringify(id)}&&!document.getElementById('activityDetail').hidden`),'activity '+id);
  const pageReady=(route,title)=>poll(()=>evaluate(`location.pathname+location.search===${JSON.stringify(route)}&&document.title===${JSON.stringify(title)}&&document.readyState==='complete'`),'page '+route,60000);
  const visit=async(route,title)=>{await command('Page.navigate',{url:origin+route});await pageReady(route,title);};
  const shot=async name=>{const metrics=await command('Page.getLayoutMetrics');const data=await command('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width:Math.min(metrics.cssContentSize.width,1600),height:Math.min(metrics.cssContentSize.height,2100),scale:1}});await fs.writeFile(path.join(output,name+'.png'),Buffer.from(data.data,'base64'));};
  await command('Runtime.enable');await command('Page.enable');await command('Emulation.setDeviceMetricsOverride',{width:1280,height:1000,deviceScaleFactor:1,mobile:false});
  for(const [kind,title] of [['bubble_lottery','糖泡卡配置'],['wing_lottery','翅膀卡配置']]){
   await visit('/gm/activities.html','特殊活动管理');
   await loaded(halloween.id);
   const selector='nav.tabs a[data-lottery-kind="'+kind+'"]';
   await click(selector);
   await pageReady('/gm/lucky-star.html?kind='+kind,title);
   assert.equal(await evaluate('document.querySelector("nav.tabs a[aria-current=page]").dataset.lotteryKind'),kind);
  }
  if(cardNavigationOnly){
   assert.deepEqual(errors,[]);
   console.log('PASS: special activities links to both card editors and highlights the selected tab');
   return;
  }
  await visit('/gm/activities.html','特殊活动管理');await loaded(halloween.id);await poll(()=>evaluate('document.querySelectorAll("#versionList [data-revision]").length===2'),'Halloween history');
  assert.equal(await evaluate('document.querySelectorAll("#list [data-activity-id]").length'),2,'draft with old dates stays current');
  assert.equal(await evaluate('document.querySelector("#list [data-activity-id=past-event]")!==null'),false);
  await shot('special-current');
  await click('[data-revision="1"]');assert.equal(await evaluate('document.getElementById("configFields").disabled'),true);assert.equal(await evaluate('document.getElementById("save").hidden'),true);assert.equal(await evaluate('document.getElementById("title").value'),'万圣节活动初版');
  await click('[data-editor-tab="adventure"]');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).adventure.routes[0].levels.length'),10,'history keeps all retired levels');
  assert.equal(await evaluate('document.getElementById("adventureFields").textContent.includes("已停用，仅供历史回看")'),true);
  await shot('special-adventure-legacy');
  await click('#reload');await poll(()=>evaluate('document.getElementById("title").value==="万圣节活动初版"'),'reload preserves reviewed snapshot');await shot('special-history-version');
  await click('#latest');assert.equal(await evaluate('document.getElementById("configFields").disabled'),false);
  await fill('#title','万圣节活动 · 编辑中');acceptDialogs=false;await click('[data-activity-id="new-version-gift"]');assert.equal(await evaluate('document.getElementById("title").value'),'万圣节活动 · 编辑中','cancelled navigation kept changes');acceptDialogs=true;
  delayGift=true;await click('[data-activity-id="new-version-gift"]');await loaded(gift.id);await click('[data-activity-id="halloween-2026"]');await loaded(halloween.id);await pause(260);assert.equal(await evaluate('document.querySelector("#versionList").getAttribute("aria-label")'),'万圣节活动编辑记录','late gift reply polluted current versions');
  await click('#transactions');await click('[data-activity-id="new-version-gift"]');await loaded(gift.id);await pause(260);assert.equal(await evaluate('document.getElementById("transactionRows").textContent'),'','late transaction response leaked across activities');await click('[data-activity-id="halloween-2026"]');await loaded(halloween.id);
  await click('[data-editor-tab="offers"]');await poll(()=>evaluate('document.querySelector("#offerEditor .activity-item-image img")?.complete'),'existing thumbnails');
  await click('#offerEditor .activity-item-controls button');await poll(()=>evaluate('document.getElementById("activityItemPicker").open&&document.querySelectorAll("[data-choose-item]").length>0'),'image picker');await click('#activityItemPicker header button');
  await click('[data-editor-tab="boss"]');await poll(()=>evaluate('!document.getElementById("enableBossDrops").disabled'),'boss catalog');
  assert.equal(await evaluate(`document.querySelector('[aria-label="彩雀竞技触发秒数"]').value`),'120','legacy carrier defaults');
  await fill('[aria-label="彩雀竞技触发秒数"]','135');
  await click('[aria-label="彩雀竞技 BOSS"]');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).carrier.boss_enabled'),false);
  await click('[aria-label="彩雀竞技 BOSS"]');
  await fill('[aria-label="彩雀竞技触发秒数"]','120');
  await shot('special-carrier');
  await click('#enableBossDrops');await fill('#bossDropSelect','first_mate');
  assert.equal(await evaluate('document.querySelectorAll("[data-boss-id]").length'),10,'all encounters listed');
  assert.equal(await evaluate(`document.querySelector('[aria-label="条目 boss_high 概率"]').value`),'60');
  await click('[data-editor-tab="pools"]');
  assert.equal(await evaluate('document.querySelectorAll("[data-pool]").length'),3);
  assert.equal(await evaluate('document.getElementById("poolEditor").textContent.includes("10 / 10")'),true);
  await fill('[aria-label="boss_high每日上限"]','9');await fill('[aria-label="boss_high共享池名称"]','挑战礼盒池测试');
  await shot('shared-pools');
  await click('[data-editor-tab="boss"]');await fill('#bossDropSelect','first_mate');
  assert.equal(await evaluate(`document.querySelector('[aria-label="条目 boss_high 额度池"]').textContent.includes('每日 9')`),true);
  await shot('all-boss-rules');
  await fill('[aria-label="BOSS 默认真人数"]','1');await fill('[aria-label="条目 boss_high 概率"]','37.5');
  await click('[data-copy-boss="hook"]');await evaluate('Array.from(document.querySelectorAll("#bossDropEditor button")).find(b=>b.textContent==="复制到勾选 BOSS").click()');
  await fill('#bossDropSelect','hook');assert.equal(await evaluate(`document.querySelector('[aria-label="条目 boss_high 概率"]').value`),'37.5','copy keeps custom probability');assert.equal(await evaluate(`document.querySelector('[aria-label="BOSS 默认真人数"]').value`),'1','single-human allowed');
  await fill('#bossDropSelect','rooney');assert.equal(await evaluate(`document.querySelector('[aria-label="条目 boss_high 概率"]').value`),'60','copy does not affect unselected boss');
  for(const width of [1024,736,360]){await command('Emulation.setDeviceMetricsOverride',{width,height:1100,deviceScaleFactor:1,mobile:false});await evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');assert.equal(await evaluate('document.documentElement.scrollWidth<=window.innerWidth+2'),true,'boss page overflow at '+width);}
  await command('Emulation.setDeviceMetricsOverride',{width:1280,height:1000,deviceScaleFactor:1,mobile:false});

  await fill('#bossDropSelect','sailor');
  assert.equal(await evaluate('document.querySelectorAll("#bossDropEditor [data-boss-entry]").length'),2,'legacy entries preserved');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).boss_drops.bosses[0].min_real_players'),1,'single-player legacy minimum');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).boss_drops.bosses[0].drops[1].min_real_players'),2,'different legacy entry minimum');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).boss_drops.bosses[0].min_elapsed_seconds'),30);
  await fill('[aria-label="BOSS 最短对局秒数"]','45');
  await fill('[aria-label="条目 boss5 概率"]','17.25');await fill('[aria-label="条目 boss5 全队数量"]','3');
  await evaluate('Array.from(document.querySelectorAll("#bossDropEditor button")).find(b=>b.textContent==="看图添加掉落材料").click()');
  // Reproduce a late close event from an earlier picker after it has reopened.
  await evaluate('document.getElementById("activityItemPicker").dispatchEvent(new Event("close"))');
  await poll(()=>evaluate('document.getElementById("activityItemPicker").open&&document.querySelectorAll("[data-choose-item]").length>0'),'boss material picker');
  assert.equal(await evaluate('document.querySelectorAll("[data-choose-item]").length'),2,'only materials offered');
  await click('[data-choose-item="32006"]');await poll(()=>evaluate('document.querySelectorAll("#bossDropEditor [data-boss-entry]").length===3'),'new independent entry');
  await fill('#bossDropSelect','ghost_griffin');assert.equal(await evaluate('document.querySelectorAll("#bossDropEditor [data-boss-entry]").length'),1);
  await fill('#bossDropSelect','sailor');assert.equal(await evaluate('String(JSON.parse(document.getElementById("rules").value).boss_drops.bosses[0].drops[0].chance_bps/100)'),'17.25','switch preserved draft');
  await shot('special-boss-materials');
  await click('[data-editor-tab="adventure"]');
  assert.equal(await evaluate('document.querySelectorAll("#adventureFields .adventure-table tr").length'),3,'only two material rows');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).adventure.routes[0].levels'),undefined);
  assert.equal(await evaluate(`document.querySelector('[aria-label="糖果概率"]').value`),'17.01','uses difficulty zero, not first historical row');
  await fill('[aria-label="糖果概率"]','23.45');await fill('[aria-label="礼盒全队数量"]','7');
  await fill('[aria-label="探险路线"]','2');
  assert.equal(await evaluate(`document.querySelector('[aria-label="糖果概率"]').value`),'17.02','other route unchanged');
  await fill('[aria-label="探险路线"]','1');
  assert.equal(await evaluate(`document.querySelector('[aria-label="糖果概率"]').value`),'23.45','route switch retains edit');
  await shot('special-adventure-route');
  await click('[data-editor-tab="basic"]');await fill('#title','万圣节活动已调整');
  await fill('#claimEnds','2099-12-01T00:00');
  assert.equal(await evaluate('document.getElementById("cleanup").value'),'2099-12-01T00:00');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).convert.starts_at'),'2099-11-30T00:00:00+08:00');
  await fill('#claimEnds','2099-11-15T12:00');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).convert.starts_at'),'2099-11-15T00:00:00+08:00');
  await fill('#claimEnds','2100-01-01T00:00');
  assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).convert.starts_at'),'2099-12-31T00:00:00+08:00');
  await shot('special-linked-deadline');await click('#save');await poll(()=>evaluate('document.getElementById("activityVersionMeta").textContent.includes("v3")'),'save creates child v3');await poll(()=>evaluate('document.querySelectorAll("#versionList [data-revision]").length===3'),'new version visible');assert.equal(configs.get(halloween.id).title,'万圣节活动已调整');assert.equal(configs.get(halloween.id).boss_drops.bosses[0].min_elapsed_seconds,45);assert.equal(configs.get(halloween.id).boss_drops.bosses[0].drops[0].chance_bps,1725);assert.equal(configs.get(halloween.id).boss_drops.bosses[0].drops.length,3);
  assert.equal(configs.get(halloween.id).cleanup_at,'2100-01-01T00:00:00+08:00');
  assert.equal(configs.get(halloween.id).convert.ends_at,'2100-01-01T00:00:00+08:00');
  assert.equal(configs.get(halloween.id).convert.starts_at,'2099-12-31T00:00:00+08:00');
  assert.equal(configs.get(halloween.id).adventure.routes[0].candy.chance_bps,2345);
  assert.equal(configs.get(halloween.id).adventure.routes[0].gift_box.quantity,7);
  assert.equal(configs.get(halloween.id).adventure.routes[1].candy.chance_bps,1702);
  assert.equal(configs.get(halloween.id).adventure.routes[0].levels,undefined);
  assert.deepEqual(configs.get(halloween.id).carrier,{competitive_enabled:true,boss_enabled:true,adventure_enabled:true,competitive_delay_seconds:120});
  assert.equal(originals[halloween.id][0].config.carrier,undefined,'historical configuration remains unchanged');
  failSave=true;await fill('#title','不应保存的名称');await click('#save');await poll(()=>evaluate('document.getElementById("status").textContent.includes("已更新")&&!document.getElementById("save").disabled'),'failed save');assert.equal(configs.get(halloween.id).revision,3);assert.equal(histories.get(halloween.id).length,3);failSave=false;
  await click('[data-activity-section="history"]');await poll(()=>evaluate('!document.getElementById("activityOverview").hidden'),'past activity overview');await click('#activityOverview button');await loaded(past.id);assert.equal(await evaluate('document.getElementById("configFields").disabled'),true,'ended latest snapshot is readonly');
  await poll(()=>evaluate('Array.from(document.querySelectorAll("#versionList [data-revision]")).some(e=>e.dataset.revision==="1")'),'past versions loaded');await click('[data-revision="1"]');await click('#copy');await poll(()=>evaluate('!document.getElementById("activityCreate").hidden'),'copy creation panel');
  await fill('#newId',lucky.id);await evaluate('document.getElementById("createForm").requestSubmit()');await poll(()=>evaluate('document.getElementById("createStatus").textContent.includes("已被")'),'cross-channel ID collision');
  await fill('#newId','past-copy-next');await fill('#newTitle','新一期活动');await evaluate('document.getElementById("createForm").requestSubmit()');await loaded('past-copy-next');assert.equal(configs.get('past-copy-next').status,'draft');assert.equal(configs.get('past-copy-next').revision,1);assert.equal(histories.get('past-copy-next').length,1);assert.equal(configs.get('past-copy-next').display_enabled,false);
  await click('[data-activity-section="create"]');await fill('#newId','new-gift-next');await fill('#newTitle','全新礼包');await fill('#newKind','gift');await evaluate('document.getElementById("createForm").requestSubmit()');await loaded('new-gift-next');assert.equal(configs.get('new-gift-next').kind,'gift');await shot('special-created-draft');
  await visit('/gm/lucky-star.html','欢乐星配置');await loaded(lucky.id);await poll(()=>evaluate('document.querySelectorAll("#versionList [data-revision]").length===2'),'lucky history');assert.equal(await evaluate('document.getElementById("price").value'),'5000');assert.equal(await evaluate('document.getElementById("pity").value'),'200');
  await click('[data-revision="1"]');assert.equal(await evaluate('document.getElementById("price").value'),'6000');assert.equal(await evaluate('document.getElementById("configFields").disabled'),true);await click('#latest');
  await click('[data-editor-tab="prizes"]');await poll(()=>evaluate('document.querySelectorAll("#prizes tr").length===5'),'five prizes');
  assert.equal(await evaluate('document.querySelectorAll("#prizes input[type=checkbox]").length'),5);
  await click('#prizes tr:nth-child(2) input[type=checkbox]');
  assert.equal(await evaluate('document.querySelector("#prizes tr:nth-child(2) input[type=checkbox]").checked'),true);
  assert.equal(await evaluate('document.getElementById("estimate").textContent.includes("动态奖池")'),true);
  await click('#save');await poll(()=>evaluate('document.getElementById("activityVersionMeta").textContent.includes("v3")'),'unique prize saved');
  assert.equal(configs.get(lucky.id).lottery.prizes[1].unique_per_round,true);
  assert.equal(!!configs.get(lucky.id).lottery.prizes[4].unique_per_round,false,'currency must remain repeatable');
  assert.equal(!!histories.get(lucky.id).at(-1).config.lottery.prizes[1].unique_per_round,false,'history changed');
  await shot('lucky-current-pool');
  await click('#copy');await fill('#newId','lucky-copy-next');await fill('#newTitle','欢乐星新一期');await evaluate('document.getElementById("createForm").requestSubmit()');await loaded('lucky-copy-next');assert.equal(configs.get('lucky-copy-next').lottery.price,5000);assert.equal(configs.get('lucky-copy-next').lottery.first_rare_pity,200);assert.equal(histories.get('lucky-copy-next').length,1);
  await fill('#price','5500');await click('#save');await poll(()=>evaluate('document.getElementById("activityVersionMeta").textContent.includes("v2")'),'lucky saved own version');assert.equal(configs.get(lucky.id).lottery.price,5000,'copy edit altered original');
  if(process.argv[4]){
   await click('[data-editor-tab="prizes"]');const beforeLoad=writes.length;await click('#template');
   await poll(()=>evaluate('document.querySelectorAll("#prizes tr").length===13'),'reviewed 13-prize template');
   assert.equal(writes.length,beforeLoad,'loading template wrote an existing period');
   assert.equal(await evaluate('document.getElementById("rare").value'),'night-cat');
   assert.equal(await evaluate('document.getElementById("total").textContent'),'概率合计 100%');
   await click('#save');await poll(()=>evaluate('document.getElementById("activityVersionMeta").textContent.includes("v3")'),'template saved as revision');
   assert.deepEqual(configs.get('lucky-copy-next').lottery,luckyTemplate.lottery);
   assert.equal(configs.get(lucky.id).lottery.rare_prize_id,'frost-moon-cat','template altered another period');
   await click('[data-activity-section="create"]');await fill('#newId','lucky-fresh-template');await fill('#newTitle','全新默认欢乐星');
   await evaluate('document.getElementById("createForm").requestSubmit()');await loaded('lucky-fresh-template');
   assert.deepEqual(configs.get('lucky-fresh-template').lottery,luckyTemplate.lottery);assert.equal(configs.get('lucky-fresh-template').status,'draft');
   await shot('lucky-reviewed-default-pool');
  }
  // JSON and forms share an explicit draft; exporting never writes the fixture.
  await click('[data-activity-section="current"]');await click('[data-activity-id="lucky-star-2026"]');await loaded(lucky.id);
  const jsonWrites=writes.length,savedLucky=clone(configs.get(lucky.id));
  await click('[data-editor-tab="advanced"]');
  assert.deepEqual(await evaluate('JSON.parse(document.getElementById("rules").value)'),savedLucky,'saved export must preserve complete config');
  await click('[data-editor-tab="prizes"]');await fill('#prizes tr:first-child input[data-field="weight"]','0');
  await click('[data-editor-tab="advanced"]');assert.equal(await evaluate('document.getElementById("editorPane-prizes").hidden'),false,'invalid form silently exported stale weight');
  await fill('#prizes tr:first-child input[data-field="weight"]',String(savedLucky.lottery.prizes[0].weight/100));
  await click('[data-editor-tab="basic"]');await fill('#price','5750');await fill('#description','导出时包含未保存的表单修改');
  await click('[data-editor-tab="notice"]');await fill('#noticeTitle','尚未发布的公告草稿');
  await click('[data-editor-tab="advanced"]');
  const formDraft=await evaluate('JSON.parse(document.getElementById("rules").value)');
  assert.equal(formDraft.lottery.price,5750);assert.equal(formDraft.description,'导出时包含未保存的表单修改');assert.equal(formDraft.notice_draft.title,'尚未发布的公告草稿');
  assert.match(await evaluate('document.getElementById("jsonState").textContent'),/未保存/);
  await command('Browser.setDownloadBehavior',{behavior:'allow',downloadPath:output});
  await click('#downloadJSON');
  const draftFile=path.join(output,'lucky-star-2026-v'+savedLucky.revision+'-draft.json');
  await poll(async()=>{try{return JSON.parse(await fs.readFile(draftFile,'utf8')).lottery.price===5750;}catch{return false;}},'JSON draft download');
  assert.deepEqual(JSON.parse(await fs.readFile(draftFile,'utf8')),formDraft);
  await evaluate('Object.defineProperty(navigator,"clipboard",{configurable:true,value:{writeText:async text=>{window.__copiedJSON=text;}}})');
  await click('#copyJSON');await poll(()=>evaluate('!!window.__copiedJSON'),'JSON copy');assert.deepEqual(await evaluate('JSON.parse(window.__copiedJSON)'),formDraft);
  await evaluate('Object.defineProperty(window,"isSecureContext",{configurable:true,value:false});document.execCommand=command=>{window.__fallbackCopy={command,text:document.getElementById("rules").value};return true;}');
  await click('#copyJSON');assert.equal(await evaluate('window.__fallbackCopy.command'),'copy');assert.deepEqual(await evaluate('JSON.parse(window.__fallbackCopy.text)'),formDraft,'HTTP clipboard fallback');
  await fill('#rules','{ broken');await click('#applyJSON');assert.match(await evaluate('document.getElementById("status").textContent'),/JSON 格式错误/);
  await click('[data-editor-tab="basic"]');assert.equal(await evaluate('document.getElementById("editorPane-advanced").hidden'),false,'pending invalid JSON must not be discarded');
  await click('#save');assert.equal(writes.length,jsonWrites,'unapplied JSON saved');
  await click('#resetJSON');assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).lottery.price'),5750,'reset discarded form edits');
  const invalidPrize=clone(formDraft);invalidPrize.lottery.prizes[1].weight=0;
  await fill('#rules',JSON.stringify(invalidPrize));await click('#applyJSON');assert.match(await evaluate('document.getElementById("status").textContent'),/第 2 项.*不能为 0/);
  const changedID=clone(formDraft);changedID.id='other-activity';await fill('#rules',JSON.stringify(changedID));await click('#applyJSON');assert.match(await evaluate('document.getElementById("status").textContent'),/编号 id/);
  const changedRevision=clone(formDraft);changedRevision.revision++;await fill('#rules',JSON.stringify(changedRevision));await click('#applyJSON');assert.match(await evaluate('document.getElementById("status").textContent'),/版本 revision/);
  formDraft.lottery.price=6500;formDraft.lottery.prizes[0].reward.money=100;
  formDraft.lottery.prizes[0].reward.items.push({item_id:20055,quantity:2});
  await fill('#rules',JSON.stringify(formDraft));await click('#applyJSON');
  assert.equal(writes.length,jsonWrites,'applying JSON wrote remote config');
  assert.equal(await evaluate('document.getElementById("price").value'),'6500');
  assert.equal(await evaluate('document.getElementById("noticeTitle").value'),'尚未发布的公告草稿');
  assert.equal(await evaluate('document.getElementById("prizes").textContent.includes("组合奖励")'),true,'combined rewards were flattened');
  await click('[data-editor-tab="notice"]');
  await evaluate('Array.from(document.querySelectorAll("#noticeEditor button")).find(b=>b.textContent==="预览草稿").click()');
  await poll(()=>evaluate('document.querySelector("#noticeEditor [role=status]").textContent.includes("未保存")'),'notice requires saved JSON draft');
  await click('[data-editor-tab="advanced"]');await shot('lucky-json-draft');
  failSave=true;await click('#save');await poll(()=>evaluate('document.getElementById("status").textContent.includes("已更新")'),'JSON stale save');
  assert.equal(configs.get(lucky.id).revision,savedLucky.revision);assert.equal(await evaluate('JSON.parse(document.getElementById("rules").value).lottery.price'),6500,'conflict lost draft');failSave=false;
  await click('#save');await poll(()=>evaluate('document.getElementById("activityVersionMeta").textContent.includes("v'+(savedLucky.revision+1)+'")'),'JSON saved revision');
  assert.equal(configs.get(lucky.id).lottery.price,6500);assert.deepEqual(configs.get(lucky.id).lottery.prizes[0].reward,formDraft.lottery.prizes[0].reward);
  await poll(()=>evaluate('document.querySelectorAll("#versionList [data-revision]").length>=2'),'JSON history');await click('[data-revision="'+savedLucky.revision+'"]');
  assert.equal(await evaluate('document.getElementById("rules").readOnly'),true);assert.equal(await evaluate('document.getElementById("applyJSON").disabled'),true);
  assert.equal(await evaluate('document.getElementById("copyJSON").disabled'),false);assert.equal(await evaluate('document.getElementById("downloadJSON").disabled'),false);
  assert.deepEqual(await evaluate('JSON.parse(document.getElementById("rules").value)'),savedLucky,'history export changed snapshot');
  await click('#downloadJSON');const historyFile=path.join(output,'lucky-star-2026-v'+savedLucky.revision+'.json');
  await poll(async()=>{try{return JSON.parse(await fs.readFile(historyFile,'utf8')).revision===savedLucky.revision;}catch{return false;}},'history JSON download');
  assert.deepEqual(JSON.parse(await fs.readFile(historyFile,'utf8')),savedLucky);
  await shot('lucky-json-history');
  await click('a[data-lottery-kind="wing_lottery"]');await pageReady('/gm/lucky-star.html?kind=wing_lottery','翅膀卡配置');await loaded(wing.id);
  assert.equal(await evaluate('document.querySelector("nav.tabs a[aria-current=page]").textContent'),'翅膀卡配置');
  await poll(()=>evaluate('!document.getElementById("cardLotteryEnabled").disabled'),'wing switch loaded');
  assert.equal(await evaluate('document.getElementById("cardLotteryEnabled").checked'),false);
  assert.equal(await evaluate('document.getElementById("pity").value'),'');
  assert.deepEqual(await evaluate('Array.from(document.querySelectorAll("#prizes input[data-field=weight], #prizes input[data-field=duration_days]")).map(input=>input.value)'),Array(6).fill(''));
  await click('#cardLotteryEnabled');await click('#saveCardLotterySwitch');
  await poll(()=>evaluate('document.getElementById("cardLotterySwitchStatus").textContent==="已开启"'),'wing switch saved');
  assert.equal(switches.bubble_lottery,true);assert.equal(configs.get(wing.id).revision,1);
  await click('#transactions');await poll(()=>evaluate('document.getElementById("transactionRows").textContent.includes("wing-card-draft")'),'wing transactions');
  await shot('wing-card-switch');
  await fill('#pity','12');await click('#save');
  await poll(()=>configs.get(wing.id).revision===2,'wing draft saved');
  await poll(()=>evaluate('document.getElementById("status").textContent.includes("已保存版本 2")'),'wing draft reloaded');
  assert.equal(configs.get(wing.id).lottery.first_rare_pity,12);
  assert.deepEqual(configs.get(wing.id).lottery.prizes,wing.lottery.prizes);
  await click('a[data-lottery-kind="bubble_lottery"]');
  await pageReady('/gm/lucky-star.html?kind=bubble_lottery','糖泡卡配置');
  await poll(()=>evaluate('document.title==="糖泡卡配置"&&!document.getElementById("cardLotteryEnabled")?.disabled'),'bubble switch loaded');
  assert.equal(await evaluate('document.querySelector("nav.tabs a[aria-current=page]").textContent'),'糖泡卡配置');
  assert.equal(await evaluate('document.querySelectorAll("nav.tabs a[data-lottery-kind]").length'),2);
  assert.equal(await evaluate('document.getElementById("cardLotteryEnabled").checked'),true);
  await click('#cardLotteryEnabled');await click('#saveCardLotterySwitch');
  await poll(()=>evaluate('document.getElementById("cardLotterySwitchStatus").textContent==="已关闭"'),'bubble switch saved');
  assert.deepEqual(switches,{bubble_lottery:false,wing_lottery:true});
  const bubbleID='bubble-card-browser-qa';
  await click('[data-activity-section="create"]');await fill('#newId',bubbleID);await fill('#newTitle','糖泡卡回归草稿');
  await click('#new');await loaded(bubbleID);
  assert.equal(configs.get(bubbleID).kind,'bubble_lottery');
  assert.deepEqual(configs.get(bubbleID).lottery,bubbleTemplate.lottery);
  await fill('#pity','35');await fill('#prizes input[data-field="duration_days"]','90');await click('#save');
  await poll(()=>configs.get(bubbleID).revision===2,'bubble draft saved');
  await poll(()=>evaluate('document.getElementById("status").textContent.includes("已保存版本 2")'),'bubble draft reloaded');
  assert.equal(configs.get(bubbleID).lottery.first_rare_pity,35);
  assert.equal(configs.get(bubbleID).lottery.prizes[0].duration_days,90);
  assert.equal(configs.get(wing.id).revision,2);
  // Preserve byte-equivalent old snapshots for both channels and ended events.
  for(const [id,rows] of Object.entries(originals)){const now=histories.get(id);assert.deepEqual(now.slice(-rows.length),rows,'historical snapshots changed: '+id);}
  for(const width of [1024,736,360]){await command('Emulation.setDeviceMetricsOverride',{width,height:1100,deviceScaleFactor:1,mobile:false});await evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');assert.equal(await evaluate('document.documentElement.scrollWidth<=window.innerWidth+2'),true,'horizontal page overflow at '+width);}
  const starfleece={...base,id:'starfleece-2026',title:'缀夜星活动',kind:'exchange',offers:[],
   drop_sources:[{source:'boss5',pool_name:'星星',item_id:32738,chance_bps:0,quantity:1,daily_limit:0,min_real_players:1},
    {source:'competitive',quota_source:'boss5',item_id:32738,chance_bps:5000,quantity:0,daily_limit:0,min_real_players:1,delay_min_seconds:120,delay_max_seconds:120}],
   boss_drops:{schema_version:1,ground:true,bosses:[{boss_id:'sailor',enabled:true,min_real_players:1,
    drops:[{id:'star',enabled:true,item_id:32738,chance_bps:5000,quantity:2,quota_source:'boss5'}]}]},
   adventure:{enabled:true,min_real_players:1,routes:[{route_id:1,enabled:true,candy:{chance_bps:5000,quantity:0}}]}};
  items.push({id:32738,name:'星星',kind:'account-item',activity_material:true,has_image:true,image_url:'/gm/api/items/32738/image'});
  configs.set(starfleece.id,clone(starfleece));
  histories.set(starfleece.id,[{config:clone(starfleece),actor:'system:defaults',saved_at:'2026-11-17T00:00:00Z'}]);
  await command('Emulation.setDeviceMetricsOverride',{width:1280,height:1000,deviceScaleFactor:1,mobile:false});
  await visit('/gm/activities.html','特殊活动管理');await loaded(halloween.id);
  const inputFor=label=>'input[aria-label="'+label+'"]';
  for(const period of [halloween,starfleece]){
   await click('[data-activity-id="'+period.id+'"]');await loaded(period.id);
   const isStar=period.id===starfleece.id;
   if(isStar){
    await click('[data-editor-tab="pools"]');
    assert.deepEqual(await evaluate('Array.from(document.querySelectorAll("#poolEditor [data-pool]")).map(e=>e.dataset.pool)'),['boss5']);
   }
   const bossLabel='条目 '+(isStar?'star':'boss5')+' ';
   const adventureLabel=isStar?'星星':'糖果';
   const views=[
    ['competitive','竞技','竞技全队数量',c=>c.drop_sources.find(d=>d.source==='competitive')],
    ['boss',bossLabel,bossLabel+'全队数量',c=>c.boss_drops.bosses.find(b=>b.boss_id==='sailor').drops.find(d=>d.id===(isStar?'star':'boss5'))],
    ['adventure',adventureLabel,adventureLabel+'全队数量',c=>c.adventure.routes[0].candy]
   ];
   const visitRule=async tab=>{
    await click('[data-editor-tab="'+tab+'"]');
    if(tab==='boss')await fill('#bossDropSelect','sailor');
    if(tab==='adventure')await fill('select[aria-label="探险路线"]','1');
   };
   for(const [tab,prefix,weekday] of views){
    await visitRule(tab);
    if(isStar&&tab!=='boss')assert.equal(await evaluate('document.querySelector('+JSON.stringify(inputFor(weekday))+').value'),'0');
    await fill(inputFor(weekday),'2');
    await fill(inputFor(prefix+'周六全队数量'),'0');
    await fill(inputFor(prefix+'周日全队数量'),'');
   }
   const revision=configs.get(period.id).revision;
   await click('#save');await poll(()=>configs.get(period.id).revision===revision+1,'weekly quantity saved '+period.id).catch(async e=>{throw Error(e.message+' / '+await evaluate('document.getElementById("status").textContent'));});
   await poll(()=>evaluate('document.getElementById("status").textContent.includes("保存成功，版本 '+(revision+1)+'")'),'weekly activity reloaded');
   for(const [tab,prefix,,get] of views){
    const sent=get(writes.at(-1));
    assert.equal(sent.quantity,2);
    assert.equal(sent.saturday_quantity,0);
    assert.equal(Object.hasOwn(sent,'sunday_quantity'),false);
    await visitRule(tab);
    const saturday=inputFor(prefix+'周六全队数量');
    assert.equal(await evaluate('document.querySelector('+JSON.stringify(saturday)+').value'),'0');
    await fill(saturday,'');
    await fill(inputFor(prefix+'周日全队数量'),'4');
   }
   await click('#save');await poll(()=>configs.get(period.id).revision===revision+2,'blank quantity saved '+period.id);
   await poll(()=>evaluate('document.getElementById("status").textContent.includes("保存成功，版本 '+(revision+2)+'")'),'cleared activity reloaded');
   for(const [,,,get] of views){
    const sent=get(writes.at(-1));
    assert.equal(Object.hasOwn(sent,'saturday_quantity'),false);
    assert.equal(sent.sunday_quantity,4);
   }
  }
  await shot('starfleece-weekend-quantities');
  assert.equal(requests.some(s=>/reset|delete|reward|progress/.test(s)),false,'navigation touched player progress');assert.deepEqual(errors,[]);
  await fs.writeFile(path.join(output,'verification.json'),JSON.stringify({passed:true,writes:writes.length,requests:requests.length,errors,checks:['all ten bosses covered','separate quota and boss pages','pool names and limits survive boss switches','copy targets only selected boss','boss page responsive 1024/736/360','activity-scoped history','readonly snapshots and ended events','history survives reload','unsaved changes kept on cancel','late response isolation','image picker preserved','save appends without rewriting old history','failed save preserves draft','cross-page ID collisions','copy and fresh draft creation','lottery 5000/200 defaults and pool','per-Boss material picker and independent draft edits','legacy per-entry minimums preserved','player-progress endpoints untouched','JSON form and notice draft synchronization','JSON copy and real file download','JSON apply has no remote write','prize-specific JSON validation and ID/revision protection','pending JSON survives tab switches and failed saves','combined reward JSON roundtrip','readonly history JSON export','responsive 1024/736/360','Halloween and Starfleece weekday/Saturday/Sunday save, clear, zero and reload across competitive, Boss and adventure']},null,2));
  console.log('PASS: both GM pages, nested history, snapshot preservation, readonly, create/copy/save, image picker, async isolation and responsive widths');
 }finally{
  if(socket)socket.close();
  browser.kill();
  await browserClosed;
  await new Promise(resolve=>fixture.close(resolve));
  const resolvedProfile=await fs.realpath(profile);
  assert.equal(resolvedProfile,realProfile);
  await fs.rm(resolvedProfile,{recursive:true,force:true,maxRetries:3,retryDelay:150});
 }
}
main().catch(e=>{console.error(e);process.exitCode=1;});
