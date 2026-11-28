"use strict";
// Executes the shipped app.js callbacks with a minimal DOM and a fake fetch.
// This is a callback-level regression, not a live GM page or a real browser:
// it verifies the actual fetchAPI/sendReward/loadOperationHistory source.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const elements = new Map();
function escapeText(value) {
    return String(value).replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}
function makeNode(id) {
    const node = {
        id, value: "", checked: false, disabled: false, hidden: false, open: false,
        className: "", dataset: {}, listeners: {},
        classList: {
            _set: new Set(),
            add(value) { this._set.add(value); },
            remove(value) { this._set.delete(value); },
            contains(value) { return this._set.has(value); }
        },
        addEventListener(name, fn) { this.listeners[name] = fn; },
        append() {},
        replaceChildren() {},
        showModal() { this.open = true; },
        close() { this.open = false; },
        querySelectorAll(selector) {
            if (selector === "[data-history-recipients]" && this.innerHTML.includes('data-history-recipients="')) {
                return [this._recipientButton ||= makeNode(`${id}-recipients`)];
            }
            return [];
        },
        querySelector() { return null; },
        setAttribute() {},
        getAttribute() { return null; },
        removeAttribute() {},
        get nextElementSibling() { return (this._next ||= makeNode(`${id}-next`)); }
    };
    // Mirror the textContent-to-innerHTML escaping used by escapeHtml in app.js.
    let text = "", html = "";
    Object.defineProperty(node, "textContent", { get: () => text, set: value => { text = String(value ?? ""); } });
    Object.defineProperty(node, "innerHTML", { get: () => (html !== "" ? html : escapeText(text)), set: value => { html = String(value); text = ""; } });
    return node;
}
function element(id) {
    if (!elements.has(id)) elements.set(id, makeNode(id));
    return elements.get(id);
}

const requests = [];
const toasts = [];
const historyError = "GM 操作失败：json: cannot unmarshal number -1 into Go struct field GMHistoryItem.items.RewardItem.quantity of type uint32";
let postFailure = false;
let historyFailure = true;
let accountsFailure = false;
let historyRecords = [];

function response(status, data) {
    return { ok: status >= 200 && status < 300, status, json: async () => data };
}
async function fakeFetch(url, options = {}) {
    requests.push({ url: String(url), options });
    const method = options.method || "GET";
    if (url === "/gm/api/rewards" && method === "POST") {
        if (postFailure) return response(500, { error: "GM 操作失败：数据库写入失败" });
        return response(200, { ok: true, recipient_count: 1 });
    }
    if (String(url).startsWith("/gm/api/rewards/history")) {
        if (historyFailure) return response(500, { error: historyError });
        return response(200, { records: historyRecords, page: 1, page_size: 20, total_count: historyRecords.length, total_pages: 1 });
    }
    if (String(url).startsWith("/gm/api/accounts?")) {
        if (accountsFailure) return response(500, { error: "账号列表暂时无法读取" });
        return response(200, { accounts: [{ uin: 1000001, nickname: "甲", money: 100 }], page: 1, total_pages: 1, total_count: 1 });
    }
    if (String(url).startsWith("/gm/api/items?")) {
        return response(200, { items: [], total: 0, kinds: [] });
    }
    throw new Error(`unexpected fixture request: ${url}`);
}

const context = vm.createContext({
    document: {
        getElementById: element,
        createElement: () => makeNode("created"),
        querySelector: () => makeNode("selector"),
        querySelectorAll: () => [],
        addEventListener() {},
        hidden: false
    },
    location: { hash: "", protocol: "http:" },
    console,
    URLSearchParams, AbortController, Date, Number, Math, JSON, Promise, Set, Map, Array, Object, String, Boolean, Error,
    setTimeout: () => 0, clearTimeout: () => {}, setInterval: () => 0, clearInterval: () => {},
    confirm: () => true,
    fetch: fakeFetch,
    Option: function Option(text, value) { this.text = text; this.value = value; }
});
vm.runInContext(fs.readFileSync(path.join(__dirname, "../internal/server/gm/web/app.js"), "utf8"), context);
const run = expression => vm.runInContext(expression, context);
const realShowToast = run("showToast");
context.showToast = (message, type) => {
    toasts.push({ message, type });
    realShowToast(message, type);
};
context.event = { preventDefault() {}, target: { reportValidity: () => true } };

function selectReward(money = "5") {
    element("rewardScope").value = "selected";
    element("rewardMoney").value = money;
    element("sendReward").disabled = false;
    element("rewardFields").disabled = false;
    element("rewardResult").textContent = "";
    element("rewardResult").classList.remove("error");
    run("rewardSelectedUsers.clear(); rewardSelectedUsers.set(1000001,{uin:1000001,nickname:'甲'}); rewardSelectedItems.clear(); rewardSelectedItems.set(20044,{id:20044,name:'测试道具',quantity:2,available_period:4294967295});");
}
function postCount() {
    return requests.filter(request => request.url === "/gm/api/rewards" && (request.options.method || "GET") === "POST").length;
}
function requestToastCount() {
    return toasts.filter(toast => toast.message.startsWith("请求失败")).length;
}
const legacyRecord = {
    id: 11, kind: "rewards", actor: "旧版GM", created_at: "2026-11-01T00:00:00Z",
    details: { scope: "selected", recipient_count: 1, money: 10, items: [{ item_id: 20043, quantity: -1, name: "旧版负数道具", available_period: 4294967295 }] }
};

