using System.Collections.ObjectModel;
using System.Globalization;
using System.IO;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.RegularExpressions;
using QQTResourceTools.Core.Map;
using QQTResourceTools.Core.Text;

namespace QQTMapRuleInspector;

public sealed class MapRuleAnalyzer
{
    private static readonly Regex ClientMapLine = new(
        @"(?m)^\(\s*([0-9]+),\s*'([^']+)',\s*'([^']*)',\s*[0-9]+,\s*[0-9]+,\s*([0-9]+),\s*'([^']+\.map)',\s*'[^']*',\s*'[^']*',\s*([0-9]+),\s*'[^']*'\s*,\s*([01])\s*,\s*([0-9]+)\s*\),",
        RegexOptions.Compiled | RegexOptions.CultureInvariant);

    private static readonly HashSet<uint> KnownNativeRules = [1, 2, 3, 4, 5, 6, 7, 8, 13];
    private static readonly HashSet<uint> DeterministicIds =
    [
        1, 2, 3, 4, 5, 6, 7, 8, 21, 23, 24, 25, 26, 27, 28,
        47, 61, 62, 81, 82, 83, 84, 85, 101, 104, 107, 108, 109, 110, 114, 115
    ];

    public static MapRuleAnalyzer Load(string clientRoot)
    {
        string normalizedRoot = NormalizeClientRoot(clientRoot);
        string mapDirectory = Path.Combine(normalizedRoot, "map");
        string mapDescriptionPath = Path.Combine(mapDirectory, "mapDesc.py");
        if (!File.Exists(mapDescriptionPath))
        {
            throw new FileNotFoundException("找不到 map\\mapDesc.py。请选择客户端根目录。", mapDescriptionPath);
        }

        CompetitiveMapRulesConfig rules = LoadRules();
        var maps = new List<MapEntry>();
        string description = File.ReadAllText(mapDescriptionPath, CodePages.Gbk);
        foreach (Match match in ClientMapLine.Matches(description))
        {
            uint id = ParseUInt(match.Groups[1].Value, "地图 ID");
            string fileName = match.Groups[5].Value;
            string mapPath = Path.Combine(mapDirectory, fileName);
            if (!File.Exists(mapPath))
            {
                continue;
            }

            MapData data = MapReader.Read(mapPath);
            maps.Add(new MapEntry
            {
                Id = id,
                Family = match.Groups[2].Value,
                Name = match.Groups[3].Value.Replace("\\n", " ", StringComparison.Ordinal),
                FileName = fileName,
                PlayerLimit = byte.Parse(match.Groups[4].Value, CultureInfo.InvariantCulture),
                RequiredPoints = ParseUInt(match.Groups[6].Value, "地图所需积分"),
                Selectable = match.Groups[7].Value == "1",
                RequiredItemField = byte.Parse(match.Groups[8].Value, CultureInfo.InvariantCulture),
                Data = data,
                NativeRules = data.WallItemRules.Select(ToWallRule).ToList(),
                RuleName = NativeRuleName(data.Header.NativeRuleId),
                NativeRule = data.Header.NativeRuleId
            });
        }

        if (maps.Count == 0)
        {
            throw new InvalidDataException("mapDesc.py 中没有可读取的竞技地图。请检查客户端目录。 ");
        }

        maps = maps.GroupBy(map => map.Id).Select(group => group.First()).OrderBy(map => map.Id).ToList();
        foreach (MapEntry map in maps)
        {
            map.ResolvedRules = [];
            map.Profile = "current";
        }

        ApplyRules(maps, rules);
        return new MapRuleAnalyzer(normalizedRoot, rules, maps);
    }

    private MapRuleAnalyzer(string clientRoot, CompetitiveMapRulesConfig rules, List<MapEntry> maps)
    {
        ClientRoot = clientRoot;
        Rules = rules;
        Maps = new ReadOnlyCollection<MapEntry>(maps);
    }

    public string ClientRoot { get; }
    public CompetitiveMapRulesConfig Rules { get; }
    public IReadOnlyList<MapEntry> Maps { get; }

