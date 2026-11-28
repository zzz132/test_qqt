package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

const welcomeNoticePrefix = "QQT_WELCOME_GIFT|"

func (server *Server) sendWelcomeNoticeAfterLobby(session *connectionSession, connectionID string) {
	if server.playerStore == nil || !server.config.WelcomeGift.Enabled || session == nil || session.UIN == 0 {
		return
	}
	uin := session.UIN
	campaignID := server.config.WelcomeGift.CampaignID
	nonce, ready, err := server.playerStore.ReserveWelcomeNotice(context.Background(), uin, campaignID, time.Now())
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "welcome_notice_deferred", ConnectionID: connectionID,
			AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		return
	}
	if !ready {
		return
	}
	message := welcomeNoticePrefix + nonce + "|" + welcomeNoticeBody(server.config.WelcomeGift)
	server.sendUINNotification(uin, "qqt_welcome_gift_notice", func(template []byte) ([]byte, error) {
		// SourceUIN zero is reserved by the authenticated chat boundary: player
		// notifications always use their nonzero session UIN. QQTSection passes
		// this field through to NotifyBroadcast(name, uin, msg).
		return game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{
			SourceUIN: 0, Nickname: "系统", Content: message,
		})
	})
}

func welcomeNoticeBody(config WelcomeGiftConfig) string {
	message := "新人礼包已发放，请查看背包。"
	if config.PurpleDiamondDays != 0 {
		message += "限时权益等已到账。"
	}
	if config.PetTypeID != 0 {
		name := config.PetName
		if name == "" {
			name = "宠物"
		}
		message += fmt.Sprintf("%s如遇宠物栏已满，腾出空位后补发。", name)
	}
	return message
}

func (server *Server) acknowledgeWelcomeNotice(uin uint32, nonce string) bool {
	if server.playerStore == nil || !server.config.WelcomeGift.Enabled || uin == 0 || len(nonce) != 32 {
		return false
	}
	acknowledged, err := server.playerStore.AcknowledgeWelcomeNotice(
		context.Background(), uin, server.config.WelcomeGift.CampaignID, nonce, time.Now())
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "welcome_notice_ack_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		return false
	}
	return acknowledged
}
