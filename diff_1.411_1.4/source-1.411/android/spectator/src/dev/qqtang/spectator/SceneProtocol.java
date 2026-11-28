package dev.qqtang.spectator;

import java.io.*;
import java.nio.*;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.*;
import java.util.zip.Inflater;

/** Complete, independently renderable drawing snapshots. No Android dependency. */
public final class SceneProtocol {
    public static final int MAX_FRAME=2*1024*1024,MAX_ASSET=4*1024*1024+4096;
    public static final class Asset {
        public final String id;public final int width,height;public final byte[] rgba,encoded;
        Asset(String i,int w,int h,byte[] pixels,byte[] zipped){id=i;width=w;height=h;rgba=pixels;encoded=zipped;}
    }
    public static final class Command {
        public final int kind,primitive,flags,color,x,y,width,height;public final int[] state;
        public final float depth;public final String asset;public final float[] vertices;
        Command(int k,int p,int f,int c,int a,int b,int w,int h,int[] s,float z,String image,float[] v){kind=k;primitive=p;flags=f;color=c;x=a;y=b;width=w;height=h;state=s;depth=z;asset=image;vertices=v;}
    }
    public static final class Frame {
        public final long sequence;public final List<Command> commands;public final List<SpectatorProtocol.Name> names;
        public final List<SpectatorProtocol.Player> players;public final Set<String> assets;
        Frame(long s,List<Command> c,List<SpectatorProtocol.Name> n,List<SpectatorProtocol.Player> p,Set<String> images){sequence=s;commands=Collections.unmodifiableList(c);names=n;players=p;assets=Collections.unmodifiableSet(images);}
    }
    static byte[] inflate(byte[] data,int limit)throws IOException{
        if(data.length==0||data.length>MAX_ASSET)throw new IOException("绘制数据大小错误");
        Inflater inflater=new Inflater();inflater.setInput(data);
        try{ByteArrayOutputStream out=new ByteArrayOutputStream();byte[] block=new byte[8192];
            while(!inflater.finished()){int n=inflater.inflate(block);if(n==0)throw new IOException("绘制数据不完整");if(out.size()+n>limit)throw new IOException("绘制数据超出限制");out.write(block,0,n);}
            if(inflater.getRemaining()!=0)throw new IOException("绘制数据包含多余内容");return out.toByteArray();
        }catch(java.util.zip.DataFormatException e){throw new IOException("绘制数据损坏");}finally{inflater.end();}
    }
    private static ByteBuffer buffer(byte[] raw,String magic)throws IOException{
        if(raw.length<4||!new String(raw,0,4,StandardCharsets.US_ASCII).equals(magic))throw new IOException("绘制版本不兼容");return ByteBuffer.wrap(raw).order(ByteOrder.LITTLE_ENDIAN);
    }
    private static int u16(ByteBuffer b){return b.getShort()&65535;}
    public static Asset asset(byte[] data)throws Exception{
        byte[] raw=inflate(data,MAX_ASSET);ByteBuffer b=buffer(raw,"QSA2");if(raw.length<44)throw new IOException("素材数据不完整");
        byte[] hash=Arrays.copyOfRange(raw,4,36);b.position(36);int w=u16(b),h=u16(b);
        if(w<1||h<1||w>1024||h>1024||raw.length!=44+w*h*4||!new String(raw,40,4,StandardCharsets.US_ASCII).equals("RGBA"))throw new IOException("素材尺寸错误");
        MessageDigest digest=MessageDigest.getInstance("SHA-256");digest.update(raw,36,raw.length-36);
        if(!MessageDigest.isEqual(hash,digest.digest()))throw new IOException("素材校验失败");
        for(int at=44;at<raw.length;at+=4)if(raw[at+3]==0&&(raw[at]!=0||raw[at+1]!=0||raw[at+2]!=0))throw new IOException("素材透明区域错误");
        return new Asset(SpectatorProtocol.hex(hash),w,h,Arrays.copyOfRange(raw,44,raw.length),data);
    }
    public static Frame frame(byte[] data)throws Exception{
        byte[] raw=inflate(data,MAX_FRAME);ByteBuffer b=buffer(raw,"QSC2");if(raw.length<20)throw new IOException("场景数据不完整");b.position(4);
        long sequence=Integer.toUnsignedLong(b.getInt());int width=u16(b),height=u16(b),count=u16(b),namesSize=u16(b),rosterSize=u16(b),reserved=u16(b);
        if(sequence==0||width!=800||height!=600||count<1||count>4096||namesSize>512||rosterSize>512||reserved!=0)throw new IOException("场景参数错误");
        List<Command> commands=new ArrayList<>();Set<String> assets=new HashSet<>();int vertices=0;boolean complete=false;
        for(int i=0;i<count;i++){
            if(b.remaining()-namesSize-rosterSize<66)throw new IOException("场景绘制数据不完整");
            int kind=b.get()&255,primitive=b.get()&255,flags=u16(b);int[] state=new int[12];for(int s=0;s<12;s++)state[s]=b.get()&255;
            int color=b.getInt(),x=u16(b),y=u16(b),w=u16(b),h=u16(b);float depth=b.getFloat();byte[] hash=new byte[32];b.get(hash);int n=u16(b);
            if(x+w>800||y+h>600||!Float.isFinite(depth)||depth<0||depth>1)throw new IOException("场景裁剪错误");
            String id=SpectatorProtocol.hex(hash);boolean empty=id.equals("0000000000000000000000000000000000000000000000000000000000000000");
            float[] values=new float[0];
            if(kind==0){if(primitive!=0||n!=0||flags==0||(flags&~48)!=0||!empty)throw new IOException("场景清除参数错误");for(int s:state)if(s!=0)throw new IOException("场景清除参数错误");if((flags&16)!=0&&x==0&&y==0&&w==800&&h==600)complete=true;}
            else if(kind==1){
                if(!complete||(flags&~63)!=0||(flags>>4)<1||(flags>>4)>3||primitive<1||primitive>6||n<1||n>8192||(primitive==2&&n%2!=0)||(primitive==4&&n%3!=0)||((primitive==5||primitive==6)&&n<3))throw new IOException("场景绘制参数错误");
                for(int s=0;s<2;s++)if(state[s]<1||state[s]>11)throw new IOException("场景混合参数错误");
                for(int s=2;s<4;s++)if(state[s]<1||state[s]>8)throw new IOException("场景比较参数错误");
                if((state[5]&2)!=0||((state[5]>>2)&7)<1||((state[5]>>2)&7)>4||(state[5]>>5)<1||(state[5]>>5)>4||state[6]<2||state[6]>7||state[9]<1||state[9]>7)throw new IOException("场景采样参数错误");
                for(int s:new int[]{7,8,10,11})if((state[s]&15)>3||(state[s]&~63)!=0)throw new IOException("场景着色参数错误");
                vertices+=n;if(vertices>32768||b.remaining()-namesSize-rosterSize<n*24)throw new IOException("场景顶点过多");
                values=new float[n*9];for(int v=0;v<n;v++){for(int f=0;f<5;f++){float value=b.getFloat();if(!Float.isFinite(value)||Math.abs(value)>(f>2?1000:100000))throw new IOException("场景坐标错误");values[v*9+f]=value;}
                    int c=b.getInt();values[v*9+5]=((c>>>16)&255)/255f;values[v*9+6]=((c>>>8)&255)/255f;values[v*9+7]=(c&255)/255f;values[v*9+8]=(c>>>24)/255f;}
                if(!empty)assets.add(id);
            } else throw new IOException("场景指令不兼容");
            commands.add(new Command(kind,primitive,flags,color,x,y,w,h,state,depth,empty?"":id,values));
        }
        if(!complete||b.remaining()!=namesSize+rosterSize)throw new IOException("场景不是完整画面");
        for(int at=b.position();at<raw.length;at++)if(raw[at]<32||raw[at]>126)throw new IOException("名单格式错误");
        String names=new String(raw,b.position(),namesSize,StandardCharsets.US_ASCII),roster=new String(raw,b.position()+namesSize,rosterSize,StandardCharsets.US_ASCII);
        return new Frame(sequence,commands,SpectatorProtocol.nameRows(names,true),SpectatorProtocol.playerRows(roster),assets);
    }
}
