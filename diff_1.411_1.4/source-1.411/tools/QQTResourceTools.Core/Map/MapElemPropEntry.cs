namespace QQTResourceTools.Core.Map;

public readonly record struct MapElemPropEntry(
    int Id,
    short Width,
    short Height,
    short OffsetX,
    short OffsetY,
    int Life,
    int Level,
    int Special,
    int[] Attrs)
{
    public static MapElemPropEntry ReadFrom(BinaryReader reader)
    {
        ArgumentNullException.ThrowIfNull(reader);

        int id = reader.ReadInt32();
        short width = reader.ReadInt16();
        short height = reader.ReadInt16();
        short offsetX = reader.ReadInt16();
        short offsetY = reader.ReadInt16();
        int life = reader.ReadInt32();
        int level = reader.ReadInt32();
        int special = reader.ReadInt32();

        if (width <= 0 || height <= 0)
        {
            throw new InvalidDataException($"Invalid mapElem.prop entry size: {width}x{height} (id: {id}).");
        }

        int attrCount = checked(width * height);
        int[] attrs = new int[attrCount];
        for (int i = 0; i < attrs.Length; i++)
        {
            attrs[i] = reader.ReadInt32();
        }

        return new MapElemPropEntry(id, width, height, offsetX, offsetY, life, level, special, attrs);
    }
}