    public AnalysisResult Analyze(MapEntry map, uint itemSeed, int playerCount, int largestTeamSize, bool bossActive)
    {
        ArgumentNullException.ThrowIfNull(map);
        if (itemSeed == 0) throw new ArgumentOutOfRangeException(nameof(itemSeed), "ItemSeed 必须大于 0。 ");
        if (playerCount < 1) throw new ArgumentOutOfRangeException(nameof(playerCount), "人数必须大于 0。 ");
        if (largestTeamSize < 1 || largestTeamSize > playerCount) throw new ArgumentOutOfRangeException(nameof(largestTeamSize), "最大队伍人数必须在 1 到总人数之间。 ");

        int capacity = map.Data.HiddenItemCells.Points.Count;
        List<ItemQuantity> sampled = RollWallItems(map, itemSeed, playerCount, capacity);
        List<ItemQuantity> processed = map.Profile switch
        {
            "current" => bossActive ? EnhanceBoss(sampled, playerCount, itemSeed) : EnhanceOrdinary(sampled, map.ResolvedRules, playerCount),
            "bounded_uniform" when bossActive => DoubleItems(sampled, capacity, itemSeed ^ map.Id),
            _ => sampled
        };
        List<ItemQuantity> objective = ObjectiveItems(map, largestTeamSize, itemSeed);
        List<ItemQuantity> final = Merge(processed, objective);

        var preview = new List<PreviewRow>();
        AppendPreview(preview, "墙内抽取", sampled, "配置概率独立抽取；容量上限 " + capacity);
        AppendPreview(preview, "策略后处理", processed, map.Profile == "current" ? (bossActive ? "BossActive=true，执行 Boss 墙内处理" : "BossActive=false，执行普通满级转换") : map.Profile == "bounded_uniform" ? (bossActive ? "Boss 数量翻倍，容量不足时裁剪" : "按总数区间重抽") : "literal_wall，不执行基础后处理");
        AppendPreview(preview, "玩法目标道具", objective, "目标道具不占用墙内隐藏埋点容量");
        AppendPreview(preview, "最终合并", final, "开局发送的最终道具池");

        return new AnalysisResult(map, itemSeed, playerCount, largestTeamSize, bossActive, capacity, sampled, processed, objective, final, preview);
    }

    public static string ToJson(AnalysisResult result)
    {
        var document = new
        {
            map = new
            {
                id = result.Map.Id,
                name = result.Map.Name,
                family = result.Map.Family,
                file_name = result.Map.FileName,
                native_rule_id = result.Map.NativeRule,
                native_rule_name = result.Map.RuleName,
                item_field = result.Map.RequiredItemField,
                hidden_item_capacity = result.Capacity,
                pipeline_profile = result.Map.Profile,
                total_minimum = result.Map.TotalMinimum,
                total_maximum = result.Map.TotalMaximum,
                applied_json_rules = result.Map.AppliedOverrides
            },
            options = new
            {
                item_seed = result.ItemSeed,
                players = result.PlayerCount,
                largest_team_size = result.LargestTeamSize,
                boss_active = result.BossActive
            },
            native_wall_item_rules = result.Map.NativeRules,
            applied_rule_details = result.Map.AppliedOverrideDetails,
            resolved_wall_item_rules = result.Map.ResolvedRules,
            sampled_wall_items = result.Sampled,
            processed_wall_items = result.Processed,
            objective_items = result.Objective,
            final_items = result.Final,
            preview = result.Preview
        };
        return JsonSerializer.Serialize(document, new JsonSerializerOptions { WriteIndented = true, PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower }) + Environment.NewLine;
    }

    private static string NormalizeClientRoot(string clientRoot)
    {
        if (string.IsNullOrWhiteSpace(clientRoot)) throw new ArgumentException("客户端目录不能为空。", nameof(clientRoot));
        string full = Path.GetFullPath(clientRoot.Trim());
        if (Path.GetFileName(full).Equals("map", StringComparison.OrdinalIgnoreCase)) full = Directory.GetParent(full)?.FullName ?? full;
        return full;
    }

    private static CompetitiveMapRulesConfig LoadRules()
    {
        using Stream stream = typeof(MapRuleAnalyzer).Assembly.GetManifestResourceStream("QQTMapRuleInspector.competitive-map-rules.json")
            ?? throw new InvalidDataException("程序中缺少内置竞技地图规则。 ");
        var options = new JsonSerializerOptions
        {
            PropertyNameCaseInsensitive = false,
            UnmappedMemberHandling = JsonUnmappedMemberHandling.Disallow
        };
        CompetitiveMapRulesConfig? rules = JsonSerializer.Deserialize<CompetitiveMapRulesConfig>(stream, options);
        if (rules is null || rules.SchemaVersion != 3) throw new InvalidDataException("配置 schema_version 必须为 3。 ");
        rules = NormalizeRules(rules);
        ValidateRules(rules);
        return rules;
    }

    private static CompetitiveMapRulesConfig NormalizeRules(CompetitiveMapRulesConfig rules)
    {
        List<Distribution> distributions = (rules.Distributions ?? []).Select(distribution => distribution with
        {
            Items = distribution.Items ?? []
        }).ToList();
        return rules with
        {
            Distributions = distributions,
            ModeRules = rules.ModeRules ?? [],
            FamilyRules = rules.FamilyRules ?? [],
            MapRules = rules.MapRules ?? []
        };
    }

