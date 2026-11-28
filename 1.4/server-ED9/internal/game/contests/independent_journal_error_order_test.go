package contests

import (
    "errors"
    "strings"
    "testing"
)

func TestIndependentJournalRunFirstFailureCannotBeReplacedByLaterStageIO(t *testing.T) {
    later:=errors.New("later-real-stage-write-error")
    options,actual:=nativeFaultOptions(t,func(file *nativeFaultFile){file.blockAt=2;file.failAt=2;file.writeError=later;file.entered=make(chan struct{});file.release=make(chan struct{})})
    options.QueueDepth=8
    root:=t.TempDir()
    run,err:=NewNativeDataRun(root,nativeTestRunID,options)
    if err!=nil {t.Fatal(err)}
    init:=nativeTestInit()
    if _,err=run.BeginPublishedStage(t.Context(),init);err!=nil {t.Fatal(err)}
    file:=*actual
    nativeAwait(t,file.entered)
    const earliest="earliest-upstream-observation-gap"
    run.MarkIncomplete(earliest)
    close(file.release)
    stage,err:=run.SealStage(t.Context(),init.Key,NativeDataTerminal{Outcome:"disconnect"})
    if !errors.Is(err,later)||!strings.Contains(stage.FirstError,later.Error()) {t.Fatalf("stage setup %+v %v",stage,err)}
    report,err:=run.SealRun(t.Context(),"disconnect",1)
    actualReport,readErr:=ReadNativeDataRun(root,nativeTestRunID)
    if err==nil||err.Error()!=earliest||readErr!=nil {t.Fatalf("run setup err=%v read=%v",err,readErr)}
    if report.FirstError!=earliest||actualReport.FirstError!=earliest {
        t.Fatalf("earliest run error was lost: CloseErr=%v returnedFirst=%q persistedFirst=%q persistedLater=%v",err,report.FirstError,actualReport.FirstError,actualReport.LaterErrors)
    }
}
