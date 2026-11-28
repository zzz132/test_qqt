using System.Globalization;
using System.Text;
using System.Text.Json;

namespace QQTResourceTools.Core.Map;

public static class MapReportFormatter
{
    public static string ToText(
        MapData mapData,
        string? sourceName = null,
        Func<string, bool>? resourceExists = null)
    {
        ArgumentNullException.ThrowIfNull(mapData);

        var output = new StringBuilder();
        if (!string.IsNullOrWhiteSpace(sourceName))
        {
            output.AppendLine($"文件: {sourceName}");
        }

        output.AppendLine($"大小: {mapData.FileSize} 字节");
        output.AppendLine($"SHA-256: {mapData.Sha256}");
        output.AppendLine($"版本: {mapData.Header.Version}");
        output.AppendLine($"原生规则: {mapData.Header.NativeRuleId} ({MapNativeRules.GetName(mapData.Header.NativeRuleId)})");
        output.AppendLine($"最大人数: {mapData.Header.MaxPlayers}");
        output.AppendLine($"地图尺寸: {mapData.Header.Width} x {mapData.Header.Height}");
        output.AppendLine($"文件头: offset=0, size={mapData.Header.HeaderSize}");
        output.AppendLine($"最终偏移: {mapData.FinalOffset}, 未解析尾部: {mapData.TrailingByteCount}");

        output.AppendLine();
        output.AppendLine("[文件分段]");
        foreach (MapLayer layer in mapData.Layers)
        {
            output.AppendLine($"瓦片层 {layer.Index}: offset={layer.Offset}, size={layer.ByteLength}");
        }

        output.AppendLine($"墙内道具规则数量: offset={mapData.WallItemRuleCountOffset}, count={mapData.WallItemRules.Count}");
        foreach (MapPointGroup group in mapData.PointGroups)
        {
            output.AppendLine($"{GetPointGroupName(group.Kind)}: countOffset={group.CountOffset}, cellsOffset={group.CellsOffset}, count={group.Points.Count}");
        }

        output.AppendLine();
        output.AppendLine("[墙内道具规则]");
        output.AppendLine(".map 原始字段只有 SceneID、最小值、最大值和概率；名称/语义来自客户端行为映射，不是文件内字符串。");
        if (mapData.WallItemRules.Count == 0)
        {
            output.AppendLine("(文件中没有规则)");
        }
        else
        {
            output.AppendLine("序号  偏移    SceneID   最小   最大   概率          float32 bits  名称/语义");
            foreach (MapWallItemRule rule in mapData.WallItemRules)
            {
                string line = string.Create(
                    CultureInfo.InvariantCulture,
                    $"{rule.Index,4}  {rule.Offset,6}  {rule.SceneId,9}  {rule.Minimum,5}  {rule.Maximum,5}  {rule.Probability,12:0.########}  0x{rule.ProbabilityBits:x8}");
                if (MapSceneItems.TryGet(rule.SceneId, out MapSceneItemInfo info))
                {
                    line += $"  {info.Name}；{info.Details}";
                }

                output.AppendLine(line);
            }
        }

        output.AppendLine();
        output.AppendLine("[坐标表]");
        foreach (MapPointGroup group in mapData.PointGroups)
        {
            output.AppendLine($"{GetPointGroupName(group.Kind)} ({group.Points.Count})");
            foreach (MapPoint point in group.Points)
            {
                output.AppendLine($"  [{point.Index,3}] offset={point.Offset,6} row={point.Y,3}, col={point.X,3}");
            }
        }

        output.AppendLine();
        output.AppendLine("[三层原始矩阵]");
        output.AppendLine("文件按 0、1、2 层存储；合成图按 2 → 1 → 0 绘制。负数是编辑器延续标记，不会单独创建贴图对象。");
        foreach (MapLayer layer in mapData.Layers)
        {
            output.AppendLine();
            output.AppendLine($"瓦片层 {layer.Index} (offset={layer.Offset})");
            for (int y = 0; y < layer.Height; y++)
            {
                output.Append($"row {y,3}: ");
                for (int x = 0; x < layer.Width; x++)
                {
                    if (x > 0)
                    {
                        output.Append(' ');
                    }

                    output.Append(layer.GetRawValue(x, y).ToString(CultureInfo.InvariantCulture).PadLeft(7));
                }

                output.AppendLine();
            }
        }

        output.AppendLine();
        output.AppendLine("[地图元素锚点与贴图路径]");
        bool hasAnchors = false;
        foreach (MapLayer layer in mapData.Layers)
        {
            for (int y = 0; y < layer.Height; y++)
            {
                for (int x = 0; x < layer.Width; x++)
                {
                    MapElement element = layer.GetElement(x, y);
                    if (!element.IsAnchor)
                    {
                        continue;
                    }

                    hasAnchors = true;
                    string path = MapElementResources.TryGetRelativeImagePath(element, out string relativePath)
                        ? relativePath
                        : "(无法从编号推导路径)";
                    output.Append($"layer={layer.Index}, row={y}, col={x}, value={element.Value}, city={element.CityId}, element={element.ElementId}, path={path}");
                    AppendResourceStatus(output, path, resourceExists);
                    output.AppendLine();
                }
            }
        }

        if (!hasAnchors)
        {
            output.AppendLine("(没有正数地图元素锚点)");
        }

        AppendDerivedObjectiveOverlays(output, mapData, resourceExists);
        return output.ToString();
    }

