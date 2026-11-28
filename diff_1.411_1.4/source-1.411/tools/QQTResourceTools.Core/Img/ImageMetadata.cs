namespace QQTResourceTools.Core.Img;

public readonly record struct ImageMetadata(uint Width, uint Height, uint Unknown)
{
    public static ImageMetadata ReadFrom(BinaryReader reader)
    {
        uint width = reader.ReadUInt32();
        uint height = reader.ReadUInt32();
        uint unknown = reader.ReadUInt32();
        return new ImageMetadata(width, height, unknown);
    }
}

