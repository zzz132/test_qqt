package room

import "testing"

func TestAdventureDefaultMapFourSeatsAndCannotReopen(t *testing.T) {
    state, err := New(71, Member{PlayerID: 1, TeamID: 1, SeatID: 1}, MatchSettings{GameType: GameTypeAdventure, Map: RandomMapSelection()})
    if err != nil { t.Fatal(err) }
    s := state.Snapshot()
    if s.Settings.Map.Kind != MapSelectionFixed || s.Settings.Map.MapID != DefaultAdventureMapID ||
        s.Settings.SelectedMapType != 21 || s.Capacity() != 4 {
        t.Fatalf("adventure initial map/seats: %+v",s)
    }
    for i:=byte(5);i<=8;i++ {
        if !s.LockedSeats[i-1] { t.Fatalf("seat %d not locked",i) }
        if _,err:=state.SetSeatLocked(1,i,false);err==nil {t.Fatalf("seat %d reopened",i)}
        if _,err:=state.SetSeatLocked(1,i,true);err!=nil {t.Fatalf("repeated lock %d: %v",i,err)}
        if _,err:=state.Join(Member{PlayerID:uint16(100+i),TeamID:1,SeatID:i});err==nil {t.Fatalf("seat %d joined",i)}
    }
    for i:=byte(2);i<=4;i++ {
        if _,err:=state.Join(Member{PlayerID:uint16(i),TeamID:1,SeatID:i});err!=nil {t.Fatal(err)}
    }
    if _,err:=state.Join(Member{PlayerID:8,TeamID:1});err==nil { t.Fatal("5th adventure member accepted") }
}

func TestCompetitiveRetainsEightSeatsAndExplicitAdventureMap(t *testing.T) {
    cmp,err:=New(73,Member{PlayerID:1,TeamID:1},MatchSettings{GameType:GameTypeCompetitiveItem, Map:RandomMapSelection()})
    if err!=nil {t.Fatal(err)}
    if cmp.Snapshot().Capacity()!=8 {t.Fatal("competitive capacity changed")}
    if _,err=cmp.Join(Member{PlayerID:5,TeamID:1,SeatID:5});err!=nil {t.Fatal(err)}
    if _,err=cmp.UpdateMatchSettings(1,MatchSettings{GameType:GameTypeAdventure, Map:FixedMapSelection(1623)});err==nil {
        t.Fatal("mode switch accepted occupied 5th seat")
    }
    adv,err:=New(74,Member{PlayerID:1,TeamID:1},MatchSettings{GameType:GameTypeAdventure,Map:FixedMapSelection(1623)})
    if err!=nil {t.Fatal(err)}
    if adv.Snapshot().Settings.Map.MapID!=1623 {t.Fatal("explicit chosen adventure map overwritten")}
}
