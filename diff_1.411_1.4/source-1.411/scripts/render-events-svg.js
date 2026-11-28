"use strict";

// Rasterize original repository SVGs into pinned transparent 2x PNG exports.
// This is SVG production rendering, not a game screenshot or image-edit tool.
const fs = require("node:fs/promises");
const path = require("node:path");
const { openBrowser } = require("./lib/headless-cdp");

async function main() {
    const [executable, artPath, scratchPath] = process.argv.slice(2);
    if (!executable || !artPath || !scratchPath) throw new Error("renderer needs browser, art source and task scratch paths");
    const art = path.resolve(artPath);
    const sourcePath = path.join(art, "sources.json");
    const sources = JSON.parse(await fs.readFile(sourcePath, "utf8"));
    const browser = await openBrowser(executable, path.resolve(scratchPath));
    try {
        for (const spec of sources.components) {
            const [width, height] = spec.logical;
            const svg = await fs.readFile(path.join(art, spec.source), "utf8");
            if (!Number.isInteger(width) || !Number.isInteger(height) || width < 1 || height < 1 || spec.frames > 4) throw new Error("invalid source canvas");
            await browser.call("Emulation.setDeviceMetricsOverride", { width: width*2,
                height: height*spec.frames*2, deviceScaleFactor: 1, mobile: false });
            await browser.call("Emulation.setDefaultBackgroundColorOverride", { color: { r: 0, g: 0, b: 0, a: 0 } });
            await browser.evaluate(`document.open(); document.write(${JSON.stringify('<!doctype html><meta charset="utf-8"><style>html,body{margin:0;width:100%;height:100%;background:transparent;overflow:hidden}svg{display:block;width:100%;height:100%}</style>'+svg)}); document.close();`);
            await browser.evaluate("new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))");
            const exportPath = path.join(art, spec.export);
            await fs.mkdir(path.dirname(exportPath), { recursive: true });
            const image = await browser.call("Page.captureScreenshot", { format: "png", captureBeyondViewport: false });
            await fs.writeFile(exportPath, Buffer.from(image.data, "base64"));
        }
        sources.renderer = browser.version + " native SVG, transparent 2x canvas";
        await fs.writeFile(sourcePath, JSON.stringify(sources, null, 2)+"\n");
        console.log(JSON.stringify({ renderer: sources.renderer, exports: sources.components.length }));
    } finally { await browser.close(); }
}

main().catch(error => { console.error(error.stack); process.exitCode = 1; });
