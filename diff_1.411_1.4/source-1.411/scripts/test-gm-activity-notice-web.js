// Real GM API, temporary database and original game-font preview.
'use strict';
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),net=require('node:net'),path=require('node:path');
const {spawn}=require('node:child_process');
const pause=ms=>new Promise(r=>setTimeout(r,ms));
async function poll(check,label){const end=Date.now()+20000;while(Date.now()<end){if(await check())return;await pause(40);}throw Error('timeout: '+label);}
async function main(){
 const [browserPath,file,output]=process.argv.slice(2);await fs.mkdir(output,{recursive:true});const profile=path.join(output,'browser-profile');
 const fixture=JSON.parse(await fs.readFile(file,'utf8'));const origin=fixture.url;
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

  const byText=text=>evaluate(`Array.from(document.querySelectorAll('#noticeEditor button')).find(b=>b.textContent===${JSON.stringify(text)}).click()`);
  const message=()=>evaluate(`document.querySelector('#noticeEditor [role=status]').textContent`);
  const api=async p=>{const r=await fetch(origin+'/gm/api/'+p);assert(r.ok);return r.json();};
  for(const [page,id,isLottery]of [['activities',fixture.exchange,false],['lucky-star',fixture.lottery,true]]){
   await command('Page.navigate',{url:origin+'/gm/'+page+'.html'});
   await poll(()=>evaluate(`!!document.querySelector('[data-activity-id="${id}"]')`),'activity row');await click(`[data-activity-id="${id}"]`);await loaded(id);
   await click('[data-editor-tab="notice"]');await poll(()=>evaluate(`!!document.querySelector('#noticeTitle')`),'editor');
   await fill('#noticeTitle','2026 圣诞庆典');await byText('添加正文');
   await evaluate(`(()=>{const row=document.querySelector('#noticeEditor .notice-block:last-child');const kind=row.querySelector('select');kind.value='emphasis';kind.dispatchEvent(new Event('change'));})()`);
   await fill('#noticeEditor .notice-block:last-child textarea',isLottery?'每抽【单抽价格】糖币，首次最多【保底次数】抽获得【保底奖励】。':'每日可领取【每日领取数量】颗【材料名称】，欢迎参加圣诞庆典。');
   await evaluate(`Array.from(document.querySelectorAll('#noticeEditor .notice-block:last-child button')).find(b=>b.textContent==='上移').click()`);
   await byText('发布公告');assert((await message()).includes('请先预览'));
   await byText('预览草稿');await poll(async()=> (await message()).includes('预览成功'),'server preview');
   await byText('保存公告草稿');await poll(async()=> (await api('activities')).find(c=>c.id===id).notice_draft?.title==='2026 圣诞庆典','draft saved');
   let current=(await api('activities')).find(c=>c.id===id);assert(!current.notice,'draft leaked');assert.equal(current.revision,2);
   await poll(()=>evaluate(`document.getElementById('activityVersionMeta').textContent.includes('v2')`),'updated revision');
   await byText('预览草稿');await poll(async()=> (await message()).includes('预览成功'),'saved preview');
   await evaluate(`document.querySelector('#noticeEditor input[type=range]').value=0;document.querySelector('#noticeEditor input[type=range]').dispatchEvent(new Event('input'))`);
   const png=await evaluate(`document.querySelector('#noticeEditor canvas').toDataURL('image/png').split(',')[1]`);await fs.writeFile(path.join(output,page+'-native-preview.png'),Buffer.from(png,'base64'));
   await byText('发布公告');await poll(async()=>!!(await api('activities')).find(c=>c.id===id).notice,'published');
   current=(await api('activities')).find(c=>c.id===id);assert.equal(current.revision,3);assert.equal(current.notice.title,'2026 圣诞庆典');
   await poll(()=>evaluate(`document.getElementById('activityVersionMeta').textContent.includes('v3')`),'published revision');
   await fill('#noticeTitle','未发布的新版');await byText('保存公告草稿');await poll(async()=> (await api('activities')).find(c=>c.id===id).revision===4,'second draft');
   current=(await api('activities')).find(c=>c.id===id);assert.equal(current.notice.title,'2026 圣诞庆典');assert.equal(current.notice_draft.title,'未发布的新版');
   await poll(()=>evaluate(`document.getElementById('activityVersionMeta').textContent.includes('v4')`),'draft revision');
   const history=await api('activities/history?id='+id);assert.equal(history.length,4);assert(!history[2].config.notice);assert.equal(history[1].config.notice.title,'2026 圣诞庆典');
   await click('[data-revision="2"]');assert.equal(await evaluate('document.getElementById("noticeTitle").disabled'),true);await poll(async()=> (await message()).includes('预览成功'),'readonly preview');
   assert.equal(await evaluate(`Array.from(document.querySelectorAll('#noticeEditor button')).find(b=>b.textContent==='发布公告').disabled`),true);
   await click('#latest');await byText('查看已发布');await poll(async()=> (await message()).includes('正在查看已发布'),'published preview');
   if(isLottery){
    await fill('#price','6000');await byText('预览草稿');assert((await message()).includes('请先点击页面底部'));
    await click('#save');await poll(async()=> (await api('activities')).find(c=>c.id===id).revision===5,'updated price');
    await poll(()=>evaluate(`document.getElementById('activityVersionMeta').textContent.includes('v5')`),'updated price UI');
    const changed=(await api('activities')).find(c=>c.id===id);assert.equal(changed.notice.title,'2026 圣诞庆典');
    const response=await fetch(origin+'/gm/api/activities/notice-preview',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({config:changed,document:changed.notice})});assert(response.ok);const resolved=await response.json();assert(resolved.lines.map(l=>l.text).join('').includes('每抽6000糖币'));
    await byText('查看已发布');await poll(async()=> (await message()).includes('正在查看已发布'),'updated variable preview');
   }
   await evaluate(`document.querySelector('#noticeEditor .notice-preview-area').scrollIntoView({block:'center'})`);await shot(page+'-notice-editor');
   for(const width of [1280,736,360]){await command('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});assert.equal(await evaluate('document.documentElement.scrollWidth<=window.innerWidth+2'),true,'page overflows '+width);}
   await command('Emulation.setDeviceMetricsOverride',{width:1280,height:1000,deviceScaleFactor:1,mobile:false});
  }
  assert.deepEqual(errors,[]);await fs.writeFile(path.join(output,'verification.json'),JSON.stringify({passed:true,checks:['both real GM editors','publish requires preview','draft/live separation','new history per save','readonly history','native GBK font canvas','shared server preview','no page overflow 1280/736/360']},null,2));
  console.log('PASS: both real GM pages and API; independent draft/publish, history, original-font preview, responsive layout');
 }finally{if(socket)socket.close();browser.kill();await fs.writeFile(file+'.stop','done');}
}
main().catch(e=>{console.error(e);process.exitCode=1;});
