package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func bestProtocolResult(t *testing.T, server *Server, uin uint32, sequence int, kind contests.Kind, mapID, elapsed uint32, damage uint64, video bool, ended time.Time) contests.Result {
	t.Helper()
	if err := server.playerStore.Save(t.Context(), uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	initial := contests.Result{
		ID: fmt.Sprintf("%032x", uint64(uin)*100+uint64(sequence)), UIN: uin,
		Nickname: "中文|玩家", Kind: kind, MapID: mapID, Status: "running",
		StartedAt: ended.Add(-time.Duration(elapsed) * time.Millisecond), RuleVersion: contests.CurrentRuleVersion,
		Metadata: []byte(`{"schema":1,"fixture":"contest-protocol"}`),
	}
	if kind == contests.LowTier {
		tier := byte(9)
		initial.CombatTier, initial.CombatHP, initial.CombatRole = &tier, 1400, 2
	}
	if _, err := server.playerStore.StartContest(t.Context(), initial); err != nil {
		t.Fatal(err)
	}
	finish := persistence.ContestFinish{Status: "cleared", ElapsedMS: elapsed, RecordingMS: elapsed, Damage: damage, ClearedStages: 2, InformationComplete: true}
	if video {
		archive, err := contests.NewArchive(server.playerStore.ContestArchiveRoot(), initial.ID, initial.Metadata)
		if err != nil {
			t.Fatal(err)
		}
		var frame bytes.Buffer
		if err = jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
			t.Fatal(err)
		}
		for at := uint32(0); at < elapsed; at += 2000 {
			if err = archive.Frame(at, frame.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
		if err = archive.Frame(elapsed, frame.Bytes()); err != nil {
			t.Fatal(err)
		}
		summary, closeErr := archive.Close(elapsed)
		if closeErr != nil || !summary.VideoComplete {
			t.Fatalf("invalid complete recording fixture: %+v %v", summary, closeErr)
		}
		finish.VideoComplete, finish.ArchiveSHA256 = summary.VideoComplete, summary.SHA256
	}
	result, err := server.playerStore.FinishContest(t.Context(), initial.ID, finish, ended)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func bestProtocolSession(uin uint32) *connectionSession {
	session := &connectionSession{UIN: uin}
	session.contestReady.Store(true)
	return session
}

func bestProtocolFrames(t *testing.T, messages []string, uin uint32, source, kind, mapID, page, token string) map[string][][]string {
	t.Helper()
	frames := make(map[string][][]string)
	want := []string{token, source, kind, mapID, page}
	for _, message := range messages {
		p := strings.Split(message, "|")
		if len(p) < 8 || p[0] != "QQT_EVENT" || p[1] != strconv.FormatUint(uint64(uin), 10) || strings.Join(p[3:8], "|") != strings.Join(want, "|") {
			t.Fatalf("response lost its authenticated recipient or filter/token: %q", message)
		}
		frames[p[2]] = append(frames[p[2]], p)
	}
	return frames
}

func TestContestListV2RejectsUnboundedOrInjectableRequests(t *testing.T) {
	valid := []string{"events", "list2", "best", "damage", "1650", "0", "screen_7-page-1"}
	request, err := parseContestListRequest(valid, 1000001)
	if err != nil || request.Target != 1000001 || request.Token != valid[6] {
		t.Fatalf("valid request rejected: %+v %v", request, err)
	}
	for _, tc := range []struct {
		name  string
		index int
		value string
	}{
		{"source", 2, "all"}, {"mode", 3, "ranked"}, {"wrong_damage_map", 4, "1900"},
		{"zero_map", 4, "0"}, {"map_overflow", 4, "4294967296"},
		{"negative_page", 5, "-1"}, {"page_bound", 5, "100001"}, {"page_overflow", 5, strings.Repeat("9", 80)},
		{"token_empty", 6, ""}, {"token_long", 6, strings.Repeat("x", 33)},
		{"token_delimiter", 6, "a|ROW2"}, {"token_newline", 6, "a\nb"}, {"token_unicode", 6, "玩家"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string(nil), valid...)
			args[tc.index] = tc.value
			parsed, err := parseContestListRequest(args, 1000001)
			if err == nil {
				t.Fatalf("accepted invalid filter: %v", args)
			}
			for _, frame := range parsed.failure(1000001, "invalid_request", "请求无效") {
				if strings.Count(frame, "|") != 9 {
					t.Fatalf("untrusted value injected a field: %q", frame)
				}
			}
		})
	}
	for _, target := range []string{"0", "-1", "4294967296", "1|2"} {
		args := []string{"events", "list2", "history", "speedrun", "1649", "0", "history1", target}
		if _, err := parseContestListRequest(args, 1000001); err == nil {
			t.Fatalf("invalid target accepted: %q", target)
		}
	}
	if _, err := parseContestListRequest(append(valid, "1000002"), 1000001); err == nil {
		t.Fatal("peer parameter changed the owner of My Best")
	}
	if _, err := parseContestListRequest(valid, 0); err == nil {
		t.Fatal("anonymous query accepted")
	}
}

func TestContestReadBudgetIsBoundedPerConnectionWithoutChargingActions(t *testing.T) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	budget := contestReadBudget{}
	for i := 0; i < contestReadBurst; i++ {
		if !budget.allow(now) {
			t.Fatalf("initial open burst stopped at %d", i)
		}
	}
	if budget.allow(now) || budget.allow(now.Add(-time.Hour)) {
		t.Fatal("exhausted or backward clock budget granted an extra read")
	}
	if !budget.allow(now.Add(250*time.Millisecond)) || budget.allow(now.Add(250*time.Millisecond)) {
		t.Fatal("budget did not refill exactly one read after 250ms")
	}
	other := contestReadBudget{}
	if !other.allow(now) {
		t.Fatal("one player consumed another connection's budget")
	}
	for _, command := range []string{"prepare", "attest", "select", "cancel", "current"} {
		if contestLegacyRead(command) {
			t.Fatalf("read flood could block challenge operation %s", command)
		}
	}
}