    private static void ValidateRules(CompetitiveMapRulesConfig rules)
    {
        var distributionIds = new HashSet<string>(StringComparer.Ordinal);
        foreach (Distribution item in rules.Distributions)
        {
            ValidateUniqueId(item.Id, distributionIds, "分布");
            ValidateName(item.Name, item.Id);
            ValidateItems(item.Items, item.Id);
            ValidateProfile(item.PipelineProfile, item.Id);
            if (item.PipelineProfile == "bounded_uniform")
            {
                if (item.Items.Any(x => x.ChancePercent is not null and not 100)) throw new InvalidDataException($"分布 {item.Id} 的等概率道具不能设置额外命中概率。 ");
                int minimum = item.Items.Sum(x => x.Minimum), maximum = item.Items.Sum(x => x.Maximum);
                if (item.TotalMinimum < 0 || item.TotalMaximum < item.TotalMinimum || item.TotalMaximum < minimum || item.TotalMinimum > maximum)
                    throw new InvalidDataException($"分布 {item.Id} 的总数区间不可达。 ");
            }
            else if (item.TotalMinimum != 0 || item.TotalMaximum != 0) throw new InvalidDataException($"分布 {item.Id} 的总数区间需要 bounded_uniform。 ");
        }

        var selectorIds = new HashSet<string>(StringComparer.Ordinal);
        var nativeRules = new HashSet<uint>();
        foreach (ModeRule item in rules.ModeRules)
        {
            ValidateSelector(item.Id, item.Name, item.DistributionId, selectorIds, distributionIds);
            if (!KnownNativeRules.Contains(item.NativeRuleId) || !nativeRules.Add(item.NativeRuleId)) throw new InvalidDataException($"模式规则 {item.Id} 的 native_rule_id 无效或重复。 ");
        }
        var families = new HashSet<string>(StringComparer.Ordinal);
        foreach (FamilyRule item in rules.FamilyRules)
        {
            ValidateSelector(item.Id, item.Name, item.DistributionId, selectorIds, distributionIds);
            if (string.IsNullOrWhiteSpace(item.Family) || item.Family.Trim() != item.Family || !families.Add(item.Family)) throw new InvalidDataException($"分类规则 {item.Id} 的 family 无效或重复。 ");
        }
        var mapIds = new HashSet<uint>();
        foreach (MapRule item in rules.MapRules)
        {
            ValidateSelector(item.Id, item.Name, item.DistributionId, selectorIds, distributionIds);
            if (item.MapId == 0 || !mapIds.Add(item.MapId)) throw new InvalidDataException($"单图覆盖 {item.Id} 的 map_id 无效或重复。 ");
        }
    }

    private static void ValidateSelector(string id, string name, string distributionId, HashSet<string> selectorIds, HashSet<string> distributionIds)
    {
        ValidateUniqueId(id, selectorIds, "规则");
        ValidateName(name, id);
        if (!distributionIds.Contains(distributionId)) throw new InvalidDataException($"规则 {id} 引用了不存在的分布 {distributionId}。 ");
    }

    private static void ValidateUniqueId(string id, HashSet<string> ids, string kind)
    {
        if (string.IsNullOrWhiteSpace(id) || id.Trim() != id || !ids.Add(id)) throw new InvalidDataException($"{kind} ID 无效或重复：{id}。 ");
    }

    private static void ValidateName(string name, string id)
    {
        if (string.IsNullOrWhiteSpace(name) || name.Trim() != name) throw new InvalidDataException($"规则 {id} 的 name 无效。 ");
    }

    private static void ValidateProfile(string? profile, string id)
    {
        if (profile is not null && profile is not ("current" or "literal_wall" or "bounded_uniform")) throw new InvalidDataException($"规则 {id} 的 pipeline_profile 无效。 ");
    }

    private static void ValidateItems(List<ConfiguredItem> items, string id)
    {
        var itemIds = new HashSet<uint>();
        foreach (ConfiguredItem item in items)
        {
            if (!IsClientSceneId(item.SceneId) || !itemIds.Add(item.SceneId)) throw new InvalidDataException($"覆盖 {id} 的 items.scene_id 无效或重复。 ");
            ValidateName(item.Name, id);
            if (item.Minimum < 0 || item.Maximum < item.Minimum || item.Maximum > 32767) throw new InvalidDataException($"覆盖 {id} 的数量范围无效。 ");
            if (item.ChancePercent is < 0 or > 100) throw new InvalidDataException($"覆盖 {id} 的 chance_percent 无效。 ");
        }
    }

    private static bool IsClientSceneId(uint id) => DeterministicIds.Contains(id) || id is >= 9 and <= 1000 or >= 9001 and <= 9010 or >= 24001 and <= 24499 or >= 25001 and <= 29000 or >= 30001 and <= 31999 or 161 or 162 or 163 or 164 or 165 or 201 or 203 or 204;

    private static void ApplyRules(List<MapEntry> maps, CompetitiveMapRulesConfig rules)
    {
        var distributions = rules.Distributions.ToDictionary(item => item.Id, StringComparer.Ordinal);
        var modesByNativeRule = rules.ModeRules.ToDictionary(item => item.NativeRuleId);
        var familyRules = rules.FamilyRules.ToDictionary(item => item.Family, StringComparer.Ordinal);
        var mapRules = rules.MapRules.ToDictionary(item => item.MapId);
        foreach (FamilyRule item in rules.FamilyRules)
        {
            if (maps.All(map => map.Family != item.Family)) throw new InvalidDataException($"分类规则 {item.Id} 引用了不存在的分类 {item.Family}。 ");
        }
        foreach (MapRule item in rules.MapRules)
        {
            if (maps.All(map => map.Id != item.MapId)) throw new InvalidDataException($"单图覆盖 {item.Id} 引用了不存在的地图 {item.MapId}。 ");
        }

        foreach (MapEntry map in maps)
        {
            if (!modesByNativeRule.TryGetValue(map.NativeRule, out ModeRule? mode)) throw new InvalidDataException($"地图 {map.Id} 的模式 {map.NativeRule} 没有 JSON 默认规则。 ");
            ApplyDistribution(map, mode.Id, "mode_rule", distributions[mode.DistributionId]);
            if (familyRules.TryGetValue(map.Family, out FamilyRule? family)) ApplyDistribution(map, family.Id, "family_rule", distributions[family.DistributionId]);
            bool hasMapRule = mapRules.TryGetValue(map.Id, out MapRule? single);
            if (map.RequiredItemField != 0 && !hasMapRule) throw new InvalidDataException($"道具场地图 {map.Id} 缺少单地图 JSON 规则。 ");
            if (hasMapRule) ApplyDistribution(map, single!.Id, "map_rule", distributions[single.DistributionId]);
        }
    }

