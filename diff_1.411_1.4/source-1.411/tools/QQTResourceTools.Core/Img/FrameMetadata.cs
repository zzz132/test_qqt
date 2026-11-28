namespace QQTResourceTools.Core.Img;

public readonly record struct FrameMetadata(int Cx, int Cy, uint Mode)
{
    public static FrameMetadata ReadFrom(BinaryReader reader)
    {
        uint magic = reader.ReadUInt32();
        if (magic != 0)
        {
            throw new InvalidDataException($"Unexpected IMG frame metadata magic: {magic}.");
        }

        int cx = reader.ReadInt32();
        int cy = reader.ReadInt32();
        uint mode = reader.ReadUInt32();
        return new FrameMetadata(cx, cy, mode);
    }
}

