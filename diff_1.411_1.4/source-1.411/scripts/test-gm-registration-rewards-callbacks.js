"use strict";
// Execute the actual editor callbacks with isolated DOM/network doubles.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

function deferred() { let resolve, reject; const promise = new Promise((yes, no) => { resolve = yes; reject = no; }); return { promise, resolve, reject }; }
function fixture() {
    const elements = new Map();
    const element = id => {
        if (!elements.has(id)) elements.set(id, { value: "", checked: false, disabled: false, open: false, textContent: "", innerHTML: "", addEventListener() {}, querySelectorAll() { return []; }, showModal() { this.open = true; }, close() { this.open = false; } });
        return elements.get(id);
    };
    const calls = [];
    const replies = [];
    const context = vm.createContext({ document: { getElementById: element }, URLSearchParams, setTimeout, clearTimeout, ITEM_PAGE_SIZE: 24,
        escapeHtml: value => String(value), itemImage: () => "", showToast() {}, renderRewardPagination() {},
        fetchAPI: (route, options = {}) => { calls.push({ route, options }); assert(replies.length, "unexpected request"); return replies.shift(); }
    });
    vm.runInContext(fs.readFileSync(path.join(__dirname, "../internal/server/gm/web/registration-rewards.js"), "utf8"), context);
    const run = expression => vm.runInContext(expression, context);
    return { element, calls, replies, run, context };
}
async function main() {
    let checks = 0;
    const f = fixture();
    f.replies.push(Promise.resolve({ enabled: false, money: 0, items: [] }));
    await f.run("loadRegistrationReward()");
    assert.equal(f.element("registrationRewardEnabled").checked, false);
    assert.equal(f.element("registrationRewardFields").disabled, false); checks++;

    const first = deferred(); const second = deferred();
    f.replies.push(first.promise, second.promise);
    const oldRead = f.run("loadRegistrationReward()"); const newRead = f.run("loadRegistrationReward()");
    second.resolve({ enabled: true, money: 25, items: [{ item_id: 20044, quantity: 2 }] }); await newRead;
    first.resolve({ enabled: true, money: 77, items: [] }); await oldRead;
    assert.equal(f.element("registrationRewardMoney").value, 25);
    assert.equal(f.run("registrationRewardItems.get(20044).quantity"), 2); checks++;

    const saving = deferred(); f.replies.push(saving.promise);
    f.context.event = { preventDefault() {}, target: { reportValidity: () => true } };
    const before = f.calls.length;
    const save = f.run("saveRegistrationReward(event)"); await f.run("saveRegistrationReward(event)");
    assert.equal(f.calls.length, before + 1);
    assert.equal(f.element("registrationRewardFields").disabled, true);
    assert.equal(f.element("registrationRewardReload").disabled, true);
    saving.reject(new Error("fixture save failed")); await save;
    assert.equal(f.element("registrationRewardFields").disabled, false);
    assert.equal(f.run("registrationRewardItems.get(20044).quantity"), 2);
    assert.match(f.element("registrationRewardResult").textContent, /内容已保留/); checks++;

    f.replies.push(Promise.resolve({ enabled: true, money: 25, items: [{ item_id: 20044, quantity: 2 }] }));
    await f.run("saveRegistrationReward(event)");
    const request = f.calls.at(-1);
    assert.equal(request.route, "/registration-reward"); assert.equal(request.options.method, "PUT");
    assert.deepEqual(JSON.parse(request.options.body), { enabled: true, money: 25, items: [{ item_id: 20044, quantity: 2 }] });
    assert.match(f.element("registrationRewardResult").textContent, /未向现有账号发放/); checks++;

    f.run("displayRegistrationReward({enabled:true,money:0,items:[]})");
    const count = f.calls.length; await f.run("saveRegistrationReward(event)");
    assert.equal(f.calls.length, count); assert.match(f.element("registrationRewardResult").textContent, /至少配置/); checks++;

    f.replies.push(Promise.reject(new Error("fixture load failed"))); await f.run("loadRegistrationReward()");
    assert.equal(f.element("registrationRewardFields").disabled, true);
    await f.run("saveRegistrationReward(event)"); assert.equal(f.calls.length, count + 1); checks++;
    f.replies.push(Promise.resolve({ enabled: false, money: 0, items: [] })); await f.run("loadRegistrationReward()");
    assert.equal(f.element("registrationRewardFields").disabled, false); checks++;

    const catalog = deferred(); f.replies.push(catalog.promise); f.element("registrationRewardModal").open = true;
    const loading = f.run("loadRegistrationRewardCatalog()"); f.element("registrationRewardModal").open = false;
    catalog.resolve({ total: 1, items: [{ id: 20044, name: "测试道具" }] }); await loading;
    assert.equal(f.element("registrationRewardCatalog").innerHTML, ""); checks++;
    assert(f.calls.every(call => call.route === "/registration-reward" || call.route.startsWith("/items?")));
    console.log(`PASS: ${checks} registration-template callback checks; DOM/network doubles; no live grants`);
}
main().catch(error => { console.error(error); process.exitCode = 1; });