    private static void ApplyDistribution(MapEntry map, string id, string level, Distribution distribution)
    {
        if (map.NativeRule == 1 && distribution.Items.Any(item => !DeterministicIds.Contains(item.SceneId))) throw new InvalidDataException($"规则 1 地图 {map.Id} 的规则 {id} 含有当前分析器不支持的 Scene ID。 ");
        map.ResolvedRules.Clear();
        foreach (ConfiguredItem item in distribution.Items)
        {
            int chance = item.ChancePercent ?? 100;
            map.ResolvedRules.Add(new ResolvedRule(new WallRule(0, item.SceneId, item.Minimum, item.Maximum, chance / 100.0), level, id, chance));
        }
        map.Profile = distribution.PipelineProfile ?? "current";
        map.TotalMinimum = distribution.TotalMinimum;
        map.TotalMaximum = distribution.TotalMaximum;
        map.AppliedOverrides.Add(id);
        map.AppliedOverrideDetails.Add(new AppliedOverrideRow(level, id, "replace", distribution.Id));
    }

    private static List<ItemQuantity> RollWallItems(MapEntry map, uint itemSeed, int players, int capacity)
    {
        return map.Profile switch
        {
            "bounded_uniform" => RollBoundedUniform(map, itemSeed, capacity),
            "literal_wall" => RollLiteral(map.ResolvedRules, map.Id, itemSeed, capacity),
            _ => RollCurrent(map.ResolvedRules, map.Id, itemSeed, players, capacity, capacity / 2)
        };
    }

    private static List<ItemQuantity> RollBoundedUniform(MapEntry map, uint itemSeed, int capacity)
    {
        if (capacity < map.TotalMinimum) throw new InvalidDataException($"地图 {map.Id} 的隐藏格不足以放置最少道具。 ");
        string selectorId = map.ResolvedRules.FirstOrDefault()?.OverrideId ?? "bounded_uniform";
        var random = new ConfigRandom(itemSeed, map.Id, selectorId);
        while (true)
        {
            List<ItemQuantity> items = map.ResolvedRules.Select(rule => new ItemQuantity(rule.SceneId, rule.Minimum + (int)random.Bounded((uint)(rule.Maximum - rule.Minimum + 1)))).Where(item => item.Quantity > 0).ToList();
            int total = items.Sum(item => item.Quantity);
            if (total >= map.TotalMinimum && total <= map.TotalMaximum && total <= capacity) return items;
        }
    }

    private static List<ItemQuantity> DoubleItems(List<ItemQuantity> items, int capacity, uint seed)
    {
        int[] allocated = AllocateWall(items.Select(item => item.Quantity * 2).ToArray(), capacity, seed);
        return items.Select((item, index) => new ItemQuantity(item.SceneId, allocated[index])).Where(item => item.Quantity > 0).ToList();
    }

    private static List<ItemQuantity> RollCurrent(List<ResolvedRule> candidates, uint mapId, uint itemSeed, int players, int capacity, int baseCapacity)
    {
        var legacy = new LegacyRandom(itemSeed, mapId);
        var streams = new Dictionary<string, ConfigRandom>(StringComparer.Ordinal);
        int[] quantities = new int[candidates.Count];
        int[] floors = new int[candidates.Count];
        for (int index = 0; index < candidates.Count; index++)
        {
            ResolvedRule candidate = candidates[index];
            if (candidate.SceneId is < 1 or > 3 || candidate.Maximum <= 0 || candidate.Minimum > candidate.Maximum || IsZero(candidate)) continue;
            quantities[index] = RollQuantity(candidate, legacy, GetConfigRandom(candidate, streams, itemSeed, mapId));
            floors[index] = Math.Min(candidate.Maximum, 3 + (players + 1) / 2);
        }

        int[] allocated = FinalizeBase(candidates, quantities, floors, capacity, baseCapacity);
        int baseQuantity = candidates.Select((candidate, index) => candidate.SceneId is >= 1 and <= 3 ? allocated[index] : 0).Sum();
        int remaining = Math.Max(0, capacity - baseQuantity);
        if (remaining > 0)
        {
            int[] nonBase = new int[candidates.Count];
            for (int index = 0; index < candidates.Count; index++)
            {
                ResolvedRule candidate = candidates[index];
                if (candidate.SceneId is >= 1 and <= 3) continue;
                double probability = candidate.ChancePercent.HasValue ? candidate.Probability : CompensatedProbability(candidate.Probability, capacity, remaining);
                nonBase[index] = RollQuantity(candidate, legacy, GetConfigRandom(candidate, streams, itemSeed, mapId), probability);
            }
            int[] nonBaseAllocated = AllocateWall(nonBase, remaining, itemSeed ^ mapId ^ 0xA17E4E5D);
            for (int index = 0; index < allocated.Length; index++) if (candidates[index].SceneId is < 1 or > 3) allocated[index] = nonBaseAllocated[index];
        }
        return ItemsFromQuantities(candidates.Select(candidate => candidate.Rule).ToList(), allocated, true);
    }