    public static string ToJson(
        MapData mapData,
        string? sourceName = null,
        Func<string, bool>? resourceExists = null)
    {
        ArgumentNullException.ThrowIfNull(mapData);

        using var stream = new MemoryStream();
        using (var writer = new Utf8JsonWriter(stream, new JsonWriterOptions { Indented = true }))
        {
            writer.WriteStartObject();
            if (!string.IsNullOrWhiteSpace(sourceName))
            {
                writer.WriteString("source", sourceName);
            }

            writer.WriteNumber("file_size", mapData.FileSize);
            writer.WriteString("sha256", mapData.Sha256);

            writer.WritePropertyName("header");
            writer.WriteStartObject();
            writer.WriteNumber("offset", 0);
            writer.WriteNumber("size", mapData.Header.HeaderSize);
            writer.WriteNumber("version", mapData.Header.Version);
            writer.WriteNumber("native_rule_id", mapData.Header.NativeRuleId);
            writer.WriteString("native_rule_name", MapNativeRules.GetName(mapData.Header.NativeRuleId));
            writer.WriteNumber("max_players", mapData.Header.MaxPlayers);
            writer.WriteNumber("width", mapData.Header.Width);
            writer.WriteNumber("height", mapData.Header.Height);
            writer.WriteEndObject();

            writer.WritePropertyName("sections");
            writer.WriteStartObject();
            writer.WriteNumber("wall_item_rule_count_offset", mapData.WallItemRuleCountOffset);
            writer.WriteNumber("wall_item_rules_offset", mapData.WallItemRuleCountOffset + sizeof(uint));
            foreach (MapPointGroup group in mapData.PointGroups)
            {
                writer.WritePropertyName(GetPointGroupJsonName(group.Kind));
                writer.WriteStartObject();
                writer.WriteNumber("count_offset", group.CountOffset);
                writer.WriteNumber("cells_offset", group.CellsOffset);
                writer.WriteNumber("count", group.Points.Count);
                writer.WriteEndObject();
            }
            writer.WriteNumber("final_offset", mapData.FinalOffset);
            writer.WriteNumber("unparsed_trailing_bytes", mapData.TrailingByteCount);
            writer.WriteEndObject();

            writer.WritePropertyName("tile_layers");
            writer.WriteStartArray();
            foreach (MapLayer layer in mapData.Layers)
            {
                WriteLayer(writer, layer, resourceExists);
            }
            writer.WriteEndArray();

            writer.WriteString("wall_item_rule_semantics_note", "Raw map fields are scene_id, minimum, maximum and probability. Names and details are client-behavior annotations.");
            writer.WritePropertyName("wall_item_rules");
            writer.WriteStartArray();
            foreach (MapWallItemRule rule in mapData.WallItemRules)
            {
                writer.WriteStartObject();
                writer.WriteNumber("index", rule.Index);
                writer.WriteNumber("offset", rule.Offset);
                writer.WriteNumber("scene_id", rule.SceneId);
                if (MapSceneItems.TryGet(rule.SceneId, out MapSceneItemInfo info))
                {
                    writer.WriteString("scene_name", info.Name);
                    writer.WriteString("scene_details", info.Details);
                }
                writer.WriteNumber("minimum", rule.Minimum);
                writer.WriteNumber("maximum", rule.Maximum);
                writer.WriteNumber("probability", rule.Probability);
                writer.WriteString("probability_bits_hex", $"0x{rule.ProbabilityBits:x8}");
                writer.WriteEndObject();
            }
            writer.WriteEndArray();

            writer.WritePropertyName("cell_tables");
            writer.WriteStartArray();
            foreach (MapPointGroup group in mapData.PointGroups)
            {
                writer.WriteStartObject();
                writer.WriteString("name", GetPointGroupJsonName(group.Kind));
                writer.WriteNumber("count_offset", group.CountOffset);
                writer.WriteNumber("cells_offset", group.CellsOffset);
                writer.WriteNumber("count", group.Points.Count);
                writer.WritePropertyName("cells");
                writer.WriteStartArray();
                foreach (MapPoint point in group.Points)
                {
                    writer.WriteStartObject();
                    writer.WriteNumber("index", point.Index);
                    writer.WriteNumber("offset", point.Offset);
                    writer.WriteNumber("row", point.Y);
                    writer.WriteNumber("col", point.X);
                    writer.WriteEndObject();
                }
                writer.WriteEndArray();
                writer.WriteEndObject();
            }
            writer.WriteEndArray();

            writer.WritePropertyName("derived_objective_overlays");
            writer.WriteStartArray();
            WriteDerivedObjectiveOverlays(writer, mapData, resourceExists);
            writer.WriteEndArray();

            writer.WriteEndObject();
        }

        return Encoding.UTF8.GetString(stream.ToArray()) + Environment.NewLine;
    }

