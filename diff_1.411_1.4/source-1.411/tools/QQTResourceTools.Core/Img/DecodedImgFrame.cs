namespace QQTResourceTools.Core.Img;

public sealed record DecodedImgFrame(
    int Direction,
    int FrameIndex,
    uint Mode,
    uint Width,
    uint Height,
    string OutputPath
);

