"use strict";

// Real embedded GM page, isolated Chromium profile and synthetic HTTP feed.
// Authentication/account-transaction behavior is covered by the Go tests.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");
const {spawn} = require("node:child_process");

async function until(check, label) {
    const end = Date.now() + 15000;
    while (Date.now() < end) {
        if (await check()) return;
        await new Promise(resolve => setTimeout(resolve, 30));
    }
    throw new Error(`timeout: ${label}`);
}
async function attach(url) {
    const socket = new WebSocket(url);
    await new Promise((resolve, reject) => {
        socket.addEventListener("open", resolve, {once: true});
        socket.addEventListener("error", reject, {once: true});
    });
    let sequence = 0;
    const pending = new Map(), errors = [];
    const command = (method, params = {}) => new Promise((resolve, reject) => {
        const id = ++sequence;
        pending.set(id, {resolve, reject});
        socket.send(JSON.stringify({id, method, params}));
    });
    socket.addEventListener("message", event => {
        const message = JSON.parse(event.data);
        if (message.method === "Runtime.exceptionThrown") errors.push(message.params.exceptionDetails.text);
        const waiter = pending.get(message.id);
        if (!waiter) return;
        pending.delete(message.id);
        if (message.error) waiter.reject(new Error(message.error.message));
        else waiter.resolve(message.result);
    });
    const evaluate = async expression => {
        const result = await command("Runtime.evaluate", {expression, returnByValue: true, awaitPromise: true});
        assert(!result.exceptionDetails, JSON.stringify(result.exceptionDetails));
        return result.result.value;
    };
    await command("Page.enable");
    await command("Runtime.enable");
    await command("Page.addScriptToEvaluateOnNewDocument", {source:
        "Object.defineProperty(document,'hidden',{configurable:true,value:false});"});
    return {socket, command, evaluate, errors};
}
async function main() {
    const [browserPath, outputPath] = process.argv.slice(2);
    assert(browserPath && outputPath);
    const output = path.resolve(outputPath), web = path.resolve(__dirname, "../internal/server/gm/web");
    await fs.mkdir(output, {recursive: true});
    const profile = await fs.mkdtemp(path.join(output, "browser-profile-"));
    let principal = "synthetic-GM", stream = "a".repeat(64), status = 200, requests = 0, active = 0, maximumActive = 0;
    const mutations = [], events = [];
    const add = (kind = "integrity15") => {
        const cursor = events.length + 1;
        events.push({cursor, id: cursor.toString(16).padStart(64, "0"), uin: 1000000 + cursor, game_id: 77, kind,
            at: "2026-10-24T00:00:00Z", action: kind === "integrity15" ? "ban_matching_account" : "deduct_adventure_experience",
            evidence: kind === "integrity15" ? {function: "<img src=x onerror='throw Error(1)'>", points: [{rva: 123, actual: "90", expected: "75"}]} :
                {normal_final_award: 200, requested_deduction: 2000, applied_deduction: 2000, balance_before: 1000, balance_after: -1000}});
    };
    add();
    const fixture = http.createServer(async (request, response) => {
        const url = new URL(request.url, "http://127.0.0.1");
        if (request.method !== "GET") mutations.push(request.method + " " + url.pathname);
        if (url.pathname === "/gm/api/enforcement-notifications") {
            requests++; active++; maximumActive = Math.max(active, maximumActive);
            await new Promise(resolve => setTimeout(resolve, 20));
            const after = Number(url.searchParams.get("after") || 0), limit = Number(url.searchParams.get("limit") || 20);
            const entries = events.filter(event => event.cursor > after).slice(0, limit);
            response.writeHead(status, {"Content-Type": "application/json", "Cache-Control": "no-store"});
            response.end(JSON.stringify({principal, stream_id: stream, after, next_cursor: entries.at(-1)?.cursor || after,
                has_more: entries.length === limit, events: entries}));
            active--; return;
        }
        if (url.pathname === "/gm/api/online-users") {
            response.writeHead(200, {"Content-Type": "application/json"});
            response.end(JSON.stringify({users: [], count: 0, page: 1, total_pages: 1})); return;
        }
        const name = url.pathname === "/gm/" ? "index.html" : url.pathname.slice(4);
        if (!/^[a-z0-9.-]+\.(html|js|css)$/.test(name)) { response.writeHead(404); response.end(); return; }
        try {
            const data = await fs.readFile(path.join(web, name));
            response.writeHead(200, {"Content-Type": name.endsWith(".js") ? "text/javascript" : name.endsWith(".css") ? "text/css" : "text/html",
                "Content-Security-Policy": "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'"});
            response.end(data);
        } catch (_) { response.writeHead(404); response.end(); }
    });
    await new Promise(resolve => fixture.listen(0, "127.0.0.1", resolve));
    const free = net.createServer();
    await new Promise(resolve => free.listen(0, "127.0.0.1", resolve));
    const port = free.address().port;
    await new Promise(resolve => free.close(resolve));
    const browser = spawn(browserPath, ["--headless", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
        `--user-data-dir=${profile}`, "--remote-debugging-address=127.0.0.1", `--remote-debugging-port=${port}`, "about:blank"],
        {windowsHide: true, stdio: "ignore"});
    const tabs = [];
    let checks = 0;
    try {
        let pages;
        await until(async () => { try { pages = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json(); return pages.some(p => p.type === "page"); } catch (_) { return false; } }, "isolated browser");
        const first = await attach(pages.find(p => p.type === "page").webSocketDebuggerUrl); tabs.push(first);
        const url = `http://127.0.0.1:${fixture.address().port}/gm/`;
        await first.command("Emulation.setDeviceMetricsOverride", {width: 1280, height: 900, deviceScaleFactor: 1, mobile: false});
        await first.command("Page.navigate", {url});
        await until(() => first.evaluate("document.querySelectorAll('#enforcementEvents>li').length===1"), "first authorized-feed record"); checks++;
        assert.equal(await first.evaluate("document.querySelectorAll('#enforcementEvents img, #enforcementEvents script').length"), 0); checks++;
        assert.equal(await first.evaluate("document.getElementById('enforcementStatus').getAttribute('aria-atomic')"), "true");
        await first.evaluate("document.querySelector('#enforcementEvents summary').focus();document.querySelector('#enforcementEvents details').open=true");
        add("minimum_victory");
        await first.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => first.evaluate("document.querySelectorAll('#enforcementEvents>li').length===2"), "new XP deduction");
        assert.equal(await first.evaluate("document.activeElement.tagName==='SUMMARY' && document.activeElement.parentNode.open"), true); checks++;
        assert.equal(await first.evaluate("document.getElementById('enforcementEvents').textContent.includes('1000 → -1000')"), true); checks++;
        await fs.writeFile(path.join(output, "gm-enforcement-desktop.png"), Buffer.from((await first.command("Page.captureScreenshot", {format: "png"})).data, "base64"));
        await first.command("Emulation.setDeviceMetricsOverride", {width: 375, height: 812, deviceScaleFactor: 1, mobile: false});
        await first.command("Emulation.setEmulatedMedia", {features: [{name: "prefers-reduced-motion", value: "reduce"}]});
        assert.equal(await first.evaluate("document.getElementById('enforcementPanel').scrollWidth<=document.getElementById('enforcementPanel').clientWidth"), true);
        assert.equal(await first.evaluate("document.getElementById('enforcementDismiss').getBoundingClientRect().height>=44"), true); checks++;
        await fs.writeFile(path.join(output, "gm-enforcement-375.png"), Buffer.from((await first.command("Page.captureScreenshot", {format: "png"})).data, "base64"));
        // A failed DOM render must not claim an unread event permanently.
        await first.evaluate("window.qaRenderFailed=false;document.getElementById('enforcementEvents').prepend=function(){delete this.prepend;window.qaRenderFailed=true;throw Error('synthetic render failure')}");
        add();
        await first.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => first.evaluate("window.qaRenderFailed"), "real render failure injected");
        assert.equal(await first.evaluate("Number(localStorage.getItem('qqt-gm-enforcement/v1/synthetic-GM/" + "a".repeat(64) + "'))"), 2);
        await first.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => first.evaluate("document.querySelectorAll('#enforcementEvents>li').length===3"), "unread event retried after render failure"); checks++;
        await first.evaluate("window.qaStorageFailed=false;window.qaSetItem=Storage.prototype.setItem;Storage.prototype.setItem=function(key,value){if(key.startsWith('qqt-gm-enforcement/')&&!window.qaStorageFailed){window.qaStorageFailed=true;throw Error('synthetic storage failure')}return window.qaSetItem.call(this,key,value)}");
        add();
        await first.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => first.evaluate("window.qaStorageFailed&&document.querySelectorAll('#enforcementEvents>li').length===4"), "failed cursor storage keeps rendered record");
        assert.equal(await first.evaluate("document.getElementById('enforcementStatus').textContent.includes('未能保存')"), true);
        await first.evaluate("Storage.prototype.setItem=window.qaSetItem;document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => first.evaluate("Number(localStorage.getItem('qqt-gm-enforcement/v1/synthetic-GM/" + "a".repeat(64) + "'))===4"), "cursor storage recovers without losing or duplicating records"); checks++;
        await first.command("Page.reload");
        await until(() => first.evaluate("document.readyState==='complete'&&Boolean(document.getElementById('enforcementPanel'))"), "reload");
        const before = requests;
        await first.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => requests > before, "reload cursor read");
        assert.equal(await first.evaluate("document.getElementById('enforcementPanel').hidden"), true); checks++;
        const created = await first.command("Target.createTarget", {url: "about:blank"});
        pages = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
        const second = await attach(pages.find(p => p.id === created.targetId).webSocketDebuggerUrl); tabs.push(second);
        await second.command("Page.navigate", {url});
        await until(() => second.evaluate("document.readyState==='complete'&&Boolean(document.getElementById('enforcementPanel'))"), "second tab");
        // Both real pages remain visible for this deterministic concurrency test.
        add();
        await Promise.all(tabs.map(tab => tab.evaluate("document.dispatchEvent(new Event('visibilitychange'))")));
        await until(async () => (await Promise.all(tabs.map(tab => tab.evaluate("document.querySelectorAll('#enforcementEvents>li').length")))).reduce((a,b)=>a+b,0) === 1, "cross-tab single claim");
        assert.equal(maximumActive, 1); checks++;
        const displayed = await first.evaluate("document.querySelectorAll('#enforcementEvents>li').length") ? first : second;
        status = 503;
        await displayed.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => displayed.evaluate("document.getElementById('enforcementStatus').textContent.includes('读取失败')"), "failed read retained");
        assert.equal(await displayed.evaluate("document.querySelectorAll('#enforcementEvents>li').length"), 1); checks++;
        status = 200;
        principal = "another-synthetic-GM";
        await displayed.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => displayed.evaluate(`document.querySelectorAll('#enforcementEvents>li').length===${events.length}`), "separate administrator cursor"); checks++;
        stream = "b".repeat(64); events.length = 0; add("minimum_victory");
        await displayed.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => displayed.evaluate("document.querySelectorAll('#enforcementEvents>li').length===1&&document.getElementById('enforcementEvents').textContent.includes('扣除 2000')"), "replacement database stream"); checks++;
        status = 401;
        await displayed.evaluate("document.dispatchEvent(new Event('visibilitychange'))");
        await until(() => displayed.evaluate("document.getElementById('enforcementPanel').hidden&&document.querySelectorAll('#enforcementEvents>li').length===0"), "expired authorization clears evidence"); checks++;
        assert.deepEqual(mutations, []);
        for (const tab of tabs) assert.deepEqual(tab.errors, []);
        await fs.writeFile(path.join(output, "browser-result.json"), JSON.stringify({passed: true, checks, fixture_only: true, maximum_concurrent_feed_reads: maximumActive, mutations, runtime_errors: tabs.flatMap(t => t.errors)}, null, 2));
        console.log(`PASS ${checks}: real GM page, exact action details, escaped evidence, focus retained, 375px/reduced motion, durable reload and two-tab dedup, isolated principal/database cursors, read failures and authorization expiry; no mutation`);
        await first.command("Browser.close").catch(() => {});
    } finally {
        for (const tab of tabs) tab.socket.close();
        if (browser.exitCode === null) { browser.kill(); await new Promise(resolve => { browser.once("exit", resolve); setTimeout(resolve, 3000); }); }
        await new Promise(resolve => fixture.close(resolve));
        // This is the freshly created, task-owned profile. Resolve and verify
        // containment before the only recursive cleanup in this fixture.
        const resolved = path.resolve(profile);
        assert(resolved.startsWith(output + path.sep) && path.basename(resolved).startsWith("browser-profile-"));
        assert(!(await fs.lstat(resolved)).isSymbolicLink());
        await fs.rm(resolved, {recursive: true, force: true, maxRetries: 5, retryDelay: 100});
    }
}
main().catch(error => { console.error(error); process.exitCode = 1; });
