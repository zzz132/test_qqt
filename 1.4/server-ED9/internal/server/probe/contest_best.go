package probe

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/server/persistence"
)

const (
	contestReadBurst    = 8
	contestReadRate     = 4 // Queries per second after the initial UI-open burst.
	contestReadWait     = 5 * time.Second
	contestDataReadWait = 30 * time.Second
)

// A budget belongs to an authenticated connection. It cannot grow with the
// number of accounts ever seen by a long-running server and is not shared by
// unrelated players. Challenge starts, telemetry and settlement are excluded.
type contestReadBudget struct {
	mu     sync.Mutex
	last   time.Time
	tokens float64
}

func (budget *contestReadBudget) allow(now time.Time) bool {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if budget.last.IsZero() {
		budget.last, budget.tokens = now, contestReadBurst
	} else if now.After(budget.last) {
		budget.tokens += now.Sub(budget.last).Seconds() * contestReadRate
		if budget.tokens > contestReadBurst {
			budget.tokens = contestReadBurst
		}
		budget.last = now
	}
	if budget.tokens < 1 {
		return false
	}
	budget.tokens--
	return true
}

func contestLegacyRead(command string) bool {
	switch command {
	case "status", "maps", "history", "board", "replay":
		return true
	}
	return false
}

// Each version-two frame carries the complete query identity. The client
// buffers a response and replaces the visible page only at ENDLIST2; neither a
// delayed row nor an error from an old map/page can alter the current view.
type contestListRequest struct {
	Source string
	Kind   contests.Kind
	MapID  uint32
	Page   int
	Token  string
	Target uint32
}

