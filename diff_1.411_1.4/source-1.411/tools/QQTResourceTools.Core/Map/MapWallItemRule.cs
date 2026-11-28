namespace QQTResourceTools.Core.Map;

public readonly record struct MapWallItemRule(
    int Index,
    int Offset,
    uint SceneId,
    uint Minimum,
    uint Maximum,
    float Probability,
    uint ProbabilityBits);
