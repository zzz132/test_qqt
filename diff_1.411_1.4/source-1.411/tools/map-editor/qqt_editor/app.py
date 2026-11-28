"""Windows desktop UI. No browser, local HTTP service or command prompt."""
import copy
import io
import json
import os
from pathlib import Path
import tkinter as tk
from tkinter import ttk, filedialog, messagebox, simpledialog
import xml.etree.ElementTree as ET
import zipfile
from PIL import Image, ImageDraw, ImageTk
from . import core, assets, integration, __version__

FONT = ('Microsoft YaHei UI', 10)
LAYER_LABELS = {'back':'背景 / 地面', 'mid':'障碍 / 墙体', 'fore':'前景 / 遮挡'}
INFO_LABELS = {'NPCID':'怪物编号', 'NickName':'怪物名称', 'ImageID':'外观编号', 'IsBoss':'首领（0/1）',
    'HP':'血量', 'Defense':'防御', 'Harm':'接触伤害', 'Speed':'移动速度', 'MoveStrategy':'移动策略',
    'BattleStrategy':'战斗策略', 'BornRow':'出生行（从0起）', 'BornCol':'出生列（从0起）', 'View':'视野',
    'BeginRow':'范围起始行','BeginCol':'范围起始列','EndRow':'范围结束行','EndCol':'范围结束列'}
PAGE_SIZE = 12


def integer_input(value, label):
    text = value.strip()
    if not text:
        raise ValueError(label+'不能为空')
    try:
        return int(text)
    except ValueError:
        raise ValueError(label+'需要填写整数，当前值：'+repr(value)) from None


class ScrollPanel(ttk.Frame):
    def __init__(self, parent):
        super().__init__(parent)
        self.canvas=tk.Canvas(self,highlightthickness=0)
        bar=ttk.Scrollbar(self,orient='vertical',command=self.canvas.yview)
        self.canvas.configure(yscrollcommand=bar.set)
        bar.pack(side='right',fill='y')
        self.canvas.pack(side='left',fill='both',expand=True)
        self.inner=ttk.Frame(self.canvas)
        window=self.canvas.create_window((0,0),window=self.inner,anchor='nw')
        self.inner.bind('<Configure>',lambda e:self.canvas.configure(scrollregion=self.canvas.bbox('all')))
        self.canvas.bind('<Configure>',lambda e:self.canvas.itemconfigure(window,width=e.width))
        self.canvas.bind('<MouseWheel>',lambda e:self.canvas.yview_scroll(-int(e.delta/120),'units'))


