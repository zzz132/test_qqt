package persistence

import "database/sql"

// DiagnosticDBStats returns process-wide pool counters, never account data.
func (store *PlayerStore) DiagnosticDBStats() sql.DBStats {
	if store == nil || store.db == nil {
		return sql.DBStats{}
	}
	return store.db.Stats()
}
