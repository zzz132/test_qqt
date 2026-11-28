namespace QQTResourceTools.Core.Map;

public readonly record struct MapElement(int Value)
{
    private const int ElementEncodingBase = 1000;

    public bool IsEmpty => Value == 0;
    public bool IsAnchor => Value > 0;
    public bool IsContinuationMarker => Value < 0;
    public int CityId => IsAnchor ? Value / ElementEncodingBase : 0;
    public int ElementId => IsAnchor ? Value % ElementEncodingBase : 0;
}
