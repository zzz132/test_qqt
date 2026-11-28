"use strict";

// Only the authenticated GM feed supplies this panel. Web Locks serialize
// claims across same-origin tabs; storage holds cursors, never account evidence
// or credentials. Reading notifications performs no moderation/reward action.
(() => {
    const panel = document.getElementById("enforcementPanel");
    if (!panel) return;
    const list = document.getElementById("enforcementEvents");
    const status = document.getElementById("enforcementStatus");
    const state = {key: "", cursor: 0, rows: [], busy: false, stopped: false, timer: null, durable: true};

    const readCursor = key => {
        try {
            const n = Number(localStorage.getItem(key) || 0);
            return Number.isSafeInteger(n) && n >= 0 ? n : 0;
        } catch (_) { state.durable = false; return 0; }
    };
    const remember = (key, cursor) => {
        try { localStorage.setItem(key, String(cursor)); }
        catch (_) { state.durable = false; }
    };
    const textNode = (tag, text) => {
        const node = document.createElement(tag);
        node.textContent = text;
        return node;
    };
    // Reviewed, version-bound display text only; this does not classify or apply actions.
    const integrityManifest = "ec6ad214dcde13d0b113c603f44a7ff3472d238139f3212c54e7716830739c55";
    const integrityModules = [
        {sha256: "dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68", timestamp: 1423136074, imageSize: 14041088},
        {sha256: "bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272", timestamp: 1380785114, imageSize: 528384},
    ];
    const integrityLocations = [
        {module: "Client.exe", rva: 0x002113a5, expected: "75",
            label: "分派条件分支", explanation: "原逻辑是条件分派；该值及具体玩法用途尚未完整证实。"},
        {module: "Client.exe", rva: 0x001b7e25, expected: "32",
            label: "多条件校验的失败返回", explanation: "此位置参与多个条件校验的失败返回；具体作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x001b7e4e, expected: "74",
            label: "对象容器遍历与空值分支", explanation: "此位置位于对象容器查询校验；具体对象业务与作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x00210c45, expected: "0f",
            label: "原处理函数的布尔校验分支", explanation: "此位置位于原处理函数的条件校验，具体作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x001ad1c0, expected: "7e",
            label: "数值和对象状态校验", explanation: "此位置参与数值与对象状态校验；字段业务含义和作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x0020c1aa, expected: "0f",
            label: "对象相等性与后续浮点处理", explanation: "此位置位于对象比较后的处理分支；具体作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x001bc949, expected: "32",
            label: "两条件判断的失败返回", explanation: "此位置位于两项条件检查的失败返回；具体作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x004071bc, expected: "00",
            label: "可写动态数据，运行值未知", explanation: "动态数据点，合法运行取值尚未证实；仅待核，不据此处罚。"},
        {module: "Client.exe", rva: 0x001a3cb0, expected: "6a",
            label: "倒计数后的分派调用", explanation: "此位置位于计数到期后的分派路径；计数的完整业务含义及作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x0002ed61, expected: "2b",
            label: "计时差、等待节流及调用频率统计", explanation: "此位置位于计时与等待节流逻辑；具体作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x001aa0e5, expected: "34",
            label: "数值处理常量的一字节", explanation: "此位置位于数值处理常量中；相关业务字段和具体作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x0020468f, expected: "74",
            label: "查询结果的空指针分支", explanation: "此位置位于对象查询结果的空值检查；具体作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x001cccf6, expected: "0f",
            label: "查询结果为零的分支", explanation: "此位置位于查询结果的零值分支；完整玩法语义和作弊功能尚未证实。"},
        {module: "Client.exe", rva: 0x00210cdf, expected: "0f",
            label: "数值转换后的参数校验分支", explanation: "此位置位于转换后的参数校验路径；具体作弊功能尚未证实。"},
        {module: "QQTSection.dll", rva: 0x0000aa6e, expected: "7e",
            label: "八项筛选计数与状态字段更新", explanation: "此位置位于八项筛选计数后的状态更新；状态业务含义和具体作弊功能尚未证实。"},
    ];
    function integrityLocationText(proof) {
        const unavailable = ["该版本暂无位置说明，请查原始证据"];
        if (proof.manifest_sha256 !== integrityManifest || !Array.isArray(proof.points) ||
            proof.points.length !== integrityLocations.length) return unavailable;
        if (!Array.isArray(proof.modules) || proof.modules.length !== integrityModules.length) return unavailable;
        const modulesSeen = new Set();
        for (const module of proof.modules) {
            if (!module || !Number.isSafeInteger(module.ID) || module.ID < 1 ||
                module.ID > integrityModules.length || modulesSeen.has(module.ID)) return unavailable;
            modulesSeen.add(module.ID);
            const identity = integrityModules[module.ID - 1];
            if (module.SHA256 !== identity.sha256 || module.Timestamp !== identity.timestamp ||
                module.ImageSize !== identity.imageSize) return unavailable;
        }
        const seen = new Set(), descriptions = [];
        for (const point of proof.points) {
            if (!point || !Number.isSafeInteger(point.point_id) || point.point_id < 1 ||
                point.point_id > integrityLocations.length || seen.has(point.point_id)) return unavailable;
            seen.add(point.point_id);
            const location = integrityLocations[point.point_id - 1];
            if (point.module !== location.module || point.rva !== location.rva ||
                point.width !== 1 || point.expected !== location.expected) return unavailable;
            // Point 8 remains unverified dynamic data even if a payload claims a confirmed change.
            if (point.point_id === 8 || point.verdict === "confirmed_byte_change") {
                descriptions.push(`位置 ${point.point_id}（${location.label}）：${location.explanation}`);
            }
        }
        return descriptions;
    }
    function minimumVictoryStageText(proof) {
        if (!Array.isArray(proof.stages) || proof.stages.length > 128) return [];
        const result = [];
        for (const stage of proof.stages) {
            if (!stage || ![stage.stage_id, stage.map_id, stage.minimum_ms].every(n => Number.isSafeInteger(n) && n > 0 && n <= 0xffffffff) ||
                !Number.isSafeInteger(stage.elapsed_ns) || stage.elapsed_ns < 0) return [];
            const whole = Math.floor(stage.elapsed_ns / 1000000000);
            const fraction = String(stage.elapsed_ns % 1000000000).padStart(9, "0").replace(/0+$/, "");
            result.push(`关卡 ${stage.stage_id} · 地图 ${stage.map_id}：服务端用时 ${whole}${fraction ? "." + fraction : ""} 秒，门槛 ${stage.minimum_ms / 1000} 秒。`);
        }
        return result;
    }
    function render() {
        const wanted = new Set(state.rows.map(row => row.id));
        for (const node of Array.from(list.children)) {
            if (!wanted.has(node.dataset.enforcementId)) node.remove();
        }
        const present = new Set(Array.from(list.children, node => node.dataset.enforcementId));
        for (const row of state.rows) {
            if (present.has(row.id)) continue;
            const proof = row.evidence || {};
            const item = document.createElement("li");
            item.dataset.enforcementId = row.id;
            const integrity = row.kind === "integrity15";
            item.appendChild(textNode("strong", integrity ? `${row.uin} 已永久封禁` : `${row.uin} 探险经验扣除 ${proof.applied_deduction}`));
            const when = new Date(row.at);
            item.appendChild(textNode("p", `${Number.isNaN(when.getTime()) ? row.at : when.toLocaleString("zh-CN", {hour12: false})} · 对局 ${row.game_id}`));
            item.appendChild(textNode("p", integrity ? "指定点完整性变动；仅处理该账号。" :
                `本局最终胜利，服务端关卡用时严格低于既有门槛。正常经验 ${proof.normal_final_award}，应扣 ${proof.requested_deduction}，实际扣除 ${proof.applied_deduction}；余额 ${proof.balance_before} → ${proof.balance_after}。`));
            if (integrity) {
                for (const text of integrityLocationText(proof)) item.appendChild(textNode("p", text));
            } else {
                item.appendChild(textNode("p", `证据 ${row.id}`));
                for (const text of minimumVictoryStageText(proof)) item.appendChild(textNode("p", text));
            }
            const details = document.createElement("details");
            details.appendChild(textNode("summary", "查看判定依据"));
            // Never interpret module/context/reason bytes as HTML.
            details.appendChild(textNode("pre", JSON.stringify(proof, null, 2)));
            item.appendChild(details);
            list.prepend(item);
        }
        panel.hidden = state.rows.length === 0;
    }
    function announce(count) {
        let message = `新增 ${count} 条自动处理记录，本页保留最近 ${state.rows.length} 条。`;
        if (!state.durable) message += " 浏览器未能保存提醒位置，刷新或多个标签页可能再次显示。";
        if (!navigator.locks) message += " 当前浏览器不支持跨标签页去重，请仅保留一个后台标签页。";
        status.textContent = message;
    }
    async function collect() {
        const response = await fetch(`/gm/api/enforcement-notifications?after=${state.cursor}&limit=20`,
            {credentials: "same-origin", cache: "no-store"});
        if (response.status === 401 || response.status === 403) {
            state.stopped = true;
            state.rows = [];
            render();
            return false;
        }
        if (!response.ok) throw new Error("提醒读取失败");
        const report = await response.json();
        if (typeof report.principal !== "string" || !report.principal || !/^[a-f0-9]{64}$/.test(report.stream_id) ||
            !Number.isSafeInteger(report.next_cursor) || report.next_cursor < 0 || !Array.isArray(report.events)) {
            throw new Error("提醒数据无效");
        }
        const key = `qqt-gm-enforcement/v1/${encodeURIComponent(report.principal)}/${report.stream_id}`;
        if (state.key !== key) {
            const switched = state.key !== "";
            state.key = key;
            state.rows = [];
            state.cursor = 0;
            render();
            if (switched) return true; // Re-fetch a different database/account from its own cursor.
        }
        if (report.next_cursor < state.cursor) throw new Error("提醒位置回退");
        const claimed = Math.max(state.cursor, readCursor(key));
        let previous = state.cursor;
        for (const event of report.events) {
            if (!Number.isSafeInteger(event.cursor) || event.cursor <= previous || event.cursor > report.next_cursor ||
                !/^[a-f0-9]{64}$/.test(event.id) || !["integrity15", "minimum_victory"].includes(event.kind) ||
                !Number.isSafeInteger(event.uin) || event.uin < 1 || !event.evidence || typeof event.evidence !== "object") {
                throw new Error("提醒记录无效");
            }
            previous = event.cursor;
        }
        const fresh = report.events.filter(event => event.cursor > claimed);
        const next = Math.max(claimed, report.next_cursor);
        if (fresh.length) {
            const focused = document.activeElement?.closest("[data-enforcement-id]")?.dataset.enforcementId;
            const retained = state.rows.find(row => row.id === focused);
            const previousRows = state.rows;
            state.rows = state.rows.concat(fresh).slice(-100);
            if (retained && !state.rows.some(row => row.id === retained.id)) state.rows.unshift(retained);
            try { render(); }
            catch (error) { state.rows = previousRows; throw error; }
            // The same cross-tab lock covers render and cursor persistence.
            // A render failure must leave the unread cursor available to retry.
            state.cursor = next;
            remember(key, state.cursor);
            announce(fresh.length);
        } else {
            state.cursor = next;
            remember(key, state.cursor);
        }
        return Boolean(report.has_more) || state.cursor > report.next_cursor;
    }
    async function poll() {
        if (state.busy || state.stopped || document.hidden) return;
        state.busy = true;
        clearTimeout(state.timer);
        let more = false;
        try {
            if (navigator.locks) more = await navigator.locks.request("qqt-gm-enforcement-poll/v1", collect);
            else more = await collect();
        } catch (_) {
            if (state.rows.length) status.textContent = "提醒读取失败，稍后自动重试；已显示记录保留。";
        } finally {
            state.busy = false;
            if (!state.stopped) state.timer = setTimeout(poll, more ? 100 : 5000);
        }
    }
    document.getElementById("enforcementDismiss").addEventListener("click", () => {
        state.rows = [];
        render();
    });
    document.addEventListener("visibilitychange", () => { if (!document.hidden) poll(); });
    document.addEventListener("DOMContentLoaded", poll);
})();