class Editor(tk.Tk):
    def __init__(self, bundle=None):
        super().__init__()
        self.bundle = bundle or assets.Bundle()
        self.catalog = self.bundle.elements
        self.doc = core.Document()
        self.geometry('%dx%d' % (min(1320,self.winfo_screenwidth()-60),min(840,self.winfo_screenheight()-100)))
        self.minsize(1080, 700)
        self.option_add('*Font', FONT)
        style = ttk.Style(self)
        if 'vista' in style.theme_names():
            style.theme_use('vista')
        style.configure('TButton', padding=(8, 4))
        style.configure('Title.TLabel', font=('Microsoft YaHei UI', 13, 'bold'))
        self.tool, self.layer, self.brush = 'brush', 'back', None
        self.zoom, self.grid = 1.0, tk.BooleanVar(self, value=True)
        self.selected_npc, self.template = None, None
        self.photos, self.map_photos = {}, []
        self.palette_page, self.palette_rows, self.palette_photos = 0, [], []
        self.stroke = None
        self.test_path = None
        self._build()
        self.protocol('WM_DELETE_WINDOW', self.close)
        self.bind('<Control-s>', lambda e:self.save())
        self.bind('<Control-o>', lambda e:self.open())
        self.bind('<Control-z>', lambda e:self.history(False) if not isinstance(self.focus_get(), (tk.Text, ttk.Entry)) else None)
        self.bind('<Control-y>', lambda e:self.history(True) if not isinstance(self.focus_get(), (tk.Text, ttk.Entry)) else None)
        self.refresh_palette()
        self.refresh_templates()
        self.refresh()

    def guard(self, fn):
        try:
            return fn()
        except Exception as e:
            messagebox.showerror('操作未完成', str(e), parent=self)
            return None

    def _build(self):
        menu = tk.Menu(self)
        fm = tk.Menu(menu, tearoff=False)
        for text, cmd in [('新建地图…', self.new), ('打开工程 / 地图…', self.open), ('打开内置示例…', self.example),
                          ('保存工程', self.save), ('另存工程…', lambda:self.save(True)), ('导出地图作品…', self.export)]:
            fm.add_command(label=text, command=cmd)
        fm.add_separator()
        fm.add_command(label='退出', command=self.close)
        menu.add_cascade(label='文件', menu=fm)
        em = tk.Menu(menu, tearoff=False)
        em.add_command(label='撤销  Ctrl+Z', command=lambda:self.history(False))
        em.add_command(label='重做  Ctrl+Y', command=lambda:self.history(True))
        em.add_command(label='清空当前图层（可撤销）',command=self.clear_layer)
        menu.add_cascade(label='编辑', menu=em)
        mm = tk.Menu(menu, tearoff=False)
        mm.add_command(label='导入怪物 XML / DAT…', command=self.import_monsters)
        mm.add_command(label='编辑战场区域 / 通关出口…', command=self.stage_dialog)
        menu.add_cascade(label='关卡', menu=mm)
        tm = tk.Menu(menu, tearoff=False)
        tm.add_command(label='导入独立测试客户端…', command=self.test_dialog)
        tm.add_command(label='恢复最近一次测试地图…', command=self.restore_test)
        menu.add_cascade(label='本机测试', menu=tm)
        menu.add_command(label='使用帮助', command=self.help)
        self.config(menu=menu)

        bar = ttk.Frame(self, padding=(10, 8))
        bar.pack(fill='x')
        ttk.Label(bar, text='QQ堂地图工坊', style='Title.TLabel').pack(side='left', padx=(0, 18))
        for text, cmd in [('新建', self.new), ('打开', self.open), ('保存工程', self.save),
                          ('撤销', lambda:self.history(False)), ('重做', lambda:self.history(True)),
                          ('检查地图', self.check), ('导出作品', self.export), ('本机试跑', self.test_dialog)]:
            ttk.Button(bar, text=text, command=cmd).pack(side='left', padx=2)

        toolbar = ttk.Frame(self, padding=(10, 0, 10, 8))
        toolbar.pack(fill='x')
        self.layer_var = tk.StringVar(self, value=LAYER_LABELS['back'])
        layer_box = ttk.Combobox(toolbar, textvariable=self.layer_var, values=list(LAYER_LABELS.values()), state='readonly', width=17)
        layer_box.pack(side='left', padx=(0, 10))
        layer_box.bind('<<ComboboxSelected>>', lambda e:self.change_layer())
        self.tool_var = tk.StringVar(self, value='brush')
        for key, name in [('brush','画笔'),('fill','填充'),('erase','橡皮'),('pick','吸管'),('sp1','出生A'),('sp2','出生B'),
                          ('itpoints','藏道具点'),('bao','目标点'),('npc','放怪物')]:
            ttk.Radiobutton(toolbar, text=name, value=key, variable=self.tool_var, command=self.change_tool).pack(side='left', padx=2)
        ttk.Checkbutton(toolbar, text='网格', variable=self.grid, command=self.render).pack(side='left', padx=8)
        ttk.Button(toolbar, text='−', width=3, command=lambda:self.set_zoom(self.zoom-.25)).pack(side='left')
        self.zoom_label = ttk.Label(toolbar, text='100%', width=6, anchor='center')
        self.zoom_label.pack(side='left')
        ttk.Button(toolbar, text='+', width=3, command=lambda:self.set_zoom(self.zoom+.25)).pack(side='left')

        panes = ttk.Panedwindow(self, orient='horizontal')
        panes.pack(fill='both', expand=True, padx=10)
        left = ttk.Frame(panes, width=270, padding=(0, 0, 8, 0))
        center = ttk.Frame(panes, width=700)
        right = ttk.Frame(panes, width=315, padding=(8, 0, 0, 0))
        panes.add(left, weight=0)
        panes.add(center, weight=1)
        panes.add(right, weight=0)
        ttk.Label(left, text='素材库', style='Title.TLabel').pack(anchor='w', pady=(0, 6))
        self.kind = tk.StringVar(self, value='地面')
        group = ttk.Frame(left)
        group.pack(fill='x')
        for name in ['地面','墙体','遮挡','全部']:
            ttk.Radiobutton(group, text=name, variable=self.kind, value=name, command=self.refresh_palette).pack(side='left')
        self.theme = tk.StringVar(self, value='全部主题')
        themes = ttk.Combobox(left, textvariable=self.theme, values=['全部主题'] + list(assets.NAMES.values()), state='readonly')
        themes.pack(fill='x', pady=6)
        themes.bind('<<ComboboxSelected>>', lambda e:self.refresh_palette())
        self.search = tk.StringVar(self)
        entry = ttk.Entry(left, textvariable=self.search)
        entry.pack(fill='x')
        self.search.trace_add('write', lambda *_:self.refresh_palette())
        ttk.Label(left, text='按编号搜索；点选地面会自动切到背景层', wraplength=255).pack(anchor='w', pady=6)
        self.palette = ttk.Frame(left)
        self.palette.pack(fill='both', expand=True)
        pager = ttk.Frame(left)
        pager.pack(fill='x', pady=6)
        ttk.Button(pager, text='上一页', command=lambda:self.page(-1)).pack(side='left')
        self.page_label = ttk.Label(pager, anchor='center')
        self.page_label.pack(side='left', fill='x', expand=True)
        ttk.Button(pager, text='下一页', command=lambda:self.page(1)).pack(side='right')
        self.element_detail = ttk.Label(left, text='选择素材后，在地图上单击或拖动绘制。', wraplength=255)
        self.element_detail.pack(fill='x', pady=(2, 10))

        caption=ttk.Frame(center)
        caption.pack(fill='x')
        caption.columnconfigure(0,weight=1)
        self.map_caption = ttk.Label(caption, text='', padding=5)
        self.map_caption.grid(row=0,column=0,sticky='ew')
        self.mode_var=tk.StringVar(self,value='1 普通')
        modes=ttk.Combobox(caption,textvariable=self.mode_var,values=['%d %s'%(k,v) for k,v in core.MODE_NAMES.items()],state='readonly',width=12)
        modes.grid(row=0,column=3,padx=4,sticky='e')
        modes.bind('<<ComboboxSelected>>',lambda e:self.change_mode())
        self.capacity_var=tk.StringVar(self,value=str(self.doc.map['maxp']))
        capacity=ttk.Combobox(caption,textvariable=self.capacity_var,values=('1','2','3','4'),state='readonly',width=2)
        capacity.grid(row=0,column=2,padx=4,sticky='e')
        capacity.bind('<<ComboboxSelected>>',lambda e:self.change_capacity())
        ttk.Label(caption,text='人数（最多4）').grid(row=0,column=1,sticky='e')
        frame = ttk.Frame(center)
        frame.pack(fill='both', expand=True)
        frame.rowconfigure(0, weight=1)
        frame.columnconfigure(0, weight=1)
        self.canvas = tk.Canvas(frame, bg='#e5e9ed', highlightthickness=1, highlightbackground='#a9b6c3')
        self.canvas.grid(row=0, column=0, sticky='nsew')
        ybar = ttk.Scrollbar(frame, orient='vertical', command=self.canvas.yview)
        xbar = ttk.Scrollbar(frame, orient='horizontal', command=self.canvas.xview)
        ybar.grid(row=0, column=1, sticky='ns')
        xbar.grid(row=1, column=0, sticky='ew')
        self.canvas.configure(yscrollcommand=ybar.set, xscrollcommand=xbar.set)
        self.canvas.bind('<Button-1>', self.press)
        self.canvas.bind('<B1-Motion>', self.drag)
        self.canvas.bind('<ButtonRelease-1>', lambda e:setattr(self, 'stroke', None))
        self.canvas.bind('<Button-3>', self.right_click)
        self.canvas.bind('<Button-2>', lambda e:self.canvas.scan_mark(e.x, e.y))
        self.canvas.bind('<B2-Motion>', lambda e:self.canvas.scan_dragto(e.x, e.y, gain=1))
        self.canvas.bind('<MouseWheel>', lambda e:self.canvas.yview_scroll(-int(e.delta/120), 'units'))
        self.canvas.bind('<Control-MouseWheel>', lambda e:(self.set_zoom(self.zoom+(.25 if e.delta>0 else -.25)), 'break')[-1])
        ttk.Label(center, text='左键绘制 · 右键擦除 / 删除选中怪物 · 中键拖动画布 · Ctrl+滚轮缩放', padding=6).pack(fill='x')

        self.tabs = ttk.Notebook(right)
        self.tabs.pack(fill='both', expand=True)
        monster_scroll = ScrollPanel(self.tabs)
        monsters = monster_scroll.inner
        points = ttk.Frame(self.tabs, padding=6)
        self.report_tab = ttk.Frame(self.tabs, padding=6)
        self.tabs.add(monster_scroll, text='怪物')
        self.tabs.add(points, text='出生 / 道具')
        self.tabs.add(self.report_tab, text='地图检查')
        self._monster_panel(monsters)
        ttk.Label(points, text='出生点与道具', style='Title.TLabel').pack(anchor='w', pady=8)
        ttk.Label(points, text='地图最多4名玩家。出生A/B是两组候选坐标，每组最多4个，单人探险通常使用A组。可炸墙体会自动生成藏道具点。', wraplength=275).pack(anchor='w')
        ttk.Button(points,text='旧地图适配4人（可撤销）',command=self.adapt_four_players).pack(fill='x',pady=(6,0))
        form = ttk.Frame(points)
        form.pack(fill='x', pady=12)
        self.item_id, self.item_weight = tk.StringVar(self, value='51'), tk.StringVar(self, value='1.0')
        self.item_min, self.item_max = tk.StringVar(self, value='1'), tk.StringVar(self, value='3')
        for i, (label, variable) in enumerate([('道具原生编号', self.item_id), ('最少数量',self.item_min), ('最多数量',self.item_max), ('生成概率（0–1）', self.item_weight)]):
            ttk.Label(form, text=label).grid(row=i, column=0, sticky='w', pady=4)
            ttk.Entry(form, textvariable=variable, width=16).grid(row=i, column=1, padx=8)
        ttk.Button(points, text='添加掉落规则', command=self.add_drop_rule).pack(fill='x')
        self.drop_list=tk.Listbox(points,height=4,exportselection=False)
        self.drop_list.pack(fill='x',pady=6)
        ttk.Button(points,text='删除选中规则',command=self.delete_drop_rule).pack(fill='x')
        self.spawn_text = tk.Text(points, height=14, width=28, wrap='word', state='disabled')
        self.spawn_text.pack(fill='both', expand=True)
        ttk.Button(points, text='战场区域 / 通关出口…', command=self.stage_dialog).pack(fill='x', pady=10)
        self.report = tk.Text(self.report_tab, wrap='word', width=28, state='disabled')
        self.report.pack(fill='both', expand=True)
        ttk.Button(self.report_tab, text='重新检查', command=self.check).pack(fill='x', pady=6)
        self.status = tk.StringVar(self, value='就绪')
        ttk.Label(self, textvariable=self.status, relief='sunken', anchor='w', padding=(10, 5)).pack(fill='x', pady=(6, 0))

    def _monster_panel(self, frame):
        ttk.Label(frame, text='怪物模板库（含原有技能）').pack(anchor='w')
        self.npc_search = tk.StringVar(self)
        ttk.Entry(frame, textvariable=self.npc_search).pack(fill='x', pady=4)
        self.npc_search.trace_add('write', lambda *_:self.refresh_templates())
        self.template_list = tk.Listbox(frame, height=5, exportselection=False)
        self.template_list.pack(fill='x')
        self.template_list.bind('<<ListboxSelect>>', self.select_template)
        ttk.Button(frame, text='选模板后，点地图放置怪物', command=self.use_template).pack(fill='x', pady=4)
        actions = ttk.Frame(frame)
        actions.pack(fill='x')
        ttk.Button(actions, text='导入 XML / DAT', command=self.import_monsters).pack(side='left', expand=True, fill='x')
        ttk.Button(actions, text='删除怪物', command=self.remove_npc).pack(side='left', expand=True, fill='x', padx=(4, 0))
        ttk.Label(frame, text='当前地图的怪物').pack(anchor='w', pady=(8, 3))
        self.npc_list = tk.Listbox(frame, height=4, exportselection=False)
        self.npc_list.pack(fill='x')
        self.npc_list.bind('<<ListboxSelect>>', self.select_npc)
        self.npc_preview = tk.Canvas(frame, height=85, bg='#e5e9ed', highlightthickness=0)
        self.npc_preview.pack(fill='x', pady=4)
        form = ttk.Frame(frame)
        form.pack(fill='x')
        self.npc_fields = {}
        # Common properties stay visible; IDs and native strategies live in the advanced dialog.
        for i, key in enumerate(('NickName','HP','Defense','Harm','Speed','BornRow','BornCol')):
            ttk.Label(form, text=INFO_LABELS[key]).grid(row=i, column=0, sticky='w', pady=1)
            var = tk.StringVar(self)
            self.npc_fields[key] = var
            ttk.Entry(form, textvariable=var, width=16).grid(row=i, column=1, sticky='ew', padx=(8, 0))
        form.columnconfigure(1, weight=1)
        ttk.Button(frame, text='应用怪物属性', command=self.apply_npc).pack(fill='x', pady=6)
        ttk.Button(frame, text='高级属性 / 活动范围 / 技能…', command=self.advanced_npc).pack(fill='x')

    def refresh_palette(self):
        query = self.search.get().strip().lower()
        kind = self.kind.get()
        theme = self.theme.get()
        rows = []
        for elem, info in sorted(self.catalog.items()):
            ground = all(a == 3855 for a in info['grid_attr'])
            hide = bool(info['can_hide'])
            if kind == '地面' and not ground or kind == '墙体' and (ground or hide) or kind == '遮挡' and not hide:
                continue
            if theme != '全部主题' and assets.NAMES.get(info['theme']) != theme:
                continue
            if query and query not in str(elem):
                continue
            rows.append(elem)
        self.palette_rows, self.palette_page = rows, 0
        self.draw_palette()

    def page(self, delta):
        self.palette_page = max(0, min((max(1, len(self.palette_rows))-1)//PAGE_SIZE, self.palette_page+delta))
        self.draw_palette()

    def draw_palette(self):
        for child in self.palette.winfo_children():
            child.destroy()
        self.palette_photos = []
        rows = self.palette_rows[self.palette_page*PAGE_SIZE:(self.palette_page+1)*PAGE_SIZE]
        for i, elem in enumerate(rows):
            info = self.catalog[elem]
            image = self.bundle.image(elem=elem)
            thumb = Image.new('RGBA', (54, 50), '#f3f5f7')
            if image:
                image = image.copy()
                image.thumbnail((50, 46), Image.Resampling.NEAREST)
                thumb.alpha_composite(image, ((54-image.width)//2, (50-image.height)//2))
            photo = ImageTk.PhotoImage(thumb, master=self)
            self.palette_photos.append(photo)
            button = ttk.Button(self.palette, text=str(elem), image=photo, compound='top', width=7,
                                command=lambda e=elem:self.pick(e))
            button.grid(row=i//4, column=i%4, padx=1, pady=3)
            if not info['available'] or info.get('required_mode',self.doc.map['mode'])!=self.doc.map['mode']:
                button.state(['disabled'])
                button.bind('<Enter>',lambda event:self.status.set('灰色的基地素材需要先在画布上方选择包子玩法，并设置两个目标点。'))
        if not rows:
            ttk.Label(self.palette, text='没有匹配素材\n请换主题或清空搜索').grid(padx=10, pady=25)
        self.page_label.config(text='%d/%d · %d种' % (self.palette_page+1, max(1,(len(self.palette_rows)+PAGE_SIZE-1)//PAGE_SIZE),len(self.palette_rows)))

    def pick(self, elem):
        self.brush = elem
        info = self.catalog[elem]
        ground = all(a == 3855 for a in info['grid_attr'])
        self.layer = 'back' if ground else 'fore' if info['can_hide'] else 'mid'
        self.layer_var.set(LAYER_LABELS[self.layer])
        self.tool_var.set('brush')
        self.change_tool()
        self.element_detail.config(text='编号 %d · %s\n占地 %d×%d 格 · %s\n已切到%s' %
            (elem, assets.NAMES.get(info['theme'], info['theme']), *info['size'],
             '可炸毁（%d次）'%info['life'] if info['life']>0 else '不可炸毁', LAYER_LABELS[self.layer]))
        self.status.set('已选元素 %d；在地图上绘制' % elem)

    def change_mode(self):
        mode=int(self.mode_var.get().split()[0])
        if self.doc.level is not None and core.roster(self.doc.level) and mode!=12:
            self.mode_var.set('%d %s'%(self.doc.map['mode'],core.MODE_NAMES[self.doc.map['mode']]))
            messagebox.showerror('已有怪物配置','含怪物的地图使用探险玩法；制作其它玩法请新建地图。',parent=self)
            return
        self.doc.checkpoint()
        self.doc.map['mode']=mode
        if mode!=12:
            self.doc.level=None
        self.refresh_palette()
        self.refresh()

    def change_layer(self):
        self.layer = next(k for k,v in LAYER_LABELS.items() if v == self.layer_var.get())

    def change_capacity(self):
        def action():
            value=integer_input(self.capacity_var.get(),'玩家人数')
            if not 1<=value<=core.MAX_PLAYERS:
                self.capacity_var.set(str(self.doc.map['maxp']))
                raise ValueError('玩家人数只能为1–4名')
            self.doc.checkpoint()
            self.doc.map['maxp']=value
            self.refresh()
        self.guard(action)

    def adapt_four_players(self):
        self.doc.checkpoint()
        removed=sum(max(0,len(self.doc.map[key])-core.MAX_PLAYERS) for key in ('sp1','sp2'))
        self.doc.map['maxp']=core.MAX_PLAYERS
        for key in ('sp1','sp2'):
            self.doc.map[key]=self.doc.map[key][:core.MAX_PLAYERS]
        self.refresh()
        self.status.set('已适配4人，保留每组前4个出生点；移除%d个多余点，可撤销恢复'%removed)

    def change_tool(self):
        self.tool = self.tool_var.get()
        self.canvas.config(cursor='crosshair' if self.tool != 'pick' else 'hand2')

    def set_zoom(self, value):
        self.zoom = min(2.5, max(.5, value))
        self.zoom_label.config(text='%d%%' % (self.zoom*100))
        self.render()

    def refresh(self):
        self.title(('* ' if self.doc.dirty else '') + self.doc.title + ' — QQ堂地图工坊 '+__version__)
        m = self.doc.map
        self.capacity_var.set(str(m['maxp']))
        self.mode_var.set('%d %s'%(m['mode'],core.MODE_NAMES.get(m['mode'],'未知')))
        if getattr(self,'palette_mode',None)!=m['mode']:
            self.draw_palette()
            self.palette_mode=m['mode']
        self.map_caption.config(text='%s    %d×%d 格    怪物 %d只' % (self.doc.title, m['W'],m['H'],len(core.roster(self.doc.level))))
        self.refresh_npcs()
        text = '人数上限：%d（最多4名）\n\n出生A：%s\n\n出生B：%s\n\n藏道具点：%s\n\n模式目标点：%s\n\n掉落规则：%d 项' % (
            m['maxp'],m['sp1'], m['sp2'], m['itpoints'], m['bao'], len(m['items']))
        self.set_text(self.spawn_text, text)
        self.drop_list.delete(0,'end')
        for item,minimum,maximum,probability in m['items']:
            self.drop_list.insert('end','ID%d · %d–%d个 · %.0f%%'%(item,minimum,maximum,probability*100))
        self.render()

    @staticmethod
    def set_text(widget, value):
        widget.config(state='normal')
        widget.delete('1.0', 'end')
        widget.insert('1.0', value)
        widget.config(state='disabled')

    def render(self):
        self.canvas.delete('all')
        self.map_photos = []
        m, size, pad = self.doc.map, 40*self.zoom, 40*self.zoom
        for layer in core.LAYERS:
            for r, row in enumerate(m[layer]):
                for c, elem in enumerate(row):
                    if elem <= 0:
                        continue
                    info = self.catalog.get(elem)
                    image = self.bundle.image(elem=elem)
                    if image is None or info is None:
                        self.canvas.create_rectangle(pad+c*size,pad+r*size,pad+(c+1)*size,pad+(r+1)*size,fill='#ffd1ca',outline='#c12e1c')
                        self.canvas.create_text(pad+(c+.5)*size,pad+(r+.5)*size,text=str(elem),fill='#8b160b')
                        continue
                    key = (elem,self.zoom)
                    if key not in self.photos:
                        scaled = image.resize((max(1,round(image.width*self.zoom)),max(1,round(image.height*self.zoom))),Image.Resampling.NEAREST)
                        self.photos[key] = ImageTk.PhotoImage(scaled, master=self)
                    photo = self.photos[key]
                    # Native editor Draw2 uses grid origin minus the element's offset.
                    x,y = pad+(c*40-info['offset'][0])*self.zoom, pad+(r*40-info['offset'][1])*self.zoom
                    self.canvas.create_image(x,y,image=photo,anchor='nw')
        if self.grid.get():
            for c in range(m['W']+1):
                self.canvas.create_line(pad+c*size,pad,pad+c*size,pad+m['H']*size,fill='#acb9c4',stipple='gray50')
            for r in range(m['H']+1):
                self.canvas.create_line(pad,pad+r*size,pad+m['W']*size,pad+r*size,fill='#acb9c4',stipple='gray50')
        for key, color, label in [('sp1','#005ba9','A'),('sp2','#147042','B'),('itpoints','#6a3696','I'),('bao','#8d5a00','G')]:
            for index,(r,c) in enumerate(m.get(key,[]),1):
                self.mark(r,c,label+str(index) if key in ('sp1','sp2') else label,color,size,pad)
        for i,npc in enumerate(core.roster(self.doc.level)):
            info = npc.find('NPCInfo')
            try:
                r,c = int(info.get('BornRow')),int(info.get('BornCol'))
            except (ValueError,TypeError):
                continue
            self.mark(r,c,'M%d'%(i+1),'#b32c20',size,pad)
            if self.selected_npc == i:
                self.canvas.create_rectangle(pad+c*size,pad+r*size,pad+(c+1)*size,pad+(r+1)*size,outline='#9b160c',width=4)
        if self.doc.level is not None:
            node = self.doc.level.find('map')
            try:
                self.mark(int(node.get('LevelRow')),int(node.get('LevelCol')),'出口','#005d64',size,pad)
            except (ValueError, TypeError):
                pass
        self.canvas.configure(scrollregion=(0,0,(m['W']+2)*size,(m['H']+2)*size))

    def mark(self,r,c,text,color,size,pad):
        x,y = pad+c*size,pad+r*size
        self.canvas.create_rectangle(x+2,y+2,x+size-2,y+size-2,outline=color,width=2)
        self.canvas.create_text(x+size/2,y+size/2,text=text,fill=color,font=('Microsoft YaHei UI',max(8,int(9*self.zoom)),'bold'))

    def cell(self,event):
        size = 40*self.zoom
        c = int(self.canvas.canvasx(event.x)//size)-1
        r = int(self.canvas.canvasy(event.y)//size)-1
        return (r,c) if 0<=r<self.doc.map['H'] and 0<=c<self.doc.map['W'] else None

    def press(self,event):
        pos = self.cell(event)
        if pos is None:
            return
        self.doc.checkpoint()
        self.stroke = None
        self.guard(lambda:self.paint(*pos))

    def drag(self,event):
        pos = self.cell(event)
        if pos is not None and pos != self.stroke and self.tool in ('brush','erase'):
            self.guard(lambda:self.paint(*pos))

    def paint(self,r,c):
        m = self.doc.map
        self.stroke = r,c
        if self.tool == 'brush':
            if self.brush is None:
                self.status.set('请先从左侧素材库选择地面或墙体')
                return
            if self.brush in core.BUN_BASES:
                if m['mode']!=3:
                    raise ValueError('包子基地只能放在包子玩法中')
                if self.brush==8014 and [r,c] not in m['bao']:
                    raise ValueError('中立基地外观需要放在已设置的模式目标点上')
                if self.brush==8010 and not m['bao']:
                    raise ValueError('请先放置蓝色基地8009，再放置红色基地8010')
                if self.brush in (8009,8010):
                    target=0 if self.brush==8009 else 1
                    if len(m['bao'])>target:
                        oldr,oldc=m['bao'][target]
                        if 0<=oldr<m['H'] and 0<=oldc<m['W'] and m['fore'][oldr][oldc] in core.BUN_BASES:
                            core.erase(m,self.catalog,'fore',oldr,oldc)
                        m['bao'][target]=[r,c]
                    else:m['bao'].append([r,c])
            core.place(m,self.catalog,self.layer,r,c,self.brush)
        elif self.tool == 'fill':
            if self.brush is None:
                raise ValueError('请先选择地面或墙体素材')
            core.flood_fill(m,self.catalog,self.layer,r,c,self.brush)
        elif self.tool == 'erase':
            core.erase(m,self.catalog,self.layer,r,c)
        elif self.tool == 'pick':
            elem = abs(m[self.layer][r][c])
            if elem in self.catalog:
                self.pick(elem)
            return
        elif self.tool in ('sp1','sp2','itpoints','bao'):
            value = [r,c]
            points = m[self.tool]
            if self.tool in ('sp1','sp2') and value not in points and len(points)>=core.MAX_PLAYERS:
                raise ValueError('每组最多4个出生点；请先右键移除旧点，再放置新点')
            points.remove(value) if value in points else points.append(value)
        elif self.tool == 'npc':
            if self.template is None:
                for i,npc in enumerate(core.roster(self.doc.level)):
                    info=npc.find('NPCInfo')
                    if [int(info.get('BornRow')),int(info.get('BornCol'))] == [r,c]:
                        self.selected_npc=i
                        self.refresh_npcs()
                        self.load_npc_fields()
                        self.render()
                        return
                raise ValueError('请先在怪物模板库选一只怪物')
            if self.doc.level is None:
                self.doc.level=core.new_level(m['W'],m['H'])
                m['mode']=12
            node=ET.fromstring(self.template['xml'])
            node.find('NPCInfo').set('BornRow',str(r))
            node.find('NPCInfo').set('BornCol',str(c))
            bounds=node.find('NPCBounds')
            for k,v in zip(('BeginRow','BeginCol','EndRow','EndCol'),(0,0,m['H']-1,m['W']-1)):
                bounds.set(k,str(v))
            self.doc.level.find('map/NPCs').append(node)
            self.selected_npc=len(core.roster(self.doc.level))-1
        self.refresh()
        if self.tool == 'npc':
            self.load_npc_fields()

    def right_click(self,event):
        pos=self.cell(event)
        if pos is None:
            return
        self.doc.checkpoint()
        def action():
            r,c=pos
            if self.tool=='npc':
                for i,node in enumerate(core.roster(self.doc.level)):
                    info=node.find('NPCInfo')
                    if [int(info.get('BornRow')),int(info.get('BornCol'))]==[r,c]:
                        self.doc.level.find('map/NPCs').remove(node)
                        self.selected_npc=None
                        break
            elif self.tool in ('sp1','sp2','itpoints','bao'):
                self.doc.map[self.tool]=[p for p in self.doc.map[self.tool] if p!=[r,c]]
            else:
                core.erase(self.doc.map,self.catalog,self.layer,r,c)
            self.refresh()
        self.guard(action)

    def history(self,redo):
        self.doc.redo() if redo else self.doc.undo()
        self.selected_npc=None
        self.refresh()

    def clear_layer(self):
        self.doc.checkpoint()
        self.doc.map[self.layer]=[[0]*self.doc.map['W'] for _ in range(self.doc.map['H'])]
        if self.layer=='mid':
            core.rebuild_item_points(self.doc.map,self.catalog)
        self.refresh()

    def add_drop_rule(self):
        def action():
            item,minimum,maximum,probability=int(self.item_id.get()),int(self.item_min.get()),int(self.item_max.get()),float(self.item_weight.get())
            if item<=0 or not 0<=minimum<=maximum<=32767 or not 0<=probability<=1:
                raise ValueError('道具ID须大于0，0≤最少≤最多≤32767，概率须在0–1之间')
            self.doc.checkpoint()
            self.doc.map['items'].append([item,minimum,maximum,probability])
            self.refresh()
        self.guard(action)

    def delete_drop_rule(self):
        selected=self.drop_list.curselection()
        if selected:
            self.doc.checkpoint()
            del self.doc.map['items'][selected[0]]
            self.refresh()

    def may_replace(self):
        if not self.doc.dirty:
            return True
        answer=messagebox.askyesnocancel('保存工程','当前作品有未保存的修改，先保存吗？',parent=self)
        if answer is None:
            return False
        if answer:
            return bool(self.save())
        return True

    def close(self):
        if self.may_replace():
            self.destroy()

    def new(self):
        if not self.may_replace():
            return
        dialog=tk.Toplevel(self)
        dialog.title('新建地图')
        dialog.transient(self)
        dialog.grab_set()
        variables={}
        for i,(key,label,value) in enumerate([('title','作品名称','我的地图'),('w','宽（格）','15'),('h','高（格）','13')]):
            ttk.Label(dialog,text=label).grid(row=i,column=0,padx=12,pady=8,sticky='w')
            variables[key]=tk.StringVar(dialog,value=value)
            ttk.Entry(dialog,textvariable=variables[key],width=24).grid(row=i,column=1,padx=12,pady=8)
        ttk.Label(dialog,text='探险第一关本机试跑使用40×17格。新建为空白，\n从“地面”分类选择素材后绘制背景。').grid(row=3,column=0,columnspan=2,padx=12,pady=8)
        def create():
            def action():
                m=core.new_map(int(variables['w'].get()),int(variables['h'].get()))
                self.doc=core.Document(m,title=variables['title'].get().strip() or '我的地图')
                self.selected_npc=None
                self.refresh()
                dialog.destroy()
            self.guard(action)
        ttk.Button(dialog,text='创建',command=create).grid(row=4,column=1,sticky='e',padx=12,pady=12)

    def open(self):
        if not self.may_replace():
            return
        path=filedialog.askopenfilename(parent=self,title='打开工程或原版地图',filetypes=[('地图工程与地图','*.qqmap *.map'),('地图工程','*.qqmap'),('QQ堂地图','*.map')])
        if path:
            def action():
                self.doc=core.Document.open(path)
                self.selected_npc=None
                self.refresh()
            self.guard(action)

    def save(self,as_new=False):
        path=self.doc.path if not as_new else None
        if not path:
            path=filedialog.asksaveasfilename(parent=self,title='保存地图工程（含怪物和技能）',initialfile=self.doc.title+'.qqmap',defaultextension='.qqmap',filetypes=[('QQ堂地图工程','*.qqmap')])
        if not path:
            return False
        def action():
            self.doc.save(path)
            self.refresh()
            self.status.set('工程已保存：'+str(path))
            return True
        return self.guard(action)

    def example(self):
        if not self.may_replace():
            return
        dialog=tk.Toplevel(self)
        dialog.title('打开内置示例')
        dialog.transient(self)
        listing=tk.Listbox(dialog,width=48,height=18,exportselection=False)
        listing.pack(padx=12,pady=12)
        for item in self.bundle.maps:
            listing.insert('end','%s · %s · %d×%d'%(item['name'],core.MODE_NAMES.get(item.get('mode',0),''),item['width'],item['height']))
        def choose():
            if not listing.curselection():
                return
            item=self.bundle.maps[listing.curselection()[0]]
            m=core.decode_map(self.bundle.archive.read('maps/'+item['name']))
            self.doc=core.Document(m,title=item['name'].removesuffix('.map'))
            self.selected_npc=None
            self.refresh()
            dialog.destroy()
        ttk.Button(dialog,text='打开此地图',command=choose).pack(pady=(0,12))
        listing.bind('<Double-Button-1>',lambda e:choose())

    def refresh_templates(self):
        query=self.npc_search.get().strip().lower()
        self.filtered_templates=[t for t in self.bundle.templates if not query or query in ('%s %s %s'%(t['name'],t['id'],t['source'])).lower()]
        self.template_list.delete(0,'end')
        for t in self.filtered_templates:
            self.template_list.insert('end','%s%s [%d] HP%d'%('首领 ' if t['boss'] else '',t['name'],t['id'],t['hp']))

    def select_template(self,event=None):
        sel=self.template_list.curselection()
        if sel:
            self.template=self.filtered_templates[sel[0]]
            self.show_npc_image(self.template['image'])

    def use_template(self):
        if self.template is None:
            messagebox.showinfo('选择怪物','先在上面的模板库选一只怪物。',parent=self)
            return
        self.tool_var.set('npc')
        self.change_tool()
        self.status.set('点地图放置：'+self.template['name']+'；原技能将随模板保留')

    def refresh_npcs(self):
        self.npc_list.delete(0,'end')
        for i,node in enumerate(core.roster(self.doc.level)):
            info=node.find('NPCInfo')
            self.npc_list.insert('end','%d. %s  HP%s'%(i+1,info.get('NickName','?'),info.get('HP','?')))
        if self.selected_npc is not None and self.selected_npc<len(core.roster(self.doc.level)):
            self.npc_list.selection_set(self.selected_npc)

    def select_npc(self,event=None):
        sel=self.npc_list.curselection()
        if sel:
            self.selected_npc=sel[0]
            self.template=None
            self.load_npc_fields()
            self.render()

    def load_npc_fields(self):
        node=self.current_npc()
        if node is None:
            return
        info=node.find('NPCInfo')
        for key,var in self.npc_fields.items():
            var.set(info.get(key,''))
        self.show_npc_image(info.get('ImageID'))

    def current_npc(self):
        nodes=core.roster(self.doc.level)
        return nodes[self.selected_npc] if self.selected_npc is not None and self.selected_npc<len(nodes) else None

    def show_npc_image(self,image_id):
        self.npc_preview.delete('all')
        image=self.bundle.image(npc=image_id)
        if image is not None:
            image=image.copy()
            box=image.getbbox()
            if box:
                image=image.crop(box)
            image.thumbnail((150,80),Image.Resampling.NEAREST)
            self.npc_photo=ImageTk.PhotoImage(image,master=self)
            self.npc_preview.create_image(135,42,image=self.npc_photo)
        else:
            self.npc_preview.create_text(135,42,text='外观 %s（无预览）'%image_id)

    def apply_npc(self):
        node=self.current_npc()
        if node is None:
            return
        def action():
            values={key:var.get().strip() for key,var in self.npc_fields.items()}
            for key,value in values.items():
                if key!='NickName':
                    integer_input(value,INFO_LABELS.get(key,key))
            self.doc.checkpoint()
            node.find('NPCInfo').attrib.update(values)
            self.refresh()
            self.status.set('怪物属性已应用；导出前会检查范围和出生位置')
        self.guard(action)

    def remove_npc(self):
        node=self.current_npc()
        if node is not None:
            self.doc.checkpoint()
            self.doc.level.find('map/NPCs').remove(node)
            self.selected_npc=None
            self.refresh()

    def import_monsters(self):
        path=filedialog.askopenfilename(parent=self,title='导入关卡怪物（保留技能、战场和出口）',filetypes=[('怪物 XML / DAT','*.xml *.dat')])
        if not path:
            return
        def action():
            level=core.decode_level(Path(path).read_bytes())
            self.doc.checkpoint()
            self.doc.level=level
            self.doc.map['mode']=12
            self.selected_npc=None
            self.refresh()
            self.status.set('已导入%d只怪物；原技能、范围、出口均已保留。请检查地图尺寸是否一致。'%len(core.roster(level)))
        self.guard(action)

    def advanced_npc(self):
        node=self.current_npc()
        if node is None:
            messagebox.showinfo('选择怪物','先选择当前地图中的一只怪物。',parent=self)
            return
        dialog=tk.Toplevel(self)
        dialog.title('怪物高级属性 / 范围 / 技能')
        dialog.geometry('620x650')
        tabs=ttk.Notebook(dialog)
        tabs.pack(fill='both',expand=True,padx=12,pady=12)
        props=ttk.Frame(tabs,padding=10)
        skilltab=ttk.Frame(tabs,padding=10)
        tabs.add(props,text='高级属性与活动范围')
        tabs.add(skilltab,text='技能配置')
        variables=[]
        for group,keys in [('NPCInfo',('NPCID','ImageID','IsBoss','MoveStrategy','BattleStrategy','View')),
                            ('NPCBounds',('BeginRow','BeginCol','EndRow','EndCol'))]:
            for key in keys:
                i=len(variables)
                label=INFO_LABELS.get(key,key)
                ttk.Label(props,text=label).grid(row=i,column=0,sticky='w',pady=5)
                variable=tk.StringVar(dialog,value=node.find(group).get(key,''))
                variables.append((group,key,variable))
                ttk.Entry(props,textvariable=variable,width=24).grid(row=i,column=1,padx=12)
        ttk.Label(skilltab,text='保留原版技能全部字段。每个 Skills 节点代表一个技能；\n可从模板复制。错误的编号或触发参数可能使技能失效。',wraplength=560).pack(anchor='w',pady=(0,8))
        text=tk.Text(skilltab,wrap='none',height=20)
        text.pack(fill='both',expand=True)
        skills=node.find('NPCSkillInfo')
        text.insert('1.0',ET.tostring(skills,encoding='unicode') if skills is not None else '<NPCSkillInfo SkillNums="0" />')
        def apply():
            def action():
                raw=text.get('1.0','end').strip()
                if '<!DOCTYPE' in raw.upper() or '<!ENTITY' in raw.upper() or len(raw)>65536:
                    raise ValueError('技能 XML 不合法或过大')
                parsed=ET.fromstring(raw)
                if parsed.tag!='NPCSkillInfo' or len(parsed)>64:
                    raise ValueError('需要 NPCSkillInfo 节点，技能最多64个')
                core.validate_skill_numbers(parsed)
                values=[(group,key,str(integer_input(var.get(),INFO_LABELS.get(key,key))))
                        for group,key,var in variables]
                self.doc.checkpoint()
                for group,key,value in values:
                    node.find(group).set(key,value)
                if skills is not None:
                    node.remove(skills)
                node.append(parsed)
                self.refresh()
                dialog.destroy()
            self.guard(action)
        ttk.Button(dialog,text='应用并关闭',command=apply).pack(pady=(0,12))

    def stage_dialog(self):
        m=self.doc.map
        if self.doc.level is None:
            self.doc.checkpoint()
            self.doc.level=core.new_level(m['W'],m['H'])
            self.doc.map['mode']=12
        node=self.doc.level.find('map')
        dialog=tk.Toplevel(self)
        dialog.title('通关出口与战场区域')
        variables={}
        for i,(key,label) in enumerate([('ContinueID','路线编号'),('NextMapIndex','下一关（单关填0）'),('LevelRow','出口行（从0起）'),('LevelCol','出口列（从0起）')]):
            ttk.Label(dialog,text=label).grid(row=i,column=0,padx=12,pady=7,sticky='w')
            variables[key]=tk.StringVar(dialog,value=node.get(key,'0'))
            ttk.Entry(dialog,textvariable=variables[key]).grid(row=i,column=1,padx=12)
        ttk.Label(dialog,text='战场区域：每行填 x,y,宽,高（单位：格）').grid(row=4,column=0,columnspan=2,padx=12,pady=(10,4))
        text=tk.Text(dialog,height=8,width=45)
        text.grid(row=5,column=0,columnspan=2,padx=12)
        fields=node.find('BattleFields')
        for field in fields if fields is not None else []:
            text.insert('end',','.join(field.get(k,'0') for k in ('ox','oy','w','h'))+'\n')
        def apply():
            def action():
                values={k:str(int(v.get())) for k,v in variables.items()}
                regions=[]
                for line in text.get('1.0','end').splitlines():
                    if not line.strip():
                        continue
                    region=[int(v.strip()) for v in line.replace('，',',').split(',')]
                    if len(region)!=4:
                        raise ValueError('每行需要4个数字：x,y,宽,高')
                    regions.append(region)
                if not regions or len(regions)>64:
                    raise ValueError('战场区域需要1–64个')
                self.doc.checkpoint()
                node.attrib.update(values)
                if fields is not None:
                    node.remove(fields)
                replacement=ET.SubElement(node,'BattleFields',BattleNum=str(len(regions)))
                for i,region in enumerate(regions,1):
                    ET.SubElement(replacement,'Field%d'%i,**dict(zip(('ox','oy','w','h'),map(str,region))))
                self.refresh()
                dialog.destroy()
            self.guard(action)
        ttk.Button(dialog,text='应用',command=apply).grid(row=6,column=1,sticky='e',padx=12,pady=12)

    def check(self):
        errors,warnings=core.validate(self.doc.map,self.doc.level,self.catalog)
        text='地图检查：%d 个错误，%d 个提示\n\n'%(len(errors),len(warnings))
        text+='\n'.join('错误：'+e for e in errors)
        text+='\n\n'+'\n'.join('提示：'+w for w in warnings)
        if not errors:
            text+='\n结构检查通过。实际技能、特殊机关和通关仍以游戏试跑为准。'
        self.set_text(self.report,text.strip())
        self.tabs.select(self.report_tab)
        self.status.set('检查完成：%d 个错误，%d 个提示'%(len(errors),len(warnings)))
        return not errors

    def export(self):
        if not self.check():
            messagebox.showerror('暂不能导出','请先修复“地图检查”中的错误。',parent=self)
            return
        path=filedialog.asksaveasfilename(parent=self,title='导出地图作品包',initialfile=self.doc.title+'.zip',defaultextension='.zip',filetypes=[('地图作品包','*.zip')])
        if not path:
            return
        def action():
            raw=io.BytesIO()
            with zipfile.ZipFile(raw,'w',zipfile.ZIP_DEFLATED) as archive:
                archive.writestr('作品.qqmap',self.doc.project_bytes())
                archive.writestr('map/作品.map',core.encode_map(self.doc.map))
                if self.doc.level is not None:
                    xml=core.encode_level(self.doc.level)
                    archive.writestr('config/怪物配置.xml',xml)
                    archive.writestr('config/怪物配置.dat',core.deflate(xml))
                archive.writestr('作品信息.json',json.dumps(dict(title=self.doc.title,width=self.doc.map['W'],height=self.doc.map['H'],
                     monsters=len(core.roster(self.doc.level)),native_gameplay_verified=False),ensure_ascii=False,indent=2))
                archive.writestr('使用说明.txt','用地图工坊打开“作品.qqmap”继续编辑。\n地图试跑：在工坊选择“本机试跑”，选择独立本地测试客户端和同尺寸关卡槽位。\n作品包不会自动上传服务器；联网发布需要服主审核登记。\n')
            core.atomic_write(path,raw.getvalue())
            self.status.set('作品包已导出：'+str(path))
            messagebox.showinfo('导出完成','工程、地图、怪物 DAT 和 XML 已导出。\n接收者可打开包内“作品.qqmap”继续编辑。',parent=self)
        self.guard(action)

    def test_dialog(self):
        path=filedialog.askdirectory(parent=self,title='选择独立本地测试客户端目录')
        if not path:
            return
        def action():
            root,rows=integration.test_slots(path)
            rows=[r for r in rows if core.decode_map((root/'map'/r[6]).read_bytes())['mode']==self.doc.map['mode']]
            if not rows:
                raise ValueError('所选客户端没有与当前作品玩法相同的测试关卡')
            self.test_path=path
            dialog=tk.Toplevel(self)
            dialog.title('导入本机测试关卡')
            ttk.Label(dialog,text='退出所选测试客户端后导入。只替换地图、怪物配置与\n配置大小登记，并自动备份。进入练习场，选下面的关卡试跑。\n同一客户端测试目录可在“本机测试”菜单恢复。',padding=12).pack()
            choices=['%d · %s · %d×%d'%(r[0],r[2].replace('\n',' '),r[3],r[4]) for r in rows]
            selected=tk.StringVar(dialog,value=choices[0] if choices else '')
            ttk.Combobox(dialog,textvariable=selected,values=choices,state='readonly',width=52).pack(padx=12,pady=8)
            def apply():
                def do():
                    row=rows[choices.index(selected.get())]
                    backup=integration.install(self.doc,self.catalog,path,row[0])
                    messagebox.showinfo('已接入本机测试','已导入关卡%d。打开此测试客户端，进入练习场选择该关卡。\n备份：%s'%(row[0],backup),parent=dialog)
                    dialog.destroy()
                self.guard(do)
            ttk.Button(dialog,text='备份并导入',command=apply).pack(pady=12)
        self.guard(action)

    def restore_test(self):
        path=filedialog.askdirectory(parent=self,title='选择要恢复地图的本地测试客户端')
        if path:
            def action():
                map_id=integration.restore(path)
                messagebox.showinfo('已恢复','关卡%d已恢复到本次导入前的内容。'%map_id,parent=self)
            self.guard(action)

    def help(self):
        messagebox.showinfo('使用地图工坊','1. 新建或打开地图。左侧“地面”可选背景，“墙体”和“遮挡”会自动切层。\n\n2. 地图人数在画布上方选择，最多4名。出生A/B是两组候选坐标，每组最多4个，单人探险通常用A组。旧图可用“出生 / 道具”页的适配按钮转成4人，可撤销。\n\n3. 左键或拖动绘制，右键擦除，Ctrl+Z撤销。多格元素整块放置、擦除。\n\n4. 在“怪物”页搜索模板，选择后点地图放置。也可以导入现有关卡 XML/DAT。技能、范围和出口均随工程保存。原版技能的空白可选参数会原样保留。\n\n5. 保存 .qqmap 工程，检查并导出作品包。本机试跑选择独立测试目录和同尺寸探险关卡，导入后进入练习场。测试完用菜单恢复。\n\n特殊机关依赖原游戏模式，单独放素材不一定能触发完整玩法。',parent=self)


def main():
    if os.name=='nt':
        import ctypes
        try:
            ctypes.windll.shcore.SetProcessDpiAwareness(1)
        except (AttributeError,OSError):
            pass
    try:
        app=Editor()
        app.mainloop()
    except Exception as e:
        root=tk.Tk()
        root.withdraw()
        messagebox.showerror('地图工坊启动失败','请重新下载完整的地图工坊 EXE 后重试。\n\n'+str(e),parent=root)
        root.destroy()
