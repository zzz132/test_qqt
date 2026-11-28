# coding: utf-8
# Dedicated UI controls never masquerade as human speech. Old native modules
# fail closed rather than falling back to a quota-consuming chat call.
def qqtSendFeatureCommand(inRoom, command, expectedAccount=None):
    aliases = {
        '查询房间设置': '/qqt room-options',
        '开启随机队友': '/qqt random-teams on',
        '关闭随机队友': '/qqt random-teams off',
        '开启随机地图': '/qqt random-map on',
        '关闭随机地图': '/qqt random-map off',
        '抢包山随机地图': '/qqt random-map 3',
        '英雄传说随机地图': '/qqt random-map 6',
        '机械世界随机地图': '/qqt random-map 7',
        '糖客战随机地图': '/qqt random-map 13'
    }
    command = aliases.get(command, command)
    try:
        import qqtfeatures
        # The paired sender temporarily isolates its native route selectors
        # and restores them before returning. Do not invoke chat UI bindings:
        # switching whisper/kin mode can clear a player's unsubmitted draft.
        send = getattr(qqtfeatures, 'feature_command_preserve_chat', None)
        if send is None:
            send = getattr(qqtfeatures, 'feature_command', None)
        if not send:
            return 0
        if expectedAccount is not None and long(GetLocalUin()) != expectedAccount:
            return 0
        # An older sender may safely reject a selected private/family route.
        # Keep that failure visible to the caller; never reset or resend over
        # human chat to force it through.
        if expectedAccount is not None and long(GetLocalUin()) != expectedAccount:
            return 0
        return send(inRoom, command)
    except (ImportError, AttributeError):
        return 0
