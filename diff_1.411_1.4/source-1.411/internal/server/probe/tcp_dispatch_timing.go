package probe

import (
	"fmt"
	"strings"
	"time"

	"qqtang/internal/protocol/game"
)

// ReadCompletedUTC is the application Read that completed this frame, not its
// arrival at the network card. Coalesced frames share that timestamp, exposing
// time spent handling an earlier frame from the same Read.
type tcpDispatchTimingReport struct {
	Operation        string    `json:"operation"`
	ReadCompletedUTC time.Time `json:"read_completed_utc"`
	ReadToHandleMS   float64   `json:"read_to_handle_ms"`
	PreDispatchMS    float64   `json:"pre_dispatch_ms"`
	// Includes roomSignupSnapshot in the actor wrapper, not only mailbox wait.
	ExecutorQueueAndSetupMS float64 `json:"executor_queue_and_setup_ms"`
	SessionWaitMS           float64 `json:"session_wait_ms"`
	SessionHeldMS           float64 `json:"session_held_ms"`
	HandlerMS               float64 `json:"handler_ms"`
	PostResponseMS          float64 `json:"post_response_ms"`
	HandleTotalMS           float64 `json:"handle_total_ms"`
}

type tcpDispatchTimingSample struct {
	readCompleted, started time.Time
	executorRequested      time.Time
	executorEntered        time.Time
	sessionAcquired        time.Time
	sessionReleased        time.Time
	handlerStarted         time.Time
	handlerCompleted       time.Time
	postResponseDuration   time.Duration
	operation              string
	command                uint16
	roomID                 uint16
	firstBit               uint32
}

func (sample *tcpDispatchTimingSample) noteCommand(command uint16) {
	sample.command = command
	switch command {
	case game.LoginCommand:
		sample.operation, sample.firstBit = "login", 128
	case game.RoomListCommand:
		sample.operation, sample.firstBit = "room_list", 256
	case game.PlayerListCommand:
		sample.operation, sample.firstBit = "player_list", 512
	default:
		sample.operation = "other"
	}
}

func (sample *tcpDispatchTimingSample) noteResult(result string) {
	switch {
	case result == "qqt_login_success":
		sample.noteCommand(game.LoginCommand)
	case strings.HasPrefix(result, "qqt_room_list_"):
		sample.noteCommand(game.RoomListCommand)
	case strings.HasPrefix(result, "qqt_player_list_"):
		sample.noteCommand(game.PlayerListCommand)
	}
}

func dispatchDurationMS(start, end time.Time) float64 {
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return 0
	}
	return float64(end.Sub(start)) / float64(time.Millisecond)
}

func (sample *tcpDispatchTimingSample) finish(server *Server, session *connectionSession, id string, data []byte) {
	finished := time.Now()
	if server.logWriter == nil || session == nil {
		return
	}
	slow := finished.Sub(sample.started) >= 250*time.Millisecond || sample.started.Sub(sample.readCompleted) >= 250*time.Millisecond
	if !slow && sample.firstBit == 0 {
		return
	}
	// Successful lobby results already identify their command. Only an otherwise
	// unclassified slow request needs decoding, never every auxiliary packet.
	if sample.operation == "" {
		inspection, err := game.InspectLocalPacket(data)
		if err != nil {
			return // No auth, spectator ticket, or undecoded payload is logged.
		}
		sample.noteCommand(inspection.Command)
	}
	first := sample.firstBit != 0 && session.lobbyDiagnosticBits.Or(sample.firstBit)&sample.firstBit == 0
	if !first && !slow {
		return
	}
	report := &tcpDispatchTimingReport{
		Operation: sample.operation, ReadCompletedUTC: sample.readCompleted.UTC(),
		ReadToHandleMS:          dispatchDurationMS(sample.readCompleted, sample.started),
		PreDispatchMS:           dispatchDurationMS(sample.started, sample.executorRequested),
		ExecutorQueueAndSetupMS: dispatchDurationMS(sample.executorRequested, sample.executorEntered),
		SessionWaitMS:           dispatchDurationMS(sample.executorEntered, sample.sessionAcquired),
		SessionHeldMS:           dispatchDurationMS(sample.sessionAcquired, sample.sessionReleased),
		HandlerMS:               dispatchDurationMS(sample.handlerStarted, sample.handlerCompleted),
		PostResponseMS:          float64(sample.postResponseDuration) / float64(time.Millisecond),
		HandleTotalMS:           dispatchDurationMS(sample.started, finished),
	}
	event := logEvent{Level: "info", Event: "tcp_dispatch_timing", ConnectionID: id,
		MessageID: fmt.Sprintf("0x%04X", sample.command), TCPDispatchTiming: report}
	if sample.roomID != 0 {
		event.RoomID = fmt.Sprint(sample.roomID)
	}
	server.log(event)
}