func TestContestListV2PreservesUint64AndEscapesVariableText(t *testing.T) {
	request := contestListRequest{Source: "best", Kind: contests.Damage, MapID: 1650, Page: 1, Token: "query2"}
	result := contests.Result{
		ID: strings.Repeat("a", 32), UIN: 1000009, Nickname: "玩家|QQT_EVENT\n昵称", Kind: contests.Damage, MapID: 1650,
		Status: "timeout", Damage: ^uint64(0), ElapsedMS: 300000, InformationComplete: true, VideoComplete: true,
		StartedAt: time.Date(2026, 10, 9, 15, 58, 0, 0, time.UTC), FinishedAt: time.Date(2026, 10, 9, 16, 3, 0, 0, time.UTC),
		ArchiveSHA256: strings.Repeat("b", 64), ReplayState: "verified",
	}
	entry := contests.Entry{Rank: 11, Result: result}
	view := persistence.ContestBestPage{Entries: []contests.Entry{entry}, Total: 11, Page: 1, PageSize: 10, Mine: persistence.ContestPersonalBest{State: "ranked", Entry: &entry}}
	messages := contestListRecords(1000001, request, view)
	frames := bestProtocolFrames(t, messages, 1000001, "best", "damage", "1650", "1", "query2")
	row := frames["ROW2"][0]
	if len(row) != 27 || row[15] != "18446744073709551615" || row[20] != "2026-10-10 00:03" || row[26] != "2026-10-09 23:58" || row[22] != "-1" || row[24] != "verified" {
		t.Fatalf("wire truncated damage, lost date precision, or invented combat tier: %v", row)
	}
	if row[11] != eventText(result.Nickname) || row[25] != eventText("unknown") || len(frames["MYBEST2"][0]) != 28 || frames["MYBEST2"][0][16] != row[15] {
		t.Fatalf("variable text or My Best shape diverged: %v", messages)
	}
	if strings.Contains(strings.Join(messages, "\n"), result.Nickname) {
		t.Fatal("nickname injected literal protocol delimiters")
	}
	template := taskPacketForTest(t, game.TaskActionCommand, 1000001, 2, 2)
	for _, message := range messages {
		if _, err := game.BuildLocalRawSectionChatNotification(template, message); err != nil {
			t.Fatalf("version-two row cannot pass the actual retail packet builder: %v", err)
		}
	}
	if contestDate(time.Time{}) != "" {
		t.Fatal("empty historical time was replaced with a fictitious date")
	}
}

