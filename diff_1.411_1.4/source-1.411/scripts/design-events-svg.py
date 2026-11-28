"""Author the source SVG component library for the native QQTang events UI.

These are original code-native vector shapes, not AI-generated bitmap artwork.
Every component keeps a logical pixel canvas. The entry label is fixed artwork;
all dynamic text remains in the controller.
Run this only when editing the design, then build-events-assets.py --render.
"""
from pathlib import Path
import base64
import json

ROOT = Path(__file__).resolve().parents[1]
ART = ROOT / 'assets/art/events-ui'
DEFS = '''<defs>
<linearGradient id="o" x2="0" y2="1"><stop stop-color="#0952a7"/><stop offset="1" stop-color="#043866"/></linearGradient>
<linearGradient id="body" x2="0" y2="1"><stop stop-color="#52cefa"/><stop offset=".38" stop-color="#2eafe5"/><stop offset="1" stop-color="#168ed0"/></linearGradient>
<linearGradient id="head" x2="0" y2="1"><stop stop-color="#4dc6fb"/><stop offset=".42" stop-color="#159de2"/><stop offset="1" stop-color="#0571bc"/></linearGradient>
<linearGradient id="ice" x2="0" y2="1"><stop stop-color="#f6fdff"/><stop offset="1" stop-color="#d8f3ff"/></linearGradient>
<linearGradient id="gold" x2="0" y2="1"><stop stop-color="#fff7b4"/><stop offset=".45" stop-color="#ffdc51"/><stop offset="1" stop-color="#ec9a1c"/></linearGradient>
<radialGradient id="bubble" cx=".32" cy=".25"><stop stop-color="#ffffff" stop-opacity=".96"/><stop offset=".22" stop-color="#b5f4ff" stop-opacity=".54"/><stop offset=".78" stop-color="#53cdfc" stop-opacity=".04"/><stop offset="1" stop-color="#d5fbff" stop-opacity=".76"/></radialGradient>
<linearGradient id="ribbon" x2="0" y2="1"><stop stop-color="#26b0ee"/><stop offset="1" stop-color="#0862b6"/></linearGradient>
</defs>'''


def svg(width, height, body):
    return '<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">%s%s</svg>\n' % (width, height, width, height, DEFS, body)


def trophy(x, y, scale=1):
    return '''<g transform="translate(%s %s) scale(%s)" stroke="#955318" stroke-linejoin="round">
<path d="M8 9H3v8c0 6 6 8 12 7M28 9h5v8c0 6-6 8-12 7" fill="none" stroke-width="3"/>
<path d="M9 4h18v12c0 7-4 11-9 11s-9-4-9-11Z" fill="url(#gold)" stroke-width="1.5"/>
<path d="M12 6h12M12 9v8" fill="none" stroke="#fffed5" stroke-width="2" stroke-linecap="round"/>
<path d="M16 27h4v5h7v5H9v-5h7Z" fill="url(#gold)" stroke-width="1.5"/>
<path d="m18 10 1.8 3.9 4.2.4-3.2 2.8.9 4.1-3.7-2.1-3.7 2.1.9-4.1-3.2-2.8 4.2-.4Z" fill="#fff8ac" stroke="#dd941d" stroke-width=".6"/>
</g>''' % (x,y,scale)