async function main() {
    let checks = 0;

    // The screenshot scenario: entering the rewards tab while a legacy row
    // contains quantity -1. The panel shows the error locally and the quiet
    // history read must not raise the global "请求失败" toast.
    historyFailure = true; accountsFailure = false;
    selectReward();
    toasts.length = 0;
    await run('loadTabData("rewards")');
    assert.match(element("rewardsHistoryList").textContent, /历史加载失败：GM 操作失败：json: cannot unmarshal number -1/);
    assert.equal(requestToastCount(), 0);
    assert.equal(requests.filter(request => request.url.startsWith("/gm/api/rewards/history")).length, 1); checks++;

    // POST committed, history refresh fails: the grant stays a success.
    historyFailure = true; accountsFailure = false;
    selectReward();
    toasts.length = 0;
    let before = postCount();
    await run("sendReward(event)");
    assert.equal(postCount() - before, 1, "exactly one POST for one submission");
    assert.match(element("rewardResult").textContent, /^已向 1 个用户发放奖励。/);
    assert.match(element("rewardResult").textContent, /奖励已发放；发放历史刷新失败，请稍后点击刷新查看。/);
    assert.doesNotMatch(element("rewardResult").textContent, /发放失败/);
    assert.equal(element("rewardResult").classList.contains("error"), false);
    assert.equal(String(element("rewardMoney").value), "0");
    assert.equal(run("rewardSelectedItems.size"), 0);
    assert.equal(element("sendReward").disabled, true);
    assert.equal(toasts.at(-1).message, "奖励已发放，但发放历史刷新失败，请稍后刷新");
    assert.equal(requestToastCount(), 0, "post-success history read stays quiet"); checks++;

    // POST committed, only the user list refresh fails: name that failure.
    historyFailure = false; accountsFailure = true; historyRecords = [];
    selectReward();
    toasts.length = 0;
    before = postCount();
    await run("sendReward(event)");
    assert.equal(postCount() - before, 1);
    assert.match(element("rewardResult").textContent, /奖励已发放；列表刷新失败，请稍后点击刷新查看。/);
    assert.doesNotMatch(element("rewardResult").textContent, /发放历史刷新失败/);
    assert.doesNotMatch(element("rewardResult").textContent, /发放失败/);
    assert.equal(toasts.at(-1).message, "奖励已发放，但列表刷新失败，请稍后刷新");
    assert.equal(requestToastCount(), 0, "post-success user-list refresh stays quiet"); checks++;

    // Both refreshes fail after a committed POST: report both, still success.
    historyFailure = true; accountsFailure = true;
    selectReward();
    toasts.length = 0;
    before = postCount();
    await run("sendReward(event)");
    assert.equal(postCount() - before, 1);
    assert.match(element("rewardResult").textContent, /奖励已发放；列表和发放历史刷新失败，请稍后点击刷新查看。/);
    assert.doesNotMatch(element("rewardResult").textContent, /发放失败/);
    assert.equal(toasts.at(-1).message, "奖励已发放，但列表和发放历史刷新失败，请稍后刷新");
    assert.equal(requestToastCount(), 0); checks++;

    // A true POST failure keeps the input and reports the grant failure.
    postFailure = true; historyFailure = false; accountsFailure = false;
    selectReward("9");
    toasts.length = 0;
    before = postCount();
    await run("sendReward(event)");
    assert.equal(postCount() - before, 1);
    assert.equal(element("rewardResult").textContent, "发放失败：GM 操作失败：数据库写入失败。填写的奖励已保留。");
    assert.equal(element("rewardResult").classList.contains("error"), true);
    assert.equal(String(element("rewardMoney").value), "9");
    assert.equal(run("rewardSelectedItems.size"), 1);
    assert.equal(toasts.at(-1).message, "请求失败: GM 操作失败：数据库写入失败"); checks++;

    // A user-initiated recipient-detail read is not a post-grant refresh:
    // its failure keeps the default global feedback.
    postFailure = false; historyFailure = false; accountsFailure = false;
    historyRecords = [legacyRecord];
    await run('loadOperationHistory("rewards")');
    assert.match(element("rewardsHistoryList").innerHTML, /旧版负数道具（20043）× -1（永久）/);
    const button = element("rewardsHistoryList").querySelectorAll("[data-history-recipients]")[0];
    button.dataset.historyRecipients = "11";
    historyFailure = true;
    toasts.length = 0;
    await button.listeners.click();
    assert.equal(toasts.at(-1).message, `请求失败: ${historyError}`);
    assert.equal(button.getAttribute("aria-expanded"), null); checks++;

    // Default tab loads keep the original loud account-list feedback.
    historyFailure = false; accountsFailure = true; historyRecords = [];
    toasts.length = 0;
    await run('loadTabData("rewards")');
    assert.equal(toasts.at(-1).message, "请求失败: 账号列表暂时无法读取");
    assert.equal(requestToastCount(), 1); checks++;

    console.log(`PASS: ${checks} GM reward-refresh callback checks; real app.js in a VM with DOM/network doubles; no live grants`);
}
main().catch(error => { console.error(error); process.exitCode = 1; });