    private static void WriteLayer(Utf8JsonWriter writer, MapLayer layer, Func<string, bool>? resourceExists)
    {
        writer.WriteStartObject();
        writer.WriteNumber("index", layer.Index);
        writer.WriteNumber("offset", layer.Offset);
        writer.WriteNumber("byte_length", layer.ByteLength);

        writer.WritePropertyName("rows");
        writer.WriteStartArray();
        for (int y = 0; y < layer.Height; y++)
        {
            writer.WriteStartArray();
            for (int x = 0; x < layer.Width; x++)
            {
                writer.WriteNumberValue(layer.GetRawValue(x, y));
            }
            writer.WriteEndArray();
        }
        writer.WriteEndArray();

        writer.WritePropertyName("non_zero_entries");
        writer.WriteStartArray();
        for (int y = 0; y < layer.Height; y++)
        {
            for (int x = 0; x < layer.Width; x++)
            {
                MapElement element = layer.GetElement(x, y);
                if (element.IsEmpty)
                {
                    continue;
                }

                writer.WriteStartObject();
                writer.WriteNumber("row", y);
                writer.WriteNumber("col", x);
                writer.WriteNumber("value", element.Value);
                writer.WriteString("kind", element.IsAnchor ? "anchor" : "continuation_marker");
                if (element.IsAnchor)
                {
                    writer.WriteNumber("city_id", element.CityId);
                    writer.WriteNumber("element_id", element.ElementId);
                    if (MapElementResources.TryGetRelativeImagePath(element, out string relativePath))
                    {
                        writer.WriteString("image_path", relativePath);
                        if (resourceExists is not null)
                        {
                            writer.WriteBoolean("resource_exists", resourceExists(relativePath));
                        }
                    }
                }
                writer.WriteEndObject();
            }
        }
        writer.WriteEndArray();
        writer.WriteEndObject();
    }

    private static void AppendDerivedObjectiveOverlays(
        StringBuilder output,
        MapData mapData,
        Func<string, bool>? resourceExists)
    {
        IReadOnlyList<int> specialValues = MapGameModes.GetSpecialElementValues(checked((int)mapData.Header.NativeRuleId));
        int count = Math.Min(specialValues.Count, mapData.ObjectiveCells.Points.Count);
        if (count == 0)
        {
            return;
        }

        output.AppendLine();
        output.AppendLine("[派生目标贴图]");
        output.AppendLine("以下编号由原生规则和目标格推导，不是 .map 中额外存储的元素字段。");
        for (int index = 0; index < count; index++)
        {
            MapPoint point = mapData.ObjectiveCells.Points[index];
            var element = new MapElement(specialValues[index]);
            string path = MapElementResources.TryGetRelativeImagePath(element, out string relativePath)
                ? relativePath
                : "(无法从编号推导路径)";
            output.Append($"row={point.Y}, col={point.X}, value={element.Value}, path={path}");
            AppendResourceStatus(output, path, resourceExists);
            output.AppendLine();
        }
    }

    private static void WriteDerivedObjectiveOverlays(
        Utf8JsonWriter writer,
        MapData mapData,
        Func<string, bool>? resourceExists)
    {
        IReadOnlyList<int> specialValues = MapGameModes.GetSpecialElementValues(checked((int)mapData.Header.NativeRuleId));
        int count = Math.Min(specialValues.Count, mapData.ObjectiveCells.Points.Count);
        for (int index = 0; index < count; index++)
        {
            MapPoint point = mapData.ObjectiveCells.Points[index];
            var element = new MapElement(specialValues[index]);
            writer.WriteStartObject();
            writer.WriteNumber("row", point.Y);
            writer.WriteNumber("col", point.X);
            writer.WriteNumber("value", element.Value);
            if (MapElementResources.TryGetRelativeImagePath(element, out string relativePath))
            {
                writer.WriteString("image_path", relativePath);
                if (resourceExists is not null)
                {
                    writer.WriteBoolean("resource_exists", resourceExists(relativePath));
                }
            }
            writer.WriteEndObject();
        }
    }

    private static void AppendResourceStatus(StringBuilder output, string path, Func<string, bool>? resourceExists)
    {
        if (resourceExists is null || path.StartsWith('('))
        {
            return;
        }

        output.Append(resourceExists(path) ? ", resource=存在" : ", resource=缺失");
    }

    private static string GetPointGroupName(MapPointGroupKind kind) =>
        kind switch
        {
            MapPointGroupKind.HiddenItemCells => "隐藏道具格",
            MapPointGroupKind.SpawnGroupA => "出生点 A",
            MapPointGroupKind.SpawnGroupB => "出生点 B",
            MapPointGroupKind.ObjectiveCells => "目标格",
            _ => kind.ToString(),
        };

    private static string GetPointGroupJsonName(MapPointGroupKind kind) =>
        kind switch
        {
            MapPointGroupKind.HiddenItemCells => "hidden_item",
            MapPointGroupKind.SpawnGroupA => "spawn_group_a",
            MapPointGroupKind.SpawnGroupB => "spawn_group_b",
            MapPointGroupKind.ObjectiveCells => "objective",
            _ => kind.ToString(),
        };
}