func TestContestListV2LongestFramesFitRetailNotificationLimit(t *testing.T) {
	tier := byte(40)
	result := contests.Result{
		ID: strings.Repeat("a", 32), UIN: ^uint32(0), Nickname: strings.Repeat("界", 65),
		Kind: contests.LowTier, MapID: ^uint32(0), Status: "interrupted", ElapsedMS: ^uint32(0),
		Damage: ^uint64(0), ClearedStages: ^uint16(0), CombatHP: ^uint32(0), CombatTier: &tier, CombatRole: ^byte(0),
		RuleVersion: strings.Repeat("版", 65), ReplayState: "unavailable",
		StartedAt: time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC), FinishedAt: time.Date(2026, 10, 10, 0, 5, 0, 0, time.UTC),
	}
	entry := contests.Entry{Rank: 1000001, Result: result}
	candidate := result
	candidate.ID = strings.Repeat("b", 32)
	request := contestListRequest{Source: "history", Kind: contests.LowTier, MapID: ^uint32(0), Page: 100000, Token: strings.Repeat("t", 32)}
	view := persistence.ContestBestPage{
		Entries: []contests.Entry{entry}, Pending: []contests.Entry{{Result: candidate, PendingFirstPlace: true}},
		PendingState: "missing_recording", Total: 1000001, Page: 100000, PageSize: 10,
		Mine: persistence.ContestPersonalBest{State: "ranked", Entry: &entry, Pending: &candidate, PendingState: "missing_recording"},
	}
	template := taskPacketForTest(t, game.TaskActionCommand, result.UIN, 2, 2)
	for _, message := range contestListRecords(result.UIN, request, view) {
		if len(message) > game.RoomChatNotifyContentMaximum {
			t.Fatalf("longest bounded frame exceeds the retail packet limit: %d > %d", len(message), game.RoomChatNotifyContentMaximum)
		}
		if _, err := game.BuildLocalRawSectionChatNotification(template, message); err != nil {
			t.Fatalf("longest bounded frame cannot be encoded: %v", err)
		}
	}
	wire := contestWireEntry(entry)
	if wire[3] != eventText(strings.Repeat("界", 64)) || wire[17] != eventText(strings.Repeat("版", 64)) {
		t.Fatal("variable text did not retain whole GBK characters within its protocol bound")
	}
}

func TestContestListV2BestAndMineAgreeBeyondFirstPageAcrossDays(t *testing.T) {
	server, _ := personalContestFixture(t)
	ended := time.Now().Add(-72 * time.Hour)
	var own contests.Result
	for uin := uint32(1000001); uin <= 1000012; uin++ {
		result := bestProtocolResult(t, server, uin, 1, contests.Speedrun, 1649, 60000, 0, true, ended)
		if uin == 1000012 {
			own = result
		}
	}
	otherMap := bestProtocolResult(t, server, own.UIN, 2, contests.Speedrun, 1700, 30000, 0, true, ended.Add(24*time.Hour))
	bestProtocolResult(t, server, own.UIN, 3, contests.Speedrun, 1649, 90000, 0, true, ended.Add(25*time.Hour))
	session := bestProtocolSession(own.UIN)
	messages := server.executeContestCommand(session, []string{"events", "list2", "best", "speedrun", "1649", "1", "best_page_1"})
	frames := bestProtocolFrames(t, messages, own.UIN, "best", "speedrun", "1649", "1", "best_page_1")
	if len(frames["ROW2"]) != 2 || frames["LIST2"][0][8] != "12" || frames["LIST2"][0][9] != "false" || frames["ROW2"][1][8] != "12" || frames["ROW2"][1][9] != own.ID {
		t.Fatalf("page skipped or duplicated an owner: %v", messages)
	}
	mine := frames["MYBEST2"][0]
	if mine[8] != "ranked" || mine[9] != "12" || mine[10] != own.ID || mine[14] != "60000" {
		t.Fatalf("inferior later run or page affected My Best: %v", mine)
	}
	// No historical query publishes a result into today's reward basis.
	if id, err := server.playerStore.ContestSelection(t.Context(), own.UIN, contests.Speedrun, time.Now()); err != nil || id != "" {
		t.Fatalf("reading historical best published a daily result: %q %v", id, err)
	}
	today := server.executeContestCommand(session, []string{"events", "list2", "board", "speedrun", "1649", "0", "today_page"})
	todayFrames := bestProtocolFrames(t, today, own.UIN, "board", "speedrun", "1649", "0", "today_page")
	if len(todayFrames["ROW2"]) != 0 || todayFrames["MYBEST2"][0][10] != own.ID {
		t.Fatalf("empty daily board erased historical My Best: %v", today)
	}
	history := server.executeContestCommand(session, []string{"events", "list2", "history", "speedrun", "1700", "0", "other_map", strconv.FormatUint(uint64(own.UIN), 10)})
	historyFrames := bestProtocolFrames(t, history, own.UIN, "history", "speedrun", "1700", "0", "other_map")
	if len(historyFrames["ROW2"]) != 1 || historyFrames["ROW2"][0][9] != otherMap.ID || historyFrames["LIST2"][0][8] != "1" || historyFrames["MYBEST2"][0][10] != otherMap.ID {
		t.Fatalf("map filter leaked another route or lost My Best: %v", history)
	}
}

