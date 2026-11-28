package probe

import (
 "testing"
 "time"

 "qqtang/internal/game/contests"
)

func TestContestTierEditUnblocksOnceFinalizationHasStarted(t *testing.T) {
 const uin uint32=1000001
 run:=&contestRuntime{uin:uin,kind:contests.LowTier}
 server:=&Server{contestRuns:map[uint32]*contestRuntime{77:run}}
 if !server.accountContestRunning(uin)||!server.accountContestActive(uin){t.Fatal("active contest not guarded")}
 run.mu.Lock()
 run.finishingAt=time.Now()
 run.finishStatus="quit"
 run.mu.Unlock()
 if server.accountContestRunning(uin){t.Fatal("abandoned contest blocks tier reset during persistence retry")}
 if !server.accountContestActive(uin){t.Fatal("archive pending guard was removed")}
 run.mu.Lock();run.finished=true;run.mu.Unlock()
 if server.accountContestActive(uin){t.Fatal("finished contest still active")}
}
