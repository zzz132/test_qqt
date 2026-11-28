package dev.qqtang.spectator;

import java.io.IOException;
import java.util.Locale;

/** A server name and optional port. Never accepts a URL, userinfo or path. */
final class SpectatorEndpoint {
    static final int DEFAULT_PORT = 18444;
    final String host;
    final int port;

    private SpectatorEndpoint(String host, int port) {
        this.host = host;
        this.port = port;
    }

    static SpectatorEndpoint parse(String value) throws IOException {
        if (value == null) throw invalid();
        value = value.trim().toLowerCase(Locale.ROOT);
        String[] parts = value.split(":", -1);
        if (parts.length > 2 || parts[0].isEmpty() || parts[0].length() > 253) throw invalid();
        String host = parts[0];
        int port = DEFAULT_PORT;
        if (parts.length == 2) {
            if (!parts[1].matches("[0-9]{1,5}")) throw invalid();
            port = Integer.parseInt(parts[1]);
            if (port < 1 || port > 65535) throw invalid();
        }
        for (String label : host.split("\\.", -1)) {
            if (!label.matches("[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")) throw invalid();
        }
        if (host.matches("[0-9.]+")) {
            String[] octets = host.split("\\.", -1);
            if (octets.length != 4) throw invalid();
            for (String octet : octets) {
                if (octet.length() > 3 || (octet.length() > 1 && octet.charAt(0) == '0') || Integer.parseInt(octet) > 255) throw invalid();
            }
        }
        return new SpectatorEndpoint(host, port);
    }

    String authority() {
        return host + (port == DEFAULT_PORT ? "" : ":" + port);
    }

    private static IOException invalid() {
        return new IOException("请输入服务器IP或域名，可附加端口，例如 192.168.1.10:18444");
    }
}