def panel(width, height, finish=False):
    result = '<rect x="1" y="3" width="%d" height="%d" rx="19" fill="#063968"/>' % (width-2,height-4)
    body = 'body'
    if finish:
        # The shared finish/detail dialog uses white native labels. Keep one
        # continuous dark body instead of the former ice card behind them.
        body = 'finish_body'
        result += '<defs><linearGradient id="finish_body" x2="0" y2="1"><stop stop-color="#156ea3"/><stop offset="1" stop-color="#105e91"/></linearGradient></defs>'
    result += '<rect x="3" y="2" width="%d" height="%d" rx="17" fill="url(#%s)" stroke="#094b88" stroke-width="2"/>' % (width-6,height-6,body)
    result += '<rect x="6" y="5" width="%d" height="%d" rx="14" fill="none" stroke="#b9f4ff" stroke-width="2"/>' % (width-12,height-12)
    result += '<path d="M18 7H%dQ%d 7 %d 21v23H8V21Q8 7 18 7Z" fill="url(#head)"/>' % (width-18,width-8,width-8)
    result += '<path d="M18 9H%d" stroke="#d6faff" stroke-width="2" stroke-linecap="round"/>' % (width-18)
    result += '<path d="M9 42Q%d 28 %d 42" fill="none" stroke="#66d8fa" stroke-width="2"/>' % (width//2,width-9)
    result += trophy(17,5,.85)
    for x,y,r in [(width-86,19,11),(width-117,30,5),(width-149,17,7),(width-65,35,4)]:
        result += '<circle cx="%d" cy="%d" r="%d" fill="url(#bubble)" stroke="#d6faff" stroke-opacity=".4"/>'%(x,y,r)
    if finish:
        return result
    result += '<rect x="14" y="122" width="196" height="315" rx="12" fill="#0c87c5" stroke="#0a609c" stroke-width="2"/>'
    result += '<rect x="17" y="125" width="190" height="309" rx="10" fill="url(#ice)" stroke="#a3eaff"/>'
    result += '<rect x="220" y="122" width="494" height="240" rx="10" fill="#084c87"/>'
    result += '<path d="M230 123h474q9 0 9 9v15H221v-15q0-9 9-9Z" fill="url(#head)"/>'
    result += '<rect x="222" y="148" width="490" height="211" rx="2" fill="#e8f8ff"/>'
    result += '<rect x="221" y="444" width="492" height="49" rx="9" fill="#075f9e"/>'
    result += '<rect x="224" y="447" width="486" height="43" rx="7" fill="#fff6ca" stroke="#f3cf60"/>'
    result += '<path d="M238 489q14-17 28 0M684 448l8 5-8 5-8-5Z" fill="#f4de8e" opacity=".65"/>'
    result += '<path d="M16 528H712" stroke="#9fe9ff"/><path d="M16 529H712" stroke="#147abc"/>'
    result += '<path d="M16 89H712" stroke="#0979b7"/><path d="M16 90H712" stroke="#96eaff"/>'
    result += '<path d="M28 369h170" stroke="#acd9ea"/><circle cx="34" cy="99" r="9" fill="url(#bubble)"/>'
    result += '<path d="m32 96 5-2v9l-5 2-5-2v-9Z" fill="#e7fbff" stroke="#0863a4"/><path d="M32 96v9" stroke="#338dbb"/>'
    return result


PALETTES = {
 'blue': [('44b9ee','0b84c9','7fe6ff','07528e'),('a3bccb','7d9cac','cee1e9','557987'),('75dfff','17a4e4','d4fbff','07528e'),('1a93ce','39bdeb','b1efff','034475')],
 'selected': [('37b4ec','056ab3','fff3a0','e3a32d'),('a3bccb','7d9cac','cee1e9','557987'),('77ddff','188ad2','fffbd2','ffce3d'),('1684c4','0e6bb1','f6d76a','b37a10')],
 'gold': [('fff2aa','f4b637','ffffd9','ad691a'),('cbd4d7','9daeb5','e8eeee','70818c'),('fffbcf','ffcf51','fffef1','cc8623'),('e5a126','f5c854','fff0a7','905516')],
 'map': [('f5fdff','d3edf8','ffffff','78bddb'),('e1e9ed','d2dce1','f1f6f8','9aacb6'),('d9faff','ace6fa','ffffff','148fca'),('b6e3f5','8dcee9','d8f4ff','267ca9')],
 'map_selected': [('fff8cf','ffe397','fffef0','c69129'),('e1e9ed','d2dce1','f1f6f8','9aacb6'),('fffdda','ffeaa5','ffffff','dca72f'),('ecd18a','ffebac','fff7d6','b18221')],
 'row': [('f9fdff','e9f7fe','ffffff','c6e6f4'),('e7eff3','d6e0e5','eff5f8','afc0ca'),('e6fcff','bde9fa','ffffff','5fb8d9'),('c2e4f4','91cce7','eafaff','398ebc')],
 'row_selected': [('fffbdc','ffedaf','fffef3','dcb854'),('e7eff3','d6e0e5','eff5f8','afc0ca'),('fffce4','fff1bc','ffffff','eac54e'),('f1dca1','ffeab0','fffbe1','c8a247')]
}


def buttons(width, height, palette, icon=''):
    result=''
    for index, colors in enumerate(PALETTES[palette]):
        top, bottom, light, edge=colors
        radius=7 if height>26 else 5
        body='<defs><linearGradient id="g%d" x2="0" y2="1"><stop stop-color="#%s"/><stop offset=".49" stop-color="#%s"/><stop offset=".51" stop-color="#%s"/><stop offset="1" stop-color="#%s"/></linearGradient></defs>'%(index,top,top,bottom,bottom)
        body+='<rect x="1" y="2" width="%d" height="%d" rx="%d" fill="#%s"/>'%(width-2,height-3,radius,edge)
        body+='<rect x="1.5" y="1.5" width="%d" height="%d" rx="%d" fill="url(#g%d)" stroke="#%s" stroke-width="1.5"/>'%(width-3,height-4,radius,index,edge)
        body+='<path d="M%d 4H%d" stroke="#%s" stroke-width="1.3" stroke-linecap="round"/>'%(radius+1,width-radius-1,light)
        if palette.startswith('row'):
            for x in [36,122,206,334,430]:body+='<path d="M%d 4v%d" stroke="#77b3d0" stroke-opacity=".25"/>'%(x,height-8)
        elif icon=='map':
            body+='<path d="m8 9 4-2 4 2 4-2v10l-4 2-4-2-4 2Z" fill="#c5f3ff" stroke="#4c97b9" stroke-width=".8"/><path d="M12 8v9m4-8v9" stroke="#66a9c3" stroke-width=".6"/>'
        elif icon=='close':
            body+='<path d="m9 9 8 8m0-8-8 8" stroke="#fff" stroke-width="2.8" stroke-linecap="round"/>'
        elif icon=='entry':body+=trophy(8,2,.59)
        if palette=='selected':body+='<path d="M%d %dl-4-4h8Z" fill="#fff3a7"/>'%(width//2,height-3)
        result+='<g transform="translate(0 %d)">%s</g>'%(index*height,body)
    return result


def entry_art():
    """Keep the retail Pet Home frame and manually plot the four replacement glyphs."""
    spec=json.loads((ART/'entry-handdrawn.json').read_text(encoding='utf-8'))
    template=base64.b64encode((ART/spec['template']).read_bytes()).decode('ascii')
    result='<image width="84" height="156" href="data:image/png;base64,%s"/>'%template
    result+='<defs><clipPath id="entryLetterBed"><path d="M8 5H49V8H77V32H8Z"/></clipPath></defs>'
    for index in range(4):
        disabled=index==1
        ink='#91a6b6' if disabled else '#fffafd'
        shadow='#284356' if disabled else '#695075'
        dx,dy=(.5,.5) if index==3 else (0,0)
        result+='<g transform="translate(0 %s)" clip-path="url(#entryLetterBed)"><g transform="translate(%s %s)" fill="none" stroke-linecap="round" stroke-linejoin="round">'%(index*39,dx,dy)
        # Paint all shadows first, so crossing strokes share one white silhouette.
        for color,extra,offset in ((shadow,5.5,.5),(ink,0,0)):
            result+='<g transform="translate(0 %s)" stroke="%s">'%(offset,color)
            for number,glyph in enumerate(spec['glyphs']):
                # Match the two letter heights on the adjacent player profile button.
                fit='translate(2.6 .1) scale(.92 .765)' if number<2 else 'translate(3.7 2.0) scale(.94 .765)'
                result+='<g transform="%s %s">'%(fit,glyph['transform'])
                # Thicken the main pair inside the existing shadow, preserving the small label.
                ink_gain=2.5 if number<2 and color==ink else 0
                for path,width in glyph['strokes']:
                    result+='<path d="%s" stroke-width="%s"/>'%(path,width+extra+ink_gain)
                result+='</g>'
            result+='</g>'
        result+='</g></g>'
    return result


def medal(kind):
    colors={'gold':('#fff1a5','#ffd050','#e89924','#9d611b'), 'silver':('#f6fdff','#d4eaf2','#99b2ce','#536f92'), 'bronze':('#ffe7c7','#eeb47c','#bd8049','#8a5535')}
    a,b,c,d=colors[kind]
    return '''<path d="m4 12-2 10 5-2 3 4 3-11M18 12l2 10-5-2-3 4-3-11" fill="#207bc3" stroke="#095195" stroke-width=".7"/>
<circle cx="11" cy="10" r="9" fill="%s" stroke="%s" stroke-width="1.2"/>
<circle cx="11" cy="10" r="6.7" fill="%s" stroke="%s" stroke-width=".7"/>
<path d="m11 5 1.6 3.3 3.6.5-2.6 2.6.6 3.6L11 13.3l-3.2 1.7.6-3.6-2.6-2.6 3.6-.5Z" fill="%s" stroke="%s" stroke-width=".6"/>
<path d="M5 6q3-4 7-3" stroke="#fff" stroke-width="1.4" stroke-linecap="round" fill="none"/>
'''%(b,d,c,b,a,d)


def state_icon(kind):
    result='<circle cx="32" cy="32" r="29" fill="url(#bubble)" stroke="#9ee5ff" stroke-width="2"/>'
    if kind=='empty':
        result+='<path d="M14 35h11l4 5h8l4-5h10v13H14Z" fill="#ccecf9" stroke="#4c9bc3" stroke-width="2"/><path d="m14 35 7-13h23l7 13" fill="#eafbff" stroke="#4c9bc3" stroke-width="2"/>'
        result+='<path d="M24 16q8-6 15 0M29 11l-2-5m9 5 2-5" fill="none" stroke="#67aed0" stroke-width="2" stroke-linecap="round"/>'
    elif kind=='error':
        result+='<path d="m32 12 22 37H10Z" fill="url(#gold)" stroke="#c08228" stroke-width="2.5" stroke-linejoin="round"/><path d="M32 25v11" stroke="#8c5a20" stroke-width="4" stroke-linecap="round"/><circle cx="32" cy="42" r="2.4" fill="#8c5a20"/>'
    else:
        result+='<path d="M20 15h24M20 49h24" stroke="#126d9f" stroke-width="4" stroke-linecap="round"/><path d="M22 17v7l8 8-8 8v7h20v-7l-8-8 8-8v-7Z" fill="#e6faff" stroke="#428eb8" stroke-width="1.5"/><path d="M25 20h14l-7 9ZM25 43l7-8 7 8Z" fill="#f5bd3b"/>'
    result+='<circle cx="15" cy="14" r="3.5" fill="#fff" opacity=".9"/>'
    return result


COMPATIBILITY_MODES = [{'name': 'mode_speedrun', 'logical': [32, 32], 'frames': 1, 'anchor': [0, 0], 'source': 'mode_speedrun.svg', 'export': 'exports/mode_speedrun@2x.png', 'purpose': 'speedrun identity icon'}, {'name': 'mode_damage', 'logical': [32, 32], 'frames': 1, 'anchor': [0, 0], 'source': 'mode_damage.svg', 'export': 'exports/mode_damage@2x.png', 'purpose': 'damage identity icon'}, {'name': 'mode_lowtier', 'logical': [32, 32], 'frames': 1, 'anchor': [0, 0], 'source': 'mode_lowtier.svg', 'export': 'exports/mode_lowtier@2x.png', 'purpose': 'lowtier identity icon'}, {'name': 'mode_ranked', 'logical': [32, 32], 'frames': 1, 'anchor': [0, 0], 'source': 'mode_ranked.svg', 'export': 'exports/mode_ranked@2x.png', 'purpose': 'ranked identity icon'}]

def main():
    ART.mkdir(parents=True,exist_ok=True)
    specs=[]
    def add(name,w,h,count,body,purpose):
        (ART/(name+'.svg')).write_text(svg(w,h*count,body),encoding='utf-8',newline='\n')
        specs.append(dict(name=name,logical=[w,h],frames=count,anchor=[0,0],source=name+'.svg',export='exports/'+name+'@2x.png',purpose=purpose))
        if name=='entry':
            specs[-1].update(frame_template='entry-frame-template.png',lettering_box=[8,8,77,32],
                             raised_letter_box=[8,5,49,8])
    add('panel',728,550,1,panel(728,550),'QQTEventPanel background at (36,42); logical canvas only')
    add('finish',450,180,1,panel(450,180,True),'QQTEventFinish at (175,196)')
    for name,w,h,palette,icon,purpose in [
        ('tab',165,32,'blue','','four primary tabs'),('tab_selected',165,32,'selected','','selected primary tab'),
        ('subtab',96,26,'blue','','Today / All-time / Runs'),('subtab_selected',96,26,'selected','','selected secondary tab'),
        ('button',146,28,'blue','','replay selected / publish selected'),('button_wide',180,28,'blue','','replay my best'),
        ('button_small',70,26,'blue','','pagination'),('button_refresh',94,26,'blue','','refresh'),
        ('button_link',239,26,'blue','','selected player run history'),('button_gold',184,36,'gold','','start challenge'),
        ('button_finish',194,32,'blue','','publish / keep daily selection'),
        ('map',180,24,'map','map','map selector'),('map_selected',180,24,'map_selected','map','selected route'),
        ('row',488,21,'row','','six independently rendered text columns'),('row_selected',488,21,'row_selected','','selected leaderboard row'),
        ('close',26,26,'blue','close','close / Esc'),('entry',84,39,'blue','entry','Pet Home style hand-drawn event entrance')]:
        add(name,w,h,4,entry_art() if name=='entry' else buttons(w,h,palette,icon),purpose)
    for name in ('gold','silver','bronze'):add('medal_'+name,22,20,1,'<g transform="translate(2 0) scale(.82)">'+medal(name)+'</g>','leaderboard rank '+name)
    for name in ('empty','error','loading'):add(name,64,64,1,state_icon(name),name+' state artwork')
    specs.extend(COMPATIBILITY_MODES)
    (ART/'sources.json').write_text(json.dumps(dict(schema=1,theme='classic-arena-20261010',layout={'panel': [36, 42, 728, 550], 'finish': [175, 196, 450, 180], 'map_slots': 8},provenance='Original 20261010 c8da280 panel artwork retained except the lobby entry title changed to 赛事汇总 on 20261016 and the shared finish/detail dialog ice card removed for white-text readability on 20261018; current controller and four hidden compatibility icons retained.',components=specs),ensure_ascii=False,indent=2)+'\n',encoding='utf-8',newline='\n')
    print('Authored %d native UI SVG sources'%len(specs))

if __name__=='__main__':main()
