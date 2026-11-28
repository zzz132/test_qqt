package probe

import (
	"context"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/protocol/game"
)

// executeNewbieCommand is the player-facing read-only view of the durable
// weekly role/points system. It never accepts a role, point or salary value
// from the client.
func (server *Server) executeNewbieCommand(session *connectionSession, args []string) (string, func()) {
	if server.playerStore == nil || session == nil || session.UIN == 0 {
		return "萌新职务服务暂不可用。", nil
	}
	if len(args) > 2 || (len(args) == 2 && args[1] != "top") {
		return "用法：/qqt newbie [top]", nil
	}
	ctx := context.Background()
	now := time.Now()
	week := game.NewbieWeekKey(now)
	role, rolePoints, roleWeek, _, err := server.playerStore.NewbieRole(ctx, session.UIN)
	if err != nil {
		return "萌新职务读取失败，请稍后重试。", nil
	}
	points, err := server.playerStore.NewbieWeekPoints(ctx, session.UIN, week)
	if err != nil {
		return "萌新积分读取失败，请稍后重试。", nil
	}
	var message strings.Builder
	weekStart := game.NewbieWeekStart(now)
	fmt.Fprintf(&message, "萌新周报 本周 %s～%s（周评日 %s）", weekStart.Format("2006-01-02"), weekStart.AddDate(0, 0, 6).Format("2006-01-02"), weekStart.Format("2006-01-02"))
	if role != game.NewbieRoleNone {
		fmt.Fprintf(&message, "；当前职务：%s（上周 %d 分），日薪%d糖币，探险经验+%d%%",
			role.Label(), rolePoints, role.DailySalary(), role.AdventureExperienceBonusPercent())
	} else {
		message.WriteString("；当前无萌新职务")
	}
	fmt.Fprintf(&message, "；本周积分：%d", points)
	entries, err := server.playerStore.NewbieLeaderboard(ctx, week, 10)
	if err != nil {
		return "萌新排行榜读取失败，请稍后重试。", nil
	}
	if len(entries) == 0 {
		message.WriteString("；本周暂无有效胜利积分")
		return message.String(), nil
	}
	uins := make([]uint32, 0, len(entries))
	for _, entry := range entries {
		uins = append(uins, entry.UIN)
	}
	labels, labelErr := server.playerStore.LoadPlayerLabels(ctx, uins)
	if labelErr != nil {
		labels = nil
	}
	message.WriteString("；本周前十：")
	for index, entry := range entries {
		name := fmt.Sprintf("%d", entry.UIN)
		if label, ok := labels[entry.UIN]; ok && label.Nickname != "" {
			name = label.Nickname
		}
		fmt.Fprintf(&message, "%d.%s %d分", index+1, name, entry.Points)
		if entry.Role != 0 {
			fmt.Fprintf(&message, "（%s）", entry.RoleLabel)
		}
		if index != len(entries)-1 {
			message.WriteString("；")
		}
	}
	if roleWeek != "" {
		fmt.Fprintf(&message, "；职务周：%s", roleWeek)
	}
	return message.String(), nil
}
