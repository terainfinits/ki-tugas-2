package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

type runInfo struct {
	ID                             int
	Mode, Started, Finished, State string
	Progress                       int
	Result                         *benchResult `json:",omitempty"`
}
type activity struct {
	Files, Measured, OriginalBytes, EncryptedBytes int64
	Sources                                        map[string]int
	Ciphers                                        []cipherStat
}
type cipherStat struct {
	Name          string
	Copies, Bytes int64
	MeanMS        float64
}

func (s *server) activity(user string) (activity, error) {
	a := activity{Sources: map[string]int{}}
	// All aggregates belong to a single SQLite snapshot.
	err := s.transaction(func(tx *sql.Tx) error {
		err := tx.QueryRow("SELECT COUNT(*),COUNT(m.item_id),COALESCE(SUM(m.original_bytes),0) FROM items i LEFT JOIN item_metrics m ON m.item_id=i.id WHERE i.user_id=?", user).Scan(&a.Files, &a.Measured, &a.OriginalBytes)
		if err != nil {
			return err
		}
		rows, err := tx.Query("SELECT COALESCE(m.source,'unknown'),COUNT(*) FROM items i LEFT JOIN item_metrics m ON m.item_id=i.id WHERE i.user_id=? GROUP BY 1", user)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var source string
			var n int
			if err = rows.Scan(&source, &n); err != nil {
				return err
			}
			a.Sources[source] = n
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows, err = tx.Query("SELECT c.cipher,COUNT(*),SUM(m.encrypted_bytes),AVG(m.encrypt_ns)/1000000.0 FROM copy_metrics m JOIN copies c ON m.copy_id=c.id JOIN items i ON i.id=c.item_id WHERE i.user_id=? GROUP BY c.cipher ORDER BY c.cipher", user)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v cipherStat
			if err = rows.Scan(&v.Name, &v.Copies, &v.Bytes, &v.MeanMS); err != nil {
				return err
			}
			a.Ciphers = append(a.Ciphers, v)
			a.EncryptedBytes += v.Bytes
		}
		return rows.Err()
	})
	return a, err
}
func scanRun(row *sql.Row) (*runInfo, error) {
	var run runInfo
	var raw string
	err := row.Scan(&run.ID, &run.Mode, &run.Started, &run.Finished, &run.State, &run.Progress, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if raw != "" {
		if err = json.Unmarshal([]byte(raw), &run.Result); err != nil {
			return nil, err
		}
	}
	return &run, nil
}
func (s *server) analytics(w http.ResponseWriter, r *http.Request, u identity) error {
	return s.render(w, r, "analytics", page{"User": u.User})
}
func (s *server) analyticsData(w http.ResponseWriter, r *http.Request, u identity) error {
	if _, err := s.db.Exec(expireJobs); err != nil {
		return err
	}
	a, err := s.activity(u.User)
	if err != nil {
		return err
	}
	const cols = "SELECT id,mode,started,COALESCE(finished,''),state,progress,"
	run, err := scanRun(s.db.QueryRow(cols + "'' FROM benchmark_runs ORDER BY id DESC LIMIT 1"))
	if err != nil {
		return err
	}
	last, err := scanRun(s.db.QueryRow(cols + "result FROM benchmark_runs WHERE state='done' ORDER BY id DESC LIMIT 1"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(map[string]any{"activity": a, "run": run, "last": last})
}
