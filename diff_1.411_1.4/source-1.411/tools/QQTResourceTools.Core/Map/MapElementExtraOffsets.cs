namespace QQTResourceTools.Core.Map;

public readonly record struct MapOffset(int X, int Y);

public static class MapElementExtraOffsets
{
    public static MapOffset Get(int elementValue) =>
        elementValue switch
        {
            14116 => new MapOffset(-7, -13),
            14117 => new MapOffset(+7, +4),
            14118 => new MapOffset(+7, -13),
            14119 => new MapOffset(-7, -12),
            _ => default,
        };
}

