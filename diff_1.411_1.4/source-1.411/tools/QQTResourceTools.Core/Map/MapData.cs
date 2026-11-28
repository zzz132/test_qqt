namespace QQTResourceTools.Core.Map;

public sealed record MapData(
    int FileSize,
    string Sha256,
    int WallItemRuleCountOffset,
    int FinalOffset,
    MapHeader Header,
    IReadOnlyList<MapLayer> Layers,
    IReadOnlyList<MapWallItemRule> WallItemRules,
    IReadOnlyList<MapPointGroup> PointGroups
)
{
    public int TrailingByteCount => FileSize - FinalOffset;

    public MapPointGroup HiddenItemCells => GetPointGroup(MapPointGroupKind.HiddenItemCells);
    public MapPointGroup SpawnGroupA => GetPointGroup(MapPointGroupKind.SpawnGroupA);
    public MapPointGroup SpawnGroupB => GetPointGroup(MapPointGroupKind.SpawnGroupB);
    public MapPointGroup ObjectiveCells => GetPointGroup(MapPointGroupKind.ObjectiveCells);

    public MapPointGroup GetPointGroup(MapPointGroupKind kind) =>
        PointGroups.First(group => group.Kind == kind);
}
