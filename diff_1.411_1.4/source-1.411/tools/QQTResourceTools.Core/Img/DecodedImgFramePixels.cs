namespace QQTResourceTools.Core.Img;

public readonly record struct DecodedImgFramePixels(
    int Direction,
    int Frame,
    int Cx,
    int Cy,
    uint Mode,
    uint Width,
    uint Height,
    byte[] Rgba32
);

