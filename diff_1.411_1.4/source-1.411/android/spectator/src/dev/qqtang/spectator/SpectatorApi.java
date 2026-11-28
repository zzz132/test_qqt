package dev.qqtang.spectator;

import android.content.Context;
import org.json.JSONObject;
import javax.net.ssl.*;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.cert.CertificateFactory;
import java.util.Properties;
import java.util.concurrent.atomic.AtomicReference;

final class SpectatorApi {
    static final class ApiException extends IOException {final int status;ApiException(int s,String m){super(m);status=s;}}
    private final SSLSocketFactory tls;
    final SceneBundle bundle;
    private final AtomicReference<HttpsURLConnection> live=new AtomicReference<>();
    volatile String host="180.188.24.87", token="";
    final String defaultHost;
    SpectatorApi(Context context)throws Exception{
        bundle=new SceneBundle(context.getAssets());
        Properties settings=new Properties();
        try(InputStream input=context.getAssets().open("connection.properties")){settings.load(input);}
        catch(FileNotFoundException legacy){}
        defaultHost=validHost(settings.getProperty("default_endpoint","180.188.24.87"));host=defaultHost;
        KeyStore trust=KeyStore.getInstance(KeyStore.getDefaultType());trust.load(null,null);
        try(InputStream input=context.getAssets().open("server-cert.pem")){trust.setCertificateEntry("qqt-spectator",CertificateFactory.getInstance("X.509").generateCertificate(input));}
        TrustManagerFactory managers=TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());managers.init(trust);
        SSLContext ssl=SSLContext.getInstance("TLS");ssl.init(null,managers.getTrustManagers(),null);tls=ssl.getSocketFactory();
    }
    static String validHost(String value)throws IOException{
        return SpectatorEndpoint.parse(value).authority();
    }
    HttpsURLConnection open(String path,String method)throws IOException{
        SpectatorEndpoint endpoint=SpectatorEndpoint.parse(host);
        HttpsURLConnection c=(HttpsURLConnection)new URL("https",endpoint.host,endpoint.port,path).openConnection();
        c.setSSLSocketFactory(tls);c.setConnectTimeout(6000);c.setReadTimeout(8000);c.setRequestMethod(method);c.setUseCaches(false);c.setRequestProperty("Accept","application/json");
        if(!token.isEmpty())c.setRequestProperty("Authorization","Bearer "+token);return c;
    }
    static String readText(InputStream input,int limit)throws IOException{
        if(input==null)return "";try(InputStream in=input;ByteArrayOutputStream buffer=new ByteArrayOutputStream()){byte[] part=new byte[4096];int n;while((n=in.read(part))!=-1){if(buffer.size()+n>limit)throw new IOException("服务器回应过大");buffer.write(part,0,n);}return buffer.toString("UTF-8");}
    }
    static void check(HttpsURLConnection c)throws Exception{
        int status=c.getResponseCode();if(status!=200){String raw=readText(c.getErrorStream(),4096);String message="服务器连接失败（"+status+"）";try{message=new JSONObject(raw).optString("error",message);}catch(Exception ignored){}throw new ApiException(status,message);}
    }
    JSONObject request(String path,JSONObject body)throws Exception{
        HttpsURLConnection c=open(path,body==null?"GET":"POST");try{
            if(body!=null){byte[] data=body.toString().getBytes(StandardCharsets.UTF_8);c.setDoOutput(true);c.setRequestProperty("Content-Type","application/json");c.setFixedLengthStreamingMode(data.length);try(OutputStream out=c.getOutputStream()){out.write(data);}}
            check(c);return new JSONObject(readText(c.getInputStream(),262144));
        }finally{c.disconnect();}
    }
    void login(long uin,char[] password)throws Exception{
        token="";try{
            JSONObject c=request("/v1/challenge",new JSONObject().put("uin",uin));
            byte[] proof=SpectatorProtocol.proof(password,SpectatorProtocol.unhex(c.getString("salt")),c.getInt("iterations"),SpectatorProtocol.unhex(c.getString("nonce")),uin);
            try{JSONObject result=request("/v1/login",new JSONObject().put("challenge",c.getString("challenge")).put("proof",SpectatorProtocol.hex(proof)));token=result.getString("token");}
            finally{java.util.Arrays.fill(proof,(byte)0);}
        }finally{java.util.Arrays.fill(password,'\0');}
    }
    interface StreamListener {boolean active();void opened(StreamInfo info);void packet(SpectatorProtocol.Packet p)throws Exception;}
    void watch(int room,StreamListener listener)throws Exception{
        HttpsURLConnection c=open("/v1/watch?room="+room+"&mode=scene&have="+bundle.have(),"GET");live.set(c);try{
            if(!listener.active())return;c.setRequestProperty("Accept","application/x-qqt-frames");check(c);
            listener.opened(StreamInfo.parse(c.getHeaderField("X-QQT-Renderer"),c.getHeaderField("X-QQT-Canvas"),c.getHeaderField("X-QQT-FPS")));
            try(DataInputStream in=new DataInputStream(new BufferedInputStream(c.getInputStream()))){while(listener.active()){SpectatorProtocol.Packet p=SpectatorProtocol.read(in);listener.packet(p);if(p.kind=='E')return;}}
        }finally{live.compareAndSet(c,null);c.disconnect();}
    }
    void stop(){HttpsURLConnection c=live.getAndSet(null);if(c!=null)c.disconnect();}
    void logout(String oldToken)throws Exception{
        if(oldToken.isEmpty())return;HttpsURLConnection c=open("/v1/logout","POST");try{c.setRequestProperty("Authorization","Bearer "+oldToken);check(c);}finally{c.disconnect();}
    }
    static String friendly(Exception error){
        if(error instanceof ApiException)return error.getMessage();
        return ConnectionFailure.message(error);
    }
}
