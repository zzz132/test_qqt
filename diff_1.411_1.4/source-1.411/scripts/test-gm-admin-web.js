"use strict";

// Exercise the embedded GM UI in an isolated headless browser against localhost
// fixtures. No production server, user browser profile, or player DB is used.
// node scripts/test-gm-admin-web.js <Chrome/Edge executable> <QA output directory>
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");
const { spawn } = require("node:child_process");

async function poll(check, label) {
    const end = Date.now() + 15000;
    while (Date.now() < end) {
        if (await check()) return;
        await new Promise(resolve => setTimeout(resolve, 50));
    }
    throw new Error(`timeout: ${label}`);
}

async function main() {
    const [browserPath, outputPath] = process.argv.slice(2);
    assert(browserPath && outputPath, "provide a browser executable and QA output directory");
    const output = path.resolve(outputPath);
    await fs.mkdir(output, { recursive: true });
    const profile = await fs.mkdtemp(path.join(output, "browser-profile-"));
    const web = path.resolve(__dirname, "../internal/server/gm/web");
    const mutations = [];
    const gameSettings = {
        experience_multiplier: 1, competitive_experience_extra: 0, courage_experience_multiplier: 5, adventure_experience_extra: 0,
        competitive_boss_small_point_cap: 900, competitive_boss_large_point_cap: 1800,
        competitive_ordinary_point_cap: 300, competitive_daily_point_cap: 9999999,
        competitive_daily_experience_base: 100000
    };
    let resetFailure = true;
    const collectionResets = [];
    let resetInventory = [{id:22, quantity:3}];
    let resetPets = [{pet_id:123,pet_type_id:25909,level:4,state:1,name:"测试宠物"}];
    let ipBan = null;
    let penalty = null;
    let failReward = true;
    const rewardGrants = [];
    let failIdentity = true;
    let delayAccountSearch = false;
    const identityBatches = [];
    const identities = [
        { value: 0, label: "平民" }, { value: 8192, label: "紫钻" },
        { value: 532480, label: "主播" }, { value: 73728, label: "裁判" },
        { value: 139264, label: "巡查" }, { value: 270336, label: "网管" },
        { value: 663552, label: "主播兼巡查" }, { value: 1187840, label: "防挂大队长" }
    ];
    const accounts = Array.from({ length: 21 }, (_, index) => ({ uin: 1000001 + index, online: index === 20, nickname: index === 0 ? "<script>bad</script>" : `玩家${index + 1}`, money: 100, degree: 1, points: 0, identity: index < 3 || index === 20 ? 8192 : index === 3 ? 73728 : 0 }));
    const originalOnlineRoster = [{ uin: 1000001, nickname: "<script>bad</script>", remote_address: "203.0.113.7:5555", player_id: 23 }];
    let onlineRoster = originalOnlineRoster;
    let onlineDelay = 0;
    let failOnline = false;
    let onlineRequests = 0;
    let onlineActive = 0;
    let onlineMaxActive = 0;
    const items = Array.from({ length: 25 }, (_, index) => ({ id: 20043 + index, name: index === 0 ? "<img src=x onerror=bad>" : `测试道具${index + 1}`, kind: "functional-prop" }));
    const pets = Array.from({ length: 45 }, (_, index) => ({ pet_type_id: 26000 + index, name: `宠物目录${index + 1}`, assignable: true, resource_status: "complete" }));
    const fixture = http.createServer(async (request, response) => {
        try {
            const url = new URL(request.url, "http://127.0.0.1");
            let body = "";
            for await (const chunk of request) body += chunk;
            const input = body ? JSON.parse(body) : null;
            if (request.method !== "GET") mutations.push({ route: url.pathname, method: request.method, body: input });
            let data;
            switch (url.pathname) {
                case "/gm/api/settings":
                    if (request.method === "PUT") Object.assign(gameSettings, input);
                    data = gameSettings;
                    break;
                case "/gm/api/online-users": {
                    onlineRequests++;
                    onlineMaxActive = Math.max(onlineMaxActive, ++onlineActive);
                    try {
                        if (onlineDelay) await new Promise(resolve => setTimeout(resolve, onlineDelay));
                        if (failOnline) {
                            response.writeHead(500, { "Content-Type": "application/json" }).end(JSON.stringify({ error: "在线列表暂时无法读取" }));
                            break;
                        }
                        const size = Number(url.searchParams.get("page_size")) || 50;
                        const pages = Math.ceil(onlineRoster.length / size);
                        const page = Math.min(Number(url.searchParams.get("page")) || 1, Math.max(1, pages));
                        data = { count: onlineRoster.length, page, page_size: size, total_pages: pages, users: onlineRoster.slice((page - 1) * size, page * size) };
                    } finally { onlineActive--; }
                    break;
                }
                case "/gm/api/accounts": {
                    const query = url.searchParams.get("q") || "";
                    if (delayAccountSearch && query === "1000001") await new Promise(resolve => setTimeout(resolve, 200));
                    const identity = url.searchParams.get("identity");
                    const filtered = accounts.filter(account => `${account.uin} ${account.nickname}`.includes(query) && (identity === null || account.identity === Number(identity)));
                    const page = Number(url.searchParams.get("page")) || 1;
                    const size = Number(url.searchParams.get("page_size")) || 20;
                    data = { accounts: filtered.slice((page - 1) * size, page * size), page, total_pages: Math.ceil(filtered.length / size), total_count: filtered.length };
                    break;
                }
                case "/gm/api/items": {
                    const query = url.searchParams.get("q") || "";
                    const filtered = items.filter(item => `${item.id} ${item.name}`.includes(query));
                    const offset = Number(url.searchParams.get("offset")) || 0;
                    const limit = Number(url.searchParams.get("limit")) || 24;
                    data = { items: filtered.slice(offset, offset + limit), total: filtered.length, kinds: ["functional-prop"] };
                    break;
                }
                case "/gm/api/progression": data = { identities, competitive_ranks: [{ degree: 1, title: "QQ堂平民", sub_level: 1, min_points: 0, max_points: 999 }], adventure_ranks: [{ max_points: 10000000000000 }], adventure_min_points: -47195712785, adventure_max_points: 10000000000000 }; break;
                case "/gm/api/pets": {
                    const offset = Number(url.searchParams.get("offset")) || 0;
                    const limit = Number(url.searchParams.get("limit")) || 20;
                    const query = url.searchParams.get("q") || "";
                    const matches = pets.filter(pet => `${pet.name} ${pet.pet_type_id}`.includes(query));
                    data = { pets: matches.slice(offset, offset + limit), total: matches.length };
                    break;
                }
                case "/gm/api/accounts/identities":
                    await new Promise(resolve => setTimeout(resolve, 100));
                    if (failIdentity) { response.writeHead(500, { "Content-Type": "application/json" }).end(JSON.stringify({ error: "账号暂时无法读取" })); break; }
                    identityBatches.push(input);
                    for (const account of accounts) if (input.uins.includes(account.uin)) account.identity = input.identity;
                    data = { ok: true, account_count: input.uins.length, identity: input.identity };
                    break;
                case "/gm/api/rewards":
                    await new Promise(resolve => setTimeout(resolve, 100));
                    if (failReward) { response.writeHead(409, { "Content-Type": "application/json" }).end(JSON.stringify({ error: "糖币余额超过上限" })); break; }
                    rewardGrants.push(input);
                    data = { ok: true, recipient_count: input.all_accounts ? accounts.length : input.all_online ? onlineRoster.length : input.uins.length };
                    break;
                case "/gm/api/penalties":
                    if (request.method === "PUT") penalty = { ...input, nickname: "测试玩家" };
                    if (request.method === "DELETE") penalty = null;
                    data = request.method === "GET" ? { entries: penalty ? [penalty] : [] } : { ok: true, kicked: 3 };
                    break;
                case "/gm/api/ip-bans":
                    if (request.method === "PUT") ipBan = { ...input, ip: "203.0.113.7", until: Math.floor(Date.now() / 1000) + input.days * 86400 };
                    if (request.method === "DELETE") ipBan = null;
                    data = request.method === "GET" ? { entries: ipBan ? [ipBan] : [] } : { ok: true, entry: ipBan, kicked: 2 };
                    break;
                case "/gm/api/rankings":
                    data = {
                        date: "2026-09-30", limit: 100, history_available: false,
                        history_note: "昨日仅有部分记录；不回填缺失历史。",
                        adventure: [{ rank: 1, uin: 1000001, nickname: "<img src=x onerror=bad>", adventure_level: 5, adventure_points: 800 }],
                        yesterday_points: [{ rank: 1, uin: 1000001, nickname: "玩家一", increase: 150 }],
                        yesterday_courage: [{ rank: 1, uin: 1000002, nickname: "玩家二", increase: 240 }],
                        recent_history_note: "小时榜记录实际增减，缺失历史不回填。",
                        hourly: [
                            { start_utc: "2026-10-01T10:00:00Z", end_utc: "2026-10-01T11:00:00Z", history_available: false,
                                points: [{ rank: 1, uin: 1000001, nickname: "玩家一", change: 150 }], courage: [{ rank: 1, uin: 1000002, nickname: "玩家二", change: -40 }] },
                            { start_utc: "2026-10-01T11:00:00Z", end_utc: "2026-10-01T12:00:00Z", history_available: true,
                                points: [{ rank: 1, uin: 1000001, nickname: "玩家一", change: 30 }], courage: [{ rank: 1, uin: 1000002, nickname: "玩家二", change: 10 }] }
                        ]
                    };
                    break;
                default: {
                    const resetMatch = /^\/gm\/api\/accounts\/(\d+)\/reset-collections$/.exec(url.pathname);
                    if (resetMatch) {
                        const uin = Number(resetMatch[1]);
                        if (request.method === "GET") { data = {records:collectionResets.filter(record=>record.uin===uin)}; break; }
                        assert.equal(request.method,"POST"); assert.equal(input.confirm_uin,uin);
                        assert(["s","all"].includes(input.codex_scope));
                        if (resetFailure) { resetFailure=false; response.writeHead(409).end(JSON.stringify({error:"旧连接尚未完成退出，未清空"})); return; }
                        await new Promise(resolve=>setTimeout(resolve,120));
                        collectionResets.unshift({uin,actor:"<img src=x onerror=bad>",created_at:"2026-10-12T00:00:00Z",codex_scope:input.codex_scope,inventory_kinds:resetInventory.length,pet_count:resetPets.length,codex_acquired:2,codex_activated:1,status:"success"});
                        resetInventory=[];resetPets=[];
                        const account=accounts.find(entry=>entry.uin===uin);
                        data={uin,pets:[],inventory_items:[],profile:{nickname:account.nickname,inventory:[],game_info:{points:account.points,money:account.money}}};
                        break;
                    }
                    const accountMatch = /^\/gm\/api\/accounts\/(\d+)$/.exec(url.pathname);
                    if (accountMatch) {
                        const account = accounts.find(entry => entry.uin === Number(accountMatch[1]));
                        assert(account, "fixture account exists");
                        if (request.method === "PUT") Object.assign(account, { nickname: input.nickname, money: input.money, points: input.points, identity: input.identity, honor: input.honor });
                        data = { uin: account.uin, pets: account.uin===1000002?resetPets:[], inventory_items: account.uin===1000002?resetInventory.map(item=>({...item,name:`道具${item.id}`,description:"不应在背包显示的介绍",image_url:"/fixture-unused-item.png",kind:"consumable"})):[], marriage: null, profile: {
                            player_id: 23, role_id: 7, nickname: account.nickname, identity: account.identity, honor: account.honor ?? 42, gender: 0, inventory: account.uin===1000002?resetInventory:[], pattern_points: [],
                            game_info: { degree: 1, points: account.points, extended_points: 800, money: account.money, wins: 0, losses: 0, draws: 0 }
                        } };
                        break;
                    }
                    const file = url.pathname === "/gm/" ? "index.html" : url.pathname.replace(/^\/gm\//, "");
                    if (!["index.html", "app.js", "app.css"].includes(file)) { response.writeHead(404).end(); return; }
                    response.setHeader("Content-Type", file.endsWith("html") ? "text/html; charset=utf-8" : file.endsWith("js") ? "application/javascript" : "text/css");
                    response.setHeader("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'");
                    response.end(await fs.readFile(path.join(web, file))); return;
                }
            }
            if (response.writableEnded) return;
            response.setHeader("Content-Type", "application/json");
            response.end(JSON.stringify(data));
        } catch (error) { response.writeHead(500).end(JSON.stringify({ error: error.message })); }
    });
    await new Promise(resolve => fixture.listen(0, "127.0.0.1", resolve));
    const freePort = net.createServer();
    await new Promise(resolve => freePort.listen(0, "127.0.0.1", resolve));
    const debugPort = freePort.address().port;
    await new Promise(resolve => freePort.close(resolve));
    const browser = spawn(browserPath, ["--headless", "--disable-gpu", "--no-first-run", "--no-default-browser-check", `--user-data-dir=${profile}`, "--remote-debugging-address=127.0.0.1", `--remote-debugging-port=${debugPort}`, "about:blank"], { windowsHide: true, stdio: "ignore" });
    let socket;
    try {
        let pages;
        await poll(async () => { try { pages = await (await fetch(`http://127.0.0.1:${debugPort}/json/list`)).json(); return pages.some(page => page.type === "page"); } catch { return false; } }, "isolated browser startup");
        socket = new WebSocket(pages.find(page => page.type === "page").webSocketDebuggerUrl);
        await new Promise((resolve, reject) => { socket.addEventListener("open", resolve, { once: true }); socket.addEventListener("error", reject, { once: true }); });
        let nextID = 0;
        const pending = new Map();
        const runtimeErrors = [];
        const command = (method, params = {}) => new Promise((resolve, reject) => {
            const id = ++nextID;
            pending.set(id, { resolve, reject });
            socket.send(JSON.stringify({ id, method, params }));
        });
        socket.addEventListener("message", event => {
            const message = JSON.parse(event.data);
            if (message.method === "Runtime.exceptionThrown") runtimeErrors.push(message.params.exceptionDetails.text);
            if (message.method === "Page.javascriptDialogOpening") command("Page.handleJavaScriptDialog", { accept: true }).catch(() => {});
            if (message.id) {
                const result = pending.get(message.id);
                if (!result) return;
                pending.delete(message.id);
                message.error ? result.reject(new Error(message.error.message)) : result.resolve(message.result);
            }
        });
        const evaluate = async expression => {
            const result = await command("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
            assert(!result.exceptionDetails, JSON.stringify(result.exceptionDetails));
            return result.result.value;
        };
        await command("Page.enable");
        await command("Runtime.enable");
        await command("Emulation.setDeviceMetricsOverride", { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
        await command("Page.navigate", { url: `http://127.0.0.1:${fixture.address().port}/gm/` });
        await poll(() => evaluate("document.querySelectorAll('[data-online-ban]').length === 1"), "online roster");
        assert.equal(await evaluate("document.querySelectorAll('#onlineUsers script').length"), 0);
        onlineRoster = Array.from({ length: 51 }, (_, index) => ({ ...originalOnlineRoster[0], uin: 1000001 + index }));
        await evaluate("loadOnlineUsers()");
        assert.equal(await evaluate("document.querySelectorAll('[data-online-ban]').length"), 50);
        assert.equal(await evaluate("document.getElementById('onlineCount').textContent"), "51");
        await evaluate("document.getElementById('onlineNext').click()");
        await poll(() => evaluate("document.getElementById('onlinePage').textContent === '第 2 / 2 页'"), "online next page");
        assert.equal(await evaluate("document.querySelector('[data-online-ban]').dataset.onlineBan"), "1000051");
        await evaluate("loadOnlineUsers()");
        assert.equal(await evaluate("onlinePage"), 2);
        onlineRoster = onlineRoster.slice(0, 50);
        await evaluate("loadOnlineUsers()");
        assert.equal(await evaluate("document.getElementById('onlinePage').textContent"), "第 1 / 1 页");
        onlineRoster = Array.from({ length: 51 }, (_, index) => ({ ...originalOnlineRoster[0], uin: 1000001 + index }));
        await evaluate("loadOnlineUsers()");
        onlineDelay = 200;
        let requestsBefore = onlineRequests;
        await evaluate("Promise.all([loadOnlineUsers(), loadOnlineUsers(true), loadOnlineUsers(), loadOnlineUsers()])");
        assert.equal(onlineRequests - requestsBefore, 2);
        assert.equal(onlineMaxActive, 1);
        await evaluate("void loadOnlineUsers(); document.getElementById('onlineNext').click()");
        await poll(() => evaluate("!onlineLoading && onlinePage === 2 && document.querySelector('[data-online-ban]').dataset.onlineBan === '1000051'"), "page change during online request");
        await evaluate("document.getElementById('onlinePrev').click()");
        await poll(() => evaluate("!onlineLoading && onlinePage === 1"), "online previous page");
        onlineDelay = 0;
        failOnline = true;
        await evaluate("loadOnlineUsers()");
        assert.equal(await evaluate("document.querySelectorAll('[data-online-ban]').length"), 50);
        assert.equal(await evaluate("onlineLoading"), false);
        failOnline = false;
        onlineRoster = [];
        await evaluate("loadOnlineUsers()");
        assert.equal(await evaluate("document.getElementById('onlineCount').textContent"), "0");
        assert.equal(await evaluate("document.getElementById('onlinePrev').disabled && document.getElementById('onlineNext').disabled"), true);
        await evaluate("Object.defineProperty(document, 'hidden', { configurable: true, value: true })");
        requestsBefore = onlineRequests;
        await new Promise(resolve => setTimeout(resolve, 5200));
        assert.equal(onlineRequests, requestsBefore);
        onlineRoster = originalOnlineRoster;
        await evaluate("delete document.hidden; document.dispatchEvent(new Event('visibilitychange'))");
        await poll(() => evaluate("document.querySelectorAll('[data-online-ban]').length === 1"), "online visibility refresh");
        await evaluate("document.querySelector('[data-tab=accounts]').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 20"), "accounts without online roster query");
        requestsBefore = onlineRequests;
        await new Promise(resolve => setTimeout(resolve, 5200));
        assert.equal(onlineRequests, requestsBefore);
        await evaluate("document.querySelector('[data-tab=online]').click()");
        await poll(() => onlineRequests > requestsBefore && evaluate("!onlineLoading"), "online tab return refresh");
        await evaluate("document.querySelector('[data-online-ban]').click()");
        assert.equal(await evaluate("document.getElementById('penaltyModal').open && document.getElementById('penaltyPermanent').checked"), true);
        await evaluate("document.getElementById('penaltyReason').value='测试封号';document.getElementById('penaltyForm').requestSubmit()");
        await poll(() => penalty && evaluate("!document.getElementById('penaltyModal').open"), "account ban save");
        assert.equal(penalty.uin, 1000001);
        assert.equal(penalty.permanent, true);
        await evaluate("document.querySelector('[data-online-ip]').click()");
        assert.equal(await evaluate("document.querySelector('.tab-btn.active').dataset.tab"), "bans");
        assert.equal(await evaluate("document.getElementById('ipBanAddress').value"), "203.0.113.7:5555");
        assert.equal(await evaluate("document.getElementById('bansTab').contains(document.getElementById('penaltyList')) && document.getElementById('bansTab').contains(document.getElementById('ipBanList'))"), true);
        assert.equal(await evaluate("document.querySelectorAll('[data-tab=penalty], [data-tab=ipBan]').length"), 0);
        await evaluate("document.getElementById('newPenaltyUIN').value='1000002';document.getElementById('newPenaltyKind').value='mute';document.getElementById('newPenaltyForm').requestSubmit()");
        assert.equal(await evaluate("document.getElementById('penaltyPermanent').checked"), false);
        await evaluate("document.getElementById('penaltyDuration').value='6';document.getElementById('penaltyReason').value='测试禁言';document.getElementById('penaltyForm').requestSubmit()");
        await poll(() => penalty?.kind === "mute" && evaluate("!document.getElementById('penaltyModal').open"), "mute save");
        assert.equal(penalty.hours, 6);
        await evaluate("document.getElementById('ipBanAddress').value='::ffff:203.0.113.7';document.getElementById('ipBanPermanent').checked=false;document.getElementById('ipBanPermanent').dispatchEvent(new Event('change'));document.getElementById('ipBanDays').value='3';document.getElementById('ipBanReason').value='<img src=x onerror=bad>';document.getElementById('ipBanForm').requestSubmit()");
        await poll(() => ipBan && evaluate("document.querySelectorAll('[data-ip-edit]').length === 1"), "temporary IP save");
        assert.equal(ipBan.days, 3);
        assert.equal(ipBan.permanent, false);
        assert.equal(await evaluate("document.querySelectorAll('#ipBanList img').length"), 0);
        await evaluate("document.querySelector('[data-ip-edit]').click();document.getElementById('ipBanPermanent').checked=true;document.getElementById('ipBanPermanent').dispatchEvent(new Event('change'));document.getElementById('ipBanForm').requestSubmit()");
        await poll(() => ipBan.permanent === true, "permanent IP edit");
        await evaluate("document.querySelector('[data-ip-lift]').click()");
        await poll(() => ipBan === null && evaluate("document.querySelectorAll('[data-ip-edit]').length === 0"), "IP lift");
        await evaluate("document.querySelector('[data-tab=online]').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-online-reward]').length === 1"), "reward shortcut");
        await evaluate("document.querySelector('[data-online-reward]').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-reward-user]').length === 20 && document.querySelectorAll('[data-reward-add-item]').length === 10"), "reward lists");
        assert.equal(await evaluate("document.querySelector('[data-reward-user=\"1000001\"]').checked"), true);
        assert.equal(await evaluate("document.querySelectorAll('#rewardUsers script, #rewardCatalog img').length"), 0);
        assert.equal(await evaluate("document.getElementById('sendReward').disabled"), true);
        await evaluate("document.getElementById('rewardUserNext').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-reward-user]').length === 1"), "reward user page two");
        await evaluate("document.querySelector('[data-reward-user]').click();document.getElementById('rewardUserPrev').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-reward-user]').length === 20"), "reward user page one");
        assert.equal(await evaluate("document.querySelector('[data-reward-user=\"1000001\"]').checked && document.querySelectorAll('[data-remove-reward-user]').length === 2"), true);
        await evaluate("document.querySelector('[data-remove-reward-user=\"1000021\"]').click();document.getElementById('rewardUserSearch').value='1000002';document.getElementById('rewardUserSearch').dispatchEvent(new Event('input'))");
        await poll(() => evaluate("document.querySelectorAll('[data-reward-user]').length === 1"), "reward user search");
        await evaluate("document.querySelector('[data-reward-user=\"1000002\"]').click();document.getElementById('rewardItemNext').click()");
        await evaluate("document.getElementById('addRewardItem').click()");
        assert.equal(await evaluate("document.getElementById('rewardItemModal').open && document.activeElement.id==='rewardItemSearch'"), true);
        await poll(() => evaluate("document.querySelectorAll('[data-reward-add-item]').length === 10 && rewardItemPage === 2"), "reward item page two");
        await evaluate("document.getElementById('rewardItemSearch').value='20043';document.getElementById('rewardItemSearch').dispatchEvent(new Event('input'))");
        await poll(() => evaluate("document.querySelectorAll('[data-reward-add-item]').length === 1 && document.querySelector('[data-reward-add-item]').dataset.rewardAddItem === '20043'"), "reward item search");
        await evaluate("document.querySelector('[data-reward-add-item]').click();document.querySelector('[data-reward-quantity]').value='3';document.querySelector('[data-reward-quantity]').dispatchEvent(new Event('input'));document.getElementById('rewardItemSearch').value='';document.getElementById('rewardItemSearch').dispatchEvent(new Event('input'))");
        await poll(() => evaluate("document.querySelectorAll('[data-reward-add-item]').length === 10"), "reward item search reset");
        await evaluate("document.querySelector('[data-reward-add-item=\"20044\"]').click();document.querySelector('[data-reward-quantity=\"20044\"]').value='5';document.querySelector('[data-reward-quantity=\"20044\"]').dispatchEvent(new Event('input'));document.getElementById('rewardMoney').value='500';document.getElementById('rewardMoney').dispatchEvent(new Event('input'))");
        assert.equal(await evaluate("document.getElementById('rewardItemSelectionCount').textContent.includes('2 种')"), true);
        await evaluate("document.getElementById('finishRewardItemSelection').click()");
        assert.equal(await evaluate("!document.getElementById('rewardItemModal').open"), true);
        assert.equal(await evaluate("document.getElementById('sendReward').disabled"), false);
        await fs.writeFile(path.join(output, "gm-rewards.png"), Buffer.from((await command("Page.captureScreenshot", { format: "png", captureBeyondViewport: true })).data, "base64"));
        await evaluate("document.getElementById('rewardForm').requestSubmit();document.getElementById('rewardForm').requestSubmit()");
        assert.equal(await evaluate("document.getElementById('rewardFields').disabled"), true);
        await poll(() => evaluate("!document.getElementById('rewardFields').disabled && document.getElementById('toast').textContent.includes('糖币余额超过上限')"), "reward failure retains form");
        assert.equal(mutations.filter(entry => entry.route === "/gm/api/rewards").length, 1);
        assert.equal(await evaluate("document.getElementById('rewardMoney').value === '500' && document.querySelectorAll('[data-reward-quantity]').length === 2 && document.querySelectorAll('[data-remove-reward-user]').length === 2"), true);
        failReward = false;
        await evaluate("document.getElementById('rewardForm').requestSubmit()");
        await poll(() => rewardGrants.length === 1 && evaluate("!document.getElementById('rewardFields').disabled"), "reward grant success");
        assert.deepEqual(rewardGrants[0], { uins: [1000001, 1000002], money: 500, items: [{ item_id: 20043, quantity: 3 }, { item_id: 20044, quantity: 5 }] });
        assert.equal(await evaluate("document.getElementById('rewardMoney').value === '0' && document.querySelectorAll('[data-reward-quantity]').length === 0 && document.getElementById('sendReward').disabled"), true);
        assert.equal(await evaluate("document.getElementById('rewardResult').textContent.includes('2 个用户')"), true);
        await evaluate("document.querySelector('[data-tab=accounts]').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-action=reward]').length === 20"), "account reward shortcuts");
        await evaluate("document.querySelector('[data-action=reward][data-uin=\"1000003\"]').click();document.getElementById('rewardMoney').value='20';document.getElementById('rewardMoney').dispatchEvent(new Event('input'));document.getElementById('rewardForm').requestSubmit()");
        await poll(() => rewardGrants.length === 2 && evaluate("!document.getElementById('rewardFields').disabled"), "money-only rewards");
        assert.deepEqual(rewardGrants[1], { uins: [1000001, 1000002, 1000003], money: 20, items: [] });
        await evaluate("document.querySelector('[data-reward-add-item=\"20044\"]').click();document.querySelector('[data-reward-quantity]').value='0';document.querySelector('[data-reward-quantity]').dispatchEvent(new Event('input'))");
        assert.equal(await evaluate("document.getElementById('sendReward').disabled"), true);
        await evaluate("document.querySelector('[data-reward-quantity]').value='2';document.querySelector('[data-reward-quantity]').dispatchEvent(new Event('input'));document.querySelector('[data-reward-remove-item]').click()");
        assert.equal(await evaluate("document.getElementById('sendReward').disabled"), true);

        await evaluate("document.querySelector('[data-reward-add-item=\"20044\"]').click();document.getElementById('rewardForm').requestSubmit()");
        await poll(() => rewardGrants.length === 3 && evaluate("!document.getElementById('rewardFields').disabled"), "item-only rewards");
        assert.deepEqual(rewardGrants[2], { uins: [1000001, 1000002, 1000003], money: 0, items: [{ item_id: 20044, quantity: 1 }] });

        // All-account grants resolve their users on the server, even when a
        // filtered page is visible and no individual user remains selected.
        await evaluate("document.getElementById('clearRewardUsers').click();document.getElementById('rewardScope').value='all';document.getElementById('rewardScope').dispatchEvent(new Event('change'));document.getElementById('rewardMoney').value='50';document.getElementById('rewardMoney').dispatchEvent(new Event('input'));document.getElementById('addRewardItem').click();document.querySelector('[data-reward-add-item=\"20044\"]').click();document.getElementById('finishRewardItemSelection').click()");
        assert.equal(await evaluate("document.getElementById('rewardUserSelection').hidden && document.getElementById('sendReward').textContent==='一键赠送所有人' && !document.getElementById('sendReward').disabled"), true);
        await fs.writeFile(path.join(output, "gm-all-rewards.png"), Buffer.from((await command("Page.captureScreenshot", { format: "png", captureBeyondViewport: true })).data, "base64"));
        failReward = true;
        const beforeAll = mutations.filter(entry => entry.route === "/gm/api/rewards").length;
        await evaluate("document.getElementById('rewardForm').requestSubmit();document.getElementById('rewardForm').requestSubmit()");
        await poll(() => evaluate("!document.getElementById('rewardFields').disabled && document.getElementById('rewardResult').classList.contains('error')"), "all reward failure");
        assert.equal(mutations.filter(entry => entry.route === "/gm/api/rewards").length, beforeAll + 1);
        assert.equal(await evaluate("document.getElementById('rewardMoney').value==='50' && document.querySelectorAll('[data-reward-quantity]').length===1"), true);
        failReward = false;
        await evaluate("document.getElementById('rewardForm').requestSubmit()");
        await poll(() => rewardGrants.length === 4 && evaluate("!document.getElementById('rewardFields').disabled"), "all rewards success");
        assert.deepEqual(rewardGrants[3], { all_accounts: true, money: 50, items: [{ item_id: 20044, quantity: 1 }] });
        assert.equal(await evaluate("document.getElementById('rewardResult').textContent.includes('21 个用户') && !document.getElementById('rewardResult').classList.contains('error')"), true);
        await evaluate("document.getElementById('rewardMoney').value='10';document.getElementById('rewardMoney').dispatchEvent(new Event('input'));document.getElementById('rewardForm').requestSubmit()");
        await poll(() => rewardGrants.length === 5 && evaluate("!document.getElementById('rewardFields').disabled"), "all money-only rewards");
        assert.deepEqual(rewardGrants[4], { all_accounts: true, money: 10, items: [] });
        await evaluate("document.getElementById('rewardScope').value='online';document.getElementById('rewardScope').dispatchEvent(new Event('change'));document.getElementById('rewardMoney').value='30';document.getElementById('rewardMoney').dispatchEvent(new Event('input'))");
        assert.equal(await evaluate("document.getElementById('rewardUserSelection').hidden && document.getElementById('clearRewardUsers').hidden && document.getElementById('rewardSummary').textContent.includes('全体在线用户') && !document.getElementById('sendReward').disabled"), true);
        await evaluate("document.getElementById('rewardForm').requestSubmit()");
        await poll(() => rewardGrants.length === 6 && evaluate("!document.getElementById('rewardFields').disabled"), "online rewards success");
        assert.deepEqual(rewardGrants[5], { all_online: true, money: 30, items: [] });
        assert.equal(await evaluate("document.getElementById('rewardResult').textContent.includes('1 个用户')"), true);
        await evaluate("document.getElementById('clearRewardUsers').click()");
        assert.equal(await evaluate("document.querySelectorAll('[data-remove-reward-user]').length === 0 && document.getElementById('sendReward').disabled"), true);
        await evaluate("document.querySelector('[data-tab=accounts]').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 20"), "identity account list");
        await poll(() => evaluate("document.getElementById('accountIdentityFilter').options.length === 9"), "identity filter options");
        assert.equal(await evaluate("Array.from(document.querySelectorAll('[data-identity-account]')).every(input => !input.disabled)"), true);
        assert.equal(await evaluate("document.getElementById('editIdentityBatch').disabled"), true);
        delayAccountSearch = true;
        await evaluate("document.getElementById('searchInput').value='1000001';window.identityRace=loadAccounts();true");
        await evaluate("document.getElementById('searchInput').value='';document.getElementById('accountIdentityFilter').value='73728';document.getElementById('accountIdentityFilter').dispatchEvent(new Event('change'))");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 1 && document.querySelector('[data-identity-account]').dataset.identityAccount === '1000004'"), "latest identity filter result");
        await evaluate("window.identityRace");
        assert.equal(await evaluate("document.querySelectorAll('[data-identity-account]').length === 1 && document.querySelector('[data-identity-account]').dataset.identityAccount === '1000004'"), true);
        delayAccountSearch = false;
        await evaluate("document.getElementById('accountIdentityFilter').value='';document.getElementById('accountIdentityFilter').dispatchEvent(new Event('change'))");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 20"), "identity filter after delayed search");
        await evaluate("document.getElementById('accountSelectPage').click()");
        assert.equal(await evaluate("document.querySelectorAll('[data-remove-identity-account]').length"), 20);
        await evaluate("document.getElementById('accountSelectPage').click()");
        assert.equal(await evaluate("document.querySelectorAll('[data-remove-identity-account]').length"), 0);
        await evaluate("document.querySelector('[data-identity-account=\"1000001\"]').click();document.getElementById('accountNext').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 1"), "identity account page two");
        assert.equal(await evaluate("document.querySelector('#accountsList .status-online').textContent"), "在线");
        await evaluate("document.querySelector('[data-identity-account=\"1000021\"]').click();document.getElementById('accountPrev').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 20"), "identity account page one");
        assert.equal(await evaluate("document.querySelector('[data-identity-account=\"1000001\"]').checked && document.querySelectorAll('[data-remove-identity-account]').length === 2"), true);
        await evaluate("document.getElementById('accountIdentityFilter').value='73728';document.getElementById('accountIdentityFilter').dispatchEvent(new Event('change'))");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 1 && document.querySelector('[data-identity-account]').dataset.identityAccount === '1000004'"), "filter staff identity");
        await evaluate("document.querySelector('[data-identity-account]').click();document.getElementById('accountIdentityFilter').value='';document.getElementById('accountIdentityFilter').dispatchEvent(new Event('change'))");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 20"), "clear identity filter");
        await evaluate("document.querySelector('[data-identity-account=\"1000005\"]').click()");
        await evaluate("document.getElementById('searchInput').value='1000002';document.getElementById('searchInput').dispatchEvent(new Event('input'))");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 1"), "identity account search");
        await evaluate("document.querySelector('[data-identity-account=\"1000002\"]').click();document.querySelector('[data-remove-identity-account=\"1000021\"]').click()");
        assert.equal(await evaluate("document.querySelectorAll('#identitySelectedAccounts script').length"), 0);
        assert.equal(await evaluate("document.querySelectorAll('[data-remove-identity-account]').length"), 4);
        await evaluate("document.getElementById('editIdentityBatch').click()");
        await poll(() => evaluate("document.getElementById('identityBatchModal').open"), "identity batch preview");
        assert.equal(await evaluate("document.getElementById('submitIdentityBatch').disabled"), true);
        assert.deepEqual(await evaluate("Array.from(document.getElementById('identityBatchTarget').options).slice(1).map(option => ({ value: Number(option.value), label: option.textContent }))"), identities);
        assert.equal(await evaluate("document.querySelectorAll('#identityBatchPreview tbody tr').length"), 4);
        assert.equal(await evaluate("document.querySelectorAll('#identityBatchPreview script').length"), 0);
        await evaluate("document.getElementById('identityBatchTarget').value='1187840';document.getElementById('identityBatchTarget').dispatchEvent(new Event('change'))");
        assert.equal(await evaluate("document.getElementById('submitIdentityBatch').disabled && document.getElementById('identityBatchHint').textContent.includes('原任会自动降为巡查')"), true);
        await evaluate("document.getElementById('identityBatchForm').requestSubmit()");
        assert.equal(await evaluate("identityBatchSending"), false);
        await evaluate("document.getElementById('identityBatchTarget').value='8192';document.getElementById('identityBatchTarget').dispatchEvent(new Event('change'))");
        assert.equal(await evaluate("Array.from(document.querySelectorAll('#identityBatchPreview tbody tr')).every(row => row.children[3].textContent === '紫钻')"), true);
        await evaluate("document.getElementById('cancelIdentityBatch').click()");
        assert.equal(await evaluate("!document.getElementById('identityBatchModal').open && document.querySelectorAll('[data-remove-identity-account]').length === 4"), true);
        assert.equal(mutations.filter(entry => entry.route === "/gm/api/accounts/identities").length, 0);
        await evaluate("document.getElementById('editIdentityBatch').click()");
        await poll(() => evaluate("document.getElementById('identityBatchModal').open"), "reopen identity batch");
        assert.equal(await evaluate("document.getElementById('identityBatchTarget').value"), "");
        await evaluate("document.getElementById('identityBatchTarget').value='532480';document.getElementById('identityBatchTarget').dispatchEvent(new Event('change'))");
        await fs.writeFile(path.join(output, "gm-identity-preview.png"), Buffer.from((await command("Page.captureScreenshot", { format: "png" })).data, "base64"));
        await evaluate("document.getElementById('identityBatchForm').requestSubmit();document.getElementById('identityBatchForm').requestSubmit()");
        assert.equal(await evaluate("document.getElementById('identityBatchFields').disabled && document.getElementById('closeIdentityBatchModal').disabled && document.querySelector('[data-identity-account]').disabled"), true);
        await poll(() => evaluate("!document.getElementById('identityBatchFields').disabled && document.getElementById('toast').textContent.includes('账号暂时无法读取')"), "identity batch failure retains form");
        assert.equal(mutations.filter(entry => entry.route === "/gm/api/accounts/identities").length, 1);
        assert.equal(await evaluate("document.getElementById('identityBatchModal').open && document.getElementById('identityBatchTarget').value === '532480' && document.querySelectorAll('[data-remove-identity-account]').length === 4"), true);
        failIdentity = false;
        await evaluate("document.getElementById('identityBatchForm').requestSubmit()");
        await poll(() => identityBatches.length === 1 && evaluate("!document.getElementById('identityBatchModal').open && !document.getElementById('identityBatchFields').disabled && document.querySelectorAll('[data-remove-identity-account]').length === 0 && document.getElementById('identityBatchResult').textContent.includes('4 个账号调整为主播')"), "identity batch success");
        assert.deepEqual(identityBatches[0], { uins: [1000001, 1000004, 1000005, 1000002], identity: 532480 });
        await evaluate("document.getElementById('searchInput').value='';document.getElementById('searchInput').dispatchEvent(new Event('input'))");
        await poll(() => evaluate("document.querySelectorAll('[data-identity-account]').length === 20"), "identity account search reset");
        for (const index of [0, 1, 3, 4]) assert.equal(accounts[index].identity, 532480);
        assert.equal(accounts[2].identity, 8192);
        assert.equal(accounts[20].identity, 8192);
        for (const target of identities) {
            await evaluate("document.querySelector('[data-identity-account=\"1000001\"]').click();document.getElementById('editIdentityBatch').click()");
            await poll(() => evaluate("document.getElementById('identityBatchModal').open"), "open target identity");
            const previousCount = identityBatches.length;
            await evaluate("document.getElementById('identityBatchTarget').value='" + target.value + "';document.getElementById('identityBatchTarget').dispatchEvent(new Event('change'));document.getElementById('identityBatchForm').requestSubmit()");
            await poll(() => identityBatches.length === previousCount + 1 && evaluate("!document.getElementById('identityBatchModal').open && !document.getElementById('identityBatchFields').disabled && document.querySelectorAll('[data-remove-identity-account]').length === 0"), "apply target " + target.label);
            assert.deepEqual(identityBatches.at(-1), { uins: [1000001], identity: target.value });
            assert.equal(accounts[0].identity, target.value);
        }
        await fs.writeFile(path.join(output, "gm-accounts-identities.png"), Buffer.from((await command("Page.captureScreenshot", { format: "png" })).data, "base64"));
        await evaluate("document.querySelector('[data-tab=rankings]').click()");
        await poll(() => evaluate("document.querySelectorAll('#rankingList tbody tr').length === 1"), "adventure ranking");
        assert.equal(await evaluate("document.querySelector('#rankingList tbody tr').children[3].textContent"), "Lv.5");
        assert.equal(await evaluate("document.querySelectorAll('#rankingList img').length"), 0);
        for (const [kind, increase] of [["yesterday_points", "150"], ["yesterday_courage", "240"]]) {
            await evaluate(`document.getElementById('rankingKind').value='${kind}';document.getElementById('rankingKind').dispatchEvent(new Event('change'))`);
            assert.equal(await evaluate("document.querySelector('#rankingList tbody tr').children[3].textContent"), increase);
            assert.equal(await evaluate("document.getElementById('rankingList').textContent.includes('昨日记录未覆盖完整一天')"), true);
        }
        await evaluate("document.getElementById('rankingKind').value='hourly_points';document.getElementById('rankingKind').dispatchEvent(new Event('change'))");
        assert.equal(await evaluate("document.querySelector('#rankingList').textContent.includes('本小时基础积分')"), true);
        assert.equal(await evaluate("document.querySelector('#rankingList tbody tr').children[3].textContent"), "+30");
        assert.equal(await evaluate("!document.getElementById('rankingHourGroup').hidden && document.getElementById('rankingHour').options.length===2"), true);
        await evaluate("document.getElementById('rankingHour').value='2026-10-01T10:00:00Z';document.getElementById('rankingHour').dispatchEvent(new Event('change'))");
        assert.equal(await evaluate("document.querySelector('#rankingList tbody tr').children[3].textContent"), "+150");
        assert.equal(await evaluate("document.getElementById('rankingList').textContent.includes('该时段记录不完整')"), true);
        await evaluate("document.getElementById('rankingKind').value='hourly_courage';document.getElementById('rankingKind').dispatchEvent(new Event('change'))");
        assert.equal(await evaluate("document.querySelector('#rankingList').textContent.includes('本小时基础勇气')"), true);
        assert.equal(await evaluate("document.querySelector('#rankingList tbody tr').children[3].textContent"), "-40");
        assert.equal(await evaluate("document.getElementById('rankingHour').value"), "2026-10-01T10:00:00Z");
        await fs.writeFile(path.join(output, "gm-hourly-rankings.png"), Buffer.from((await command("Page.captureScreenshot", { format: "png" })).data, "base64"));
        await evaluate("document.querySelector('#rankingList td:nth-child(3) button').click()");
        await poll(() => evaluate("document.getElementById('accountModal').open && document.getElementById('editUIN').value==='1000002'"), "ranking player management");
        assert.deepEqual(await evaluate("Array.from(document.getElementById('resetCodexScope').options,option=>option.value)"), ["all","s"]);
        const resetMoneyBefore = accounts[1].money;
        let resetRequests = mutations.filter(entry=>entry.route.endsWith("/reset-collections")).length;
        await evaluate("window.confirm=()=>false;document.querySelector('[data-action=reset-collections]').click()");
        assert.equal(mutations.filter(entry=>entry.route.endsWith("/reset-collections")).length,resetRequests);
        await evaluate("window.confirm=()=>true;document.getElementById('resetCodexScope').value='s';document.querySelector('[data-action=reset-collections]').click()");
        await poll(()=>evaluate("!document.querySelector('[data-action=reset-collections]').disabled"),"failed clear releases button");
        assert.equal(await evaluate("accountDetail.profile.inventory.length===1 && accountDetail.pets.length===1"),true);
        await evaluate("document.querySelector('[data-action=reset-collections]').click();document.querySelector('[data-action=reset-collections]').click()");
        await poll(()=>collectionResets.length===1 && evaluate("document.getElementById('collectionResetLogs').textContent.includes('S 级图鉴') && !document.querySelector('[data-action=reset-collections]').disabled"),"S clear, duplicate click and logs");
        assert.equal(mutations.filter(entry=>entry.route.endsWith("/reset-collections")).length,resetRequests+2);
        assert.equal(await evaluate("accountDetail.profile.inventory.length===0 && accountDetail.pets.length===0 && document.querySelectorAll('#collectionResetLogs img').length===0"),true);
        await evaluate("document.getElementById('resetCodexScope').value='all';document.querySelector('[data-action=reset-collections]').click()");
        await poll(()=>collectionResets.length===2 && evaluate("document.getElementById('collectionResetLogs').textContent.includes('全部图鉴') && !document.querySelector('[data-action=reset-collections]').disabled"),"all clear and history refresh");
        assert.equal(accounts[1].money,resetMoneyBefore);
        await fs.writeFile(path.join(output,"gm-collection-reset.png"),Buffer.from((await command("Page.captureScreenshot",{format:"png"})).data,"base64"));
        assert.equal(await evaluate("document.getElementById('editHonor').value"), "42");
        assert.equal(await evaluate("document.getElementById('editAdventurePoints').max"), "10000000000000");
        assert.equal(await evaluate("document.getElementById('editAdventurePoints').min"), "-47195712785");
        assert.equal(await evaluate("document.getElementById('initialAdventurePoints').max"), "10000000000000");
        for (const invalid of ["-1", "1.5", "4294967296"]) {
            assert.equal(await evaluate(`document.getElementById('editHonor').value='${invalid}';document.getElementById('editHonor').checkValidity()`), false);
        }
        await evaluate("document.getElementById('editMoney').value='321';document.getElementById('editHonor').value='12345';document.getElementById('editAccountForm').requestSubmit()");
        await poll(() => accounts[1].money === 321 && accounts[1].honor === 12345 && evaluate("accountDetail.profile.honor===12345"), "save player honor from ranking");
        await evaluate("document.getElementById('editHonor').value='0';document.getElementById('editAccountForm').requestSubmit()");
        await poll(() => accounts[1].honor === 0 && evaluate("accountDetail.profile.honor===0"), "clear player honor");
        await evaluate("document.getElementById('closeModal').click()");
        assert.equal(await evaluate("!document.getElementById('accountModal').open && document.querySelector('.tab-btn.active').dataset.tab==='rankings'"), true);
        await evaluate("document.querySelector('[data-tab=gameSettings]').click()");
        await poll(() => evaluate("document.getElementById('competitiveDailyExperienceBase').value === '100000' && document.getElementById('adventureExperienceExtra').value === '0'"), "live final daily EXP settings");
        assert.equal(await evaluate("document.getElementById('competitiveExperienceExtra').value"), "0");
        assert.equal(await evaluate("document.getElementById('competitiveExperienceExtra').closest('.form-group').textContent.includes('1.5+额外值')"), true);
        await evaluate("document.getElementById('competitiveExperienceExtra').value='0.5'");
        assert.equal(await evaluate("document.getElementById('competitiveDailyExperienceLimit').textContent.includes('Boss等旧奖励：200,000')"), true);
        assert.equal(await evaluate("document.getElementById('competitiveDailyExperienceLimit').textContent.includes('普通非Boss日上限：100,000；今日模式独立日上限：200,000（含Boss）')"), true);
        await evaluate("document.getElementById('experienceMultiplier').value='1.13';document.getElementById('experienceMultiplier').dispatchEvent(new Event('input'))");
        assert.equal(await evaluate("document.getElementById('competitiveDailyExperienceLimit').textContent.includes('Boss等旧奖励：226,000')"), true);
        assert.equal(await evaluate("document.getElementById('competitiveDailyExperienceLimit').textContent.includes('普通非Boss日上限：100,000；今日模式独立日上限：200,000（含Boss）')"), true);
        await evaluate("document.getElementById('competitiveDailyExperienceBase').value='200000';document.getElementById('competitiveDailyExperienceBase').dispatchEvent(new Event('input'));document.getElementById('experienceMultiplier').value='2.5';document.getElementById('experienceMultiplier').dispatchEvent(new Event('input'))");
        assert.equal(await evaluate("document.getElementById('competitiveDailyExperienceLimit').textContent.includes('Boss等旧奖励：1,000,000')"), true);
        assert.equal(await evaluate("document.getElementById('competitiveDailyExperienceLimit').textContent.includes('普通非Boss日上限：200,000；今日模式独立日上限：400,000（含Boss）')"), true);
        await evaluate("document.getElementById('gameSettingsForm').requestSubmit()");
        await poll(() => gameSettings.competitive_daily_experience_base === 200000 && gameSettings.experience_multiplier === 2.5, "save final EXP base and multiplier together");
        assert.equal(gameSettings.competitive_experience_extra, 0.5);
        assert.equal(gameSettings.courage_experience_multiplier, 5);
        assert.equal(gameSettings.adventure_experience_extra, 0);
        assert(!Object.hasOwn(mutations.filter(m => m.route === "/gm/api/settings" && m.method === "PUT").at(-1).body, "courage_experience_multiplier"));
        await evaluate("loadGameSettings()");
        assert.equal(await evaluate("document.getElementById('competitiveExperienceExtra').value"), "0.5");
        assert.equal(await evaluate("document.getElementById('adventureExperienceExtra').closest('.form-group').textContent.includes('周一至周五1倍，周六、周日2倍')"), true);
        await evaluate("document.getElementById('adventureExperienceExtra').value='1';document.getElementById('gameSettingsForm').requestSubmit()");
        await poll(() => gameSettings.adventure_experience_extra === 1, "save adventure additive one");
        await evaluate("loadGameSettings()");
        assert.equal(await evaluate("document.getElementById('adventureExperienceExtra').value"), "1");
        await evaluate("document.getElementById('adventureExperienceExtra').value='0';document.getElementById('gameSettingsForm').requestSubmit()");
        await poll(() => gameSettings.adventure_experience_extra === 0, "save explicit adventure zero");
        await evaluate("loadGameSettings()");
        assert.equal(await evaluate("document.getElementById('adventureExperienceExtra').value"), "0");
        await evaluate("document.getElementById('adventureExperienceExtra').scrollIntoView({block:'center'})");
        await fs.writeFile(path.join(output, "gm-adventure-experience.png"), Buffer.from((await command("Page.captureScreenshot", { format: "png" })).data, "base64"));
        assert.equal(await evaluate("document.getElementById('competitiveDailyExperienceLimit').textContent.includes('普通非Boss日上限：200,000；今日模式独立日上限：400,000（含Boss）')"), true);
        assert.equal(await evaluate("document.getElementById('competitiveDailyExperienceLimit').textContent.includes('Boss等旧奖励：1,000,000')"), true);
        await evaluate("document.getElementById('competitiveDailyExperienceBase').scrollIntoView({block:'center'})");
        await fs.writeFile(path.join(output, "gm-daily-final-experience.png"), Buffer.from((await command("Page.captureScreenshot", { format: "png" })).data, "base64"));
        await evaluate("document.querySelector('[data-tab=rankings]').click()");
        assert.equal(await evaluate("new Set(Array.from(document.querySelectorAll('[id]'),element=>element.id)).size===document.querySelectorAll('[id]').length"), true);
        assert.equal(await evaluate("document.querySelectorAll('.tab-btn.active').length===1 && document.querySelector('.tab-btn.active').dataset.tab==='rankings'"), true);
        // New management actions stay on the roster; unavailable IPs are inert.
        accounts[0].remote_address = "203.0.113.7:5555";
        accounts[1].registration_ip = "198.51.100.8";
        await evaluate("accountPage=1;document.getElementById('searchInput').value='';document.querySelector('[data-tab=accounts]').click()");
        await poll(() => evaluate("document.querySelectorAll('[data-action=ban]').length===20 && !document.querySelector('[data-action=ban-ip][data-uin=\"1000002\"]').disabled"), "management ban shortcuts");
        assert.equal(await evaluate("document.querySelector('[data-action=ban-ip][data-uin=\"1000003\"]').disabled"), true);
        await evaluate("document.querySelector('[data-action=ban][data-uin=\"1000002\"]').click()");
        assert.equal(await evaluate("pendingPenalty.uin===1000002 && document.getElementById('penaltyModal').open"), true);
        await evaluate("closePenaltyModal();document.querySelector('[data-action=ban-ip][data-uin=\"1000002\"]').click()");
        await poll(() => mutations.some(m => m.route === "/gm/api/ip-bans" && m.body.ip === "198.51.100.8"), "offline registration IP action");
        assert.equal(await evaluate("currentTab==='accounts'"), true);
        penalty = { uin:1000002,nickname:"隐藏的永久封号玩家",kind:"ban",permanent:true };
        await evaluate("loadPenalties()");
        assert.equal(await evaluate("document.querySelectorAll('#penaltyList [data-penalty-action]').length"), 0);
        await evaluate("document.getElementById('showPermanentPenalties').click()");
        await poll(() => evaluate("document.querySelectorAll('#penaltyList [data-penalty-action]').length===2"), "explicit permanent unban record");
        await evaluate("document.getElementById('showPermanentPenalties').click()");
        await poll(() => evaluate("document.querySelectorAll('#penaltyList [data-penalty-action]').length===0"), "permanent record hidden again");
        resetInventory = Array.from({length:21}, (_,i)=>({id:20043+i,quantity:i+1}));
        await evaluate("viewAccount(1000002)");
        await evaluate("selectAccountPanel('inventory')");
        assert.equal(await evaluate("document.querySelectorAll('#inventoryList .management-row').length"), 10);
        assert.equal(await evaluate("document.querySelectorAll('#inventoryList img,#inventoryList .asset-placeholder,#inventoryList p,#itemCatalog img,#itemCatalog .asset-placeholder,#itemCatalog p').length"), 0);
        assert.equal(await evaluate("document.querySelectorAll('#itemCatalog .catalog-card').length"), 10);
        assert.equal(await evaluate("document.querySelector('#inventoryList input').max"), "99999");
        await evaluate("document.getElementById('inventoryNext').click()");
        assert.equal(await evaluate("document.querySelectorAll('#inventoryList .management-row').length"), 10);
        await evaluate("document.getElementById('inventoryNext').click()");
        assert.equal(await evaluate("document.querySelectorAll('#inventoryList .management-row').length===1 && document.getElementById('inventoryNext').disabled"), true);
        await evaluate("document.getElementById('inventoryPrev').click();document.getElementById('inventoryPrev').click()");
        await fs.writeFile(path.join(output,"gm-inventory-compact.png"),Buffer.from((await command("Page.captureScreenshot",{format:"png"})).data,"base64"));
        await evaluate("selectAccountPanel('pets')");
        assert.equal(await evaluate("document.querySelectorAll('#petCatalog .catalog-card').length"), 20);
        await evaluate("document.getElementById('petNext').click()");
        await poll(() => evaluate("petPage===2 && document.querySelectorAll('#petCatalog .catalog-card').length===20"), "pet page two");
        await evaluate("document.getElementById('petNext').click()");
        await poll(() => evaluate("petPage===3 && document.querySelectorAll('#petCatalog .catalog-card').length===5 && document.getElementById('petNext').disabled"), "pet last page");
        await evaluate("document.getElementById('petSearch').value='26044';document.getElementById('petSearch').dispatchEvent(new Event('input'))");
        await poll(() => evaluate("petPage===1 && document.querySelectorAll('#petCatalog .catalog-card').length===1 && document.querySelector('[data-pet-type-id=\"26044\"]')!==null"), "pet search spans pages");
        await fs.writeFile(path.join(output,"gm-pets-paged.png"),Buffer.from((await command("Page.captureScreenshot",{format:"png"})).data,"base64"));
        await evaluate("closeModal()");
        assert.deepEqual(runtimeErrors, []);
        const screenshot = await command("Page.captureScreenshot", { format: "png" });
        await fs.writeFile(path.join(output, "gm-rankings.png"), Buffer.from(screenshot.data, "base64"));
        await fs.writeFile(path.join(output, "summary.json"), JSON.stringify({ passed: true, fixture_only: true, mutations, runtime_errors: runtimeErrors }, null, 2));
        console.log("PASS: collection reset S/all scopes, confirmation cancellation, forced-clear failure retention, duplicate clicks, escaped audit logs; live final daily EXP base/multiplier display and save, independent courage settings, online pagination, request coalescing, visibility/tab refresh, account presence, bans, selected/all-account rewards, multi-item picker, batch identities, hourly signed rankings, ranking-to-player editing, duplicate submit guards, failure retention, CSP and escaped values");
        await command("Browser.close").catch(() => {});
    } finally {
        socket?.close();
        browser.kill();
        await new Promise(resolve => fixture.close(resolve));
    }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
