namespace QQTResourceTools.Core.Map;

public static class MapGameModes
{
    // These special element values are inferred from observed game-mode-specific map point groups.
    // They are kept centralized because the exact format-level names are still unknown.
    private static readonly int[] BunSpecials = [8009, 8010];
    private static readonly int[] SculptureSpecials = [12008, 12009];
    private static readonly int[] MachineSpecials = [13016, 13017];
    private static readonly int[] TankSpecials = [19030, 19031];

    public static IReadOnlyList<int> GetSpecialElementValues(int gameModeId) =>
        gameModeId switch
        {
            3 => BunSpecials,
            6 => SculptureSpecials,
            7 => MachineSpecials,
            13 => TankSpecials,
            _ => Array.Empty<int>(),
        };
}

