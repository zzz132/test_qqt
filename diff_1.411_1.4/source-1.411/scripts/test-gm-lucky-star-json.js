'use strict';
// Pure draft validation. Browser round trips are covered by activity-navigation-web.
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const context={window:{},TextEncoder};vm.createContext(context);
vm.runInContext(fs.readFileSync(path.join(__dirname,'../internal/server/gm/web/lucky-star-json.js'),'utf8'),context);
const validate=context.window.GMLotteryConfig.validate;
const base={id:'lucky-test',revision:9,title:'欢乐星',kind:'lottery',status:'published',display_enabled:true,claim_enabled:true,drop_enabled:false,starts_at:'2026-01-01T00:00:00+08:00',earn_ends_at:'2099-01-01T00:00:00+08:00',claim_ends_at:'2099-01-01T00:00:00+08:00',lottery:{price:5000,first_rare_pity:200,rare_prize_id:'rare',prizes:[{id:'rare',title:'夜幕猫爵',grade:'S',unique_per_round:true,weight:50,reward:{items:[{item_id:28084,quantity:1}]}},{id:'money',title:'糖币',grade:'D',weight:9950,reward:{money:3333}}]}};
const clone=x=>JSON.parse(JSON.stringify(x));
assert.deepEqual(validate(clone(base),base),base);
function rejects(change,pattern){const c=clone(base);change(c);assert.throws(()=>validate(c,base),pattern);}
assert.throws(()=>validate(null,base),/对象/);
assert.throws(()=>validate([base],base),/数组/);
rejects(c=>c.id='other',/编号 id/);rejects(c=>c.revision++,/版本 revision/);
rejects(c=>c.kind='exchange',/kind/);rejects(c=>c.title='',/名称/);
rejects(c=>c.lottery.prizes[0].weight=0,/第 1 项「夜幕猫爵」.*不能为 0/);
rejects(c=>c.lottery.prizes[1].id='rare',/第 2 项「糖币」.*重复/);
rejects(c=>c.lottery.prizes[0].id='中文',/编号/);
rejects(c=>c.lottery.prizes[0].grade='s',/大写/);
rejects(c=>c.lottery.prizes[0].title='猫'.repeat(27),/80.*字节/);
rejects(c=>c.lottery.prizes[0].reward.items[0].quantity=0,/数量/);
rejects(c=>c.lottery.prizes[0].reward.items[0].item_id=65536,/编号/);
rejects(c=>c.lottery.prizes[0].reward.items.push(c.lottery.prizes[0].reward.items[0]),/物品编号重复/);
rejects(c=>c.lottery.prizes[1].reward={},/不能为空/);
rejects(c=>c.lottery.prizes[1].reward.money=100000000,/糖币/);
rejects(c=>c.lottery.prizes[0].weight=25.5,/整数/);
rejects(c=>c.lottery.prizes[0].weight=51,/合计/);
rejects(c=>c.lottery.rare_prize_id='missing',/保底目标/);
rejects(c=>c.lottery.prizes[0].unique_per_round='true',/true 或 false/);
rejects(c=>c.claim_enabled='false',/true 或 false/);
rejects(c=>c.lottery.prizes=[],/1～32/);
rejects(c=>c.login={item_id:32005,quantity:1},/特殊活动/);
rejects(c=>c.starts_at=c.claim_ends_at,/开始时间/);
rejects(c=>c.claim_ends_at='2099-01-01T00:00:00',/包含时区/);
const multi=clone(base);multi.lottery.prizes[0].reward.money=500;multi.lottery.prizes[0].reward.items.push({item_id:20055,quantity:2});validate(multi,base);
const draft=clone(base);draft.status='draft';for(const k of ['starts_at','earn_ends_at','claim_ends_at'])draft[k]='0001-01-01T00:00:00Z';validate(draft,base);
const wing=clone(draft);wing.kind='wing_lottery';wing.lottery={price:0,first_rare_pity:0,rare_prize_id:'',prizes:[
 {id:'wing-1863',title:'六翼天使翅膀',weight:0,reward:{items:[{item_id:1863,quantity:1}]}},
 {id:'wing-2005',title:'朱雀翅膀',weight:0,reward:{items:[{item_id:2005,quantity:1}]}},
 {id:'wing-84',title:'搞鬼便便帽',weight:0,reward:{items:[{item_id:84,quantity:1}]}}
]};
assert.deepEqual(validate(clone(wing),wing),wing);
const publishWing=clone(wing);publishWing.status='published';for(const k of ['starts_at','earn_ends_at','claim_ends_at'])publishWing[k]=base[k];
assert.throws(()=>validate(publishWing,wing),/保底抽数/);
publishWing.lottery.first_rare_pity=20;publishWing.lottery.rare_prize_id='wing-1863';
publishWing.lottery.prizes.forEach((p,i)=>Object.assign(p,{grade:['S','A','D'][i],unique_per_round:i===0,duration_days:30,weight:[200,800,9000][i]}));
validate(publishWing,wing);
assert.equal(base.lottery.prizes[0].weight,50,'validation mutated original');
console.log('PASS: lottery JSON validation, prize-specific errors, identity/version, dates and combined rewards');
