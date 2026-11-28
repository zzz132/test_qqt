package dev.qqtang.spectator;

import android.content.Context;
import android.opengl.GLES20;
import android.opengl.GLSurfaceView;
import java.nio.*;
import java.util.*;
import java.util.concurrent.atomic.AtomicReference;
import javax.microedition.khronos.egl.EGLConfig;
import javax.microedition.khronos.opengles.GL10;

/** Replays only bounded visible drawing snapshots into a phone's GPU. */
final class SceneView extends GLSurfaceView implements GLSurfaceView.Renderer {
    private static final class Material {final int width,height;final byte[] encoded;Material(SceneProtocol.Asset a){width=a.width;height=a.height;encoded=a.encoded;}}
    private final Map<String,Material> assets=new HashMap<>();
    private final Map<String,Integer> textures=new HashMap<>();
    private final AtomicReference<SceneProtocol.Frame> latest=new AtomicReference<>();
    private SceneProtocol.Frame frame;private int program,white,w=1,h=1,pixels;private boolean failed;
    private final java.util.function.Consumer<String> error;
    private int pos,uv,color,canvas,factor,colorOp,colorA1,colorA2,alphaOp,alphaA1,alphaA2,alphaTest,alphaRef,alphaFunc,address,textureSize,textureFilter;
    private FloatBuffer vertexBuffer;
    private static final String VERTEX="attribute vec3 aPos;attribute vec2 aUV;attribute vec4 aColor;uniform vec2 uCanvas;varying vec2 vUV;varying vec4 vColor;void main(){gl_Position=vec4(aPos.x*2.0/uCanvas.x-1.0,1.0-aPos.y*2.0/uCanvas.y,aPos.z*2.0-1.0,1.0);gl_PointSize=1.0;vUV=aUV;vColor=aColor;}";
    private static final String FRAGMENT="#ifdef GL_FRAGMENT_PRECISION_HIGH\nprecision highp float;\n#else\nprecision mediump float;\n#endif\nuniform sampler2D uTexture;uniform vec4 uFactor;uniform vec2 uAddress,uTexSize;uniform float uFilter,uColorOp,uColorA1,uColorA2,uAlphaOp,uAlphaA1,uAlphaA2,uAlphaTest,uAlphaRef,uAlphaFunc;varying vec2 vUV;varying vec4 vColor;float wrap(float x,float mode){if(mode<1.5)return fract(x);if(mode<2.5)return 1.0-abs(mod(x,2.0)-1.0);return x;}float coverage(float x,float size,float mode){if(mode<3.5)return 1.0;if(uFilter<0.5)return x<0.0||x>=1.0?0.0:1.0;return clamp(min(x+0.5/size,1.0+0.5/size-x)*size,0.0,1.0);}vec4 arg(float code,vec4 t){float base=mod(code,16.0);vec4 v=base<1.5?vColor:base<2.5?t:uFactor;if(mod(floor(code/16.0),2.0)>0.5)v=vec4(1.0)-v;if(code>=32.0)v=vec4(v.a);return v;}vec4 op(float code,vec4 a,vec4 b){if(code<2.5)return a;if(code<3.5)return b;if(code<4.5)return a*b;if(code<5.5)return 2.0*a*b;if(code<6.5)return 4.0*a*b;return a+b;}bool compare(float a,float b,float f){if(f<1.5)return false;if(f<2.5)return a<b;if(f<3.5)return a==b;if(f<4.5)return a<=b;if(f<5.5)return a>b;if(f<6.5)return a!=b;if(f<7.5)return a>=b;return true;}void main(){vec2 coord=vec2(wrap(vUV.x,uAddress.x),wrap(vUV.y,uAddress.y));vec4 t=texture2D(uTexture,coord)*coverage(vUV.x,uTexSize.x,uAddress.x)*coverage(vUV.y,uTexSize.y,uAddress.y);vec4 c=op(uColorOp,arg(uColorA1,t),arg(uColorA2,t));c.a=uAlphaOp<1.5?1.0:op(uAlphaOp,arg(uAlphaA1,t),arg(uAlphaA2,t)).a;c=clamp(c,0.0,1.0);if(uAlphaTest>0.5&&!compare(floor(c.a*255.0+0.5),uAlphaRef,uAlphaFunc))discard;gl_FragColor=c;}";
    SceneView(Context context,java.util.function.Consumer<String> error){super(context);this.error=error;setEGLContextClientVersion(2);setEGLConfigChooser(8,8,8,8,16,0);setPreserveEGLContextOnPause(true);setRenderer(this);setRenderMode(RENDERMODE_WHEN_DIRTY);}
    void asset(SceneProtocol.Asset value){queueEvent(()->{
        if(assets.containsKey(value.id))return;
        if(assets.size()>=4096||pixels+value.encoded.length>16*1024*1024){fail("手机素材缓存已满，请重新进入旁观");return;}
        assets.put(value.id,new Material(value));pixels+=value.encoded.length;
    });}
    void frame(SceneProtocol.Frame value){latest.set(value);requestRender();}
    void blank(){latest.set(null);queueEvent(()->frame=null);requestRender();}
    void clear(){latest.set(null);queueEvent(()->{frame=null;assets.clear();pixels=0;int[] ids=new int[textures.size()];int i=0;for(int id:textures.values())ids[i++]=id;if(ids.length>0)GLES20.glDeleteTextures(ids.length,ids,0);textures.clear();});requestRender();}
    private void fail(String text){if(!failed){failed=true;post(()->error.accept(text));}}
    private static int shader(int type,String source){int id=GLES20.glCreateShader(type);GLES20.glShaderSource(id,source);GLES20.glCompileShader(id);int[] status={0};GLES20.glGetShaderiv(id,GLES20.GL_COMPILE_STATUS,status,0);if(status[0]!=1){GLES20.glDeleteShader(id);throw new IllegalStateException("shader compile");}return id;}
    private int uniform(String name){return GLES20.glGetUniformLocation(program,name);}
    public void onSurfaceCreated(GL10 gl,EGLConfig config){
        textures.clear();white=0;failed=false;
        try{int vertex=shader(GLES20.GL_VERTEX_SHADER,VERTEX),fragment=shader(GLES20.GL_FRAGMENT_SHADER,FRAGMENT);program=GLES20.glCreateProgram();GLES20.glAttachShader(program,vertex);GLES20.glAttachShader(program,fragment);GLES20.glLinkProgram(program);GLES20.glDeleteShader(vertex);GLES20.glDeleteShader(fragment);int[] linked={0};GLES20.glGetProgramiv(program,GLES20.GL_LINK_STATUS,linked,0);if(linked[0]!=1)throw new IllegalStateException("shader link");
            pos=GLES20.glGetAttribLocation(program,"aPos");uv=GLES20.glGetAttribLocation(program,"aUV");color=GLES20.glGetAttribLocation(program,"aColor");canvas=uniform("uCanvas");factor=uniform("uFactor");colorOp=uniform("uColorOp");colorA1=uniform("uColorA1");colorA2=uniform("uColorA2");alphaOp=uniform("uAlphaOp");alphaA1=uniform("uAlphaA1");alphaA2=uniform("uAlphaA2");alphaTest=uniform("uAlphaTest");alphaRef=uniform("uAlphaRef");alphaFunc=uniform("uAlphaFunc");
            address=uniform("uAddress");textureSize=uniform("uTexSize");textureFilter=uniform("uFilter");
            white=upload(1,1,new byte[]{-1,-1,-1,-1});
        }catch(Exception e){fail("此手机暂时无法初始化观战画面");}
    }
    public void onSurfaceChanged(GL10 gl,int width,int height){w=width;h=height;}
    private int upload(int width,int height,byte[] raw){int[] id={0};GLES20.glGenTextures(1,id,0);GLES20.glBindTexture(GLES20.GL_TEXTURE_2D,id[0]);GLES20.glPixelStorei(GLES20.GL_UNPACK_ALIGNMENT,1);ByteBuffer buffer=ByteBuffer.allocateDirect(raw.length);buffer.put(raw).position(0);GLES20.glTexImage2D(GLES20.GL_TEXTURE_2D,0,GLES20.GL_RGBA,width,height,0,GLES20.GL_RGBA,GLES20.GL_UNSIGNED_BYTE,buffer);return id[0];}
    private static int blend(int value){int[] map={0,GLES20.GL_ZERO,GLES20.GL_ONE,GLES20.GL_SRC_COLOR,GLES20.GL_ONE_MINUS_SRC_COLOR,GLES20.GL_SRC_ALPHA,GLES20.GL_ONE_MINUS_SRC_ALPHA,GLES20.GL_DST_ALPHA,GLES20.GL_ONE_MINUS_DST_ALPHA,GLES20.GL_DST_COLOR,GLES20.GL_ONE_MINUS_DST_COLOR,GLES20.GL_SRC_ALPHA_SATURATE};return map[value];}
    private static int comparison(int value){int[] map={0,GLES20.GL_NEVER,GLES20.GL_LESS,GLES20.GL_EQUAL,GLES20.GL_LEQUAL,GLES20.GL_GREATER,GLES20.GL_NOTEQUAL,GLES20.GL_GEQUAL,GLES20.GL_ALWAYS};return map[value];}
    public void onDrawFrame(GL10 gl){
        GLES20.glDisable(GLES20.GL_SCISSOR_TEST);GLES20.glViewport(0,0,w,h);GLES20.glDepthMask(true);GLES20.glClearColor(0.025f,0.055f,0.09f,1);GLES20.glClear(GLES20.GL_COLOR_BUFFER_BIT|GLES20.GL_DEPTH_BUFFER_BIT);
        if(failed||program==0)return;SceneProtocol.Frame next=latest.getAndSet(null);if(next!=null)frame=next;if(frame==null)return;
        for(String id:frame.assets)if(!assets.containsKey(id)){fail("观战素材未同步完整，请重新进入房间");return;}
        long activePixels=0;for(String id:frame.assets){Material a=assets.get(id);activePixels+=(long)a.width*a.height*4;}if(activePixels>32*1024*1024){fail("此房间画面素材过多，请重新进入旁观");return;}
        // Retain compressed materials for future reuse; keep only this full
        // snapshot's textures in GPU memory, including changing glyph atlases.
        Iterator<Map.Entry<String,Integer>> textureIterator=textures.entrySet().iterator();while(textureIterator.hasNext()){Map.Entry<String,Integer> item=textureIterator.next();if(!frame.assets.contains(item.getKey())){GLES20.glDeleteTextures(1,new int[]{item.getValue()},0);textureIterator.remove();}}
        float scale=Math.min(w/800f,h/600f);int vw=Math.round(800*scale),vh=Math.round(600*scale),left=(w-vw)/2,bottom=(h-vh)/2;
        GLES20.glViewport(left,bottom,vw,vh);GLES20.glUseProgram(program);GLES20.glUniform2f(canvas,800,600);GLES20.glActiveTexture(GLES20.GL_TEXTURE0);GLES20.glUniform1i(uniform("uTexture"),0);GLES20.glDisable(GLES20.GL_CULL_FACE);GLES20.glEnable(GLES20.GL_SCISSOR_TEST);
        for(SceneProtocol.Command c:frame.commands){
            int x=left+Math.round(c.x*scale),y=bottom+vh-Math.round((c.y+c.height)*scale),cw=Math.round((c.x+c.width)*scale)-Math.round(c.x*scale),ch=Math.round((c.y+c.height)*scale)-Math.round(c.y*scale);
            GLES20.glScissor(x,y,cw,ch);
            if(c.kind==0){int flags=0;GLES20.glDepthMask(true);if((c.flags&16)!=0){GLES20.glClearColor(((c.color>>>16)&255)/255f,((c.color>>>8)&255)/255f,(c.color&255)/255f,(c.color>>>24)/255f);flags|=GLES20.GL_COLOR_BUFFER_BIT;}if((c.flags&32)!=0){GLES20.glClearDepthf(c.depth);flags|=GLES20.GL_DEPTH_BUFFER_BIT;}GLES20.glClear(flags);continue;}
            int texture=white,tw=1,th=1;if(!c.asset.isEmpty()){Material a=assets.get(c.asset);tw=a.width;th=a.height;Integer existing=textures.get(c.asset);if(existing==null){try{SceneProtocol.Asset decoded=SceneProtocol.asset(a.encoded);texture=upload(a.width,a.height,decoded.rgba);textures.put(c.asset,texture);}catch(Exception e){fail("观战素材损坏，请重新进入旁观");return;}}else texture=existing;}
            GLES20.glBindTexture(GLES20.GL_TEXTURE_2D,texture);int filter=(c.state[5]&1)==1?GLES20.GL_LINEAR:GLES20.GL_NEAREST;GLES20.glTexParameteri(GLES20.GL_TEXTURE_2D,GLES20.GL_TEXTURE_MIN_FILTER,filter);GLES20.glTexParameteri(GLES20.GL_TEXTURE_2D,GLES20.GL_TEXTURE_MAG_FILTER,filter);GLES20.glTexParameteri(GLES20.GL_TEXTURE_2D,GLES20.GL_TEXTURE_WRAP_S,GLES20.GL_CLAMP_TO_EDGE);GLES20.glTexParameteri(GLES20.GL_TEXTURE_2D,GLES20.GL_TEXTURE_WRAP_T,GLES20.GL_CLAMP_TO_EDGE);
            GLES20.glUniform2f(address,(c.state[5]>>2)&7,c.state[5]>>5);GLES20.glUniform2f(textureSize,tw,th);GLES20.glUniform1f(textureFilter,c.state[5]&1);
            int cull=c.flags>>4;if(cull==1)GLES20.glDisable(GLES20.GL_CULL_FACE);else{GLES20.glEnable(GLES20.GL_CULL_FACE);GLES20.glCullFace(GLES20.GL_BACK);GLES20.glFrontFace(cull==3?GLES20.GL_CW:GLES20.GL_CCW);}
            if((c.flags&1)!=0){GLES20.glEnable(GLES20.GL_BLEND);GLES20.glBlendFunc(blend(c.state[0]),blend(c.state[1]));}else GLES20.glDisable(GLES20.GL_BLEND);
            if((c.flags&4)!=0){GLES20.glEnable(GLES20.GL_DEPTH_TEST);GLES20.glDepthFunc(comparison(c.state[3]));}else GLES20.glDisable(GLES20.GL_DEPTH_TEST);GLES20.glDepthMask((c.flags&8)!=0);
            GLES20.glUniform4f(factor,((c.color>>>16)&255)/255f,((c.color>>>8)&255)/255f,(c.color&255)/255f,(c.color>>>24)/255f);GLES20.glUniform1f(colorOp,c.state[6]);GLES20.glUniform1f(colorA1,c.state[7]);GLES20.glUniform1f(colorA2,c.state[8]);GLES20.glUniform1f(alphaOp,c.state[9]);GLES20.glUniform1f(alphaA1,c.state[10]);GLES20.glUniform1f(alphaA2,c.state[11]);GLES20.glUniform1f(alphaTest,(c.flags&2)!=0?1:0);GLES20.glUniform1f(alphaRef,c.state[4]);GLES20.glUniform1f(alphaFunc,c.state[2]);
            if(vertexBuffer==null||vertexBuffer.capacity()<c.vertices.length)vertexBuffer=ByteBuffer.allocateDirect(Math.max(8192,c.vertices.length)*4).order(ByteOrder.nativeOrder()).asFloatBuffer();FloatBuffer buffer=vertexBuffer;buffer.clear();buffer.put(c.vertices).position(0);GLES20.glEnableVertexAttribArray(pos);GLES20.glVertexAttribPointer(pos,3,GLES20.GL_FLOAT,false,36,buffer);buffer.position(3);GLES20.glEnableVertexAttribArray(uv);GLES20.glVertexAttribPointer(uv,2,GLES20.GL_FLOAT,false,36,buffer);buffer.position(5);GLES20.glEnableVertexAttribArray(color);GLES20.glVertexAttribPointer(color,4,GLES20.GL_FLOAT,false,36,buffer);
            int[] modes={0,GLES20.GL_POINTS,GLES20.GL_LINES,GLES20.GL_LINE_STRIP,GLES20.GL_TRIANGLES,GLES20.GL_TRIANGLE_STRIP,GLES20.GL_TRIANGLE_FAN};GLES20.glDrawArrays(modes[c.primitive],0,c.vertices.length/9);
        }
        if(GLES20.glGetError()!=GLES20.GL_NO_ERROR)fail("手机绘制遇到问题，请重新进入旁观");
    }
}
