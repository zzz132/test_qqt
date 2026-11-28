"use strict";

let securityPage = 1;
let securityRequest = 0;
const securityNames = {fast_kill:"秒怪／异常速通",damage:"伤害异常",bombs:"无限泡／密集放泡",speed:"加速／位移异常",wall:"历史静态格位置记录",adventure_rule:"关卡规则封禁"};

function securityRow(parent, values) {
    const row = document.createElement("tr");
    values.forEach(value => { const cell=document.createElement("td");cell.textContent=String(value ?? "");row.appendChild(cell); });
    parent.appendChild(row);
}

function securityTime(value) {
    const date=new Date(value);
    return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString("zh-CN",{hour12:false});
}

async function loadSecurityObservations() {
    const request=++securityRequest;
    const status=document.getElementById("securityStatus");
    const params=new URLSearchParams({page:String(securityPage)});
    const uin=document.getElementById("securityUin").value.trim();
    const kind=document.getElementById("securityKind").value;
    if(uin)params.set("uin",uin);
    if(kind)params.set("kind",kind);
    status.textContent="正在读取防护记录…";
    try {
        const report=await fetchAPI("/security-observations?"+params);
        if(request!==securityRequest)return;
        document.getElementById("securityCount").textContent=report.total+" 条";
        const summary=document.getElementById("securitySummary");summary.replaceChildren();
        (report.summary||[]).forEach(row=>securityRow(summary,[row.uin,row.nickname||"未取得昵称",securityNames[row.kind]||row.kind,row.count,securityTime(row.last_at)]));
        if(!report.summary?.length)securityRow(summary,["暂无记录","","","",""]);
        const events=document.getElementById("securityEvents");events.replaceChildren();
        (report.events||[]).forEach(row=>securityRow(events,[securityTime(row.at),row.uin+" / "+(row.nickname||"未取得昵称"),securityNames[row.kind]||row.kind,row.room_id+" / "+row.map_id,row.reason+"；对局 "+row.game_id+"，关卡 "+row.stage_id+"，对象 "+row.actor_id]));
        if(!report.events?.length)securityRow(events,["暂无记录","","","",""]);
        const coverage=document.getElementById("securityCoverage");coverage.replaceChildren();
        (report.coverage||[]).forEach(item=>{const li=document.createElement("li");li.textContent=item.name+"："+item.scope;coverage.appendChild(li);});
        const rules=document.getElementById("securityAdventureRules");rules.replaceChildren();
        (report.adventure_rules||[]).forEach(rule=>securityRow(rules,[rule.name,rule.minimum_hp,rule.seconds.map((value,index)=>(index+1)+"关 "+value+"秒").join(" / ")]));
        const pages=Math.max(1,Math.ceil(report.total/report.page_size));
        document.getElementById("securityPage").textContent=report.page+" / "+pages;
        document.getElementById("securityPrevious").disabled=report.page<=1;
        document.getElementById("securityNext").disabled=report.page>=pages;
        let text=report.enabled?"四类对局观察已启用，供人工核查。":"对局观察尚未开启。";
        text+=" 静态墙格判定已停用，历史位置记录不能作为TAB或穿墙作弊依据。";
        text+=report.automatic_ban?" 探险关卡门槛自动封禁已启用，赛事豁免。":" 探险关卡门槛自动封禁尚未开启。";
        const missing=(report.dropped_observations||0)+(report.dropped_scopes||0);
        if(missing||report.write_failures)text+=" 记录存在缺口：队列／容量 "+missing+"，写入失败 "+(report.write_failures||0)+"。";
        if(report.summary_truncated)text+=" 汇总只展示最近200组，请按QQ号或类型筛选。";
        status.textContent=text;
    } catch(error) {
        if(request!==securityRequest)return;
        status.textContent="读取失败，已保留上次内容："+error.message;
    }
}

document.getElementById("securityFilterForm").addEventListener("submit",event=>{event.preventDefault();securityPage=1;loadSecurityObservations();});
document.getElementById("securityPrevious").addEventListener("click",()=>{if(securityPage>1)securityPage--;loadSecurityObservations();});
document.getElementById("securityNext").addEventListener("click",()=>{securityPage++;loadSecurityObservations();});