func TestContestListV2PendingBestKeepsPreviousRecordedRunAndReplayID(t *testing.T) {
	server, _ := personalContestFixture(t)
	ended := time.Now().Add(-48 * time.Hour)
	old := bestProtocolResult(t, server, 1000001, 1, contests.LowTier, 1649, 60000, 0, true, ended)
	newer := bestProtocolResult(t, server, old.UIN, 2, contests.LowTier, 1649, 30000, 0, false, ended.Add(24*time.Hour))
	session := bestProtocolSession(old.UIN)
	messages := server.executeContestCommand(session, []string{"events", "list2", "best", "lowtier", "1649", "0", "pending1"})
	frames := bestProtocolFrames(t, messages, old.UIN, "best", "lowtier", "1649", "0", "pending1")
	if len(frames["ROW2"]) != 1 || frames["ROW2"][0][9] != old.ID || frames["ROW2"][0][8] != "1" || frames["MYBEST2"][0][10] != old.ID || frames["MYBEST2"][0][8] != "ranked" {
		t.Fatalf("unrecorded improvement displaced recorded personal first: %v", messages)
	}
	if len(frames["PENDING2"]) != 1 || frames["PENDING2"][0][9] != newer.ID || frames["PENDING2"][0][8] != "0" || len(frames["MYPENDING2"]) != 1 || frames["MYPENDING2"][0][10] != newer.ID {
		t.Fatalf("pending evidence or its exact run was lost: %v", messages)
	}
	row := frames["ROW2"][0]
	if row[21] != "1400" || row[22] != "9" || row[23] != "2" {
		t.Fatalf("server-locked HP/tier/role not projected: %v", row)
	}
}

func TestContestListV2UnavailableAndRateLimitRetainTheRequestToken(t *testing.T) {
	server, _ := personalContestFixture(t)
	if err := server.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	session := bestProtocolSession(1000001)
	session.contestReads.last, session.contestReads.tokens = time.Now().Add(time.Hour), 0
	limited := server.executeContestCommand(session, []string{"events", "list2", "best", "damage", "1650", "7", "limited1"})
	frames := bestProtocolFrames(t, limited, session.UIN, "best", "damage", "1650", "7", "limited1")
	if len(frames["ERR2"]) != 1 || frames["ERR2"][0][8] != "rate_limited" || len(frames["ENDLIST2"]) != 0 {
		t.Fatalf("limit allowed a database read or committed an empty page: %v", limited)
	}
	other := bestProtocolSession(session.UIN)
	unavailable := server.executeContestCommand(other, []string{"events", "list2", "best", "damage", "1650", "2", "unavailable2"})
	frames = bestProtocolFrames(t, unavailable, other.UIN, "best", "damage", "1650", "2", "unavailable2")
	if len(frames["ERR2"]) != 1 || frames["ERR2"][0][8] != "unavailable" || len(frames["ROW2"]) != 0 || len(frames["MYBEST2"]) != 0 {
		t.Fatalf("read failure invented a best or lost query identity: %v", unavailable)
	}
	other.contestReady.Store(false)
	if got := server.executeContestCommand(other, []string{"events", "list2", "best", "damage", "1650", "0", "not_ready"}); got != nil {
		t.Fatalf("unsupported client received a private extension: %v", got)
	}
}