func validContestRequestToken(token string) bool {
	if len(token) == 0 || len(token) > 32 {
		return false
	}
	for _, c := range token {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func parseContestListRequest(args []string, owner uint32) (contestListRequest, error) {
	request := contestListRequest{Target: owner}
	// Recover only safe correlation fields, including for a rejected request.
	// No untrusted delimiter or arbitrary token is reflected into private chat.
	if len(args) > 6 && validContestRequestToken(args[6]) {
		request.Token = args[6]
	}
	if len(args) > 2 && (args[2] == "board" || args[2] == "history" || args[2] == "best") {
		request.Source = args[2]
	}
	if len(args) > 3 && contests.Kind(args[3]).Valid() {
		request.Kind = contests.Kind(args[3])
	}
	if len(args) > 4 {
		if value, err := strconv.ParseUint(args[4], 10, 32); err == nil {
			request.MapID = uint32(value)
		}
	}
	if len(args) > 5 {
		if value, err := strconv.Atoi(args[5]); err == nil && value >= 0 && value <= 100000 {
			request.Page = value
		}
	}
	if (len(args) != 7 && len(args) != 8) || request.Token == "" || request.Source == "" || !request.Kind.Valid() || owner == 0 {
		return request, fmt.Errorf("invalid event list request")
	}
	mapID, err := strconv.ParseUint(args[4], 10, 32)
	page, pageErr := strconv.Atoi(args[5])
	if err != nil || mapID == 0 || pageErr != nil || page < 0 || page > 100000 || (request.Kind == contests.Damage && uint32(mapID) != contests.DamageMapID) {
		return request, fmt.Errorf("invalid event list filter")
	}
	if len(args) == 8 {
		if request.Source != "history" {
			return request, fmt.Errorf("only history accepts a player filter")
		}
		target, targetErr := strconv.ParseUint(args[7], 10, 32)
		if targetErr != nil || target == 0 {
			return request, fmt.Errorf("invalid history player")
		}
		request.Target = uint32(target)
	}
	return request, nil
}

func (request contestListRequest) record(uin uint32, kind string, fields ...any) string {
	values := []any{kind, request.Token, request.Source, request.Kind, request.MapID, request.Page}
	return eventRecord(uin, append(values, fields...)...)
}

func (request contestListRequest) failure(uin uint32, code, message string) []string {
	return []string{request.record(uin, "ERR2", code, eventText(message))}
}

func (server *Server) contestListMessages(session *connectionSession, args []string) []string {
	request, err := parseContestListRequest(args, session.UIN)
	if err != nil {
		return request.failure(session.UIN, "invalid_request", "榜单请求无效，请重新选择地图后刷新")
	}
	if !session.contestReads.allow(time.Now()) {
		return request.failure(session.UIN, "rate_limited", "读取过于频繁，请稍后刷新")
	}
	ctx, cancel := context.WithTimeout(context.Background(), contestReadWait)
	defer cancel()
	if usesData, dataErr := server.playerStore.ContestUsesServerData(ctx, request.Kind, request.MapID); dataErr == nil && usesData {
		cancel()
		ctx, cancel = context.WithTimeout(context.Background(), contestDataReadWait)
		defer cancel()
	}
	// Keep a player's lifetime performance available even when official
	// recording verification is busy or fails. These tagged records do not
	// grant a rank, publish today's result, or bypass the ranking rules.
	records := server.contestPersonalRecordMessages(ctx, session.UIN, request)
	bestPage := request.Page
	if request.Source != "best" {
		bestPage = 0
	}
	view, err := server.playerStore.ContestBestBoard(ctx, request.Kind, request.MapID, bestPage, session.UIN)
	if err == nil && request.Source != "best" {
		view.Entries, view.Pending, view.PendingState = nil, nil, ""
		view.Page = request.Page
		switch request.Source {
		case "history":
			var rows []contests.Result
			rows, view.Total, err = server.playerStore.ContestHistoryForMap(ctx, request.Target, request.Kind, request.MapID, request.Page)
			for _, row := range rows {
				view.Entries = append(view.Entries, contests.Entry{Result: row})
			}
		case "board":
			var rows []contests.Entry
			rows, err = server.playerStore.ContestLeaderboard(ctx, persistence.ContestDay(time.Now()), request.Kind, request.MapID)
			var ranked []contests.Entry
			for _, row := range rows {
				if row.PendingFirstPlace {
					if request.Page == 0 && len(view.Pending) == 0 {
						view.Pending, view.PendingState = []contests.Entry{row}, "pending_video"
					}
					continue
				}
				ranked = append(ranked, row)
			}
			view.Total = len(ranked)
			begin := request.Page * persistence.ContestBestPageSize
			if begin < len(ranked) {
				end := min(begin+persistence.ContestBestPageSize, len(ranked))
				view.Entries = ranked[begin:end]
			}
		}
		view.PageSize = persistence.ContestBestPageSize
		view.HasMore = request.Page*view.PageSize+len(view.Entries) < view.Total
	}
	if err != nil {
		if errors.Is(err, persistence.ErrContestBestVerificationPending) {
			return append(records, request.failure(session.UIN, "verifying", "历史录像正在核验，请稍后刷新")...)
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return append(records, request.failure(session.UIN, "timeout", "榜单读取超时，请刷新重试")...)
		}
		return append(records, request.failure(session.UIN, "unavailable", "榜单读取失败，请刷新重试")...)
	}
	return append(records, contestListRecords(session.UIN, request, view)...)
}

func (server *Server) contestPersonalRecordMessages(ctx context.Context, owner uint32, request contestListRequest) []string {
	read := func(target uint32, messageKind string) string {
		result, err := server.playerStore.ContestPersonalRecord(ctx, target, request.Kind, request.MapID)
		if err != nil {
			return request.record(owner, "RECORDERR2", target, eventText("个人纪录暂时无法读取，请刷新重试"))
		}
		entry := contests.Entry{Result: contests.Result{UIN: target, Kind: request.Kind, MapID: request.MapID}}
		state := "no_result"
		if result != nil {
			entry.Result, state = *result, "saved"
		}
		fields := []any{state}
		if messageKind == "TARGETRECORD2" {
			fields = append([]any{target}, fields...)
		}
		return request.record(owner, messageKind, append(fields, contestWireEntry(entry)...)...)
	}
	messages := []string{read(owner, "MYRECORD2")}
	if request.Source == "history" && request.Target != owner {
		messages = append(messages, read(request.Target, "TARGETRECORD2"))
	}
	return messages
}

func contestListRecords(uin uint32, request contestListRequest, view persistence.ContestBestPage) []string {
	// These protocol bounds also protect an old retail UI from an accidentally
	// unbounded future repository implementation.
	entries, pending := view.Entries, view.Pending
	if len(entries) > persistence.ContestBestPageSize {
		entries = entries[:persistence.ContestBestPageSize]
	}
	if len(pending) > 1 {
		pending = pending[:1]
	}
	messages := []string{request.record(uin, "LIST2", view.Total, view.HasMore, len(entries), persistence.ContestBestPageSize, len(pending))}
	for _, entry := range entries {
		messages = append(messages, request.record(uin, "ROW2", contestWireEntry(entry)...))
	}
	for _, entry := range pending {
		fields := append(contestWireEntry(entry), contestStateWord(view.PendingState))
		messages = append(messages, request.record(uin, "PENDING2", fields...))
	}
	state := contestStateWord(view.Mine.State)
	mine := contests.Entry{}
	if view.Mine.Entry != nil {
		mine = *view.Mine.Entry
	} else if view.Mine.Pending != nil {
		mine.Result = *view.Mine.Pending
		mine.PendingFirstPlace = true
	} else if view.Mine.Latest != nil {
		mine.Result = *view.Mine.Latest
	}
	messages = append(messages, request.record(uin, "MYBEST2", append([]any{state}, contestWireEntry(mine)...)...))
	if view.Mine.Entry != nil && view.Mine.Pending != nil && view.Mine.Entry.Result.ID != view.Mine.Pending.ID {
		candidate := contests.Entry{Result: *view.Mine.Pending, PendingFirstPlace: true}
		fields := append([]any{contestStateWord(view.Mine.PendingState)}, contestWireEntry(candidate)...)
		messages = append(messages, request.record(uin, "MYPENDING2", fields...))
	}
	messages = append(messages, request.record(uin, "ENDLIST2", len(entries), len(pending)))
	return messages
}

var contestDisplayLocation = time.FixedZone("CST", 8*3600)

func contestDate(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.In(contestDisplayLocation).Format("2006-01-02 15:04")
}

func contestBoundedText(value string, maxRunes int) string {
	runes := []rune(value)
	if len(runes) > maxRunes {
		value = string(runes[:maxRunes])
	}
	return eventText(value)
}

func contestStateWord(state string) string {
	switch state {
	case "ranked", "pending_video", "incomplete", "no_result", "not_cleared", "running", "unknown_combat", "no_damage", "invalid_clock", "unranked", "unavailable", "missing_recording", "corrupt_recording":
		return state
	}
	return "unranked"
}

func contestOutcomeWord(status string) string {
	switch status {
	case "running", "cleared", "failed", "quit", "timeout", "interrupted", "":
		return status
	}
	return "unknown"
}

func contestReplayState(result contests.Result) string {
	switch result.ReplayState {
	case "verified", "recorded", "partial", "missing", "corrupt", "unavailable":
		return result.ReplayState
	}
	if len(result.ReplaySHA256()) != 64 {
		return "missing"
	}
	if !result.InformationComplete || !result.HasReplayEvidence() {
		return "partial"
	}
	// A durable completeness flag is different from a file whose bytes have
	// just been checked. Playback validates the same run's SHA before opening.
	return "recorded"
}

// ROW2 has exactly nineteen payload fields. Damage stays a decimal uint64
// string from storage to Python 2.3 long(), never a signed or float conversion.
// UIN is a machine-only history target; names and rule versions use the
// existing GBK-hex convention, so a nickname cannot inject a protocol field.
func contestWireEntry(entry contests.Entry) []any {
	r := entry.Result
	pending, tier := 0, -1
	if entry.PendingFirstPlace {
		pending = 1
	}
	if r.CombatTier != nil {
		tier = int(*r.CombatTier)
	}
	version := r.RuleVersion
	if version == "" {
		version = "unknown"
	}
	return []any{entry.Rank, r.ID, r.UIN, contestBoundedText(r.Nickname, 64), r.MapID, r.ElapsedMS, r.ClearedStages,
		strconv.FormatUint(r.Damage, 10), contestOutcomeWord(r.Status), r.InformationComplete, r.VideoComplete, pending,
		contestDate(r.FinishedAt), r.CombatHP, tier, r.CombatRole, contestReplayState(r), contestBoundedText(version, 64), contestDate(r.StartedAt)}
}

// The original replay command remains byte compatible. The paired UI uses
// replay2 so an old successful or failed request cannot open the wrong run.
func (server *Server) contestReplayMessagesV2(session *connectionSession, args []string) []string {
	token, id := "", ""
	if len(args) > 2 && contests.ValidID(args[2]) {
		id = args[2]
	}
	if len(args) > 3 && validContestRequestToken(args[3]) {
		token = args[3]
	}
	bad := func(message string) []string {
		return []string{eventRecord(session.UIN, "REPLAYERR2", token, id, eventText(message))}
	}
	if len(args) != 4 || id == "" || token == "" {
		return bad("录像请求无效，请重新选择记录")
	}
	if !session.contestReads.allow(time.Now()) {
		return bad("读取过于频繁，请稍后重试")
	}
	if session.CurrentGameID != 0 || session.RoomID != 0 {
		return bad("请先回到大厅再观看录像")
	}
	ctx, cancel := context.WithTimeout(context.Background(), contestReadWait)
	defer cancel()
	result, err := server.playerStore.ContestResult(ctx, id)
	// Playback availability follows the classes that can actually be opened, not
	// the ranking/cache hash. A stored server-data flag with a missing digest
	// must not pre-reject a still-valid original archive.
	if err != nil {
		return bad(contestReplayUnavailableText(err, ctx))
	}
	if !result.Finished() || len(contests.ReplayCandidates(result)) == 0 {
		return bad("这次挑战暂无可回看的录像")
	}
	if result.ServerDataComplete {
		cancel()
		ctx, cancel = context.WithTimeout(context.Background(), contestDataReadWait)
		defer cancel()
	}
	return []string{contestReplayRecordV2(session.UIN, token, id, server.createContestReplayContext(ctx, session, result))}
}

// A read deadline is not evidence that a run has no recording. Keep the
// REPLAYERR2 token/run identity but report the timeout instead of a false
// "nothing to watch" for a result row the store could not finish reading.
func contestReplayUnavailableText(err error, ctx context.Context) string {
	if err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return "读取录像超时，请稍后重试"
	}
	return "这次挑战暂无可回看的录像"
}

func contestReplayRecordV2(uin uint32, token, id, original string) string {
	parts := strings.Split(original, "|")
	if len(parts) == 8 && parts[0] == "QQT_EVENT" && parts[1] == strconv.FormatUint(uint64(uin), 10) && parts[2] == "VIEW" && parts[7] == contests.ServerDataReplayFormat {
		return eventRecord(uin, "VIEW2", token, id, parts[3], parts[4], parts[5], parts[6], parts[7])
	}
	if len(parts) == 7 && parts[0] == "QQT_EVENT" && parts[1] == strconv.FormatUint(uint64(uin), 10) && parts[2] == "VIEW" {
		return eventRecord(uin, "VIEW2", token, id, parts[3], parts[4], parts[5], parts[6])
	}
	if len(parts) == 4 && parts[0] == "QQT_EVENT" && parts[1] == strconv.FormatUint(uint64(uin), 10) && parts[2] == "ERR" {
		return eventRecord(uin, "REPLAYERR2", token, id, parts[3])
	}
	return eventRecord(uin, "REPLAYERR2", token, id, eventText("录像读取失败，请重试"))
}
