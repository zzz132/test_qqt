namespace QQTResourceTools.Core.Map;

public static class MapElementResources
{
    public static bool TryGetRelativeImagePath(MapElement element, out string relativePath)
    {
        relativePath = string.Empty;
        if (!element.IsAnchor || element.CityId is < MapRenderer.MinCityId or > MapRenderer.MaxCityId || element.ElementId <= 0)
        {
            return false;
        }

        relativePath = $"object/mapelem/{((MapCity)element.CityId).GetName()}/elem{element.ElementId}_stand.img";
        return true;
    }
}
