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
	Operation                                string
	Cipher                                   string
	Bytes, Overhead                          int
	Milliseconds, MiBPerSecond               float64
	SlowestMiBPerSecond, FastestMiBPerSecond float64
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

// Calibrate a batch before sampling so short operations span several clock ticks.
func measure(samples int, op func() error) ([]float64, error) {
	batch := 1
	timed := func() (time.Duration, error) {
		start := time.Now()
		for i := 0; i < batch; i++ {
			if err := op(); err != nil {
				return 0, err
			}
		}
		return time.Since(start), nil
	}
	for {
		elapsed, err := timed()
		if err != nil {
			return nil, err
		}
		if elapsed >= 5*time.Millisecond {
			break
		}
		batch *= 2
	}
	times := make([]float64, samples)
	for i := 0; i < samples; {
		elapsed, err := timed()
		if err != nil {
			return nil, err
		}
		if elapsed < time.Millisecond {
			batch *= 2
			continue
		}
		times[i] = float64(elapsed.Nanoseconds()) / 1e6 / float64(batch)
		i++
	}
	slices.Sort(times)
	return times, nil
}
func benchmark(mode string, progress func(int) error) (benchResult, error) {
	sizes, n := benchSizes(mode)
	result := benchResult{Samples: n}
	total := len(sizes) * 8
	add := func(op, name string, size, extra int, fn func() error) error {
		times, err := measure(n, fn)
		if err != nil {
			return err
		}
		mid := len(times) / 2
		ms := (times[mid] + times[(len(times)-1)/2]) / 2
		mib := float64(size) / (1 << 20)
		row := measurement{Operation: op, Cipher: name, Bytes: size, Overhead: extra, Milliseconds: ms,
			MiBPerSecond: mib * 1000 / ms, FastestMiBPerSecond: mib * 1000 / times[0], SlowestMiBPerSecond: mib * 1000 / times[len(times)-1]}
		result.Rows = append(result.Rows, row)
		return progress(len(result.Rows) * 100 / total)
	}
	secret := lac.Random(32)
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
		fmt.Printf("Benchmark gagal: %v\n", err)
	}
	_, err = s.db.Exec("UPDATE benchmark_runs SET state=?,finished=?,result=? WHERE id=? AND state='running'", state, time.Now().UTC().Format(time.RFC3339), string(output), run)
	if err != nil {
		fmt.Printf("Gagal menyimpan hasil benchmark: %v\n", err)
	}
}
