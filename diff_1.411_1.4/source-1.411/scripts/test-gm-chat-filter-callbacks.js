"use strict";
// Shipped callbacks with small DOM/network doubles; no live game service.
const assert=require("node:assert/strict"),fs=require("node:fs"),path=require("node:path"),vm=require("node:vm");
const elements=new Map();
function makeNode(){return {value:"",disabled:false,textContent:"",dataset:{},listeners:{},children:[],addEventListener(name,fn){this.listeners[name]=fn;},append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes;}};}
function element(id){if(!elements.has(id))elements.set(id,makeNode());return elements.get(id);}
const calls=[],replies=[],notices=[];
const context=vm.createContext({document:{getElementById:element,createElement:makeNode,querySelectorAll:()=>[]},console,AbortController,setTimeout,clearTimeout,location:{protocol:"http:"},showToast:text=>notices.push(text),fetchAPI:(route,options={})=>{calls.push({route,options});assert(replies.length,"unexpected network request");return replies.shift();},event:{preventDefault(){}}});
vm.runInContext(fs.readFileSync(path.join(__dirname,"../internal/server/gm/web/chat-filter.js"),"utf8"),context);
const run=code=>vm.runInContext(code,context);
const builtin=JSON.parse(fs.readFileSync(path.join(__dirname,"../internal/game/chatfilter/builtin.json"),"utf8"));
const dictionary=(custom,revision=1,extra={})=>({...builtin,custom,revision,storage:"sqlite",entries:custom.map(word=>({word,created_at:"2026-10-29T00:00:00Z",created_by:"GM-test"})),...extra});
const deferred=()=>{let resolve,reject;const promise=new Promise((yes,no)=>{resolve=yes;reject=no;});return {promise,resolve,reject};};
const input=text=>{element("chatFilterCustom").value=text;element("chatFilterCustom").listeners.input();};
async function main(){
 await run("saveChatFilter(event)");assert.equal(calls.length,0,"must load database before mutation");
 context.location.protocol="file:";await run("loadChatFilter()");assert.equal(calls.length,0);assert.match(element("chatFilterStatus").textContent,/HTML.*未连接服务端/);context.location.protocol="http:";
 replies.push(Promise.reject(Error("unavailable")));await run("loadChatFilter()");assert.equal(element("saveChatFilter").disabled,true);assert.equal(element("retryChatFilter").disabled,false);
 const first=deferred(),second=deferred();replies.push(first.promise,second.promise);const old=run("loadChatFilter()"),fresh=run("loadChatFilter()");second.resolve(dictionary(["已保存词"],2));await fresh;first.resolve(dictionary(["过时词"],1));await old;
 assert.equal(run("chatFilterSnapshot.custom[0]"),"已保存词");assert.equal(element("chatFilterCustom").value,"","saved words must not become new input");
 assert.equal(element("chatFilterList").children.length,1);assert.match(element("chatFilterCount").textContent,/数据库自定义词 1 条.*v2/);
 for(const key of Object.keys(builtin)){const id="chatFilter"+key[0].toUpperCase()+key.slice(1);assert.equal(element(id).value,builtin[key].join("\n"));assert.equal(element(id).disabled,true);}
 const before=calls.length;input(" 已保存词 \n新词\r\n新词\nVX");assert.equal(calls.length,before,"typing must never issue requests");assert.match(element("chatFilterPreview").textContent,/1 条待新增，3 条重复/);
 const save=deferred();replies.push(save.promise);const pending=run("saveChatFilter(event)");const count=calls.length;await run("saveChatFilter(event)");await run("loadChatFilter()");assert.equal(calls.length,count,"duplicate submission/reload during write");assert.equal(element("chatFilterCustom").disabled,true);
 assert.equal(calls.at(-1).options.method,"POST");assert.deepEqual(JSON.parse(calls.at(-1).options.body),{terms:["已保存词","新词","新词","VX"]});
 save.reject(Error("database full"));await pending;assert.equal(element("chatFilterCustom").value," 已保存词 \n新词\r\n新词\nVX");assert.match(element("chatFilterStatus").textContent,/输入已保留/);
 replies.push(Promise.resolve(dictionary(["已保存词","别人新增"],3)));await run("loadChatFilter()");assert.match(element("chatFilterCustom").value,/新词/);assert.equal(run("chatFilterSnapshot.custom.length"),2);
 replies.push(Promise.resolve(dictionary(["已保存词","别人新增","新词"],4,{added:1,removed:0,skipped:3})));await run("saveChatFilter(event)");assert.equal(element("chatFilterCustom").value,"");assert.equal(element("saveChatFilter").disabled,true);assert.match(notices.at(-1),/数据库.*立即生效/);
 input("保留这条草稿");replies.push(Promise.reject(Error("词库已被其他管理员修改")));await run('removeChatFilter("新词")');assert.equal(calls.at(-1).options.method,"DELETE");assert.deepEqual(JSON.parse(calls.at(-1).options.body),{terms:["新词"],revision:4});assert.equal(element("saveChatFilter").disabled,true);assert.equal(element("chatFilterCustom").value,"保留这条草稿");assert.match(element("chatFilterStatus").textContent,/重新加载/);
 replies.push(Promise.resolve(dictionary(["已保存词","别人新增","新词","并发词"],5)));await run("loadChatFilter()");replies.push(Promise.resolve(dictionary(["已保存词","别人新增","并发词"],6,{added:0,removed:1,skipped:0})));await run('removeChatFilter("新词")');assert.equal(element("chatFilterCustom").value,"保留这条草稿");assert.deepEqual(JSON.parse(calls.at(-1).options.body),{terms:["新词"],revision:5});
 replies.push(Promise.resolve({...builtin,custom:[]}));await run("loadChatFilter()");assert.equal(element("saveChatFilter").disabled,true);assert.match(element("chatFilterStatus").textContent,/尚未启用数据库/);
 const aborted=Error("aborted");aborted.name="AbortError";replies.push(Promise.reject(aborted));await run("loadChatFilter()");assert.match(element("chatFilterStatus").textContent,/请求超时/);
 replies.push(Promise.resolve(dictionary([])));await run("loadChatFilter()");assert.equal(calls.at(-1).options.cache,"no-store");assert.equal(element("saveChatFilter").disabled,false);
 console.log("PASS: DB word list, incremental add, dedup preview, stale replies, versioned delete, failure/input retention and no requests while typing");
}
main().catch(error=>{console.error(error);process.exitCode=1;});