func TestContestListV2PreservesLegacyListAndPersonalFieldShapes(t *testing.T) {
	server, _ := personalContestFixture(t)
	ended := time.Now()
	result := bestProtocolResult(t, server, 1000001, 1, contests.LowTier, 1649, 60000, 0, true, ended)
	if err := server.playerStore.SelectContest(t.Context(), result.UIN, result.ID, ended); err != nil {
		t.Fatal(err)
	}
	session := bestProtocolSession(result.UIN)
	for _, source := range []string{"board", "history"} {
		messages := server.executeContestCommand(session, []string{"events", source, "lowtier", "1649", "0"})
		list, row := personalRecord(t, messages, "LIST"), personalRecord(t, messages, "ROW")
		if len(list) != 6 || list[3] != source || len(row) != 17 || row[4] != result.ID || row[16] != "1400" {
			t.Fatalf("legacy %s field layout changed: %v", source, messages)
		}
		for _, message := range messages {
			if strings.Contains(message, "|ROW2|") || strings.Contains(message, "|MYBEST2|") {
				t.Fatal("version-two response sent to a legacy request")
			}
		}
	}
	status := server.executeContestCommand(session, []string{"events", "status"})
	if len(personalRecord(t, status, "STATUS")) != 7 || len(personalRecord(t, status, "ALLOWANCE")) != 6 {
		t.Fatalf("legacy status layout changed: %v", status)
	}
}

func TestContestListV2MessagesAreSentOnlyToTheRequestingConnection(t *testing.T) {
	server, owner, _ := contestTestParty(t)
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	peerLeft, peerRight := net.Pipe()
	defer peerLeft.Close()
	defer peerRight.Close()
	owner.connection = left
	owner.notePacket(taskPacketForTest(t, game.TaskActionCommand, owner.UIN, 2, 2))
	peer := bestProtocolSession(3)
	peer.connection = peerLeft
	peer.liveUIN.Store(3)
	peer.notePacket(taskPacketForTest(t, game.TaskActionCommand, 3, 3, 3))
	server.liveSessions[left], server.liveSessions[peerLeft] = owner, peer
	cleanupTestTCPSenders(t, server)
	messages := server.executeContestCommand(owner, []string{"events", "list2", "best", "damage", "1650", "0", "private1"})
	right.SetReadDeadline(time.Now().Add(5 * time.Second))
	reads := readChatPackets(right, len(messages))
	server.sendContestMessages(owner, messages)
	for range messages {
		read := <-reads
		if read.err != nil {
			t.Fatal(read.err)
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil || packet.Command != game.SectionChatNotifyCommand || !bytes.Contains(packet.Payload, []byte("QQT_EVENT|2|")) {
			t.Fatalf("private response used another transport/recipient: %+v %v", packet, err)
		}
	}
	peerRight.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	var one [1]byte
	if count, err := peerRight.Read(one[:]); count != 0 || err == nil {
		t.Fatal("event extension was broadcast to an uninvolved lobby player")
	} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
		t.Fatalf("unexpected peer connection failure: %v", err)
	}
}

func TestContestReplayV2BindsBothSuccessAndFailureToTheSameRun(t *testing.T) {
	id := strings.Repeat("a", 32)
	view := contestReplayRecordV2(1000001, "replay_2", id, eventRecord(1000001, "VIEW", "ticket", 8000, 60000, eventText("玩家")))
	p := strings.Split(view, "|")
	if len(p) != 9 || p[2] != "VIEW2" || p[3] != "replay_2" || p[4] != id || p[5] != "ticket" {
		t.Fatalf("replay identity detached from ticket: %v", p)
	}
	failure := contestReplayRecordV2(1000001, "replay_3", id, eventRecord(1000001, "ERR", eventText("录像损坏")))
	p = strings.Split(failure, "|")
	if len(p) != 6 || p[2] != "REPLAYERR2" || p[3] != "replay_3" || p[4] != id || p[5] != eventText("录像损坏") {
		t.Fatalf("replay failure lost its request/run: %v", p)
	}
	wrongRecipient := contestReplayRecordV2(1000001, "replay_4", id, eventRecord(1000002, "VIEW", "foreign-ticket", 8000, 60000, ""))
	if strings.Contains(wrongRecipient, "foreign-ticket") || !strings.Contains(wrongRecipient, "|REPLAYERR2|replay_4|"+id) {
		t.Fatal("a response for another account was rebound to this viewer")
	}
}

