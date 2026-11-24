package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"labpass/internal/lac"
)

type measurement struct {
	Operation                  string
	Cipher                     string
	Bytes, Overhead            int
	Milliseconds, MiBPerSecond float64
}
type benchResult struct {
	Samples int
	Rows    []measurement
}

func benchSizes(mode string) ([]int, int) {
	if mode == "quick" {
		return []int{1024, 100 * 1024, 1 << 20}, 3
	}
	return []int{1024, 100 * 1024, 1 << 20, 10 << 20, 50 << 20, 100 << 20}, 10
}
func measure(samples int, op func() error) (float64, error) {
	if err := op(); err != nil {
		return 0, err
	} // warm-up, excluded from median
	times := make([]float64, samples)
	for i := range times {
		start := time.Now()
		if err := op(); err != nil {
			return 0, err
		}
		times[i] = float64(time.Since(start).Nanoseconds()) / 1e6
	}
	slices.Sort(times)
	mid := len(times) / 2
	if len(times)%2 != 0 {
		return times[mid], nil
	}
	return (times[mid-1] + times[mid]) / 2, nil
}
func benchmark(mode string, progress func(int) error) (benchResult, error) {
	sizes, n := benchSizes(mode)
	result := benchResult{Samples: n}
	total := 3 + len(sizes)*9
	add := func(op, name string, size, extra int, fn func() error) error {
		ms, err := measure(n, fn)
		if err != nil {
			return err
		}
		row := measurement{Operation: op, Cipher: name, Bytes: size, Overhead: extra, Milliseconds: ms}
		if size > 0 && ms > 0 {
			row.MiBPerSecond = float64(size) / (1 << 20) / (ms / 1000)
		}
		result.Rows = append(result.Rows, row)
		return progress(len(result.Rows) * 100 / total)
	}
	salt := lac.Random(16)
	_, kek := lac.Derive("labpass-benchmark", salt)
	secret := lac.Random(32)
	ctx := lac.Context{User: "benchmark", Item: "synthetic", Cipher: "aes-gcm"}
	wrapped, err := lac.Wrap(kek, secret, ctx)
	if err != nil {
		return result, err
	}
	for _, v := range []struct {
		name string
		fn   func() error
	}{
		{"derive_keys", func() error { lac.Derive("labpass-benchmark", salt); return nil }},
		{"wrap_secret", func() error { _, err := lac.Wrap(kek, secret, ctx); return err }},
		{"unwrap_secret", func() error { _, err := lac.Unwrap(kek, wrapped, ctx); return err }},
	} {
		if err = add(v.name, "", 0, 0, v.fn); err != nil {
			return result, err
		}
	}
	for _, size := range sizes {
		plain := lac.Random(size)
		for _, name := range []string{"aes-gcm", "des-cbc", "rc4", "aes-cbc"} {
			c := lac.Context{User: "benchmark", Item: "synthetic", Cipher: name}
			blob, err := lac.Encrypt(plain, secret, c)
			if err != nil {
				return result, err
			}
			extra := len(blob) - size
			recovered, err := lac.Decrypt(blob, secret, c)
			if err != nil || !bytes.Equal(plain, recovered) {
				return result, errors.New("uji integritas benchmark gagal")
			}
			if err = add("encrypt", name, size, extra, func() error {
				// A new secret per encryption also keeps the per-item GCM nonce domain fresh.
				_, err := lac.Encrypt(plain, lac.Random(32), c)
				return err
			}); err != nil {
				return result, err
			}
			if err = add("decrypt", name, size, extra, func() error { _, err := lac.Decrypt(blob, secret, c); return err }); err != nil {
				return result, err
			}
		}
		if err = add("upload_x3", "", size, 0, func() error {
			for _, name := range lac.AppCiphers {
				_, _, err := seal(kek, plain, lac.Context{User: "benchmark", Item: "synthetic", Cipher: name})
				if err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return result, err
		}
	}
	return result, nil
}
func (s *server) runBenchmark(w http.ResponseWriter, r *http.Request, _ identity) error {
	mode := field(r, "mode")
	if mode != "quick" && mode != "full" {
		return bad("Pilih mode Cepat atau Lengkap.")
	}
	var run int64
	err := s.transaction(func(tx *sql.Tx) error {
		if _, err := tx.Exec(expireJobs); err != nil {
			return err
		}
		res, err := tx.Exec("INSERT OR IGNORE INTO benchmark_runs(mode,started,state) VALUES(?,?,'running')", mode, time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return problem{409, "Benchmark sedang berjalan."}
		}
		run, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return err
	}
	go s.finishBenchmark(mode, run)
	return redirect(w, r, "/analytics")
}

// A shared SQLite lease also covers two HTTP listeners using the same data directory.
// A crashed job becomes retryable after one minute.
const expireJobs = "UPDATE benchmark_runs SET state='interrupted',finished=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE state='running' AND heartbeat<unixepoch()-60"

func (s *server) finishBenchmark(mode string, run int64) {
	done := make(chan struct{})
	defer close(done)
	go func() {
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				_, _ = s.db.Exec("UPDATE benchmark_runs SET heartbeat=unixepoch() WHERE id=? AND state='running'", run)
			}
		}
	}()
	result, err := benchmark(mode, func(p int) error {
		r, err := s.db.Exec("UPDATE benchmark_runs SET progress=?,heartbeat=unixepoch() WHERE id=? AND state='running'", p, run)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err == nil && n == 0 {
			return errors.New("benchmark terhenti")
		}
		return err
	})
	state := "done"
	var output []byte
	if err == nil {
		output, err = json.Marshal(result)
	}
	if err != nil {
		state = "failed"
	}
	_, err = s.db.Exec("UPDATE benchmark_runs SET state=?,finished=?,result=? WHERE id=? AND state='running'", state, time.Now().UTC().Format(time.RFC3339), string(output), run)
	if err != nil {
		fmt.Printf("Gagal menyimpan hasil benchmark: %v\n", err)
	}
}
