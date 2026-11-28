"use strict";
// Render actual widget rectangles/captions, with a single reference transform.
// This is not an engine screenshot or a real-player acceptance claim.
const fs = require('node:fs/promises');
const path = require('node:path');
const {openBrowser} = require('./lib/headless-cdp.js');
const escape = value => String(value).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('"','&quot;');

async function main() {
    const [edge,input,output] = process.argv.slice(2);
    if (!edge || !input || !output) throw new Error('edge layouts.json output-directory required');
    const root = path.resolve(__dirname,'..');
    const source = JSON.parse(await fs.readFile(path.join(root,'assets/art/events-ui/sources.json'),'utf8'));
    const components = Object.fromEntries(source.components.map(c => [c.name,c]));
    const layouts = JSON.parse(await fs.readFile(input,'utf8'));
    await fs.mkdir(output,{recursive:true});
    const browser = await openBrowser(edge,path.join(root,'build/events-preview-browser'));
    const measurements=[];
    async function html(node) {
        const [x,y,w,h] = node.rect;
        let background='';
        if (node.image.startsWith('object/ui/events/')) {
            const name = path.basename(node.image,'.img');
            const component = components[name];
            const bytes = await fs.readFile(path.join(root,'assets/art/events-ui',component.export));
            const frame = component.frames === 4 && !node.enabled ? 3 : 0;
            background=`background-image:url(data:image/png;base64,${bytes.toString('base64')});background-size:${w}px ${h*component.frames}px;background-position:0 -${frame*h}px;`;
        }
        const color=`rgba(${node.color.slice(0,3).join(',')},${node.color[3]/255})`;
        const align=(node.style&1)?'center':'left';
        const vertical=(node.style&2)?'display:flex;align-items:center;justify-content:center;':'';
        // Approximate only the declared native glyph shadow, not a new UI style.
        const shadow=node.edge===-1?'text-shadow:0 1px 1px #123e59,1px 0 1px #123e59,-1px 0 1px #123e59;':'';
        const text=`<span data-path="${escape(node.path)}" data-width="${w}" data-height="${h}" style="font-size:${node.font}px;line-height:${node.font+2}px;color:${color};text-align:${align};${vertical}${shadow}">${escape(node.text)}</span>`;
        const children=await Promise.all(node.children.map(html));
        return `<div class="widget" style="left:${x}px;top:${y}px;width:${w}px;height:${h}px;z-index:${node.layer};${background}">${text}${children.join('')}</div>`;
    }
    try {
        for (const scene of layouts.scenes) for (const scale of [1,1.5]) {
            const width=800*scale,height=600*scale;
            await browser.call('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false});
            const elements=await Promise.all(scene.widgets.map(html));
            const document=`<!doctype html><meta charset="utf-8"><style>html,body{margin:0;width:100%;height:100%;background:#204d7c}.reference{position:relative;width:800px;height:600px;transform:scale(${scale});transform-origin:0 0}.widget{position:absolute}span{position:absolute;width:100%;height:100%;white-space:pre;font-family:SimSun,'Microsoft YaHei',sans-serif;box-sizing:border-box}</style><div class="reference">${elements.join('')}</div>`;
            await browser.call('Page.setDocumentContent',{frameId:(await browser.call('Page.getFrameTree')).frameTree.frame.id,html:document});
            await browser.evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
            const failures=await browser.evaluate(`(()=>{const canvas=document.createElement('canvas'),c=canvas.getContext('2d');return [...document.querySelectorAll('span')].filter(e=>e.textContent).map(e=>{const s=getComputedStyle(e);c.font=s.font;const width=Math.max(...e.textContent.split('\\n').map(t=>c.measureText(t).width)),height=e.textContent.split('\\n').length*parseFloat(s.lineHeight);return {path:e.dataset.path,text:e.textContent,width,height,maxWidth:+e.dataset.width,maxHeight:+e.dataset.height}}).filter(m=>m.width>m.maxWidth+1||m.height>m.maxHeight+1)})()`);
            measurements.push({scene:scene.name,width,height,overflows:failures});
            const shot=await browser.call('Page.captureScreenshot',{format:'png',clip:{x:0,y:0,width,height,scale:1}});
            await fs.writeFile(path.join(output,`${scene.name}-${width}x${height}.png`),Buffer.from(shot.data,'base64'));
        }
    } finally {await browser.close();}
    const result={evidence:layouts.evidence,renderer:browser.version,measurements};
    await fs.writeFile(path.join(output,'layout-measurements.json'),JSON.stringify(result,null,2));
    console.log(JSON.stringify({layouts:measurements.length,overflows:measurements.filter(m=>m.overflows.length).length,output}));
    if (measurements.some(m=>m.overflows.length)) process.exitCode=1;
}
main().catch(error=>{console.error(error.message);process.exitCode=1});
