package persistence

import (
    "context"
    "fmt"
    "time"
)

// Explicit authenticated login timestamps, not profile.updated_utc or account
// registration dates. An equipment edit must never count as activity.
const playerLoginActivitySchema = `CREATE TABLE IF NOT EXISTS player_login_activity (
    uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
    last_login_unix INTEGER NOT NULL CHECK(last_login_unix >= 0)
)`

// MarkSuccessfulLogin is called only after the password challenge, account
// admission, character validation and room-section lobby admission succeed.
// Clock regressions cannot move a previously active account backwards.
func (store *PlayerStore) MarkSuccessfulLogin(ctx context.Context, uin uint32, at time.Time) error {
    if store == nil || store.db == nil || uin == 0 || at.Unix() < 0 {
        return fmt.Errorf("invalid successful-login activity record")
    }
    result, err := store.db.ExecContext(ctx, `INSERT INTO player_login_activity(uin, last_login_unix)
        SELECT uin, ? FROM local_players WHERE uin = ?
        ON CONFLICT(uin) DO UPDATE SET last_login_unix =
        MAX(player_login_activity.last_login_unix, excluded.last_login_unix)`,
        at.UTC().Unix(), uin)
    if err != nil { return fmt.Errorf("record successful login: %w", err) }
    changed, err := result.RowsAffected()
    if err != nil { return err }
    if changed != 1 { return fmt.Errorf("record successful login: account %d is absent", uin) }
    return nil
}

// ListLoggedInSince returns a stable account snapshot. It includes players
// currently offline and does not mistake GM edits / inventory changes for a
// login. It intentionally does not invent historical logins prior to deployment.
func (store *PlayerStore) ListLoggedInSince(ctx context.Context, since time.Time) ([]uint32,error) {
    if store == nil || store.db == nil { return nil, fmt.Errorf("player store unavailable") }
    rows,err := store.db.QueryContext(ctx, `SELECT a.uin FROM player_login_activity a
        INNER JOIN local_players p ON p.uin=a.uin
        WHERE a.last_login_unix >= ? ORDER BY a.uin`, since.UTC().Unix())
    if err!=nil{return nil,err}
    defer rows.Close()
    result:=make([]uint32,0)
    for rows.Next(){
        var uin uint32
        if err:=rows.Scan(&uin);err!=nil{return nil,err}
        result=append(result,uin)
    }
    return result, rows.Err()
}
