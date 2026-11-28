namespace QQTResourceTools.Core.Pkg;

public readonly record struct IdxHeader(uint Magic, uint FileCount, uint TableOffset, uint TableSize)
{
    public const uint ExpectedMagic = 100;

    public static IdxHeader ReadFrom(BinaryReader reader)
    {
        uint magic = reader.ReadUInt32();
        uint fileCount = reader.ReadUInt32();
        uint tableOffset = reader.ReadUInt32();
        uint tableSize = reader.ReadUInt32();
        return new IdxHeader(magic, fileCount, tableOffset, tableSize);
    }
}

