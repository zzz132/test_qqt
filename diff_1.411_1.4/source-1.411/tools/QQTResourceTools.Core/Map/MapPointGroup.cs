namespace QQTResourceTools.Core.Map;

public enum MapPointGroupKind
{
    HiddenItemCells,
    SpawnGroupA,
    SpawnGroupB,
    ObjectiveCells,
}

public sealed record MapPointGroup(
    MapPointGroupKind Kind,
    int CountOffset,
    int CellsOffset,
    IReadOnlyList<MapPoint> Points);
