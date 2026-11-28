package dev.qqtang.spectator;

import java.io.EOFException;
import java.net.ConnectException;
import java.net.SocketException;
import java.net.SocketTimeoutException;
import java.net.UnknownHostException;
import java.security.cert.CertificateException;
import java.security.cert.CertificateExpiredException;
import java.security.cert.CertificateNotYetValidException;
import java.security.cert.CertPathBuilderException;
import java.security.cert.CertPathValidatorException;
import javax.net.ssl.SSLException;
import javax.net.ssl.SSLHandshakeException;
import javax.net.ssl.SSLPeerUnverifiedException;

/** An SSL transport error alone is not evidence of a certificate mismatch. */
final class ConnectionFailure {
    enum Kind { CERTIFICATE_DATE, PEER_IDENTITY, CERTIFICATE_TRUST, CONNECT, TIMEOUT, DNS, INTERRUPTED, TLS_HANDSHAKE, TLS_CONNECTION, OTHER }

    static Kind kind(Throwable error) {
        boolean date=false,identity=false,certificate=false,connect=false,timeout=false,dns=false,interrupted=false,handshake=false,tls=false;
        // Bound malformed/cyclic cause chains without retaining exceptions.
        for(int depth=0;error!=null&&depth<16;depth++,error=error.getCause()) {
            date|=error instanceof CertificateExpiredException||error instanceof CertificateNotYetValidException;
            if(error instanceof CertPathValidatorException) {
                CertPathValidatorException.Reason reason=((CertPathValidatorException)error).getReason();
                date|=reason==CertPathValidatorException.BasicReason.EXPIRED||reason==CertPathValidatorException.BasicReason.NOT_YET_VALID;
            }
            identity|=error instanceof SSLPeerUnverifiedException;
            certificate|=error instanceof CertificateException||error instanceof CertPathValidatorException||error instanceof CertPathBuilderException;
            connect|=error instanceof ConnectException;
            timeout|=error instanceof SocketTimeoutException;
            dns|=error instanceof UnknownHostException;
            interrupted|=error instanceof SocketException||error instanceof EOFException;
            handshake|=error instanceof SSLHandshakeException;
            tls|=error instanceof SSLException;
        }
        if(date)return Kind.CERTIFICATE_DATE;
        if(identity)return Kind.PEER_IDENTITY;
        if(certificate)return Kind.CERTIFICATE_TRUST;
        if(connect)return Kind.CONNECT;
        if(timeout)return Kind.TIMEOUT;
        if(dns)return Kind.DNS;
        if(interrupted)return Kind.INTERRUPTED;
        if(handshake)return Kind.TLS_HANDSHAKE;
        if(tls)return Kind.TLS_CONNECTION;
        return Kind.OTHER;
    }

    static String message(Throwable error) {
        switch(kind(error)) {
            case CERTIFICATE_DATE:return "C01 证书有效期校验失败，请核对手机日期和时间，并联系管理员检查证书";
            case PEER_IDENTITY:return "C02 服务器身份校验失败，请核对服务器地址，并联系管理员核对配套证书";
            case CERTIFICATE_TRUST:return "C03 服务器证书校验失败，请管理员核对服务端与APK的配套证书";
            case CONNECT:return "N01 旁观服务未能连接，请联系管理员确认服务已开启及端口可达";
            case TIMEOUT:return "N02 旁观连接超时，请检查网络，并联系管理员确认旁观服务可达";
            case DNS:return "N03 服务器地址无法找到，请检查网络和填写的地址";
            case INTERRUPTED:return "N04 旁观连接中断，请重试；持续出现时请联系管理员检查服务入口";
            case TLS_HANDSHAKE:return "T01 无法建立安全连接，请联系管理员检查旁观入口的TLS配置";
            case TLS_CONNECTION:return "T02 安全连接中断，请检查网络，并联系管理员核对旁观服务";
            default:return error==null||error.getMessage()==null?"连接中断，请重试":error.getMessage();
        }
    }
}