    private static List<ItemQuantity> RollLiteral(List<ResolvedRule> candidates, uint mapId, uint itemSeed, int capacity)
    {
        var legacy = new LegacyRandom(itemSeed, mapId);
        var streams = new Dictionary<string, ConfigRandom>(StringComparer.Ordinal);
        int[] quantities = candidates.Select(candidate => RollQuantity(candidate, legacy, GetConfigRandom(candidate, streams, itemSeed, mapId))).ToArray();
        int[] allocated = AllocateWall(quantities, capacity, itemSeed ^ mapId ^ 0xA17E4E5D);
        return ItemsFromQuantities(candidates.Select(candidate => candidate.Rule).ToList(), allocated, false);
    }

    private static int RollQuantity(ResolvedRule candidate, LegacyRandom legacy, ConfigRandom? configured, double? overrideProbability = null)
    {
        double probability = overrideProbability ?? candidate.Probability;
        if (candidate.ChancePercent.HasValue)
        {
            int chance = candidate.ChancePercent.Value;
            if (chance == 0 || candidate.Minimum > candidate.Maximum || configured is null || configured.Bounded(100) >= chance) return 0;
            return candidate.Minimum + (int)configured.Bounded((uint)(candidate.Maximum - candidate.Minimum + 1));
        }
        if (probability <= 0 || candidate.Maximum == 0) return 0;
        int minimum = candidate.Minimum == 0 && candidate.Maximum > 0 ? 1 : candidate.Minimum;
        if (minimum > candidate.Maximum || legacy.Unit() >= probability) return 0;
        int width = candidate.Maximum - minimum + 1;
        return minimum + (width > 1 ? (int)(legacy.Next() % (uint)width) : 0);
    }

    private static bool IsZero(ResolvedRule rule) => rule.ChancePercent.HasValue ? rule.ChancePercent.Value == 0 : rule.Probability <= 0;

    private static ConfigRandom? GetConfigRandom(ResolvedRule rule, Dictionary<string, ConfigRandom> streams, uint seed, uint mapId)
    {
        if (!rule.ChancePercent.HasValue || string.IsNullOrEmpty(rule.OverrideId)) return null;
        if (!streams.TryGetValue(rule.OverrideId, out ConfigRandom? random)) streams[rule.OverrideId] = random = new ConfigRandom(seed, mapId, rule.OverrideId);
        return random;
    }

    private static int[] FinalizeBase(List<ResolvedRule> rules, int[] quantities, int[] floors, int capacity, int baseCapacity)
    {
        int[] rebalanced = RebalanceBase(rules, quantities, floors);
        bool needsGuarantee = rules.Select((rule, index) => floors[index] > 0 && rebalanced[index] < floors[index]).Any(value => value);
        if (!needsGuarantee) return AllocateBase(rules, rebalanced, capacity);
        int[] targets = rebalanced.ToArray();
        for (int index = 0; index < targets.Length; index++) if (targets[index] < floors[index]) targets[index] = floors[index];
        return AllocateBase(rules, targets, baseCapacity);
    }

    private static int[] RebalanceBase(List<ResolvedRule> rules, int[] quantities, int[] floors)
    {
        int[] result = quantities.ToArray();
        while (true)
        {
            int receiver = -1;
            for (int index = 0; index < rules.Count; index++)
            {
                if (rules[index].SceneId is < 1 or > 3 || floors[index] <= 0 || result[index] >= floors[index]) continue;
                if (receiver < 0 || result[index] < result[receiver] || result[index] == result[receiver] && rules[index].SceneId < rules[receiver].SceneId) receiver = index;
            }
            if (receiver < 0) break;
            int donor = -1;
            for (int index = 0; index < rules.Count; index++)
            {
                if (index == receiver || rules[index].SceneId is < 1 or > 3 || floors[index] <= 0 || result[index] - result[receiver] < 2) continue;
                if (donor < 0 || result[index] > result[donor] || result[index] == result[donor] && rules[index].SceneId > rules[donor].SceneId) donor = index;
            }
            if (donor < 0) break;
            result[donor]--;
            result[receiver]++;
        }
        return result;
    }

