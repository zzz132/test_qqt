package dev.qqtang.spectator;

import java.io.IOException;

/** Values negotiated with the server, independent of Android UI classes. */
final class StreamInfo {
    final int fpsLimit;

    private StreamInfo(int fpsLimit) { this.fpsLimit = fpsLimit; }

    static StreamInfo parse(String renderer, String canvas, String fps) throws IOException {
        if (!"scene-2".equals(renderer) || !"800x600".equals(canvas)) {
            throw new IOException("服务器尚未启用完整画面旁观，请管理员检查配套服务");
        }
        if (fps == null || !fps.matches("[0-9]{1,2}")) throw new IOException("旁观服务返回的帧率资料无效");
        int limit = Integer.parseInt(fps);
        if (limit < 1 || limit > 60) throw new IOException("旁观服务返回的帧率资料无效");
        return new StreamInfo(limit);
    }
}
