package persistence

import("encoding/json";"testing")

// Baseline-capable test: no C05-only struct field is referenced. This catches
// the old metadata-only duplicate ACK independently from new scope helpers.
func TestIntegrity15MonitorRegressionCorruptProofAction(t *testing.T){
	store,old:=integrity15Store(t);r:=observationRequest(old);r.Readings[0].Actual^=1
	first,e:=store.RecordIntegrity15Observation(t.Context(),r);if e!=nil||!first.Created{t.Fatal(first,e)}
	rows,e:=store.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=1{t.Fatal(rows,e)}
	var proof Integrity15ObservationAudit;if e=json.Unmarshal(rows[0].Evidence,&proof);e!=nil{t.Fatal(e)}
	proof.Action="ban_matching_account";raw,e:=json.Marshal(proof);if e!=nil{t.Fatal(e)}
	if _,e=store.db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`,string(raw),first.EventID);e!=nil{t.Fatal(e)}
	if repeat,e:=store.RecordIntegrity15Observation(t.Context(),r);e==nil||repeat.EventID!=""||repeat.Created{t.Fatal("metadata-only duplicate accepted contradictory proof action",repeat,e)}
}