func TestContestReplayV2ReportsReadTimeoutInsteadOfNoRecording(t *testing.T) {
	server, _ := personalContestFixture(t)
	session := bestProtocolSession(1000001)
	missing := strings.Repeat("c", 32)
	reply := server.contestReplayMessagesV2(session, []string{"events", "replay2", missing, "absent1"})
	if len(reply) != 1 {
		t.Fatalf("a genuinely unplayable run did not answer once: %v", reply)
	}
	fields := strings.Split(reply[0], "|")
	if len(fields) != 6 || fields[2] != "REPLAYERR2" || fields[3] != "absent1" || fields[4] != missing ||
		fields[5] != eventText("这次挑战暂无可回看的录像") {
		t.Fatalf("a genuinely unplayable run lost its REPLAYERR2 identity: %v", fields)
	}

	// A store read that hits its deadline is not evidence that the run has no
	// recording; the real command must keep the same REPLAYERR2 token/run shape.
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	cases := []struct {
		name string
		err  error
		ctx  context.Context
		want string
	}{
		{"deadline error", fmt.Errorf("contest result: %w", context.DeadlineExceeded), context.Background(), "读取录像超时，请稍后重试"},
		{"expired context", errors.New("driver aborted the scan"), expired, "读取录像超时，请稍后重试"},
		{"no error", nil, context.Background(), "这次挑战暂无可回看的录像"},
		{"other error", errors.New("disk unavailable"), context.Background(), "这次挑战暂无可回看的录像"},
	}
	for _, test := range cases {
		if got := contestReplayUnavailableText(test.err, test.ctx); got != test.want {
			t.Fatalf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestContestReplayV2UsesRecordedRunAndCancelledScanKeepsExistingGrant(t *testing.T) {
	server, _ := personalContestFixture(t)
	result := bestProtocolResult(t, server, 1000001, 1, contests.Speedrun, 1649, 60000, 0, true, time.Now())
	session := bestProtocolSession(1000002)
	session.localAddress, session.remoteAddress = "127.0.0.1:8000", "127.0.0.1:9010"
	session.liveUIN.Store(session.UIN)
	messages := server.executeContestCommand(session, []string{"events", "replay2", result.ID, "same_run"})
	if len(messages) != 1 {
		t.Fatalf("unexpected replay response count: %v", messages)
	}
	view := strings.Split(messages[0], "|")
	if len(view) != 9 || view[1] != "1000002" || view[2] != "VIEW2" || view[3] != "same_run" || view[4] != result.ID || view[6] != "8000" {
		t.Fatalf("actual replay response lost its run/request identity: %v", view)
	}
	grant := server.screenGrants[view[5]]
	if grant == nil || grant.owner != session || grant.replay == nil || !strings.HasSuffix(grant.replay.File.Name(), result.ID+".qcr") || grant.replayLength != result.RecordingMS {
		t.Fatal("playback ticket refers to another run or viewer")
	}
	t.Cleanup(func() { grant.replay.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	failed := server.createContestReplayContext(ctx, session, result)
	response := strings.Split(contestReplayRecordV2(session.UIN, "cancelled", result.ID, failed), "|")
	if len(response) != 6 || response[2] != "REPLAYERR2" || response[3] != "cancelled" || response[4] != result.ID {
		t.Fatalf("cancelled replay scan lost its request identity: %v", response)
	}
	if len(server.screenGrants) != 1 || server.screenGrants[view[5]] != grant || grant.revokedReason != "" {
		t.Fatal("cancelled checksum scan replaced a usable playback grant")
	}
}

func TestContestNewFormalRunRecordsRuleVersionWithoutRewritingLegacy(t *testing.T) {
	server, _, _ := contestTestParty(t)
	run := server.contest(99)
	result, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil || result.RuleVersion != contests.CurrentRuleVersion {
		t.Fatalf("formal result did not record its rules: %+v %v", result, err)
	}
	var metadata struct {
		Schema      int    `json:"schema"`
		RuleVersion string `json:"rule_version"`
	}
	if err = json.Unmarshal(result.Metadata, &metadata); err != nil || metadata.Schema != 1 || metadata.RuleVersion != result.RuleVersion {
		t.Fatalf("replay and result rule versions diverged: %+v %v", metadata, err)
	}
	legacy := contestWireEntry(contests.Entry{Result: contests.Result{}})
	if legacy[17] != eventText("unknown") {
		t.Fatal("legacy record was assigned the current rules retroactively")
	}
}