    private static int[] AllocateBase(List<ResolvedRule> rules, int[] quantities, int capacity)
    {
        int[] result = new int[quantities.Length];
        int remaining = Math.Max(0, capacity);
        while (remaining > 0)
        {
            bool allocated = false;
            for (uint sceneId = 1; sceneId <= 3 && remaining > 0; sceneId++)
            {
                for (int index = 0; index < rules.Count && remaining > 0; index++)
                {
                    if (rules[index].SceneId != sceneId || result[index] >= quantities[index]) continue;
                    result[index]++;
                    remaining--;
                    allocated = true;
                }
            }
            if (!allocated) break;
        }
        return result;
    }

    private static int[] AllocateWall(int[] quantities, int capacity, uint seed)
    {
        int[] result = new int[quantities.Length];
        int remaining = Math.Max(0, capacity);
        int[] candidates = Enumerable.Range(0, quantities.Length).Where(index => quantities[index] > 0).ToArray();
        if (candidates.Length == 0) return result;
        int start = (int)(seed % (uint)candidates.Length);
        while (remaining > 0)
        {
            bool allocated = false;
            for (int offset = 0; offset < candidates.Length && remaining > 0; offset++)
            {
                int index = candidates[(start + offset) % candidates.Length];
                if (result[index] >= quantities[index]) continue;
                result[index]++;
                remaining--;
                allocated = true;
            }
            if (!allocated) break;
        }
        return result;
    }

    private static List<ItemQuantity> ItemsFromQuantities(List<WallRule> rules, int[] quantities, bool baseFirst)
    {
        var result = new List<ItemQuantity>();
        foreach (bool wantBase in baseFirst ? new[] { true, false } : new[] { false })
        {
            for (int index = 0; index < rules.Count; index++)
            {
                bool isBase = rules[index].SceneId is >= 1 and <= 3;
                if (quantities[index] > 0 && (!baseFirst || isBase == wantBase)) result.Add(new ItemQuantity(rules[index].SceneId, quantities[index]));
            }
        }
        return result;
    }

    private static List<ItemQuantity> EnhanceBoss(List<ItemQuantity> items, int players, uint seed)
    {
        var quantities = ToQuantityMap(items, out List<uint> order);
        int floor = (players + 1) / 2;
        foreach ((uint baseId, uint maxId) in new[] { (1u, 6u), (2u, 7u), (3u, 8u) })
        {
            int transfer = floor - quantities.GetValueOrDefault(maxId);
            if (transfer <= 0) continue;
            transfer = Math.Min(transfer, quantities.GetValueOrDefault(baseId));
            if (transfer <= 0) continue;
            quantities[baseId] -= transfer;
            Remember(order, quantities, maxId);
            quantities[maxId] = quantities.GetValueOrDefault(maxId) + transfer;
        }
        if (quantities.GetValueOrDefault(24u) == 0)
        {
            List<uint> candidates = order.Where(id => id != 24u && quantities.GetValueOrDefault(id) > 0).ToList();
            if (candidates.Count != 0)
            {
                uint state = Next(unchecked(seed ^ 0xB055F04B));
                uint donor = candidates[(int)(state % (uint)candidates.Count)];
                quantities[donor]--;
                Remember(order, quantities, 24u);
                quantities[24u] = 1;
            }
        }
        return FromQuantityMap(quantities, order);
    }

    private static List<ItemQuantity> EnhanceOrdinary(List<ItemQuantity> items, List<ResolvedRule> rules, int players)
    {
        var quantities = ToQuantityMap(items, out List<uint> order);
        int floor = (players + 3) / 4;
        foreach ((uint baseId, uint maxId) in new[] { (1u, 6u), (2u, 7u), (3u, 8u) })
        {
            if (!rules.Any(rule => rule.SceneId == baseId && rule.Probability > 0)) continue;
            int transfer = floor - quantities.GetValueOrDefault(maxId);
            if (transfer <= 0) continue;
            transfer = Math.Min(transfer, quantities.GetValueOrDefault(baseId));
            if (transfer <= 0) continue;
            quantities[baseId] -= transfer;
            Remember(order, quantities, maxId);
            quantities[maxId] = quantities.GetValueOrDefault(maxId) + transfer;
        }
        return FromQuantityMap(quantities, order);
    }

    private static List<ItemQuantity> ObjectiveItems(MapEntry map, int teamSize, uint seed) => map.NativeRule switch
    {
        5 => [new(150, 8 * teamSize), new(151, 4 * teamSize), new(152, 2 * teamSize)],
        6 => [new(161, 6), new((uint)(162 + seed % 3), 1)],
        13 => [new(201, teamSize), new(203, teamSize), new(204, teamSize)],
        _ => []
    };

    private static List<ItemQuantity> Merge(params List<ItemQuantity>[] groups)
    {
        var quantities = new Dictionary<uint, int>();
        var order = new List<uint>();
        foreach (List<ItemQuantity> group in groups)
        {
            foreach (ItemQuantity item in group)
            {
                if (item.SceneId == 0 || item.Quantity <= 0) continue;
                if (!quantities.ContainsKey(item.SceneId)) order.Add(item.SceneId);
                quantities[item.SceneId] = quantities.GetValueOrDefault(item.SceneId) + item.Quantity;
            }
        }
        return FromQuantityMap(quantities, order);
    }

