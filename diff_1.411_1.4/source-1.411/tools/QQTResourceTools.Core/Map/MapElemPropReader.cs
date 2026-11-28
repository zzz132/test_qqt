using System.Text;

namespace QQTResourceTools.Core.Map;

public static class MapElemPropReader
{
    private const int MaxElementCount = 65536;

    public static MapElemProp Read(Stream propStream)
    {
        ArgumentNullException.ThrowIfNull(propStream);
        if (!propStream.CanRead)
        {
            throw new ArgumentException("MapElemProp stream must be readable.", nameof(propStream));
        }

        using var reader = new BinaryReader(propStream, Encoding.UTF8, leaveOpen: true);
        int version = reader.ReadInt32();
        int elementCount = reader.ReadInt32();
        if (elementCount < 0 || elementCount > MaxElementCount)
        {
            throw new InvalidDataException($"Invalid mapElem.prop element count: {elementCount}.");
        }

        var elements = new List<MapElemPropEntry>(elementCount);
        for (int i = 0; i < elementCount; i++)
        {
            elements.Add(MapElemPropEntry.ReadFrom(reader));
        }

        return new MapElemProp(version, elements);
    }
}

