"use strict";
// Focused, localhost-only template-editor test. No real accounts or rewards.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");
const { spawn } = require("node:child_process");

async function poll(check, label) {
    const deadline = Date.now() + 15000;
    while (Date.now() < deadline) {
        if (await check()) return;
        await new Promise(resolve => setTimeout(resolve, 50));
    }
    throw new Error(`timeout: ${label}`);
}
async function main() {
    const [browserPath, outputPath] = process.argv.slice(2);
    assert(browserPath && outputPath, "provide browser executable and QA output directory");
    const output = path.resolve(outputPath);
    await fs.mkdir(output, { recursive: true });
    const profile = await fs.mkdtemp(path.join(output, "browser-profile-"));
    const web = path.resolve(__dirname, "../internal/server/gm/web");
    let template = { enabled: false, money: 0, items: [] };
    let failSave = true;
    let staleGet = false;
    let failGet = false;
    const mutations = [];
    const requests = [];
    const items = Array.from({ length: 25 }, (_, index) => ({ id: 20044 + index, name: `奖励道具${index + 1}`, kind: "functional-prop" }));
    const fixture = http.createServer(async (request, response) => {
        try {
            const url = new URL(request.url, "http://127.0.0.1");
            requests.push(`${request.method} ${url.pathname}`);
            let body = "";
            for await (const chunk of request) body += chunk;
            const input = body ? JSON.parse(body) : null;
            let data;
            if (url.pathname === "/gm/api/registration-reward") {
                if (request.method === "PUT") {
                    mutations.push({ route: url.pathname, input });
                    await new Promise(resolve => setTimeout(resolve, 150));
                    if (failSave) { response.writeHead(500).end(JSON.stringify({ error: "fixture save failed" })); return; }
                    template = structuredClone(input);
                } else if (failGet) { response.writeHead(500).end(JSON.stringify({ error: "fixture load failed" })); return; }
                if (staleGet && request.method === "GET") {
                    staleGet = false;
                    await new Promise(resolve => setTimeout(resolve, 250));
                    data = { enabled: true, money: 77, items: [] };
                } else data = structuredClone(template);
            } else if (url.pathname === "/gm/api/online-users") data = { users: [], page: 1, total_pages: 1, count: 0 };
            else if (url.pathname === "/gm/api/registrations") data = { requests: [] };
            else if (url.pathname === "/gm/api/progression") data = { competitive_ranks: [{ degree: 1, name: "一级", min_points: 0, max_points: 999 }], adventure_ranks: [{ max_points: 10000000000000 }], adventure_min_points: -47195712785, adventure_max_points: 10000000000000, identities: [{ value: 0, label: "普通玩家" }] };
            else if (url.pathname === "/gm/api/settings") data = { registration_mode: "direct", registration_ip_limit: 1, registration_initial: { degree: 1, points: 0, adventure_points: 0, money: 0, wins: 0, losses: 0, draws: 0, bun_mode_level: 1, match_mode_level: 1, hero_mode_level: 1, identity: 0 } };
            else if (url.pathname === "/gm/api/items") {
                const offset = Number(url.searchParams.get("offset")) || 0;
                const query = url.searchParams.get("q") || "";
                const matches = items.filter(item => !query || `${item.id} ${item.name}`.includes(query));
                data = { items: matches.slice(offset, offset + Number(url.searchParams.get("limit"))), total: matches.length, kinds: [] };
            } else {
                const filename = url.pathname === "/gm/" ? "index.html" : url.pathname.replace(/^\/gm\//, "");
                if (!["index.html", "app.js", "app.css", "registration-rewards.js"].includes(filename)) { response.writeHead(404).end(); return; }
                response.setHeader("Content-Type", filename.endsWith(".js") ? "text/javascript" : filename.endsWith(".css") ? "text/css" : "text/html");
                response.setHeader("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'");
                response.end(await fs.readFile(path.join(web, filename))); return;
            }
            response.setHeader("Content-Type", "application/json"); response.end(JSON.stringify(data));
        } catch (error) { response.writeHead(500).end(JSON.stringify({ error: error.message })); }
    });
    await new Promise(resolve => fixture.listen(0, "127.0.0.1", resolve));
    if (browserPath === "--fixture-only") {
        failSave = false;
        console.log(`Synthetic registration-template fixture: http://127.0.0.1:${fixture.address().port}/gm/`);
        console.log("In-memory fixture only. No live services, credentials, accounts, or reward-grant endpoint. Ctrl-C stops it.");
        return;
    }
    const portServer = net.createServer();
    await new Promise(resolve => portServer.listen(0, "127.0.0.1", resolve));
    const debugPort = portServer.address().port;
    await new Promise(resolve => portServer.close(resolve));
    const browser = spawn(browserPath, ["--headless", "--disable-gpu", "--no-first-run", "--no-default-browser-check", `--user-data-dir=${profile}`, "--remote-debugging-address=127.0.0.1", `--remote-debugging-port=${debugPort}`, "about:blank"], { stdio: "ignore" });
    let socket;
    try {
        let pages;
        await poll(async () => { try { pages = await (await fetch(`http://127.0.0.1:${debugPort}/json/list`)).json(); return pages.some(page => page.type === "page"); } catch { return false; } }, "browser startup");
        socket = new WebSocket(pages.find(page => page.type === "page").webSocketDebuggerUrl);
        await new Promise((resolve, reject) => { socket.addEventListener("open", resolve, { once: true }); socket.addEventListener("error", reject, { once: true }); });
        let nextID = 0;
        const pending = new Map();
        const errors = [];
        const command = (method, params = {}) => new Promise((resolve, reject) => { const id = ++nextID; pending.set(id, { resolve, reject }); socket.send(JSON.stringify({ id, method, params })); });
        socket.addEventListener("message", event => {
            const message = JSON.parse(event.data);
            if (message.method === "Runtime.exceptionThrown") errors.push(message.params.exceptionDetails.text);
            if (!message.id) return;
            const waiter = pending.get(message.id); if (!waiter) return; pending.delete(message.id);
            message.error ? waiter.reject(new Error(message.error.message)) : waiter.resolve(message.result);
        });
        const evaluate = async expression => { const result = await command("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true }); assert(!result.exceptionDetails, JSON.stringify(result.exceptionDetails)); return result.result.value; };
        await command("Page.enable"); await command("Runtime.enable");
        await command("Emulation.setDeviceMetricsOverride", { width: 1280, height: 1000, deviceScaleFactor: 1, mobile: false });
        await command("Page.navigate", { url: `http://127.0.0.1:${fixture.address().port}/gm/` });
        await poll(() => evaluate("typeof loadRegistrationReward === 'function' && document.readyState === 'complete'"), "page load");
        await evaluate("document.querySelector('[data-tab=settings]').click()");
        await poll(() => evaluate("!document.getElementById('registrationRewardFields').disabled"), "default template");
        assert.equal(await evaluate("document.getElementById('registrationRewardEnabled').checked"), false);
        await evaluate("document.getElementById('registrationRewardEnabled').checked=true;document.getElementById('registrationRewardMoney').value='25';document.getElementById('registrationRewardAdd').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-registration-add]').length===10"), "catalog");
        await evaluate("document.getElementById('registrationRewardCatalogNext').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-registration-add]').length===10 && registrationRewardCatalogPage===2"), "catalog pagination");
        await evaluate("document.getElementById('registrationRewardCatalogNext').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-registration-add]').length===5 && document.getElementById('registrationRewardCatalogNext').disabled"), "catalog last page");
        await evaluate("document.getElementById('registrationRewardCatalogPrev').click()");
        await poll(() => evaluate("registrationRewardCatalogPage===2"), "catalog previous page");
        await evaluate("document.getElementById('registrationRewardCatalogPrev').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-registration-add]').length===10 && registrationRewardCatalogPage===1"), "catalog back");
        await evaluate("document.querySelector('[data-registration-pick-quantity=\"20044\"]').value='100000';document.querySelector('[data-registration-add=\"20044\"]').click()");
        assert.equal(await evaluate("registrationRewardItems.size"), 0);
        await evaluate("document.querySelector('[data-registration-pick-quantity=\"20044\"]').value='99999';document.querySelector('[data-registration-add=\"20044\"]').click()");
        assert.equal(await evaluate("registrationRewardItems.get(20044).quantity"), 99999);
        await evaluate("document.getElementById('registrationRewardClose').click()");
        assert.equal(mutations.length, 0);
        assert.equal(await evaluate("document.getElementById('registrationRewardModal').open"), false);
        await evaluate("const q=document.querySelector('[data-registration-quantity=\"20044\"]');q.value='2';q.dispatchEvent(new Event('input'));document.getElementById('registrationRewardForm').requestSubmit();document.getElementById('registrationRewardForm').requestSubmit()");
        await poll(() => evaluate("!registrationRewardSaving && document.getElementById('registrationRewardResult').textContent.includes('保存失败')"), "failure retains input");
        assert.equal(mutations.length, 1);
        assert.equal(await evaluate("registrationRewardItems.get(20044).quantity"), 2);
        failSave = false;
        await evaluate("document.getElementById('registrationRewardForm').requestSubmit()");
        await poll(() => evaluate("!registrationRewardSaving && document.getElementById('registrationRewardResult').textContent.includes('模板已保存')"), "save retry");
        assert.deepEqual(template, { enabled: true, money: 25, items: [{ item_id: 20044, quantity: 2 }] });
        staleGet = true;
        await evaluate("Promise.all([loadRegistrationReward(),loadRegistrationReward()])");
        assert.equal(await evaluate("document.getElementById('registrationRewardMoney').value"), "25");
        failGet = true;
        await evaluate("loadRegistrationReward()");
        assert.equal(await evaluate("document.getElementById('registrationRewardFields').disabled"), true);
        failGet = false;
        await evaluate("loadRegistrationReward()");
        assert.equal(await evaluate("document.getElementById('registrationRewardFields').disabled"), false);
        await evaluate("document.getElementById('registrationRewardForm').scrollIntoView({block:'center'})");
        await fs.writeFile(path.join(output, "registration-reward-template.png"), Buffer.from((await command("Page.captureScreenshot", { format: "png" })).data, "base64"));
        assert.deepEqual(errors, []);
        assert(requests.every(request => !request.includes("/gm/api/rewards")));
        assert(mutations.every(mutation => mutation.route === "/gm/api/registration-reward"));
        await fs.writeFile(path.join(output, "summary.json"), JSON.stringify({ passed: true, fixture_only: true, mutations, runtime_errors: errors, checks: ["default disabled", "catalog paging", "picker close", "duplicate submit guard", "failed save retains input", "retry", "stale read ignored", "load failure blocks save", "load retry", "no existing-account reward endpoint"] }, null, 2));
        console.log("PASS: new-registration template browser checks; localhost fixtures only; no reward grants");
        await command("Browser.close").catch(() => {});
    } finally {
        socket?.close(); browser.kill(); fixture.closeAllConnections(); await new Promise(resolve => fixture.close(resolve));
    }
}
main().catch(error => { console.error(error); process.exitCode = 1; });
