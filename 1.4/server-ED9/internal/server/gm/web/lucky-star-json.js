'use strict';
// Shared by the form and JSON editor; the server remains the final validator.
window.GMLotteryConfig=(()=>{
 const object=v=>v!==null&&typeof v==='object'&&!Array.isArray(v);
 const integer=(v,min,max)=>Number.isInteger(v)&&v>=min&&v<=max;
 const id=v=>typeof v==='string'&&/^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$/.test(v);
 const title=v=>typeof v==='string'&&v.length>0&&new TextEncoder().encode(v).length<=80;
 function validate(c,selected){
  if(!object(c))throw Error('请填写一份活动 JSON 对象，不能是数组或空值');
  if(c.id!==selected.id||c.revision!==selected.revision)throw Error('请勿修改当前活动编号 id 或版本 revision；新一期请使用“复制为新一期草稿”');
  const card=['bubble_lottery','wing_lottery'].includes(selected.kind);
  const incomplete=selected.kind==='wing_lottery'&&c.status==='draft';
  if(c.kind!==selected.kind||!object(c.lottery))throw Error('抽奖活动 kind 必须与当前配置一致，并包含 lottery 奖池');
  if(!title(c.title))throw Error('活动名称不能为空，且不能超过 80 个 UTF-8 字节');
  if(!['draft','published'].includes(c.status))throw Error('活动状态只能是 draft 或 published');
  for(const key of ['display_enabled','claim_enabled','drop_enabled'])if(typeof c[key]!=='boolean')throw Error(key+' 必须为 true 或 false');
  if(['login','buy','convert','adventure','boss_drops'].some(k=>c[k]!=null)||['offers','drop_sources','cleanup_item_ids'].some(k=>c[k]!=null&&(!Array.isArray(c[k])||c[k].length)))throw Error('欢乐星只配置抽奖规则；签到、兑换与掉落请在特殊活动中配置');
  const dates=['starts_at','earn_ends_at','claim_ends_at'];
  for(const key of dates)if(typeof c[key]!=='string'||!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(c[key])||!Number.isFinite(Date.parse(c[key])))throw Error(key+' 必须是包含时区的完整时间');
  if(c.status==='published'&&(c.starts_at.startsWith('0001-')||!(Date.parse(c.starts_at)<Date.parse(c.earn_ends_at))||Date.parse(c.earn_ends_at)>Date.parse(c.claim_ends_at)))throw Error('已发布活动需满足：开始时间 < 获取截止时间 ≤ 结束时间');
  const l=c.lottery;
  if(card?l.price!==0:!integer(l.price,1,99999999))throw Error(card?'抽奖卡的糖币价格须为 0':'单抽价格须为 1～99999999 的整数');
  if(!integer(l.first_rare_pity,incomplete?0:1,4294967295))throw Error('发布时须填写大于 0 的保底抽数');
  if(!Array.isArray(l.prizes)||!l.prizes.length||l.prizes.length>32)throw Error('奖池须包含 1～32 个奖项');
  const seen=new Set(),bubbleItems=new Set();let total=0,sCount=0;
  for(const [i,p]of l.prizes.entries()){
   const fail=reason=>{throw Error('第 '+(i+1)+' 项'+(object(p)&&typeof p.title==='string'?'「'+p.title+'」':'')+'：'+reason);};
   if(!object(p))fail('奖项必须是对象');
   if(!id(p.id))fail('奖项编号须以英文字母或数字开头，只能包含英文字母、数字、_ . : -，最多 128 字符');
   if(seen.has(p.id))fail('奖项编号重复：'+p.id);seen.add(p.id);
   if(!title(p.title))fail('名称不能为空，且不能超过 80 个 UTF-8 字节');
   if(p.grade!==undefined&&!['','S','A','B','C','D'].includes(p.grade))fail('等级只支持大写 S、A、B、C、D 或留空');
   if(p.unique_per_round!==undefined&&typeof p.unique_per_round!=='boolean')fail('unique_per_round 必须为 true 或 false');
   if(!integer(p.weight,incomplete?0:1,10000))fail(incomplete?'weight 须为 0～10000 的整数':'weight 须为 1～10000 的整数（250=2.5%）；概率不能为 0');
   if(!object(p.reward))fail('缺少奖励内容');
   const money=p.reward.money??0,items=p.reward.items??[];
   if(!integer(money,0,99999999)||!Array.isArray(items)||items.length>30||(!money&&!items.length))fail('奖励不能为空，糖币须为 0～99999999 的整数，物品最多 30 种');
   const itemIDs=new Set();
   for(const item of items){
    if(!object(item)||!integer(item.item_id,1,65535)||!integer(item.quantity,1,4294967295))fail('物品编号须为 1～65535，数量须为大于 0 的整数');
    if(itemIDs.has(item.item_id))fail('同一奖励中物品编号重复：'+item.item_id);itemIDs.add(item.item_id);
   }
   if(card){
    if(money||items.length!==1||items[0].quantity!==1||!integer(p.duration_days??0,incomplete?0:1,3650))fail('每个奖项须发放一件限时外观，发布时填写 1～3650 天');
    if(bubbleItems.has(items[0].item_id))fail('同一外观只可在奖池登记一次');
    bubbleItems.add(items[0].item_id);
    if(!incomplete&&!['S','A','B','C','D'].includes(p.grade))fail('必须选择档位');
    if(p.grade==='S'){
     sCount++;
     if(!p.unique_per_round||p.id!==l.rare_prize_id)fail('S 奖必须每轮唯一且为保底目标');
    }
   }
   total+=p.weight;
  }
  if(!incomplete&&card&&sCount!==1)throw Error('抽奖卡必须设置一款 S 奖');
  if(!incomplete&&total!==10000)throw Error('奖池 weight 合计必须为 10000（100%），当前为 '+total+'（'+total/100+'%）');
  if(!incomplete&&!seen.has(l.rare_prize_id))throw Error('首次保底目标 rare_prize_id 必须对应奖池中的奖项编号');
  return c;
 }
 return {validate};
})();
