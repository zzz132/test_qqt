"use strict";
const assert=require("node:assert/strict"),fs=require("node:fs"),path=require("node:path"),vm=require("node:vm");
const source=fs.readFileSync(path.join(__dirname,"../internal/server/gm/web/app.js"),"utf8");
const fragment=source.slice(source.indexOf("let tomorrowRotationDay ="),source.indexOf('document.getElementById("gameSettingsForm")'));
assert(fragment.includes('saveTomorrowRotation'));
const nodes=new Map(),calls=[],replies=[],notices=[];
function element(id) {
    if(!nodes.has(id)) nodes.set(id,{value:"",textContent:"",disabled:false,listeners:{},addEventListener(name,callback){this.listeners[name]=callback;}});
    return nodes.get(id);
}
const ctx=vm.createContext({document:{getElementById:element},showToast:text=>notices.push(text),fetchAPI:(route,options={})=>{calls.push({route,options});assert(replies.length);return replies.shift();}});
vm.runInContext(fragment,ctx);
const run=code=>vm.runInContext(code,ctx);
const initial={day:"2026-10-18",tomorrow:"2026-10-19",competitive_mode:1,adventure_route:6,tomorrow_competitive_mode:0,tomorrow_adventure_route:13};
async function main(){
    const save=()=>element("saveTomorrowRotation").listeners.click({currentTarget:element("saveTomorrowRotation")});
    await save();assert.equal(calls.length,0,"unknown server date must not save");
    replies.push(Promise.resolve(initial));await run("loadDailyRotation()");
    assert.match(element("todayRotationSummary").textContent,/普通竞技.*迷之沙漠/);
    assert.match(element("tomorrowRotationDate").textContent,/2026-10-19/);
    assert.equal(element("tomorrowCompetitiveMode").value,0);
    element("tomorrowCompetitiveMode").value="8";element("tomorrowAdventureRoute").value="12";
    let finish;replies.push(new Promise(resolve=>finish=resolve));
    const pending=save();const count=calls.length;
    await save();await run("loadDailyRotation()");assert.equal(calls.length,count,"avoid concurrent save/reload");
    assert.equal(element("saveTomorrowRotation").disabled,true);
    assert.deepEqual(JSON.parse(calls.at(-1).options.body),{day:"2026-10-19",competitive_mode:8,adventure_route:12});
    assert.equal(calls.at(-1).route,"/daily-rotation");assert.equal(calls.at(-1).options.method,"PUT");
    finish({...initial,tomorrow_competitive_mode:8,tomorrow_adventure_route:12});await pending;
    assert.equal(element("saveTomorrowRotation").disabled,false);assert.match(notices.at(-1),/今天保持不变/);
    replies.push(Promise.reject(new Error("date changed")));await save();
    assert.equal(element("tomorrowCompetitiveMode").value,8,"failed save preserves entered choice");
    assert.match(element("tomorrowRotationDate").textContent,/未确认保存/);
    let old,fresh;replies.push(new Promise(r=>old=r),new Promise(r=>fresh=r));
    const a=run("loadDailyRotation()"),b=run("loadDailyRotation()");
    fresh({...initial,day:"2026-10-19",tomorrow:"2026-10-20"});await b;old(initial);await a;
    assert.match(element("tomorrowRotationDate").textContent,/2026-10-20/,"stale response overwrote new server date");
    replies.push(Promise.reject(new Error("offline")));await run("loadDailyRotation()");
    const before=calls.length;await save();assert.equal(calls.length,before,"failed status must not save stale date");
    console.log("PASS GM daily rotation: current/tomorrow, exact payload, duplicate guard, failed save, stale response, disconnected guard");
}
main().catch(error=>{console.error(error);process.exitCode=1;});
