package probe

import (
	"io"
	"net"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
)

func TestSettlementCommittedMoneyChangeNotifiesOnlinePlayer(t *testing.T) {
	for _, category := range []string{"competitive", "adventure"} {
		t.Run(category, func(t *testing.T) {
			const uin = uint32(1_000_001)
			captureWriter, err := capture.Open(filepath.Join(t.TempDir(), "money.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer captureWriter.Close()
			serverSide, clientSide := net.Pipe()
			defer serverSide.Close()
			defer clientSide.Close()
			server := &Server{capture: captureWriter, logWriter: io.Discard}
			session := &connectionSession{UIN: uin, connection: serverSide, connectionID: "pet-card-money"}
			session.notePacket(taskPacketForTest(t, game.TaskActionCommand, uin, 2, 2))
			packet := readChatPacket(clientSide)
			done := make(chan struct{})
			go func() {
				// Send the absolute committed balance after a money change.
				server.writeSettlementMoneyNotification(session, 0, 50_000, 1, 42, category)
				close(done)
			}()
			got := <-packet
			if got.err != nil {
				t.Fatal(got.err)
			}
			inspection, err := game.InspectLocalPacket(got.packet)
			if err != nil || inspection.Command != game.GameMoneyNotifyCommand {
				t.Fatalf("money notification command=0x%04X err=%v", inspection.Command, err)
			}
			notice, err := game.ParseGameMoneyNotification(inspection.Payload)
			if err != nil || notice.Money != 50_000 || notice.UIN != uin {
				t.Fatalf("money notification=%+v err=%v", notice, err)
			}
			<-done
		})
	}
}
