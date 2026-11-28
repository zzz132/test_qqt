package match

import ("testing"; "reflect")

func activityFinalLootFixture(t *testing.T) *AdventureBattle {
    t.Helper()
    b,err:=NewAdventureBattleWithStage(155,1606,43,1,1,[]AdventureParticipant{
        {UIN:1000001,PlayerID:1,TeamID:1},
        {UIN:1000002,PlayerID:2,TeamID:1},
    })
    if err!=nil {t.Fatal(err)}
    if _,err=b.RecordNPCDeath(42);err!=nil {t.Fatal(err)}
    if _,err=b.RecordDeath(2);err!=nil {t.Fatal(err)}
    if _,err=b.BeginFinalStageVictory();err!=nil {t.Fatal(err)}
    if b.CanCollectActivity(2,1000002){t.Fatal("dead recipient got material")}
    if !b.CanCollectActivity(1,1000001){t.Fatal("living recipient lost material")}
    return b
}

func TestAdventureFinalLootRevivalRestoresEventItemPickupWithoutChangingVictory(t *testing.T) {
    b:=activityFinalLootFixture(t)
    before:=append([]AdventureFinalPlayerResult(nil),b.finalVictoryPlayers...)
    if revived,err:=b.RecordPlayerRelive(2);err!=nil || !revived {
        t.Fatalf("native post-clear relive %t %v",revived,err)
    }
    if !b.CanCollectActivity(2,1000002){t.Fatal("relived present teammate still cannot take bird material")}
    if b.CanCollectActivity(2,1000001)||b.CanCollectActivity(55,1000002){t.Fatal("wrong account became collector")}
    if again,err:=b.RecordPlayerRelive(2);err!=nil || again {t.Fatalf("duplicate relive awarded transition %t %v",again,err)}
    after:=append([]AdventureFinalPlayerResult(nil),b.finalVictoryPlayers...)
    if !reflect.DeepEqual(before,after) {t.Fatal("final winners modified")}
    if _,err:=b.FinalizePendingVictory();err!=nil {t.Fatal(err)}
    if b.CanCollectActivity(2,1000002){t.Fatal("post-commit pickup eligible")}
    if _,err:=b.RecordPlayerRelive(2);err==nil{t.Fatal("revival accepted after final settlement")}
}

func TestAdventureFinalLootMedicalRescueDoesNotInventLateScore(t *testing.T) {
    b:=activityFinalLootFixture(t)
    before,err:=b.PlayerStatistics(1);if err!=nil{t.Fatal(err)}
    revived,err:=b.RecordPlayerSaved(1,2,1000)
    if err!=nil||!revived{t.Fatalf("final loot medical revive %t %v",revived,err)}
    if !b.CanCollectActivity(2,1000002){t.Fatal("post-clear medical player cannot collect")}
    after,err:=b.PlayerStatistics(1);if err!=nil{t.Fatal(err)}
    if after.RescueScore!=before.RescueScore || after.RescueCount!=before.RescueCount {t.Fatal("final loot rescue retroactively changed locked score")}
}
