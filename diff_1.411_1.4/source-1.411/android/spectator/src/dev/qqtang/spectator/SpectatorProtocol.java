package dev.qqtang.spectator;

import java.io.*;
import java.nio.ByteBuffer;
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.*;
import javax.crypto.Mac;
import javax.crypto.SecretKeyFactory;
import javax.crypto.spec.PBEKeySpec;
import javax.crypto.spec.SecretKeySpec;

/** Shared, bounded wire decoding; has no Android dependency for JVM tests. */
public final class SpectatorProtocol {
    public static final int FPS = 15, MAX_JPEG = 60000, WIDTH = 600, HEIGHT = 520;
    public static final class Packet { public final int kind; public final byte[] data; Packet(int k, byte[] d) { kind=k;data=d; } }
    public static Packet read(DataInputStream input) throws IOException {
        int size=input.readInt();
        if(size<1||size>SceneProtocol.MAX_ASSET+1)throw new IOException("画面数据格式错误");
        int kind=input.readUnsignedByte();
        int limit=kind=='A'?SceneProtocol.MAX_ASSET:kind=='S'?SceneProtocol.MAX_FRAME:MAX_JPEG+4096;
        if(size-1>limit)throw new IOException("画面数据超出限制");
        byte[] data=new byte[size-1];input.readFully(data);
        if(kind=='F'&&(data.length<6||data.length>MAX_JPEG+4||data[4]!=(byte)255||data[5]!=(byte)216))throw new IOException("画面格式错误");
        if(kind!='F'&&kind!='W'&&kind!='M'&&kind!='E'&&kind!='A'&&kind!='S')throw new IOException("旁观协议不兼容");
        if(kind=='W'&&data.length!=0)throw new IOException("等待帧格式错误");
        return new Packet(kind,data);
    }
    public static byte[] unhex(String text) throws IOException {
        if(text==null||(text.length()&1)!=0||text.length()>4096)throw new IOException("登录参数错误");
        byte[] result=new byte[text.length()/2];for(int i=0;i<result.length;i++){int a=Character.digit(text.charAt(2*i),16),b=Character.digit(text.charAt(2*i+1),16);if(a<0||b<0)throw new IOException("登录参数错误");result[i]=(byte)(a*16+b);}return result;
    }
    public static String hex(byte[] data) {StringBuilder b=new StringBuilder();for(byte v:data){b.append("0123456789abcdef".charAt((v&255)>>4));b.append("0123456789abcdef".charAt(v&15));}return b.toString();}
    private static byte[] mac(byte[] key,byte[] message)throws Exception{Mac m=Mac.getInstance("HmacSHA256");m.init(new SecretKeySpec(key,"HmacSHA256"));return m.doFinal(message);}
    public static byte[] proof(char[] password,byte[] salt,int iterations,byte[] nonce,long uin)throws Exception{
        if(password.length<6||password.length>16||salt.length<16||salt.length>64||iterations<100000||iterations>2000000||nonce.length!=32||uin<1||uin>0xffffffffL)throw new IOException("QQ号或密码格式不正确");
        for(char c:password)if(c<33||c>126)throw new IOException("游戏密码需为6至16位英文字符或数字");
        PBEKeySpec spec=new PBEKeySpec(password,salt,iterations,256);byte[] salted=null,client=null,stored=null;
        try{
            salted=SecretKeyFactory.getInstance("PBKDF2WithHmacSHA256").generateSecret(spec).getEncoded();
            client=mac(salted,"Client Key".getBytes(StandardCharsets.US_ASCII));stored=MessageDigest.getInstance("SHA-256").digest(client);
            ByteArrayOutputStream buffer=new ByteArrayOutputStream();buffer.write("QQTang local account login\0".getBytes(StandardCharsets.US_ASCII));buffer.write(ByteBuffer.allocate(4).putInt((int)uin).array());buffer.write(nonce);
            byte[] signature=mac(stored,buffer.toByteArray());for(int i=0;i<32;i++)signature[i]^=client[i];return signature;
        } finally{spec.clearPassword();Arrays.fill(password,'\0');if(salted!=null)Arrays.fill(salted,(byte)0);if(client!=null)Arrays.fill(client,(byte)0);if(stored!=null)Arrays.fill(stored,(byte)0);}
    }
    public static final class Name {public final int id,x,y;public final String text;Name(int i,int a,int b,String t){id=i;x=a;y=b;text=t;}}
    public static final class Player {public final int seat;public final long uin;public final String name;Player(int s,long u,String n){seat=s;uin=u;name=n;}}
    private static String marker(byte[] jpeg,String signature,int max){
        if(jpeg.length<2||jpeg.length>MAX_JPEG||jpeg[0]!=(byte)255||jpeg[1]!=(byte)216)return "";
        int at=2;String result="";boolean found=false;
        byte[] prefix=signature.getBytes(StandardCharsets.US_ASCII);
        while(at<jpeg.length){
            if((jpeg[at++]&255)!=255)return "";while(at<jpeg.length&&(jpeg[at]&255)==255)at++;if(at==jpeg.length)return "";
            int kind=jpeg[at++]&255;if(kind==218||kind==217)return result;if(kind==1||(kind>=208&&kind<=215))continue;
            if(kind==0||kind==216||at+2>jpeg.length)return "";int len=((jpeg[at]&255)<<8)|(jpeg[at+1]&255);if(len<2||len>jpeg.length-at)return "";
            if(kind==239&&len>=prefix.length+2){boolean equal=true;for(int i=0;i<prefix.length;i++)if(jpeg[at+2+i]!=prefix[i]){equal=false;break;}
                if(equal){if(found||len-prefix.length-2>max)return "";found=true;result=new String(jpeg,at+2+prefix.length,len-prefix.length-2,StandardCharsets.US_ASCII);}}
            at+=len;
        }return "";
    }
    private static String name(String hex)throws IOException{
        byte[] bytes=unhex(hex);if(bytes.length<1||bytes.length>20)throw new IOException("昵称长度错误");for(byte b:bytes)if((b&255)<32||(b&255)==127)throw new IOException("昵称格式错误");
        return new String(bytes,Charset.forName("GBK"));
    }
    private static int number(String text,int max){int v=Integer.parseInt(text);if(v<1||v>max)throw new NumberFormatException();return v;}
    public static List<Name> names(byte[] jpeg){
        return nameRows(marker(jpeg,"QQTNAMES1\n",512),false);
    }
    static List<Name> nameRows(String wire,boolean full){
        List<Name> result=new ArrayList<>();if(wire.isEmpty())return result;
        try{Set<Integer> ids=new HashSet<>();for(String row:wire.split(";",-1)){String[] f=row.split(",",-1);if(f.length!=4||result.size()==8)throw new IOException();int id=number(f[0],19999);if(!ids.add(id))throw new IOException();result.add(new Name(id,number(f[1],WIDTH)-1+(full?8:0),number(f[2],HEIGHT)-1+(full?20:0),name(f[3])));}}catch(Exception e){result.clear();}return result;
    }
    public static List<Player> roster(byte[] jpeg){
        return playerRows(marker(jpeg,"QQTROSTER1\n",512));
    }
    static List<Player> playerRows(String wire){
        List<Player> result=new ArrayList<>();if(wire.isEmpty())return result;
        try{Set<Integer> seats=new HashSet<>();Set<Long> ids=new HashSet<>();for(String row:wire.split(";",-1)){String[] f=row.split(",",-1);if(f.length!=3||result.size()==8)throw new IOException();int seat=number(f[0],8);long id=Long.parseLong(f[1]);if(id<1||id>0xffffffffL||!ids.add(id)||!seats.add(seat))throw new IOException();result.add(new Player(seat,id,name(f[2])));}}catch(Exception e){result.clear();}return result;
    }
}
