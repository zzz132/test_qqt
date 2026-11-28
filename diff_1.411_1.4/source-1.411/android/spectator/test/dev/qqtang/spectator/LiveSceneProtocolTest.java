package dev.qqtang.spectator;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.cert.CertificateFactory;
import java.util.*;
import java.util.zip.ZipFile;
import javax.net.ssl.*;

/** Real paired TLS/proof, Go source transfer, APK cache and Java scene decoder. */
public final class LiveSceneProtocolTest {
    static SSLSocketFactory tls;static String token="";
    static String field(String json,String name){java.util.regex.Matcher m=java.util.regex.Pattern.compile("\\\""+name+"\\\"\\s*:\\s*\\\"([^\\\"]+)\\\"").matcher(json);if(!m.find())throw new AssertionError(name);return m.group(1);}
    static HttpsURLConnection open(String path)throws Exception{HttpsURLConnection c=(HttpsURLConnection)new URL("https://127.0.0.1:18444"+path).openConnection();c.setSSLSocketFactory(tls);c.setConnectTimeout(4000);c.setReadTimeout(5000);if(!token.isEmpty())c.setRequestProperty("Authorization","Bearer "+token);return c;}
    static String post(String path,String body)throws Exception{HttpsURLConnection c=open(path);try{c.setRequestMethod("POST");c.setDoOutput(true);byte[] raw=body.getBytes(StandardCharsets.UTF_8);c.setFixedLengthStreamingMode(raw.length);c.setRequestProperty("Content-Type","application/json");try(OutputStream out=c.getOutputStream()){out.write(raw);}if(c.getResponseCode()!=200)throw new AssertionError(c.getResponseCode());try(InputStream in=c.getInputStream()){return new String(in.readAllBytes(),StandardCharsets.UTF_8);}}finally{c.disconnect();}}
    public static void main(String[] args)throws Exception{
        Map<String,SceneProtocol.Asset> materials=new HashMap<>();try(ZipFile apk=new ZipFile(args[1])){String index=new String(apk.getInputStream(apk.getEntry("assets/scene/index.txt")).readAllBytes(),StandardCharsets.US_ASCII);for(String key:index.split("\r?\n"))if(!key.isEmpty())materials.put(key,SceneProtocol.asset(apk.getInputStream(apk.getEntry("assets/scene/"+key+".z")).readAllBytes()));}
        KeyStore store=KeyStore.getInstance(KeyStore.getDefaultType());store.load(null,null);try(InputStream in=new FileInputStream(args[0])){store.setCertificateEntry("pair",CertificateFactory.getInstance("X.509").generateCertificate(in));}TrustManagerFactory managers=TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());managers.init(store);SSLContext context=SSLContext.getInstance("TLS");context.init(null,managers.getTrustManagers(),null);tls=context.getSocketFactory();
        String challenge=post("/v1/challenge","{\"uin\":1}");java.util.regex.Matcher match=java.util.regex.Pattern.compile("\\\"iterations\\\"\\s*:\\s*([0-9]+)").matcher(challenge);if(!match.find())throw new AssertionError();int iterations=Integer.parseInt(match.group(1));byte[] proof=SpectatorProtocol.proof("Qqt15test".toCharArray(),SpectatorProtocol.unhex(field(challenge,"salt")),iterations,SpectatorProtocol.unhex(field(challenge,"nonce")),1);
        token=field(post("/v1/login","{\"challenge\":\""+field(challenge,"challenge")+"\",\"proof\":\""+SpectatorProtocol.hex(proof)+"\"}"),"token");
        HttpsURLConnection c=open("/v1/watch?room=63&mode=scene&have="+String.join(",",materials.keySet()));Set<String> bundled=new HashSet<>(materials.keySet()),received=new HashSet<>();
        try{if(c.getResponseCode()!=200)throw new AssertionError("stream HTTP status");StreamInfo info=StreamInfo.parse(c.getHeaderField("X-QQT-Renderer"),c.getHeaderField("X-QQT-Canvas"),c.getHeaderField("X-QQT-FPS"));if(info.fpsLimit!=10)throw new AssertionError("reviewed server contract is 10 FPS");DataInputStream in=new DataInputStream(c.getInputStream());long start=System.nanoTime(),seq=0;int frames=0;boolean meta=false,names=false,right=false,cacheUsed=false;
            while(System.nanoTime()-start<2200000000L){SpectatorProtocol.Packet packet=SpectatorProtocol.read(in);if(packet.kind=='M')meta=true;else if(packet.kind=='A'){SceneProtocol.Asset a=SceneProtocol.asset(packet.data);if(!received.add(a.id)||bundled.contains(a.id))throw new AssertionError("material resent");materials.put(a.id,a);}else if(packet.kind=='S'){SceneProtocol.Frame frame=SceneProtocol.frame(packet.data);if(frame.sequence<=seq||!materials.keySet().containsAll(frame.assets))throw new AssertionError("snapshot");seq=frame.sequence;frames++;if(!frame.names.isEmpty()&&!frame.players.isEmpty())names=true;for(String id:frame.assets)if(bundled.contains(id))cacheUsed=true;for(SceneProtocol.Command cmd:frame.commands)for(int at=0;at<cmd.vertices.length;at+=9)if(cmd.vertices[at]>620)right=true;}else if(packet.kind=='F')throw new AssertionError("JPEG in scene mode");else if(packet.kind=='E')throw new AssertionError(new String(packet.data,StandardCharsets.UTF_8));}
            double seconds=(System.nanoTime()-start)/1e9;double fps=frames/seconds;if(!meta||!names||!right||!cacheUsed||fps<info.fpsLimit*0.75||fps>info.fpsLimit+1)throw new AssertionError("incomplete integration "+frames+" frames / "+seconds+" seconds");System.out.printf("Paired scene TLS + APK materials + Java decoder: %.2f FPS (%d frames/%.2fs), server limit %d, %d missing materials delivered once; full right-side data and names verified. Android runtime not tested.%n",fps,frames,seconds,info.fpsLimit,received.size());
        }finally{c.disconnect();}post("/v1/logout","{}");
    }
}
