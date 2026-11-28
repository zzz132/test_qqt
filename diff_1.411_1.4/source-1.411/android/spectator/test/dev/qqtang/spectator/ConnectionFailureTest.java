package dev.qqtang.spectator;

import java.io.*;
import java.net.*;
import java.security.KeyStore;
import java.security.cert.*;
import javax.net.ssl.*;

/** Real TCP/TLS failures plus Android-style nested causes; no device/emulator. */
public final class ConnectionFailureTest {
    static void require(boolean yes,String text){if(!yes)throw new AssertionError(text);}
    static boolean certificate(Throwable e){ConnectionFailure.Kind k=ConnectionFailure.kind(e);return k==ConnectionFailure.Kind.CERTIFICATE_DATE||k==ConnectionFailure.Kind.PEER_IDENTITY||k==ConnectionFailure.Kind.CERTIFICATE_TRUST;}
    static SSLSocketFactory trust(String path)throws Exception{
        KeyStore store=KeyStore.getInstance(KeyStore.getDefaultType());store.load(null,null);
        try(InputStream input=new FileInputStream(path)){store.setCertificateEntry("fixture",CertificateFactory.getInstance("X.509").generateCertificate(input));}
        TrustManagerFactory managers=TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());managers.init(store);
        SSLContext ssl=SSLContext.getInstance("TLS");ssl.init(null,managers.getTrustManagers(),null);return ssl.getSocketFactory();
    }
    static HttpsURLConnection open(int port,SSLSocketFactory tls)throws Exception{
        HttpsURLConnection c=(HttpsURLConnection)new URL("https://127.0.0.1:"+port+"/v1/rooms").openConnection();
        c.setSSLSocketFactory(tls);c.setConnectTimeout(1500);c.setReadTimeout(1500);c.setUseCaches(false);return c;
    }
    public static void main(String[] args)throws Exception{
        SSLHandshakeException reset=new SSLHandshakeException("connection closed during handshake");reset.initCause(new SocketException("connection reset"));
        require(ConnectionFailure.kind(reset)==ConnectionFailure.Kind.INTERRUPTED,"nested transport reset");
        SSLHandshakeException untrusted=new SSLHandshakeException("handshake rejected");untrusted.initCause(new CertPathValidatorException("untrusted fixture certificate"));
        require(ConnectionFailure.kind(untrusted)==ConnectionFailure.Kind.CERTIFICATE_TRUST,"nested certificate validation");
        SSLHandshakeException expired=new SSLHandshakeException("handshake rejected");expired.initCause(new CertificateExpiredException("fixture"));
        require(ConnectionFailure.kind(expired)==ConnectionFailure.Kind.CERTIFICATE_DATE,"certificate dates");
        require(ConnectionFailure.kind(new SSLPeerUnverifiedException("fixture hostname"))==ConnectionFailure.Kind.PEER_IDENTITY,"peer identity");
        require(ConnectionFailure.kind(new SSLHandshakeException("protocol negotiation"))==ConnectionFailure.Kind.TLS_HANDSHAKE,"generic handshake must not imply certificate mismatch");
        require(ConnectionFailure.kind(new SSLException("TLS transport"))==ConnectionFailure.Kind.TLS_CONNECTION,"generic TLS must not imply certificate mismatch");
        require(ConnectionFailure.kind(new SocketTimeoutException())==ConnectionFailure.Kind.TIMEOUT,"timeout");
        require(ConnectionFailure.kind(new UnknownHostException())==ConnectionFailure.Kind.DNS,"DNS");
        SSLSocketFactory pinned=trust(args[0]);
        InetAddress loopback=InetAddress.getByName("127.0.0.1");
        int closedPort;try(ServerSocket reserve=new ServerSocket(0,1,loopback)){closedPort=reserve.getLocalPort();}
        HttpsURLConnection refused=open(closedPort,pinned);
        try{refused.getResponseCode();throw new AssertionError("closed port connected");}
        catch(IOException e){require(ConnectionFailure.kind(e)==ConnectionFailure.Kind.CONNECT,"actual refused TCP: "+e.getClass().getName());}
        finally{refused.disconnect();}
        try(ServerSocket abrupt=new ServerSocket(0,1,loopback)){
            Thread peer=new Thread(()->{try(Socket socket=abrupt.accept()){}catch(IOException ignored){}});peer.setDaemon(true);peer.start();
            HttpsURLConnection c=open(abrupt.getLocalPort(),pinned);
            try{c.getResponseCode();throw new AssertionError("abrupt TCP peer completed TLS");}
            catch(IOException e){require(!certificate(e),"actual truncated TLS was mislabeled as certificate failure");}
            finally{c.disconnect();}peer.join(2000);require(!peer.isAlive(),"TCP peer stopped");
        }
        HttpsURLConnection valid=open(18444,pinned);
        try{require(valid.getResponseCode()==401,"paired TLS must pass before anonymous API rejection");}finally{valid.disconnect();}
        HttpsURLConnection wrong=open(18444,trust(args[1]));
        try{wrong.getResponseCode();throw new AssertionError("unpaired certificate was accepted");}
        catch(IOException e){require(ConnectionFailure.kind(e)==ConnectionFailure.Kind.CERTIFICATE_TRUST,"actual mismatched certificate: "+e.getClass().getName());}
        finally{wrong.disconnect();}
        System.out.println("Connection error regression passed: actual paired TLS, rejected unpaired TLS, refused TCP, truncated handshake, nested reset, certificate/date/identity, timeout and DNS. Android runtime not tested.");
    }
}
