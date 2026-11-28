package contests

import (
    "bytes"
    "context"
    "errors"
    "os"
    "path/filepath"
    "runtime"
    "strings"
    "testing"
    "time"

    "qqtang/internal/game/qbv"
)

func TestIndependentJournalExistingDataArtifactMustNotBeOverwritten(t *testing.T) {
    root,stage:=nativeTestStage(t,NativeDataOptions{QueueDepth:16})
    target:=filepath.Join(root,"native-data",nativeTestRunID,nativeDataStageName(stage.init.Key)+".ndj")
    original:=[]byte("EXISTING_IMMUTABLE_DATA_ARTIFACT")
    if err:=os.WriteFile(target,original,0600);err!=nil {t.Fatal(err)}
    report,err:=stage.SealStage(t.Context(),NativeDataTerminal{Outcome:"forensic-new-attempt"})
    got,readErr:=os.ReadFile(target)
    if readErr!=nil||!bytes.Equal(got,original) {t.Fatalf("existing data artifact overwritten: got %d bytes; seal JournalComplete=%t err=%v read=%v",len(got),report.JournalComplete,err,readErr)}
    if err==nil||report.JournalComplete||report.NativeDataComplete {t.Fatalf("collision was not rejected %+v %v",report,err)}
}

func TestIndependentJournalExistingAcceptedTailMustNotBeOverwritten(t *testing.T) {
    first:=errors.New("independent partial-main failure")
    options,actual:=nativeFaultOptions(t,func(file *nativeFaultFile){file.blockAt=3;file.failAt=3;file.short=true;file.writeError=first;file.entered=make(chan struct{});file.release=make(chan struct{})})
    options.QueueDepth=8
    root,stage:=nativeTestStage(t,options)
    file:=*actual
    if err:=stage.Flush(t.Context());err!=nil {t.Fatal(err)}
    if err:=stage.AppendAcceptedWire(nativeTestWire(1));err!=nil {t.Fatal(err)}
    nativeAwait(t,file.entered)
    if err:=stage.AppendAcceptedWire(nativeTestWire(2));err!=nil {t.Fatal(err)}
    target:=filepath.Join(root,"native-data",nativeTestRunID,nativeDataStageName(stage.init.Key)+".tail.ndj")
    original:=[]byte("EXISTING_IMMUTABLE_ACCEPTED_TAIL")
    if err:=os.WriteFile(target,original,0600);err!=nil {t.Fatal(err)}
    close(file.release)
    report,sealErr:=stage.SealStage(t.Context(),NativeDataTerminal{Outcome:"partial-main"})
    got,readErr:=os.ReadFile(target)
    if readErr!=nil||!bytes.Equal(got,original) {t.Fatalf("existing accepted-tail artifact overwritten: got %d bytes; Pending=%d Tail=%d err=%v read=%v",len(got),report.PendingRecords,report.TailRecords,sealErr,readErr)}
    pending,err:=stage.UnpersistedRecords()
    if err!=nil||len(pending)==0||report.PendingRecords==0 {t.Fatalf("collision erased owned recovery input pending=%d report=%+v err=%v",len(pending),report,err)}
}

func TestIndependentJournalInitAndTailFailureRetainsRecoverableInput(t *testing.T) {
    root:=t.TempDir()
    dir:=filepath.Join(root,"native-data",nativeTestRunID)
    if err:=os.MkdirAll(dir,0700);err!=nil {t.Fatal(err)}
    init:=nativeTestInit()
    init.GameBeginWire=[]byte("EXACT_OBSERVED_INITIALIZATION_NOT_RECONSTRUCTIBLE_FROM_A_REPORT")
    tailTarget:=filepath.Join(dir,nativeDataStageName(init.Key)+".tail.ndj.part")
    blocker:=[]byte("pre-existing tail partial must survive")
    if err:=os.WriteFile(tailTarget,blocker,0600);err!=nil {t.Fatal(err)}
    cause:=errors.New("independent magic write failure")
    options,_:=nativeFaultOptions(t,func(file *nativeFaultFile){file.failAt=1;file.writeError=cause})
    stage,err:=NewNativeDataStage(root,nativeTestRunID,init,options)
    if !errors.Is(err,cause) {t.Fatalf("primary error changed: %v",err)}
    if stage==nil {t.Fatal("main initialization and tail both failed; constructor returned nil so PendingRecords and exact owned init cannot be recovered via UnpersistedRecords")}
    pending,recoveryErr:=stage.UnpersistedRecords()
    if recoveryErr!=nil||len(pending)==0||pending[0].Lane!="stage-init" {t.Fatalf("no recoverable owned init %d %v",len(pending),recoveryErr)}
    got,_:=os.ReadFile(tailTarget)
    if !bytes.Equal(got,blocker) {t.Fatal("old failed partial clobbered")}
}

func TestIndependentJournalLossWhileManifestPublishesCannotRemainComplete(t *testing.T) {
    // Real filesystem observation, no production instrumentation or changed
    // syscall return. The large legal run outcome widens actual Write/Sync.
    // The verifier below is deliberately synthetic, never native proof.
    root:=t.TempDir()
    options:=NativeDataOptions{QueueDepth:64,VerifyNative:func(context.Context,NativeDataStageReport,NativeDataStageInit,qbv.Recording)error{return nil}}
    run,err:=NewNativeDataRun(root,nativeTestRunID,options)
    if err!=nil {t.Fatal(err)}
    init:=nativeTestInit();init.SourceInventoryWitness=[]byte("synthetic independent inventory")
    stage,err:=run.BeginPublishedStage(t.Context(),init)
    if err!=nil {t.Fatal(err)}
    nativeAppendRecording(t,stage,nativeSyntheticRecording(),nil)
    if report,err:=run.SealStage(t.Context(),init.Key,NativeDataTerminal{Outcome:"synthetic"});err!=nil||!report.NativeDataComplete {t.Fatalf("unit state setup %+v %v",report,err)}
    marked:=make(chan bool,1)
    tmp:=filepath.Join(root,"native-data",nativeTestRunID,"run.seal.json.tmp")
    go func(){
        deadline:=time.Now().Add(5*time.Second)
        for time.Now().Before(deadline) {
            if _,err:=os.Stat(tmp);err==nil {
                select {case <-run.closeDone:marked<-false;return;default:}
                run.MarkIncomplete("independent_gap_during_actual_manifest_write")
                select {case <-run.closeDone:marked<-false;default:marked<-true}
                return
            }
            runtime.Gosched()
        }
        marked<-false
    }()
    report,sealErr:=run.SealRun(t.Context(),strings.Repeat("x",1500000),1)
    if !<-marked {t.Skip("actual filesystem publication completed before independent observer; no race conclusion")}
    actual,readErr:=ReadNativeDataRun(root,nativeTestRunID)
    if report.NativeDataComplete||report.FirstError==""||sealErr==nil||readErr==nil&&actual.NativeDataComplete {
        t.Fatalf("gap was recorded before seal completed yet manifest remains complete: returnedComplete=%t first=%q error=%v readComplete=%t readErr=%v",report.NativeDataComplete,report.FirstError,sealErr,actual.NativeDataComplete,readErr)
    }
}
