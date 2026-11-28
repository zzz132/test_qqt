package probe

import (
    "testing"

    "qqtang/internal/game/itemcatalog"
    "qqtang/internal/game/itemeffect"
    "qqtang/internal/protocol/game"
)

func TestWornEquipmentGroupCapsAtTwentyPercent(t *testing.T) {
    entries:=[]itemcatalog.Entry{
        {ID:52001,RegistryCategory:"bg",Name:"test background A",Description:"所获积分增加15%，所获勇气增加15%。"},
        {ID:52002,RegistryCategory:"bg",Name:"test background B",Description:"所获积分增加20%，所获勇气增加20%。"},
        {ID:52003,RegistryCategory:"bomb",Name:"test bubble",Description:"所获积分增加5%，所获勇气增加5%。"},
    }
    server:=&Server{itemEffectCatalog:itemeffect.NewCatalog(itemeffect.Discover(entries))}
    worn:=func(id uint16)game.ItemInfo{
        item:=game.NewPermanentItemInfo(id,1)
        item.ItemStatus=game.ItemStatusActive
        item.ItemRoleID=7
        return item
    }
    p:=game.DefaultPlayerProfile()
    for _,tc:=range []struct{name string;ids []uint16;want uint32}{
       {"basic only",[]uint16{52001},15},
       {"full only",[]uint16{52002},20},
       {"basic plus bubble",[]uint16{52001,52003},20},
       {"full plus bubble",[]uint16{52002,52003},20},
       {"both backgrounds + bubble",[]uint16{52001,52002,52003},20},
    }{
       t.Run(tc.name,func(t *testing.T){
         p.Inventory=nil
         for _,id:=range tc.ids{p.Inventory=append(p.Inventory,worn(id))}
         for _,target:=range []struct{kind itemeffect.Kind;trigger itemeffect.Trigger}{
             {itemeffect.KindPointsPercent,itemeffect.TriggerCompetitiveSettlement},
             {itemeffect.KindCouragePercent,itemeffect.TriggerAdventureSettlement},
         }{
           if got:=server.equipmentRewardPercent(p,7,target.kind,target.trigger);got!=tc.want{
              t.Fatalf("kind=%s got %d want %d",target.kind,got,tc.want)
           }
         }
       })
    }
    p.Inventory=[]game.ItemInfo{worn(52002)}
    p.Inventory[0].ItemRoleID=8
    if got:=server.equipmentRewardPercent(p,7,itemeffect.KindCouragePercent,itemeffect.TriggerAdventureSettlement);got!=0 {
       t.Fatalf("other role got %d",got)
    }
}
