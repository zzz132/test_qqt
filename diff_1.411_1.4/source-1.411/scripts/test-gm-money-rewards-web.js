'use strict';
// Real embedded-page scripts against a loopback-only in-memory GM fixture.
// No installed game, live GM service, account database or grant endpoint.
// node scripts/test-gm-money-rewards-web.js <browser.exe> <QA-output>
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),http=require('node:http'),net=require('node:net'),path=require('node:path');
const {spawn}=require('node:child_process');
const clone=x=>JSON.parse(JSON.stringify(x));
const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
async function poll(check,label){const until=Date.now()+15000;while(Date.now()<until){if(await check())return;await pause(25);}throw Error('timeout: '+label);}
async function main(){
 const [browserPath,outputPath]=process.argv.slice(2);assert(browserPath&&outputPath,'provide browser executable and QA output directory');
 const output=path.resolve(outputPath);await fs.mkdir(output,{recursive:true});const profile=await fs.mkdtemp(path.join(output,'browser-profile-'));
 const web=path.resolve(__dirname,'../internal/server/gm/web');

 const historical={competitive:{daily_limit:50000,boss_round_limit:2000,win:50,loss:25,draw:30,featured_per_human:100},adventure_daily_limit:50000,adventure_round_limit:5000,routes:{12:800},ground_routes:{12:1}};
 const initial={...historical,adventure_coin_routes:{1:6,2:6,3:6,4:8,5:8,6:6,7:6,8:6,9:6,10:6,11:6,12:4,13:8}};
 const state={config:clone(initial),version:1,history:[{version:0,saved_at:'0001-01-01T00:00:00Z',config:clone(historical)}]};let writes=0,fail=false;
 const fixture=http.createServer(async(req,res)=>{try{
   const url=new URL(req.url,'http://localhost');let data;
   if(url.pathname==='/gm/api/settings/money-rewards'){
     if(req.method==='PUT'){
       let body='';for await(const part of req)body+=part;const input=JSON.parse(body);
       if(fail || input.version!==state.version){res.writeHead(400,{'Content-Type':'application/json'}).end(JSON.stringify({error:'配置已被其他管理员修改'}));return;}
       assert(!input.config.routes&&!input.config.ground_routes);
       writes++;state.config={...clone(input.config),routes:historical.routes,ground_routes:historical.ground_routes};
       state.history.push({version:state.history.length,saved_at:'2026-10-27T12:00:00Z',config:clone(state.config)});state.version=state.history.length;
     }data=state;
   }else if(url.pathname==='/gm/api/settings')data={experience_multiplier:1,competitive_experience_extra:0,adventure_experience_extra:0,competitive_boss_small_point_cap:900,competitive_boss_large_point_cap:1800,competitive_ordinary_point_cap:300,competitive_daily_point_cap:9999999,competitive_daily_experience_base:200000};
   else if(url.pathname==='/gm/api/daily-rotation')data={day:'2026-10-27',tomorrow:'2026-10-28',competitive_mode:1,adventure_route:12,tomorrow_competitive_mode:0,tomorrow_adventure_route:0};
   else if(url.pathname.startsWith('/gm/api/'))data={accounts:[],users:[],total:0,items:[]};
   else{
     const file=url.pathname.replace(/^\/gm\//,'')||'index.html';
     if(!/^[a-z-]+\.(html|css|js)$/.test(file)){res.writeHead(404).end();return;}
     res.setHeader('Content-Type',file.endsWith('.js')?'text/javascript':file.endsWith('.css')?'text/css':'text/html');res.end(await fs.readFile(path.join(web,file)));return;
   }
   res.setHeader('Content-Type','application/json');res.end(JSON.stringify(data));
 }catch(e){res.writeHead(500).end(JSON.stringify({error:e.message}));}});
 await new Promise(resolve=>fixture.listen(0,'127.0.0.1',resolve));const origin='http://127.0.0.1:'+fixture.address().port;
 const reserve=net.createServer();await new Promise(resolve=>reserve.listen(0,'127.0.0.1',resolve));const debugPort=reserve.address().port;await new Promise(resolve=>reserve.close(resolve));
 const browser=spawn(browserPath,['--headless','--disable-gpu','--no-first-run','--no-default-browser-check','--user-data-dir='+profile,'--remote-debugging-address=127.0.0.1','--remote-debugging-port='+debugPort,'about:blank'],{stdio:'ignore',windowsHide:true});let socket;
 try{
  let pages;await poll(async()=>{try{pages=await(await fetch('http://127.0.0.1:'+debugPort+'/json/list')).json();return pages.some(p=>p.type==='page');}catch{return false;}},'browser startup');
  socket=new WebSocket(pages.find(p=>p.type==='page').webSocketDebuggerUrl);await new Promise((resolve,reject)=>{socket.addEventListener('open',resolve,{once:true});socket.addEventListener('error',reject,{once:true});});
  let serial=0;const pending=new Map(),errors=[];let acceptDialogs=true;
  const command=(method,params={})=>new Promise((resolve,reject)=>{const id=++serial;pending.set(id,{resolve,reject});socket.send(JSON.stringify({id,method,params}));});
  socket.addEventListener('message',event=>{const msg=JSON.parse(event.data);if(msg.method==='Runtime.exceptionThrown')errors.push(msg.params.exceptionDetails.text);if(msg.method==='Page.javascriptDialogOpening')command('Page.handleJavaScriptDialog',{accept:acceptDialogs}).catch(e=>errors.push(e.message));const callback=pending.get(msg.id);if(callback){pending.delete(msg.id);msg.error?callback.reject(Error(msg.error.message)):callback.resolve(msg.result);}});
  const evaluate=async expression=>{const r=await command('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});assert(!r.exceptionDetails,JSON.stringify(r.exceptionDetails));return r.result.value;};
  const click=selector=>evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const fill=(selector,value)=>evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});e.value=${JSON.stringify(value)};e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));})()`);
  const loaded=id=>poll(()=>evaluate(`document.getElementById('activityIdentity')?.textContent===${JSON.stringify(id)}&&!document.getElementById('activityDetail').hidden`),'activity '+id);
  const shot=async name=>{const metrics=await command('Page.getLayoutMetrics');const data=await command('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width:Math.min(metrics.cssContentSize.width,1600),height:Math.min(metrics.cssContentSize.height,2100),scale:1}});await fs.writeFile(path.join(output,name+'.png'),Buffer.from(data.data,'base64'));};
  await command('Runtime.enable');await command('Page.enable');await command('Emulation.setDeviceMetricsOverride',{width:1280,height:1000,deviceScaleFactor:1,mobile:false});

  await command('Page.navigate',{url:origin+'/gm/index.html#gameSettings'});
  await poll(()=>evaluate('document.querySelectorAll("#moneyRewardRoutes input").length===13'),'route configuration');
  assert(await evaluate('document.body.textContent.includes("最终在场真人平分")'));
  assert.equal(await evaluate('document.getElementById("money-adventure_round_limit").value'),'5000');
  await evaluate('document.getElementById("moneyRewardLimits").scrollIntoView()');
  await fill('#money-adventure_round_limit','2000');
  const routePreview=id=>evaluate(`Array.from(document.querySelector('[data-route="${id}"]').closest('tr').querySelectorAll('[data-party]'),e=>e.textContent)`);
  assert.deepEqual(await routePreview(12),['400','1600','3200']);
  assert.deepEqual(await routePreview(7),['1200','4800','9600']);
  assert.deepEqual(await routePreview(13),['2000','8000','16000']);
  assert(await evaluate('document.querySelector("[data-route=\\"13\\"]").getAttribute("aria-label").includes("每人份额")'));
  assert(await evaluate('document.getElementById("moneyRewardPreviewHelp").textContent.includes("每日已领")'));
  await fill('#money-adventure_round_limit','123');
  assert.deepEqual(await routePreview(12),['123','492','984']);
  assert.deepEqual(await routePreview(13),['123','492','984']);
  await fill('#money-adventure_round_limit','0');
  assert.deepEqual(await routePreview(13),['0','0','0']);
  await fill('#money-adventure_round_limit','100001');
  assert.deepEqual(await routePreview(13),['—','—','—']);
  await fill('#money-adventure_round_limit','2000');
  await fill('[data-route="12"]','9');
  assert.deepEqual(await routePreview(12),['—','—','—']);
  await fill('[data-route="12"]','7');
  await evaluate('document.getElementById("moneyRewardForm").requestSubmit()');
  await poll(()=>evaluate('document.getElementById("moneyRewardStatus").textContent.includes("保存成功")'),'save');
  assert.equal(writes,1);assert.equal(state.config.adventure_round_limit,2000);assert.equal(state.config.adventure_coin_routes[12],7);
  await fill('#moneyRewardVersion','0');
  assert.equal(await evaluate('document.getElementById("moneyRewardFields").disabled'),true);
  assert.equal(await evaluate('document.getElementById("moneyRewardSave").disabled'),true);
  assert(await evaluate('document.getElementById("moneyRewardRoutes").textContent.includes("旧通关直发 800")'));
  assert(await evaluate('document.getElementById("moneyRewardPreviewHelp").textContent.includes("不代表当时的发放方式")'));
  await click('#moneyRewardCopy');
  assert.equal(await evaluate('document.querySelector(\'[data-route="12"]\').value'),'7');
  await fill('#money-adventure_daily_limit','0');
  assert.deepEqual(await routePreview(12),['0','0','0']);
  await fill('[data-route="12"]','0');
  await evaluate('document.getElementById("moneyRewardForm").requestSubmit()');
  await poll(()=>evaluate('document.getElementById("moneyRewardStatus").textContent.includes("保存成功")'),'copy save');
  assert.equal(writes,2);assert.equal(state.config.adventure_daily_limit,0);assert.equal(state.config.adventure_coin_routes[12],0);assert.deepEqual(state.history[0].config,historical);
  fail=true;await fill('[data-route="12"]','8');await evaluate('document.getElementById("moneyRewardForm").requestSubmit()');
  await poll(()=>evaluate('document.getElementById("moneyRewardStatus").textContent.includes("保存失败")'),'conflict');
  assert.equal(await evaluate('document.querySelectorAll("[data-route]")[11].value'),'8');assert.equal(writes,2);
  fail=false;await click('#moneyRewardReload');await poll(()=>evaluate('document.querySelectorAll("[data-route]")[11].value==="0"'),'reload');
  await evaluate('document.getElementById("toast").className="toast";document.getElementById("moneyRewardLimits").scrollIntoView()');
  const screenshot=await command('Page.captureScreenshot',{format:'png'});await fs.writeFile(path.join(output,'money-settings.png'),Buffer.from(screenshot.data,'base64'));
  assert.deepEqual(errors,[]);
  await fs.writeFile(path.join(output,'verification.json'),JSON.stringify({passed:true,writes,checks:['13 per-player route inputs','all denomination previews','per-player round cap before party total','zero and invalid limits','save payload','readonly legacy history and basis label','history copy keeps live counts','zero disables','failed save retains draft','reload current','no page exceptions']},null,2));
  console.log('PASS GM money configuration: routes, caps, history, copy, conflict and reload');
 }finally{if(socket)socket.close();browser.kill();await new Promise(resolve=>fixture.close(resolve));}
}
main().catch(e=>{console.error(e);process.exitCode=1;});
