package dev.qqtang.spectator;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.cert.CertificateFactory;
import javax.net.ssl.*;

/** Real paired TLS/auth/frame integration against the loopback-only fixture. */
public class LiveProtocolTest {
    private static SSLSocketFactory tls;
    private static String token="";
    private static String field(String json,String name){java.util.regex.Matcher m=java.util.regex.Pattern.compile("\\\""+name+"\\\"\\s*:\\s*\\\"([^\\\"]+)\\\"").matcher(json);if(!m.find())throw new AssertionError(name);return m.group(1);}
    private static HttpsURLConnection open(String path)throws Exception{
        HttpsURLConnection c=(HttpsURLConnection)new URL("https://127.0.0.1:18444"+path).openConnection();c.setSSLSocketFactory(tls);c.setConnectTimeout(4000);c.setReadTimeout(5000);if(!token.isEmpty())c.setRequestProperty("Authorization","Bearer "+token);return c;
    }
    private static String post(String path,String body)throws Exception{
        HttpsURLConnection c=open(path);try{c.setRequestMethod("POST");c.setDoOutput(true);byte[] raw=body.getBytes(StandardCharsets.UTF_8);c.setFixedLengthStreamingMode(raw.length);c.setRequestProperty("Content-Type","application/json");try(OutputStream out=c.getOutputStream()){out.write(raw);}if(c.getResponseCode()!=200)throw new AssertionError(c.getResponseCode());try(InputStream in=c.getInputStream()){return new String(in.readAllBytes(),StandardCharsets.UTF_8);}}finally{c.disconnect();}
    }
    public static void main(String[] args)throws Exception{
        KeyStore store=KeyStore.getInstance(KeyStore.getDefaultType());store.load(null,null);try(InputStream in=new FileInputStream(args[0])){store.setCertificateEntry("pair",CertificateFactory.getInstance("X.509").generateCertificate(in));}TrustManagerFactory managers=TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());managers.init(store);SSLContext context=SSLContext.getInstance("TLS");context.init(null,managers.getTrustManagers(),null);tls=context.getSocketFactory();
        String challenge=post("/v1/challenge","{\"uin\":1}");java.util.regex.Matcher m=java.util.regex.Pattern.compile("\\\"iterations\\\"\\s*:\\s*([0-9]+)").matcher(challenge);if(!m.find())throw new AssertionError();int iterations=Integer.parseInt(m.group(1));byte[] proof=SpectatorProtocol.proof("Qqt15test".toCharArray(),SpectatorProtocol.unhex(field(challenge,"salt")),iterations,SpectatorProtocol.unhex(field(challenge,"nonce")),1);
        token=field(post("/v1/login","{\"challenge\":\""+field(challenge,"challenge")+"\",\"proof\":\""+SpectatorProtocol.hex(proof)+"\"}"),"token");
        HttpsURLConnection c=open("/v1/watch?room=63");try{if(c.getResponseCode()!=200)throw new AssertionError(c.getResponseCode());DataInputStream in=new DataInputStream(c.getInputStream());long start=System.nanoTime();int frames=0;boolean meta=false,names=false;while(System.nanoTime()-start<2200000000L){SpectatorProtocol.Packet packet=SpectatorProtocol.read(in);if(packet.kind=='M')meta=true;else if(packet.kind=='F'){frames++;byte[] jpeg=java.util.Arrays.copyOfRange(packet.data,4,packet.data.length);if(!SpectatorProtocol.names(jpeg).isEmpty())names=true;}else if(packet.kind=='E')throw new AssertionError(new String(packet.data,StandardCharsets.UTF_8));}double seconds=(System.nanoTime()-start)/1e9;if(!meta||!names||frames<25||frames>38)throw new AssertionError("frames="+frames+" meta="+meta+" names="+names);System.out.printf("Paired TLS + Java proof + locked room + JPEG/name decoding passed. %.2f frames/sec (%d frames, %.2fs).%n",frames/seconds,frames,seconds);}finally{c.disconnect();}
        post("/v1/logout","{}");
    }
}