    private static Dictionary<uint, int> ToQuantityMap(List<ItemQuantity> items, out List<uint> order)
    {
        var result = new Dictionary<uint, int>();
        order = new List<uint>();
        foreach (ItemQuantity item in items)
        {
            if (item.SceneId == 0 || item.Quantity <= 0) continue;
            if (!result.ContainsKey(item.SceneId)) order.Add(item.SceneId);
            result[item.SceneId] = result.GetValueOrDefault(item.SceneId) + item.Quantity;
        }
        return result;
    }

    private static void Remember(List<uint> order, Dictionary<uint, int> quantities, uint id)
    {
        if (!quantities.ContainsKey(id)) order.Add(id);
    }

    private static List<ItemQuantity> FromQuantityMap(Dictionary<uint, int> quantities, List<uint> order) => order.Where(id => quantities.GetValueOrDefault(id) > 0).Select(id => new ItemQuantity(id, quantities[id])).ToList();

    private static void AppendPreview(List<PreviewRow> rows, string stage, List<ItemQuantity> items, string note)
    {
        if (items.Count == 0)
        {
            rows.Add(new PreviewRow(stage, 0, "（无）", 0, note));
            return;
        }
        rows.AddRange(items.Select(item => new PreviewRow(stage, item.SceneId, SceneName(item.SceneId), item.Quantity, note)));
    }

    private static double CompensatedProbability(double probability, int capacity, int remaining)
    {
        if (probability <= 0 || capacity <= 0 || remaining <= 0) return 0;
        if (probability >= 1 || remaining >= capacity) return Math.Min(probability, 1);
        return 1 - Math.Pow(1 - probability, Math.Sqrt((double)capacity / remaining));
    }

    private static WallRule ToWallRule(MapWallItemRule rule) => new(rule.Index, rule.SceneId, checked((int)rule.Minimum), checked((int)rule.Maximum), rule.Probability);
    private static uint ParseUInt(string value, string field) => uint.Parse(value, NumberStyles.None, CultureInfo.InvariantCulture);

    public static string NativeRuleName(uint id) => id switch
    {
        1 => "普通模式",
        2 => "踢炸弹模式",
        3 => "包子模式",
        4 => "比武模式",
        5 => "夺宝模式",
        6 => "英雄/石像模式",
        7 => "机械模式",
        8 => "推箱子模式",
        13 => "坦克模式",
        _ => "未知模式"
    };

    public static string SceneName(uint id)
    {
        if (MapSceneItems.TryGet(id, out MapSceneItemInfo info)) return info.Name;
        return id switch
        {
            150 => "宝石 1 分",
            151 => "宝石 2 分",
            152 => "宝石 3 分",
            161 => "石像碎片 12",
            162 => "石像碎片 13",
            163 => "石像碎片 14",
            164 => "石像碎片 15",
            165 => "石像碎片 16",
            201 => "坦克维修",
            203 => "坦克装甲",
            204 => "坦克护盾",
            _ => "未知 Scene"
        };
    }

    private static uint Next(uint state)
    {
        if (state == 0) state = 0xA341316C;
        state ^= state << 13;
        state ^= state >> 17;
        state ^= state << 5;
        return state;
    }

    private sealed class LegacyRandom
    {
        private uint _state;
        public LegacyRandom(uint itemSeed, uint mapId)
        {
            _state = unchecked(itemSeed ^ (mapId * 0x9E3779B9));
            if (_state == 0) _state = 0xA341316C;
        }
        public uint Next()
        {
            _state ^= _state << 13;
            _state ^= _state >> 17;
            _state ^= _state << 5;
            return _state;
        }
        public double Unit() => Next() / 4294967296.0;
    }

    private sealed class ConfigRandom
    {
        private uint _state;
        public ConfigRandom(uint itemSeed, uint mapId, string overrideId)
        {
            using var hash = IncrementalHash.CreateHash(HashAlgorithmName.SHA256);
            hash.AppendData(Encoding.UTF8.GetBytes("qqt-competitive-map-rule/v1\0"));
            AppendBigEndian(hash, itemSeed);
            AppendBigEndian(hash, mapId);
            byte[] id = Encoding.UTF8.GetBytes(overrideId);
            AppendBigEndian(hash, (uint)id.Length);
            hash.AppendData(id);
            _state = BitConverter.ToUInt32(hash.GetHashAndReset(), 0);
            if (BitConverter.IsLittleEndian) _state = System.Buffers.Binary.BinaryPrimitives.ReverseEndianness(_state);
            if (_state == 0) _state = 0x6D2B79F5;
        }
        public uint Bounded(uint bound)
        {
            if (bound <= 1) return 0;
            ulong limit = (1UL << 32) / bound * bound;
            while (true)
            {
                uint draw = Next();
                if (draw < limit) return draw % bound;
            }
        }
        private uint Next()
        {
            _state ^= _state << 13;
            _state ^= _state >> 17;
            _state ^= _state << 5;
            return _state;
        }
        private static void AppendBigEndian(IncrementalHash hash, uint value)
        {
            Span<byte> bytes = stackalloc byte[4];
            System.Buffers.Binary.BinaryPrimitives.WriteUInt32BigEndian(bytes, value);
            hash.AppendData(bytes);
        }
    }
}

