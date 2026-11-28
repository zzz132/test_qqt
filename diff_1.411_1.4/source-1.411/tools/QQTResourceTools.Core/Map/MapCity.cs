namespace QQTResourceTools.Core.Map;

public enum MapCity
{
    Desert = 1,
    Snow = 2,
    Town = 3,
    Mine = 4,
    Water = 5,
    Field = 6,
    Bomb = 7,
    Bun = 8,
    Pig = 9,
    Treasure = 10,
    Match = 11,
    Sculpture = 12,
    Machine = 13,
    Box = 14,
    Practice = 15,
    Exploration = 16,
    Common = 17,
    Pve = 18,
    Tank = 19,
}

public static class MapCityExtensions
{
    public static string GetName(this MapCity city) =>
        city switch
        {
            MapCity.Desert => "desert",
            MapCity.Snow => "snow",
            MapCity.Town => "town",
            MapCity.Mine => "mine",
            MapCity.Water => "water",
            MapCity.Field => "field",
            MapCity.Bomb => "bomb",
            MapCity.Bun => "bun",
            MapCity.Pig => "pig",
            MapCity.Treasure => "treasure",
            MapCity.Match => "match",
            MapCity.Sculpture => "sculpture",
            MapCity.Machine => "machine",
            MapCity.Box => "box",
            MapCity.Practice => "practice",
            MapCity.Exploration => "exploration",
            MapCity.Common => "common",
            MapCity.Pve => "pve",
            MapCity.Tank => "tank",
            _ => "unknown",
        };
}

