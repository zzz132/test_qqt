namespace QQTResourceTools.Core.Map;

public sealed record MapSceneItemInfo(uint SceneId, string Name, string Details);

public static class MapSceneItems
{
    private static readonly IReadOnlyDictionary<uint, MapSceneItemInfo> Items =
        new Dictionary<uint, MapSceneItemInfo>
        {
            [1] = new(1, "泡泡数量", "基础属性 +1"),
            [2] = new(2, "泡泡威力", "基础属性 +1"),
            [3] = new(3, "移动速度", "基础属性 +1"),
            [4] = new(4, "隐形泡泡", "30 秒内新放泡泡带原生 SceneFour 标志"),
            [5] = new(5, "随机属性", "随机增加一种基础属性"),
            [6] = new(6, "泡泡数量强化", "基础属性强化"),
            [7] = new(7, "泡泡威力强化", "基础属性强化"),
            [8] = new(8, "移动速度强化", "基础属性强化"),
            [21] = new(21, "电网", "拾取后获得原生 Action 41 ×1"),
            [23] = new(23, "香蕉皮", "拾取后获得原生 Action 42 ×1"),
            [24] = new(24, "叉子/脱困", "拾取后获得原生 Action 63 ×1"),
            [25] = new(25, "慢慢胶", "拾取后获得原生 Action 43 ×3"),
            [26] = new(26, "氧气瓶", "增加水下玩法氧气"),
            [27] = new(27, "飞镖", "拾取后获得原生 Action 44 ×2"),
            [28] = new(28, "远程引爆", "拾取后获得原生 Action 64 ×1"),
            [47] = new(47, "快速移动", "原生快速移动效果"),
            [61] = new(61, "隐藏道具触达", "原生隐藏道具范围效果"),
            [62] = new(62, "氧气恢复", "增加水下玩法氧气值"),
            [81] = new(81, "糖币 50", "对局糖币奖励"),
            [82] = new(82, "糖币 100", "对局糖币奖励"),
            [83] = new(83, "糖币 200", "对局糖币奖励"),
            [84] = new(84, "糖币袋 500", "对局糖币奖励"),
            [85] = new(85, "糖币箱 1000", "对局糖币奖励"),
            [86] = new(86, "经验 20", "竞技经验奖励"),
            [87] = new(87, "经验 50", "竞技经验奖励"),
            [88] = new(88, "经验 100", "竞技经验奖励"),
            [89] = new(89, "经验 200", "竞技经验奖励"),
            [101] = new(101, "角色 43 变身", "原生临时变身"),
            [104] = new(104, "鸭子变身", "可穿越静态地形"),
            [107] = new(107, "快速幽灵变身", "速度强化"),
            [108] = new(108, "糖果王变身", "泡泡数量强化"),
            [109] = new(109, "熊猫变身", "可踢泡泡并推动可破坏地图元素"),
            [110] = new(110, "恶魔变身", "速度、泡泡数量强化并反向移动"),
            [114] = new(114, "螃蟹变身", "横向快、纵向慢"),
            [115] = new(115, "斧头帮变身", "获得原生 Action 46 ×9"),
        };

    public static bool TryGet(uint sceneId, out MapSceneItemInfo info) =>
        Items.TryGetValue(sceneId, out info!);
}