public sealed class MapEntry
{
    public uint Id { get; init; }
    public string Family { get; init; } = "";
    public string Name { get; init; } = "";
    public string FileName { get; init; } = "";
    public byte PlayerLimit { get; init; }
    public uint RequiredPoints { get; init; }
    public bool Selectable { get; init; }
    public byte RequiredItemField { get; init; }
    public uint NativeRule { get; init; }
    public string RuleName { get; init; } = "";
    public MapData Data { get; init; } = null!;
    public List<WallRule> NativeRules { get; init; } = [];
    public List<ResolvedRule> ResolvedRules { get; set; } = [];
    public string Profile { get; set; } = "current";
    public int TotalMinimum { get; set; }
    public int TotalMaximum { get; set; }
    public List<string> AppliedOverrides { get; } = [];
    public List<AppliedOverrideRow> AppliedOverrideDetails { get; } = [];
    public string DisplayName => $"{Id}  {Name}  [{Family}]  {RuleName}";
    public string SelectorText => $"{Id} / {Family} / {RuleName}";
}

public sealed record WallRule(int Index, uint SceneId, int Minimum, int Maximum, double Probability);
public sealed record ResolvedRule(WallRule Rule, string Origin, string? OverrideId, int? ChancePercent)
{
    public uint SceneId => Rule.SceneId;
    public int Minimum => Rule.Minimum;
    public int Maximum => Rule.Maximum;
    public double Probability => Rule.Probability;
}
public sealed record ItemQuantity(uint SceneId, int Quantity);
public sealed record AppliedOverrideRow(string Level, string Id, string Mode, string DistributionId);
public sealed record PreviewRow(string Stage, uint SceneId, string Name, int Quantity, string Note);

public sealed record AnalysisResult(
    MapEntry Map,
    uint ItemSeed,
    int PlayerCount,
    int LargestTeamSize,
    bool BossActive,
    int Capacity,
    List<ItemQuantity> Sampled,
    List<ItemQuantity> Processed,
    List<ItemQuantity> Objective,
    List<ItemQuantity> Final,
    List<PreviewRow> Preview);

public sealed class DisplayRuleRow
{
    public int Index { get; init; }
    public uint SceneId { get; init; }
    public string Name { get; init; } = "";
    public int Minimum { get; init; }
    public int Maximum { get; init; }
    public string ProbabilityText { get; init; } = "";
    public string ChanceText { get; init; } = "";
    public string Origin { get; init; } = "";
    public string OverrideId { get; init; } = "";
}

public sealed class DisplayPreviewRow
{
    public string Stage { get; init; } = "";
    public uint SceneId { get; init; }
    public string Name { get; init; } = "";
    public int Quantity { get; init; }
    public string Note { get; init; } = "";
}

public sealed record CompetitiveMapRulesConfig(
    [property: JsonPropertyName("schema_version")] int SchemaVersion,
    [property: JsonPropertyName("distributions")] List<Distribution> Distributions,
    [property: JsonPropertyName("mode_rules")] List<ModeRule> ModeRules,
    [property: JsonPropertyName("family_rules")] List<FamilyRule> FamilyRules,
    [property: JsonPropertyName("map_rules")] List<MapRule> MapRules);

public sealed record Distribution(
    [property: JsonPropertyName("id")] string Id,
    [property: JsonPropertyName("name")] string Name,
    [property: JsonPropertyName("items")] List<ConfiguredItem> Items,
    [property: JsonPropertyName("pipeline_profile")] string? PipelineProfile,
    [property: JsonPropertyName("total_minimum")] int TotalMinimum = 0,
    [property: JsonPropertyName("total_maximum")] int TotalMaximum = 0);

public sealed record ModeRule(
    [property: JsonPropertyName("id")] string Id,
    [property: JsonPropertyName("name")] string Name,
    [property: JsonPropertyName("native_rule_id")] uint NativeRuleId,
    [property: JsonPropertyName("distribution_id")] string DistributionId);

public sealed record FamilyRule(
    [property: JsonPropertyName("id")] string Id,
    [property: JsonPropertyName("name")] string Name,
    [property: JsonPropertyName("family")] string Family,
    [property: JsonPropertyName("distribution_id")] string DistributionId);

public sealed record MapRule(
    [property: JsonPropertyName("id")] string Id,
    [property: JsonPropertyName("name")] string Name,
    [property: JsonPropertyName("map_id")] uint MapId,
    [property: JsonPropertyName("distribution_id")] string DistributionId);

public sealed record ConfiguredItem(
    [property: JsonPropertyName("scene_id")] uint SceneId,
    [property: JsonPropertyName("name")] string Name,
    [property: JsonPropertyName("minimum")] int Minimum,
    [property: JsonPropertyName("maximum")] int Maximum,
    [property: JsonPropertyName("chance_percent")] int? ChancePercent);
