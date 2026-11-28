package probe

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/taskcatalog"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func taskPacketForTest(t *testing.T, command uint16, uin uint32, tail ...uint16) []byte {
	t.Helper()
	payload := make([]byte, 8+len(tail)*2)
	binary.BigEndian.PutUint32(payload[:4], uin)
	binary.BigEndian.PutUint32(payload[4:8], 1234)
	for index, value := range tail {
		binary.BigEndian.PutUint16(payload[8+index*2:], value)
	}
	return testLocalRoutedPacketWithPayload(t, command, 1, 0xffff, 1, uin, payload)
}

func TestTaskQueryAcceptProgressAndClaim(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1_000_001
	profile := game.DefaultPlayerProfile()
	if err = store.CreateAccount(context.Background(), uin, profile, "test-password"); err != nil {
		t.Fatal(err)
	}
	definition := taskcatalog.Definition{ID: 2, Name: "爱的体验"}
	definition.Postconditions = []taskcatalog.Condition{{Kind: 1, ID: "-1", Value: "5", Maps: "311"}}
	definition.Awards.Entries = []taskcatalog.Award{{Kind: 2, ID: "1", Value: "100"}}
	location, _ := time.LoadLocation("Asia/Shanghai")
	day := time.Now().In(location).Day()
	catalog := &taskcatalog.Catalog{
		Definitions: map[int]taskcatalog.Definition{2: definition},
		Schedule:    taskcatalog.Schedule{Days: []taskcatalog.Day{{ID: day, Tasks: "2"}}},
	}
	server := &Server{playerStore: store, taskCatalog: catalog, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, Profile: profile, connectionID: "task-test"}

	query := server.handleTaskMessage(session, "task-test", taskPacketForTest(t, game.TaskInfoCommand, uin))
	if !query.handled || len(query.response) == 0 {
		t.Fatalf("query=%+v", query)
	}
	inspection, err := game.InspectLocalPacket(query.response)
	if err != nil || len(inspection.Payload) < 24 || binary.BigEndian.Uint16(inspection.Payload[22:24]) != persistence.TaskStateAvailable {
		t.Fatalf("query payload=%x err=%v", inspection.Payload, err)
	}

	accept := server.handleTaskMessage(session, "task-test", taskPacketForTest(t, game.TaskActionCommand, uin, 2, 1))
	if !accept.handled || len(accept.response) == 0 {
		t.Fatalf("accept=%+v", accept)
	}
	for range 5 {
		server.advanceTasksAfterMatch(uin, 311, 1, game.GameResultLoss, session.Profile, "task-test")
	}
	record, err := store.Task(context.Background(), uin, time.Now().In(location).Format("2006-01-02"), 2)
	if err != nil || record.State != persistence.TaskStateCompleted || record.Progress[0] != 5 {
		t.Fatalf("record=%+v err=%v", record, err)
	}
	claim := server.handleTaskMessage(session, "task-test", taskPacketForTest(t, game.TaskActionCommand, uin, 2, 2))
	if !claim.handled || len(claim.response) == 0 || session.Profile.GameInfo.Point != 100 {
		t.Fatalf("claim=%+v profile=%+v", claim, session.Profile)
	}
}

func TestTaskDuplicatePetCardClaimKeepsCardAndPushesUnchangedMoney(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = uint32(1_000_001)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 0
	if _, err := store.LoadOrCreate(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GrantPet(ctx, uin, 25057, "独角兽"); err != nil {
		t.Fatal(err)
	}
	definition := taskcatalog.Definition{ID: 2, Name: "宠物卡奖励"}
	definition.Awards.Entries = []taskcatalog.Award{{Kind: 1, ID: "28057", Value: "1"}}
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	captureWriter, err := capture.Open(filepath.Join(t.TempDir(), "task-capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer captureWriter.Close()
	server := &Server{playerStore: store, taskCatalog: &taskcatalog.Catalog{
		Definitions: map[int]taskcatalog.Definition{2: definition},
	}, logWriter: io.Discard, capture: captureWriter}
	session := &connectionSession{UIN: uin, Profile: profile, connection: serverSide, connectionID: "task-pet-card"}
	request := taskPacketForTest(t, game.TaskActionCommand, uin, 2, 2)
	session.notePacket(request)
	location, _ := time.LoadLocation("Asia/Shanghai")
	dayKey := time.Now().In(location).Format("2006-01-02")
	if _, err := store.EnsureDailyTasks(ctx, uin, dayKey, []persistence.TaskSeed{{TaskID: 2}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateDailyTasks(ctx, uin, dayKey, func(rows []persistence.TaskRecord) error {
		for index := range rows {
			if rows[index].TaskID == 2 {
				rows[index].State = persistence.TaskStateCompleted
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	result := server.handleTaskAction(session, session.connectionID, request)
	if !result.handled || len(result.response) == 0 || result.postResponse == nil || session.Profile.GameInfo.Money != 0 {
		t.Fatalf("task claim response=%+v committed money=%d", result, session.Profile.GameInfo.Money)
	}
	if item, found, err := store.InventoryItem(ctx, uin, 28057); err != nil || !found || item.NumOfItem != 1 {
		t.Fatalf("task card missing from inventory: item=%+v found=%t err=%v", item, found, err)
	}
	packets := readChatPackets(clientSide, 1)
	done := make(chan struct{})
	go func() { result.postResponse(); close(done) }()
	first := <-packets
	if first.err != nil {
		t.Fatalf("read task claim inventory refresh: %v", first.err)
	}
	inventory, err := game.InspectLocalPacket(first.packet)
	if err != nil || inventory.Command != game.PlayerItemAddNotifyCommand {
		t.Fatalf("task inventory notification command=0x%04X err=%v", inventory.Command, err)
	}
	parsedInventory, err := game.ParsePlayerItemAddNotification(inventory.Payload)
	if err != nil || len(parsedInventory.Items) != 1 || parsedInventory.Items[0].ItemID != 28057 || parsedInventory.Items[0].NumOfItem != 1 {
		t.Fatalf("task inventory notification=%+v err=%v", parsedInventory, err)
	}
	<-done
}
