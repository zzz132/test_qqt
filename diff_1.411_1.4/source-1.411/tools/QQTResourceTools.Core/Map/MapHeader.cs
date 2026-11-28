namespace QQTResourceTools.Core.Map;

public readonly record struct MapHeader(
    int Version,
    uint NativeRuleId,
    uint MaxPlayers,
    int Width,
    int Height)
{
    public const int DefaultWidth = 15;
    public const int DefaultHeight = 13;

    public int HeaderSize => Version == 4 ? 20 : 12;

    public static MapHeader ReadFrom(BinaryReader reader)
    {
        ArgumentNullException.ThrowIfNull(reader);

        int version = reader.ReadInt32();
        if (version is not 3 and not 4)
        {
            throw new InvalidDataException($"Unsupported map version: {version}.");
        }

        uint nativeRuleId = reader.ReadUInt32();
        uint maxPlayers = reader.ReadUInt32();
        int width = version == 4 ? reader.ReadInt32() : DefaultWidth;
        int height = version == 4 ? reader.ReadInt32() : DefaultHeight;
        return new MapHeader(version, nativeRuleId, maxPlayers, width, height);
    }
}
