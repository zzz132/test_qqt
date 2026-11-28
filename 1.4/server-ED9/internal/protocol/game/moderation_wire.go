package game

// ModerationSchema identifies the inner QQTMsgData business message carried by
// the corresponding top-level GM transport command. These values are recovered
// from the 5.2 Beta1 Build1 client's QQTMsgData.bin (evidence E-028).
//
// Only the identifiers are client-confirmed. The payload layouts have not yet
// been recovered, so server handlers must not decode these messages by guesswork.
type ModerationSchema uint16

const (
	GMKickRequestSchema             ModerationSchema = 0x1F42
	GMKickResponseSchema            ModerationSchema = 0x1F43
	GMKickNotifySchema              ModerationSchema = 0x1F44
	GMForbiddenRequestSchema        ModerationSchema = 0x1F45
	GMForbiddenResponseSchema       ModerationSchema = 0x1F46
	GMForbiddenNotifySchema         ModerationSchema = 0x1F47
	GMDismissGameRequestSchema      ModerationSchema = 0x1F48
	GMDismissGameResponseSchema     ModerationSchema = 0x1F49
	GMDismissGameNotifySchema       ModerationSchema = 0x1F4A
	ReportCheatSchema               ModerationSchema = 0x1F54
	SetPlayerIdentityRequestSchema  ModerationSchema = 0x1F55
	SetPlayerIdentityResponseSchema ModerationSchema = 0x1F56
)
