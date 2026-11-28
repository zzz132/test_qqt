package dev.qqtang.spectator;

import android.app.Activity;
import android.os.*;
import android.graphics.*;
import android.graphics.drawable.GradientDrawable;
import android.content.*;
import android.text.InputType;
import android.text.TextUtils;
import android.view.*;
import android.widget.*;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.*;
import java.nio.charset.StandardCharsets;
import org.json.*;

public final class MainActivity extends Activity {
    private static final int BACKGROUND=0xff0c1624,PANEL=0xff152438,TEXT=0xffeff7ff,MUTED=0xff9fb2ca,ACCENT=0xff67dcc8;
    private final Handler ui=new Handler(Looper.getMainLooper());
    private final ExecutorService work=Executors.newFixedThreadPool(2);
    private final AtomicInteger generation=new AtomicInteger();
    private volatile boolean foreground;
    private SpectatorApi api;
    private LinearLayout root,roomCards;
    private TextView status,roster;
    private EditText host,account,password;
    private Button loginButton,namesButton;
    private FrameView view;
    private String page="login";
    private int selectedRoom;
    private String selectedTitle="",lastRoster="";
    private boolean namesVisible=true;
    private int streamFpsLimit;
    private final AtomicReference<Frame> latest=new AtomicReference<>();
    private final AtomicBoolean drawQueued=new AtomicBoolean();
    private final Runnable refresh=()->{if(foreground&&page.equals("rooms"))loadRooms(false);};
    @Override public void onCreate(Bundle state){
        super.onCreate(state);
        getWindow().getDecorView().setSystemUiVisibility(View.SYSTEM_UI_FLAG_LAYOUT_STABLE|View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN|View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION|View.SYSTEM_UI_FLAG_FULLSCREEN|View.SYSTEM_UI_FLAG_HIDE_NAVIGATION|View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY);
        if(Build.VERSION.SDK_INT>=30)getWindow().setDecorFitsSystemWindows(false);
        if(Build.VERSION.SDK_INT>=33)getOnBackInvokedDispatcher().registerOnBackInvokedCallback(android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT,this::back);
        try{api=new SpectatorApi(this);}catch(Exception e){TextView error=new TextView(this);error.setText("安装包配套资料缺失，请重新安装完整APK");setContentView(error);return;}
        showLogin("");
    }
    private int dp(float n){return (int)(getResources().getDisplayMetrics().density*n+0.5f);}
    private GradientDrawable box(int color){GradientDrawable d=new GradientDrawable();d.setColor(color);d.setCornerRadius(dp(12));return d;}
    private TextView text(String value,int sp,int color){TextView v=new TextView(this);v.setText(value);v.setTextSize(sp);v.setTextColor(color);v.setFontFeatureSettings("kern");return v;}
    private Button button(String value,Runnable action){Button b=new Button(this);b.setText(value);b.setAllCaps(false);b.setTextColor(BACKGROUND);b.setTextSize(14);b.setMinHeight(dp(48));b.setBackground(box(ACCENT));b.setPadding(dp(12),0,dp(12),0);b.setOnClickListener(v->action.run());return b;}
    private void margin(View view,LinearLayout container,int width,int height,int top){LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(width,height);p.topMargin=dp(top);container.addView(view,p);}
    private LinearLayout row(){LinearLayout r=new LinearLayout(this);r.setOrientation(LinearLayout.HORIZONTAL);r.setGravity(Gravity.CENTER_VERTICAL);return r;}
    private LinearLayout column(){LinearLayout r=new LinearLayout(this);r.setOrientation(LinearLayout.VERTICAL);return r;}
    private void screen(String name){
        generation.incrementAndGet();if(api!=null)api.stop();ui.removeCallbacks(refresh);dropPending();if(view!=null){view.pause();view=null;}
        page=name;root=column();root.setBackgroundColor(BACKGROUND);root.setPadding(dp(18),dp(12),dp(18),dp(12));
        root.setOnApplyWindowInsetsListener((v,insets)->{
            int left,right,top,bottom;
            if(Build.VERSION.SDK_INT>=30){android.graphics.Insets a=insets.getInsets(WindowInsets.Type.systemBars()|WindowInsets.Type.displayCutout()|WindowInsets.Type.ime());left=a.left;right=a.right;top=a.top;bottom=a.bottom;}
            else{left=insets.getSystemWindowInsetLeft();right=insets.getSystemWindowInsetRight();top=insets.getSystemWindowInsetTop();bottom=insets.getSystemWindowInsetBottom();}
            root.setPadding(dp(18)+left,dp(12)+top,dp(18)+right,dp(12)+bottom);return insets;
        });
        setContentView(root);root.requestApplyInsets();if(!name.equals("watch"))getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
    }
    private EditText input(String hint,int type,String value){EditText e=new EditText(this);e.setSingleLine(true);e.setTextSize(16);e.setTextColor(TEXT);e.setHintTextColor(MUTED);e.setHint(hint);e.setInputType(type);e.setBackground(box(PANEL));e.setPadding(dp(14),dp(8),dp(14),dp(8));e.setText(value);return e;}
    private void showLogin(String message){
        screen("login");LinearLayout body=row();root.addView(body,new LinearLayout.LayoutParams(-1,-1));
        LinearLayout introduction=column();introduction.setGravity(Gravity.CENTER_VERTICAL);introduction.setPadding(0,0,dp(24),0);body.addView(introduction,new LinearLayout.LayoutParams(0,-1,1));
        introduction.addView(text("QQ堂\n随时看一场",32,TEXT));margin(text("完整画面 · 只读旁观",18,ACCENT),introduction,-1,-2,16);
        TextView explanation=text("用巡查或网管账号登录\n观看真实对局，昵称与QQ号一目了然\n手机登录不会顶掉电脑上的游戏",14,MUTED);explanation.setLineSpacing(dp(5),1);margin(explanation,introduction,-1,-2,18);
        ScrollView scroll=new ScrollView(this);scroll.setFillViewport(true);body.addView(scroll,new LinearLayout.LayoutParams(0,-1,1.1f));LinearLayout form=column();form.setGravity(Gravity.CENTER_VERTICAL);scroll.addView(form);
        form.addView(text("进入旁观",24,TEXT));
        LinearLayout endpoints=row();Button production=button("默认服务器",()->host.setText(api.defaultHost));Button custom=button("自定义地址",()->{host.setText("");host.requestFocus();});endpoints.addView(production,new LinearLayout.LayoutParams(0,dp(44),1));LinearLayout.LayoutParams second=new LinearLayout.LayoutParams(0,dp(44),1);second.leftMargin=dp(8);endpoints.addView(custom,second);margin(endpoints,form,-1,-2,12);
        android.content.SharedPreferences prefs=getSharedPreferences("connection",MODE_PRIVATE);
        host=input("服务器IP或域名（可附加端口）",InputType.TYPE_CLASS_TEXT|InputType.TYPE_TEXT_VARIATION_URI,prefs.getString("host",api.defaultHost));margin(host,form,-1,dp(48),10);
        account=input("QQ号",InputType.TYPE_CLASS_NUMBER,prefs.getString("uin",""));margin(account,form,-1,dp(48),8);
        password=input("游戏账号密码",InputType.TYPE_CLASS_TEXT|InputType.TYPE_TEXT_VARIATION_PASSWORD,"");password.setAutofillHints(View.AUTOFILL_HINT_PASSWORD);margin(password,form,-1,dp(48),8);
        loginButton=button("登录并查看房间",this::login);margin(loginButton,form,-1,dp(48),12);
        status=text(message.isEmpty()?"请使用游戏账号密码，服务端需开启手机旁观。":message,13,MUTED);status.setMaxLines(3);margin(status,form,-1,-2,10);
        password.setOnEditorActionListener((v,a,e)->{login();return true;});
    }
    private void login(){
        if(!loginButton.isEnabled())return;final long uin;final String endpoint;
        try{uin=Long.parseLong(account.getText().toString());endpoint=SpectatorApi.validHost(host.getText().toString());if(uin<1||uin>0xffffffffL)throw new Exception();}catch(Exception e){status.setText("请输入正确的服务器地址与QQ号");return;}
        if(password.length()==0){status.setText("请输入游戏账号密码");password.requestFocus();return;}
        final char[] pass=password.getText().toString().toCharArray();password.setText("");api.host=endpoint;loginButton.setEnabled(false);status.setText("正在验证账号…");int id=generation.get();
        work.execute(()->{try{api.login(uin,pass);ui.post(()->{if(id!=generation.get()||!foreground)return;getSharedPreferences("connection",MODE_PRIVATE).edit().putString("host",endpoint).putString("uin",Long.toString(uin)).apply();showRooms("");});}
            catch(Exception e){ui.post(()->{if(id==generation.get()){loginButton.setEnabled(true);status.setText(SpectatorApi.friendly(e));}});}finally{Arrays.fill(pass,'\0');}});
    }
    private LinearLayout header(String title){LinearLayout bar=row();TextView label=text(title,20,TEXT);label.setSingleLine(true);label.setEllipsize(TextUtils.TruncateAt.END);bar.addView(label,new LinearLayout.LayoutParams(0,dp(48),1));root.addView(bar,new LinearLayout.LayoutParams(-1,-2));return bar;}
    private void control(LinearLayout bar,Button button){LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(-2,dp(44));p.leftMargin=dp(8);bar.addView(button,p);}
    private void showRooms(String message){
        screen("rooms");LinearLayout bar=header("QQ堂旁观  /  房间");control(bar,button("刷新",()->loadRooms(true)));control(bar,button("退出账号",this::logout));
        status=text(message.isEmpty()?"正在读取房间…":message,13,MUTED);margin(status,root,-1,-2,4);
        ScrollView scroll=new ScrollView(this);margin(scroll,root,-1,0,12);((LinearLayout.LayoutParams)scroll.getLayoutParams()).weight=1;roomCards=column();scroll.addView(roomCards);
        loadRooms(false);
    }
    private int roomLoadId=-1;
    private void loadRooms(boolean manual){
        ui.removeCallbacks(refresh);int id=generation.get();if(!foreground||!page.equals("rooms")||roomLoadId==id)return;roomLoadId=id;if(manual)status.setText("正在刷新…");
        work.execute(()->{try{JSONObject response=api.request("/v1/rooms",null);ui.post(()->{if(roomLoadId==id)roomLoadId=-1;if(id!=generation.get()||!foreground)return;try{renderRooms(response.getJSONArray("rooms"));}catch(Exception e){status.setText("房间资料格式错误");}ui.postDelayed(refresh,10000);});}
            catch(Exception e){ui.post(()->{if(roomLoadId==id)roomLoadId=-1;if(id!=generation.get()||!foreground)return;if(e instanceof SpectatorApi.ApiException&&(((SpectatorApi.ApiException)e).status==401||((SpectatorApi.ApiException)e).status==403)){api.token="";showLogin(SpectatorApi.friendly(e));return;}status.setText(SpectatorApi.friendly(e));ui.postDelayed(refresh,10000);});}});
    }
    private void renderRooms(JSONArray rooms)throws Exception{
        roomCards.removeAllViews();int playing=0;
        for(int i=0;i<rooms.length();i++){
            JSONObject room=rooms.getJSONObject(i);int n=room.getInt("room");boolean live=room.getString("phase").equals("playing"),ready=room.optBoolean("ready");if(live)playing++;
            String title=String.format(Locale.CHINA,"%03d  %s",n,room.optString("name","QQ堂房间"));JSONArray players=room.getJSONArray("players");
            String detail=(live?"对局中":room.getString("phase").equals("settling")?"正在结算":"等待开局")+"  ·  "+players.length()+"/"+room.getInt("capacity")+" 人"+(room.optBoolean("locked")?"  ·  已上锁":"")+(live&&!ready?"  ·  暂无画面":"");
            LinearLayout card=row();card.setBackground(box(PANEL));card.setPadding(dp(16),dp(12),dp(12),dp(12));LinearLayout words=column();card.addView(words,new LinearLayout.LayoutParams(0,-2,1));words.addView(text(title,19,TEXT));margin(text(detail,13,MUTED),words,-1,-2,6);
            if(players.length()>0){StringBuilder names=new StringBuilder();for(int k=0;k<players.length();k++){if(k>0)names.append("  /  ");names.append(players.getJSONObject(k).optString("nickname","玩家"));}TextView list=text(names.toString(),13,MUTED);list.setMaxLines(1);list.setEllipsize(TextUtils.TruncateAt.END);margin(list,words,-1,-2,4);}
            Button watch=button(live?(ready?"旁观":"查看"):"未开局",()->startRoom(n,title));watch.setEnabled(live);LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(dp(92),dp(48));p.leftMargin=dp(16);card.addView(watch,p);margin(card,roomCards,-1,-2,8);
        }
        status.setText("共 "+rooms.length()+" 个房间，"+playing+" 场对局 · 上锁、满员均可旁观 · 每10秒刷新");
        if(rooms.length()==0)margin(text("暂时没有房间\n等玩家开局后再来看看",20,MUTED),roomCards,-1,-2,36);
    }
    private void startRoom(int room,String title){
        selectedRoom=room;selectedTitle=title;streamFpsLimit=0;screen("watch");getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);LinearLayout bar=header(title);
        namesButton=button(namesVisible?"昵称：开":"昵称：关",()->{namesVisible=!namesVisible;view.namesVisible=namesVisible;view.invalidate();namesButton.setText(namesVisible?"昵称：开":"昵称：关");});control(bar,namesButton);control(bar,button("换房间",()->showRooms("")));
        status=text("正在连接对局…",13,MUTED);margin(status,root,-1,-2,2);
        LinearLayout stage=row();margin(stage,root,-1,0,10);((LinearLayout.LayoutParams)stage.getLayoutParams()).weight=1;
        view=new FrameView(this);view.namesVisible=namesVisible;stage.addView(view,new LinearLayout.LayoutParams(0,-1,1));
        ScrollView panel=new ScrollView(this);panel.setBackground(box(PANEL));LinearLayout.LayoutParams right=new LinearLayout.LayoutParams(dp(180),-1);right.leftMargin=dp(12);stage.addView(panel,right);roster=text("参战玩家\n等待画面…",15,TEXT);roster.setPadding(dp(12),dp(14),dp(12),dp(14));roster.setLineSpacing(dp(3),1);panel.addView(roster);lastRoster="";
        panel.setVisibility(View.GONE);Button playersButton=button("玩家名单",()->{boolean show=panel.getVisibility()!=View.VISIBLE;panel.setVisibility(show?View.VISIBLE:View.GONE);});control(bar,playersButton);
        connectWatch(generation.get(),0);
    }
    private void connectWatch(int id,int retry){
        if(!foreground||!page.equals("watch")||id!=generation.get())return;
        work.execute(()->{
            final long[] counts={0,SystemClock.elapsedRealtime(),0};
            final FrameView destination=view;
            final Set<String> supplied=new HashSet<>();
            final int[] limit={0};
            try{api.watch(selectedRoom,new SpectatorApi.StreamListener(){
                public boolean active(){return foreground&&id==generation.get()&&page.equals("watch");}
                public void opened(StreamInfo info){limit[0]=info.fpsLimit;ui.post(()->{if(active()){streamFpsLimit=info.fpsLimit;status.setText("正在同步画面 · 服务上限"+info.fpsLimit+"帧/秒");}});}
                public void packet(SpectatorProtocol.Packet p)throws Exception{
                    if(!active())return;
                    if(p.kind=='A'){
                        SceneProtocol.Asset asset=SceneProtocol.asset(p.data);if(active()){destination.engine.asset(asset);supplied.add(asset.id);}
                    }else if(p.kind=='S'){
                        SceneProtocol.Frame scene=SceneProtocol.frame(p.data);
                        for(String assetId:scene.assets)if(!supplied.contains(assetId)){SceneProtocol.Asset cached=api.bundle.load(assetId);if(cached==null)throw new java.io.IOException("观战素材未同步完整，请重新进入房间");if(active()){destination.engine.asset(cached);supplied.add(assetId);}}
                        counts[0]++;long now=SystemClock.elapsedRealtime();counts[2]=now;String fps="";if(now-counts[1]>=1000){fps=String.format(Locale.CHINA,"正在旁观 · %.1f 帧/秒 · 服务上限%d帧",counts[0]*1000.0/(now-counts[1]),limit[0]);counts[0]=0;counts[1]=now;}
                        if(!active())return;
                        Frame frame=new Frame(scene,fps);latest.set(frame);queueDraw(id);
                    }else if(p.kind=='F'){
                        throw new SpectatorApi.ApiException(409,"服务器尚未启用数据还原旁观，请先更新配套服务端");
                    }else if(p.kind=='M'){
                        JSONObject room=new JSONObject(new String(p.data,StandardCharsets.UTF_8));String names=rosterText(room.getJSONArray("players"));ui.post(()->{if(active())setRoster(names);});
                    }else if(p.kind=='W'){
                        boolean stale=counts[2]==0||SystemClock.elapsedRealtime()-counts[2]>2000;ui.post(()->{if(active()&&stale){view.blankFrame();status.setText("等待房间画面，暂时没有新画面…");}});
                    }else if(p.kind=='E'){
                        String message=new String(p.data,StandardCharsets.UTF_8);ui.post(()->{if(active())showRooms(message);});
                    }
                }
            });}
            catch(Exception e){ui.post(()->{
                if(id!=generation.get()||!foreground||!page.equals("watch"))return;view.clearFrame();
                if(e instanceof SpectatorApi.ApiException){int code=((SpectatorApi.ApiException)e).status;if(code==401||code==403){api.token="";showLogin(SpectatorApi.friendly(e));}else showRooms(SpectatorApi.friendly(e));return;}
                if(e instanceof javax.net.ssl.SSLException||retry>=3){showRooms(SpectatorApi.friendly(e));return;}
                status.setText("画面连接中断，正在重新连接…");ui.postDelayed(()->connectWatch(id,retry+1),1000L<<retry);
            });}
        });
    }
    private String rosterText(JSONArray players)throws Exception{StringBuilder b=new StringBuilder("参战玩家\n");for(int i=0;i<players.length();i++){JSONObject p=players.getJSONObject(i);b.append("\n").append(p.optString("nickname","玩家")).append("\nQQ ").append(p.getLong("uin")).append("\n");}return b.toString();}
    private void setRoster(String names){if(!lastRoster.equals(names)){lastRoster=names;roster.setText(names);}}
    private void queueDraw(int id){if(!drawQueued.compareAndSet(false,true))return;ui.post(()->{
        drawQueued.set(false);Frame frame=latest.getAndSet(null);if(frame==null)return;
        if(id!=generation.get()||!foreground||!page.equals("watch"))return;
        view.setFrame(frame);if(!frame.fps.isEmpty())status.setText(frame.fps);else if(!status.getText().toString().startsWith("正在旁观"))status.setText("正在旁观 · 服务上限"+streamFpsLimit+"帧/秒");
        if(!frame.players.isEmpty()){StringBuilder b=new StringBuilder("参战玩家\n");for(SpectatorProtocol.Player p:frame.players)b.append("\n").append(p.name).append("\nQQ ").append(p.uin).append("\n");setRoster(b.toString());}
    });}
    private void dropPending(){latest.set(null);if(view!=null)view.clearFrame();}
    private void logout(){String oldToken=api.token;api.token="";screen("login");work.execute(()->{try{api.logout(oldToken);}catch(Exception ignored){}});showLogin("");}
    private void back(){if(page.equals("watch"))showRooms("");else if(page.equals("rooms"))logout();else finish();}
    @Override public void onBackPressed(){back();}
    @Override protected void onStart(){super.onStart();foreground=true;if(view!=null)view.resume();if(api==null)return;if(page.equals("watch"))connectWatch(generation.get(),0);else if(page.equals("rooms"))loadRooms(false);else if(loginButton!=null)loginButton.setEnabled(true);}
    @Override protected void onStop(){foreground=false;generation.incrementAndGet();ui.removeCallbacks(refresh);if(api!=null)api.stop();if(password!=null)password.setText("");dropPending();if(view!=null)view.pause();super.onStop();}
    @Override protected void onDestroy(){foreground=false;generation.incrementAndGet();if(api!=null)api.stop();ui.removeCallbacksAndMessages(null);work.shutdownNow();dropPending();super.onDestroy();}
    private static final class Frame {final SceneProtocol.Frame scene;final List<SpectatorProtocol.Name> names;final List<SpectatorProtocol.Player> players;final String fps;Frame(SceneProtocol.Frame s,String f){scene=s;names=s.names;players=s.players;fps=f;}}
    private final class FrameView extends FrameLayout {
        private final Paint paint=new Paint(Paint.ANTI_ALIAS_FLAG|Paint.FILTER_BITMAP_FLAG);
        private Frame frame;boolean namesVisible;final SceneView engine;
        private final View overlay;
        FrameView(Context context){super(context);setContentDescription("完整游戏画面，包含探险右侧时间和玩家栏");setBackground(box(0xff070f1a));
            engine=new SceneView(context,message->{if(view==this&&page.equals("watch"))showRooms(message);});addView(engine,new FrameLayout.LayoutParams(-1,-1));
            overlay=new View(context){@Override protected void onDraw(Canvas canvas){drawNames(canvas);}};addView(overlay,new FrameLayout.LayoutParams(-1,-1));
        }
        void resume(){engine.onResume();}void pause(){engine.onPause();}
        void setFrame(Frame value){frame=value;engine.frame(value.scene);overlay.invalidate();}
        void clearFrame(){frame=null;engine.clear();overlay.invalidate();}
        void blankFrame(){frame=null;engine.blank();overlay.invalidate();}
        @Override public void invalidate(){super.invalidate();if(overlay!=null)overlay.invalidate();}
        private void drawNames(Canvas canvas){
            if(frame==null){paint.setColor(MUTED);paint.setTextSize(dp(18));paint.setTextAlign(Paint.Align.CENTER);canvas.drawText("等待对局画面",getWidth()/2f,getHeight()/2f,paint);return;}
            float scale=Math.min(getWidth()/800f,getHeight()/600f),x=(getWidth()-800*scale)/2,y=(getHeight()-600*scale)/2;
            if(namesVisible){paint.setTextAlign(Paint.Align.CENTER);paint.setTextSize(Math.max(dp(12),14*scale));int save=canvas.save();canvas.clipRect(x,y,x+800*scale,y+600*scale);
                for(SpectatorProtocol.Name name:frame.names){float center=Math.max(x+paint.measureText(name.text)/2+dp(4),Math.min(x+800*scale-paint.measureText(name.text)/2-dp(4),x+name.x*scale));float baseline=Math.max(y+paint.getTextSize(),y+name.y*scale);paint.setStyle(Paint.Style.STROKE);paint.setStrokeWidth(dp(3));paint.setColor(0xff000000);canvas.drawText(name.text,center,baseline,paint);paint.setStyle(Paint.Style.FILL);paint.setColor(0xfffff1a8);canvas.drawText(name.text,center,baseline,paint);}
                canvas.restoreToCount(save);
            }
        }
    }
}
