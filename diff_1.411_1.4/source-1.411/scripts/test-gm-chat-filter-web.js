"use strict";
// Real embedded GM page + actual SQLite-backed API from the opt-in Go fixture.
// node scripts/test-gm-chat-filter-web.js <browser.exe> <fixture.json> <QA-output>
const assert=require("node:assert/strict"),fs=require("node:fs/promises"),net=require("node:net"),path=require("node:path"),{spawn}=require("node:child_process");
const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
async function poll(check,label){const end=Date.now()+20000;while(Date.now()<end){if(await check())return;await pause(40);}throw Error("timeout: "+label);}
async function main(){
 const [browserPath,fixturePath,outputPath]=process.argv.slice(2);assert(browserPath&&fixturePath&&outputPath,"provide browser, fixture JSON, QA output");
 const output=path.resolve(outputPath);await fs.mkdir(output,{recursive:true});
 let fixture;await poll(async()=>{try{fixture=JSON.parse(await fs.readFile(fixturePath,"utf8"));return !!fixture.url;}catch{return false;}},"Go fixture");
 const origin=fixture.url;assert(/^http:\/\/127\.0\.0\.1:\d+$/.test(origin),"fixture must be loopback-only");
 const profile=await fs.mkdtemp(path.join(output,"browser-profile-"));
 const reserve=net.createServer();await new Promise(resolve=>reserve.listen(0,"127.0.0.1",resolve));const port=reserve.address().port;await new Promise(resolve=>reserve.close(resolve));
 const browser=spawn(browserPath,["--headless","--disable-gpu","--no-first-run","--no-default-browser-check","--user-data-dir="+profile,"--remote-debugging-address=127.0.0.1","--remote-debugging-port="+port,"about:blank"],{stdio:"ignore",windowsHide:true});
 let socket;
 try{
  let pages;await poll(async()=>{try{pages=await(await fetch("http://127.0.0.1:"+port+"/json/list")).json();return pages.some(p=>p.type==="page");}catch{return false;}},"browser");
  socket=new WebSocket(pages.find(p=>p.type==="page").webSocketDebuggerUrl);await new Promise((resolve,reject)=>{socket.addEventListener("open",resolve,{once:true});socket.addEventListener("error",reject,{once:true});});
  const pending=new Map(),errors=[];let serial=0;
  const command=(method,params={})=>new Promise((resolve,reject)=>{const id=++serial;pending.set(id,{resolve,reject});socket.send(JSON.stringify({id,method,params}));});
  socket.addEventListener("message",event=>{const msg=JSON.parse(event.data);if(msg.method==="Runtime.exceptionThrown")errors.push(msg.params.exceptionDetails.text);const p=pending.get(msg.id);if(p){pending.delete(msg.id);msg.error?p.reject(Error(msg.error.message)):p.resolve(msg.result);}});
  const evaluate=async expression=>{const r=await command("Runtime.evaluate",{expression,awaitPromise:true,returnByValue:true});assert(!r.exceptionDetails,JSON.stringify(r.exceptionDetails));return r.result.value;};
  const click=selector=>evaluate("document.querySelector("+JSON.stringify(selector)+").click()");
  const fill=(selector,value)=>evaluate("(()=>{const e=document.querySelector("+JSON.stringify(selector)+");e.value="+JSON.stringify(value)+";e.dispatchEvent(new Event('input',{bubbles:true}));})()");
  const api=async(method="GET",body)=>{const r=await fetch(origin+"/gm/api/chat-filter",{method,headers:{"Content-Type":"application/json"},body:body?JSON.stringify(body):undefined});return {status:r.status,value:await r.json()};};
  const shot=async name=>{const metrics=await command("Page.getLayoutMetrics"),r=await command("Page.captureScreenshot",{format:"png",captureBeyondViewport:true,clip:{x:0,y:0,width:Math.min(metrics.cssContentSize.width,1500),height:Math.min(metrics.cssContentSize.height,2400),scale:1}});await fs.writeFile(path.join(output,name+".png"),Buffer.from(r.data,"base64"));};
  await command("Runtime.enable");await command("Page.enable");await command("Emulation.setDeviceMetricsOverride",{width:1280,height:1000,deviceScaleFactor:1,mobile:false});
  await command("Page.navigate",{url:origin+"/gm/"});await poll(()=>evaluate("document.readyState==='complete' && typeof chatFilterLoaded!=='undefined' && !!document.querySelector('[data-tab=chatFilter]')"),"GM page");await click("[data-tab=chatFilter]");
  await poll(()=>evaluate("chatFilterLoaded"),"DB dictionary loaded");
  assert.equal(await evaluate("chatFilterSnapshot.custom.length"),30);assert.equal(await evaluate("document.querySelectorAll('[data-chat-filter-delete]').length"),25);
  assert.equal(await evaluate("document.getElementById('chatFilterCustom').value"),"");assert.equal(await evaluate("document.getElementById('chatFilterInsults').disabled"),true);
  assert.equal(await evaluate("document.getElementById('chatFilterSearch').form===null"),true,"search Enter must not submit pending new words");
  await click("#chatFilterNext");assert.equal(await evaluate("document.querySelectorAll('[data-chat-filter-delete]').length"),5);await fill("#chatFilterSearch","历史测试词03");assert.equal(await evaluate("document.querySelectorAll('[data-chat-filter-delete]').length"),1);await fill("#chatFilterSearch","");
  await fill("#chatFilterCustom","新词测试\n新词测试\nVX\n历史测试词03");
  assert.match(await evaluate("document.getElementById('chatFilterPreview').textContent"),/1 条待新增，3 条重复/);
  const before=await api();await pause(250);assert.deepEqual((await api()).value,before.value,"typing changed database");
  await click("#saveChatFilter");await poll(()=>evaluate("!chatFilterSaving && document.getElementById('chatFilterStatus').textContent.includes('新增 1 条')"),"incremental add");
  let snapshot=(await api()).value;assert.equal(snapshot.custom.length,31);assert(snapshot.custom.includes("历史测试词03"));assert(snapshot.custom.includes("新词测试"));
  await command("Page.reload");await poll(()=>evaluate("document.readyState==='complete' && typeof chatFilterLoaded!=='undefined' && !!document.querySelector('[data-tab=chatFilter]')"),"reload");await click("[data-tab=chatFilter]");await poll(()=>evaluate("chatFilterLoaded && chatFilterSnapshot.custom.length===31"),"page reload retains saved words");
  await fill("#chatFilterCustom","删除时保留输入");await api("POST",{terms:["其他GM新增"]});
  await fill("#chatFilterSearch","新词测试");await click("[data-chat-filter-delete]");
  await poll(()=>evaluate("!chatFilterSaving && document.getElementById('chatFilterStatus').textContent.includes('重新加载')"),"version conflict");
  assert((await api()).value.custom.includes("新词测试"));assert.equal(await evaluate("document.getElementById('chatFilterCustom').value"),"删除时保留输入");
  await click("#retryChatFilter");await poll(()=>evaluate("chatFilterLoaded"),"reload after conflict");await click("[data-chat-filter-delete]");await poll(()=>evaluate("!chatFilterSaving && document.getElementById('chatFilterStatus').textContent.includes('已删除 1 条')"),"versioned delete");assert(!(await api()).value.custom.includes("新词测试"));
  await fill("#chatFilterCustom"," "+"超".repeat(65));await click("#saveChatFilter");await poll(()=>evaluate("!chatFilterSaving && document.getElementById('chatFilterStatus').dataset.error==='true'"),"invalid batch retained");assert.equal(await evaluate("document.getElementById('chatFilterCustom').value.trim().length"),65);
  await fill("#chatFilterCustom","失败后可重试");
  await evaluate("window.savedFetch=window.fetch;window.fetch=(...args)=>args[0]==='/gm/api/chat-filter'&&args[1]?.method==='POST'?Promise.reject(Error('injected network error')):window.savedFetch(...args)");
  await click("#saveChatFilter");await poll(()=>evaluate("!chatFilterSaving && document.getElementById('chatFilterStatus').textContent.includes('输入已保留')"),"network failure retained");
  assert.equal(await evaluate("document.getElementById('chatFilterCustom').value"),"失败后可重试");await evaluate("window.fetch=window.savedFetch");await click("#saveChatFilter");await poll(()=>evaluate("!chatFilterSaving && document.getElementById('chatFilterCustom').value===''") ,"retry succeeds");
  const xss='<img src=x onerror="window.xss=1">';await api("POST",{terms:[xss]});await click("#retryChatFilter");await poll(()=>evaluate("chatFilterLoaded"),"reload literal term");await fill("#chatFilterSearch",xss);assert.equal(await evaluate("document.querySelectorAll('#chatFilterList img').length"),0);assert.equal(await evaluate("window.xss"),undefined);
  assert.equal((await api("PUT",{custom:[]})).status,405,"old cached editor could clear DB");
  await command("Browser.setDownloadBehavior",{behavior:"allow",downloadPath:output});snapshot=(await api()).value;await click("#exportChatFilter");const filename=path.join(output,"chat-filter-custom-v"+snapshot.revision+".json");
  await poll(async()=>{try{return JSON.parse(await fs.readFile(filename,"utf8")).revision===snapshot.revision;}catch{return false;}},"JSON export");const exported=JSON.parse(await fs.readFile(filename,"utf8"));assert.deepEqual(exported.custom,snapshot.custom);assert.deepEqual(exported.entries,snapshot.entries);
  await fill("#chatFilterSearch","");await fill("#chatFilterCustom","待添加的词条\n历史测试词03");await shot("chat-filter-database-desktop");
  for(const width of [736,360]){await command("Emulation.setDeviceMetricsOverride",{width,height:1000,deviceScaleFactor:1,mobile:false});await evaluate("new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))");assert.equal(await evaluate("document.documentElement.scrollWidth<=window.innerWidth+2"),true,"page overflow "+width);}
  await shot("chat-filter-database-mobile");assert.deepEqual(errors,[]);
  await fs.writeFile(path.join(output,"verification.json"),JSON.stringify({passed:true,realSQLiteAPI:true,checks:["30 legacy words visible","search and pagination","incremental add with duplicate count","reload retains saved words","stale deletion rejected","draft preserved after conflict and failures","invalid term atomicity","literal HTML rendered safely","legacy PUT refused","actual JSON download","responsive 1280/736/360"],errors},null,2));
  console.log("PASS: real SQLite GM page, migration visibility, add/delete/conflict, failures, JSON download and responsive layout");
 }finally{if(socket)socket.close();browser.kill();await fs.writeFile(fixturePath+".stop","done");}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
