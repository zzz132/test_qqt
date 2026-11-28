"""Layout preview from the shipped widget declarations and recorded API state.

Uses synthetic contest receipts, never a player database or a running client.
This previews geometry and art, not retail engine/mouse/multiplayer acceptance.
"""
import argparse
import importlib.util
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('events_tests', ROOT/'scripts/test-events-ui.py')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


def widgets(case, widget, name):
    if not case.shown.get(name, getattr(widget, 'visible', 1)):
        return None
    result = dict(path=name, rect=widget.rect,
        text=case.text.get(name, getattr(widget, 'caption', '')),
        image=case.images.get(name, getattr(widget, 'bkimage', '')),
        enabled=case.enabled.get(name, True),
        color=case.colors.get(name,getattr(widget, 'drawcolor', (15,68,103,255))),
        font=getattr(widget, 'textsize', 12),
        edge=getattr(widget, 'textEdgeType', 0),
        style=getattr(widget, 'textstyle', 0),
        layer=getattr(widget, 'initlayer', 0), children=[])
    if hasattr(widget, 'children'):
        for child_name, child in vars(widget.children).items():
            if not isinstance(child, type):
                continue
            value = widgets(case, child, name+'.'+child_name)
            if value is not None:
                result['children'].append(value)
    return result


def scene(mode, state='full'):
    case = module.EventsUI()
    case.setUp()
    ns = case.ns
    try:
        ns['qqtEventMaps'] = [(1649,'永冬之巅'), (1627,'迷失森林'), (11,'矿洞'),
            (1648,'机械王国'), (1647,'沙漠遗迹'), (1,'水面')]
        ns['qqtEventOpen']()
        ns['qqtEventTabSelect'](mode)
        if mode != 'ranked' and state != 'loading':
            raw = case.row(rank=0, elapsed=38214, hp=1400, damage=1586300,
                replay='missing', name='海豚')
            case.frame('MYRECORD2','saved',*raw)
            rows = [case.row(rank=i+1, run=('%032x'%(i+1)),
                uin=case.account if i == 0 else 2222222+i,
                name=['海豚','糖一','南阳小盼哥','日落时的海风'][i%4],
                elapsed=45678+i*2300, damage=1500000-i*17000, hp=1400+i*100)
                for i in range(10)]
            if state == 'empty':
                case.frame('MYRECORD2','no_result',*case.row(rank=0,run=''))
                case.commit(rows=[],state='no_result')
            elif state == 'error':
                case.frame('ERR2','verifying',module.texthex('认证榜正在核验，请刷新重试'))
            else:
                case.commit(rows=rows, mine=rows[0])
                case.receipt('MYRANK|%s|%s|%d|1|ranked|45678|1500000|2|cleared'%(mode,'a'*32,ns['qqtEventMap']))
                case.receipt('STATUS|1|30|old|old')
            if state == 'detail':
                case.click('row1');case.click('playerHistory')
                case.frame('TARGETRECORD2',2222223,'saved',*case.row(rank=0,
                    run='b'*32,uin=2222223,name='糖一',elapsed=35000))
            elif state == 'rules':
                case.click('rulesButton')
            elif state == 'finish':
                ns['qqtEventAskPublish']('a'*32,
                    '本次耗时：00:38.214 · 已过 5 关\n录像不完整，优胜候选须等待核验。\n是否更新今天公开展示的成绩？\n历史最佳独立保留。')
        if state in ('live','flushing'):
            ns['qqtEventClose']();case.scene='game'
            case.native_status=(2,640,123456789,2,7 if state=='live' else 0,0)
            case.receipt('BEGIN|%s|damage|1650'%('f'*32))
            if state=='flushing': case.receipt('FLUSH|'+'f'*32)
            ns['qqtEventPump'](250)
        panel = widgets(case, ns['QQTEventPanel'],'UI.qqtEvents')
        trees = [panel] if panel is not None else []
        for cls, path in [('QQTEventFinish','UI.qqtEventFinish'),
                ('QQTEventRecordDetail','UI.qqtEventRecordDetail'),
                ('QQTEventRules','UI.qqtEventRules'),
                ('QQTEventLive','UI.qqtEventLive')]:
            value = widgets(case, ns[cls], path)
            if value is not None:
                trees.append(value)
        return dict(name=mode+'-'+state, widgets=trees)
    finally:
        case.doCleanups()


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args()
    args.output.parent.mkdir(parents=True,exist_ok=True)
    values=[scene(m) for m in ('speedrun','damage','lowtier','ranked')]
    values += [scene('speedrun',s) for s in ('loading','empty','error','detail','finish','rules')]
    values += [scene('damage',s) for s in ('live','flushing')]
    args.output.write_text(json.dumps(dict(evidence='declaration_layout_preview_not_game_screenshot',
        reference=[800,600], scenes=values),ensure_ascii=False,indent=2),encoding='utf-8')
    print('Exported %d synthetic layouts from native widget classes'%len(values))


if __name__=='__main__':
    main()
