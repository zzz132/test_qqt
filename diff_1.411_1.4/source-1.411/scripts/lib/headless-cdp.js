"use strict";

// Task-owned browser/profile on loopback, never the user's active browser.
const fs = require("node:fs/promises");
const net = require("node:net");
const path = require("node:path");
const { spawn } = require("node:child_process");

async function openBrowser(executable, scratch) {
    await fs.mkdir(scratch, { recursive: true });
    const profile = await fs.mkdtemp(path.join(scratch, "profile-"));
    const reserve = net.createServer();
    await new Promise(resolve => reserve.listen(0, "127.0.0.1", resolve));
    const port = reserve.address().port;
    await new Promise(resolve => reserve.close(resolve));
    const process = spawn(executable, ["--headless", "--disable-gpu", "--no-first-run",
        "--no-default-browser-check", `--user-data-dir=${profile}`,
        "--remote-debugging-address=127.0.0.1", `--remote-debugging-port=${port}`,
        "about:blank"], { windowsHide: true, stdio: "ignore" });
    let socket;
    try {
        let pages;
        const until = Date.now() + 20000;
        while (Date.now() < until) {
            try {
                pages = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
                if (pages.some(p => p.type === "page")) break;
            } catch {}
            await new Promise(resolve => setTimeout(resolve, 75));
        }
        if (!pages || !pages.some(p => p.type === "page")) throw new Error("isolated renderer startup failed");
        socket = new WebSocket(pages.find(p => p.type === "page").webSocketDebuggerUrl);
        await new Promise((resolve, reject) => {
            socket.addEventListener("open", resolve, { once: true });
            socket.addEventListener("error", reject, { once: true });
        });
        let serial = 0;
        const pending = new Map();
        const call = (method, params = {}) => new Promise((resolve, reject) => {
            const id = ++serial;
            const timeout = setTimeout(() => { pending.delete(id); reject(new Error(`CDP timeout: ${method}`)); }, 20000);
            pending.set(id, { resolve, reject, timeout });
            socket.send(JSON.stringify({ id, method, params }));
        });
        socket.addEventListener("message", event => {
            const reply = JSON.parse(event.data);
            const waiter = pending.get(reply.id);
            if (!waiter) return;
            pending.delete(reply.id); clearTimeout(waiter.timeout);
            reply.error ? waiter.reject(new Error(reply.error.message)) : waiter.resolve(reply.result);
        });
        const evaluate = async expression => {
            const reply = await call("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
            if (reply.exceptionDetails) throw new Error(JSON.stringify(reply.exceptionDetails));
            return reply.result.value;
        };
        await call("Page.enable"); await call("Runtime.enable");
        return { call, evaluate, profile, version: (await call("Browser.getVersion")).product,
            async close() {
                try { await call("Browser.close"); } catch {}
                if (socket.readyState === WebSocket.OPEN) socket.close();
                const until = Date.now() + 5000;
                while (process.exitCode === null && Date.now() < until) await new Promise(resolve => setTimeout(resolve, 50));
                if (process.exitCode === null) process.kill();
            } };
    } catch (error) {
        if (socket) socket.close();
        process.kill();
        throw error;
    }
}

module.exports = { openBrowser };
