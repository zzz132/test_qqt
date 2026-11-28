namespace QQTResourceTools.Core.Map;

public static class MapNativeRules
{
    public static string GetName(uint id) =>
        id switch
        {
            1 => "普通模式",
            2 => "踢炸弹模式",
            3 => "包子模式",
            4 => "比武模式",
            5 => "夺宝模式",
            6 => "英雄/石像模式",
            7 => "机械模式",
            8 => "推箱子模式",
            9 => "教学模式",
            12 => "PVE 模式",
            13 => "坦克模式",
            _ => "未知模式",
        };
}
