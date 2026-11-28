package dev.qqtang.spectator;

import java.io.IOException;

/** Connection boundaries and negotiated metadata used by the actual APK. */
public final class ConnectionContractTest {
    private static void require(boolean value) { if (!value) throw new AssertionError(); }
    public static void main(String[] args) throws Exception {
        require(SpectatorEndpoint.parse("  EXAMPLE.com ").authority().equals("example.com"));
        require(SpectatorEndpoint.parse("127.0.0.1:18444").authority().equals("127.0.0.1"));
        require(SpectatorEndpoint.parse("127.0.0.1:28444").port == 28444);
        require(SpectatorEndpoint.parse("localhost").host.equals("localhost"));
        for (String value : new String[]{"", "https://example.com", "user@example.com", "example.com/path", "example.com?x=1", "bad_host", "a..b", "-host", "host-", "256.1.1.1", "01.2.3.4", "1.2.3", "host:0", "host:65536", "host:", "host:abc", "host:1:2"}) {
            try { SpectatorEndpoint.parse(value); throw new AssertionError("accepted unsafe endpoint: " + value); }
            catch (IOException expected) { }
        }
        require(StreamInfo.parse("scene-2", "800x600", "10").fpsLimit == 10);
        require(StreamInfo.parse("scene-2", "800x600", "15").fpsLimit == 15);
        for (String[] values : new String[][]{{"jpeg", "800x600", "10"}, {null, "800x600", "10"}, {"scene-2", "600x520", "10"}, {"scene-2", "800x600", null}, {"scene-2", "800x600", "0"}, {"scene-2", "800x600", "61"}}) {
            try { StreamInfo.parse(values[0], values[1], values[2]); throw new AssertionError("accepted incompatible stream"); }
            catch (IOException expected) { }
        }
        System.out.println("Connection contract passed: endpoint isolation, optional port and actual negotiated canvas/FPS.");
    }
}
